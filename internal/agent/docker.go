package agent

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	errDockerUnavailable      = errors.New("Docker is not installed")
	errDockerHostRequired     = errors.New("agent runner requires a local Linux Docker daemon")
	errNonRootUserRequired    = errors.New("agent runner requires a non-root host user and group")
	errOverlappingDirectories = errors.New("workspace and output directories must not overlap")
	errCheckoutBaseMismatch   = errors.New("agent checkout HEAD does not match the recorded base")
	errUnsafeCredentialSource = errors.New("agent credential must be a runner-owned regular file with mode 0600")
	errChangedGitMetadata     = errors.New("agent changed protected Git metadata")
	errChangedBaseCommit      = errors.New("agent changed the recorded base commit")
	errUnsupportedContract    = errors.New("unsupported agent output contract")
	errUnsupportedPurpose     = errors.New("unsupported agent purpose")
)

const localDockerSocket = "unix:///var/run/docker.sock"

// Docker runs agent profiles on the hosted runner's local Docker daemon.
type Docker struct{ Evidence *EvidenceRecorder }

// Preflight verifies the runner's local Docker daemon and non-root identity.
func (Docker) Preflight(ctx context.Context) error {
	if os.Geteuid() == 0 || os.Getegid() == 0 {
		return errNonRootUserRequired
	}

	if _, err := exec.LookPath("docker"); err != nil {
		return errDockerUnavailable
	}

	command := dockerCommand(ctx, "info", "--format", "{{.OSType}}")

	output, err := command.Output()
	if err != nil {
		return fmt.Errorf("inspect local Docker daemon: %w", err)
	}

	if strings.TrimSpace(string(output)) != "linux" {
		return errDockerHostRequired
	}

	return nil
}

// Run bounds the task and any correction by one deadline. A repair correction
// runs in a fresh container with the workspace mounted read-only.
func (d Docker) Run(ctx context.Context, input RunInput) (Result, error) {
	started := time.Now()

	if input.Profile.image == "" {
		return Result{}, errOpenCodeImage
	}

	if input.Task.Purpose != Classify && input.Task.Purpose != Remediate {
		return Result{}, errUnsupportedPurpose
	}

	if !operation.ValidResultContract(input.Task.OutputContract) {
		return Result{}, errUnsupportedContract
	}

	runContext, cancel := context.WithTimeout(ctx, input.Profile.timeout)
	defer cancel()

	if err := d.Preflight(runContext); err != nil {
		return Result{}, err
	}

	workspace, outputDirectory, err := agentDirectories(input)
	if err != nil {
		return Result{}, err
	}

	if err := ValidateRepository(runContext, workspace, input.Task.Repository); err != nil {
		return Result{}, err
	}

	before, err := metadataSnapshot(workspace)
	if err != nil {
		return Result{}, err
	}

	head, err := workspaceGitCommand(runContext, workspace, "rev-parse", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(head)) != input.Task.BaseSHA {
		return Result{}, errCheckoutBaseMismatch
	}

	input.Task.RepositoryRef = "/workspace"

	return d.executeAttempt(runContext, input, workspace, outputDirectory, before, started)
}

func (d Docker) executeAttempt(ctx context.Context, input RunInput, workspace, output string, before [32]byte, started time.Time) (Result, error) {
	messages, err := messagesFor(input.Task.Purpose)
	if err != nil {
		return Result{}, err
	}

	if d.Evidence != nil {
		if err := d.Evidence.prompt(input, messages); err != nil {
			return Result{}, err
		}
	}

	var (
		first                Result
		previous, diagnostic string
	)

	for {
		dir, provider, err := prepareAttemptOutput(output, input.Task)
		if err != nil {
			return Result{}, err
		}

		if previous != "" {
			if err := prepareResultCorrection(provider, previous, diagnostic); err != nil {
				return Result{}, err
			}

			input.EvidenceName += "-retry"
		}

		readOnlyWorkspace := input.Task.Purpose == Classify || previous != ""
		result, runErr := invokeAgent(ctx, input, workspace, dir, provider, before, readOnlyWorkspace)
		diagnostic = ResultDiagnostic(runErr)

		retry := previous == "" && input.Task.Purpose == Remediate && diagnostic != "" && ctx.Err() == nil
		if d.Evidence != nil {
			if err := d.Evidence.recordSessions(input, messages.Model, provider, result, runErr, retry); err != nil {
				return Result{}, errors.Join(err, runErr)
			}
		}

		if retry {
			first, previous = result, provider

			continue
		}

		if first.InputTokens > math.MaxInt64-result.InputTokens || first.OutputTokens > math.MaxInt64-result.OutputTokens {
			return Result{}, errors.Join(runErr, &stageFailure{stage: "agent-usage-contract", cause: errInvalidAgentUsage})
		}

		result.InputTokens += first.InputTokens
		result.OutputTokens += first.OutputTokens
		result.RunnerSeconds = int64(time.Since(started) / time.Second)

		return result, runErr
	}
}

func invokeAgent(ctx context.Context, input RunInput, workspace, dir, provider string, before [32]byte, readOnlyWorkspace bool) (Result, error) {
	if err := runAgentContainer(ctx, input, workspace, dir, provider, readOnlyWorkspace); err != nil {
		return Result{}, err
	}

	return collectAgentOutput(ctx, input, workspace, dir, provider, before)
}

func agentDirectories(input RunInput) (string, string, error) {
	workspace, err := realDirectory(input.Workspace)
	if err != nil {
		return "", "", fmt.Errorf("workspace: %w", err)
	}

	outputDirectory, err := realDirectory(input.OutputDirectory)
	if err != nil {
		return "", "", fmt.Errorf("output directory: %w", err)
	}

	if directoryContains(workspace, outputDirectory) || directoryContains(outputDirectory, workspace) {
		return "", "", errOverlappingDirectories
	}

	return workspace, outputDirectory, nil
}

func runAgentContainer(ctx context.Context, input RunInput, workspace, outputDirectory, providerDirectory string, readOnlyWorkspace bool) error {
	// Use the fresh attempt directory to avoid collisions on retries and concurrent jobs.
	identity := sha256.Sum256([]byte(outputDirectory))
	name := fmt.Sprintf("snapforge-agent-attempt-%x", identity[:12])

	arguments, err := containerArguments(input.Profile, workspace, providerDirectory, name, readOnlyWorkspace)
	if err != nil {
		return err
	}

	logFile, err := createOutput(outputDirectory, "execution.log")
	if err != nil {
		return fmt.Errorf("create agent log: %w", err)
	}

	command := dockerCommand(ctx, arguments...)
	command.Stdout, command.Stderr = logFile, logFile

	runErr := command.Run()

	closeErr := logFile.Close()
	if runErr == nil && closeErr == nil {
		return nil
	}

	if runErr != nil {
		runErr = &stageFailure{stage: containerFailure(ctx, runErr), cause: runErr}
	}

	return errors.Join(runErr, closeErr, removeAgentContainer(ctx, name))
}

func removeAgentContainer(ctx context.Context, name string) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()

	// The auto-remove container may already have exited before cleanup starts.
	output, err := dockerCommand(cleanup, "container", "rm", "--force", name).CombinedOutput()
	if err != nil && !strings.Contains(string(output), "No such container: "+name) {
		return fmt.Errorf("remove failed agent container: %w", err)
	}

	return nil
}

func collectAgentOutput(ctx context.Context, input RunInput, workspace, outputDirectory, providerDirectory string, before [32]byte) (Result, error) {
	task := input.Task
	if err := ValidateRepository(ctx, workspace, task.Repository); err != nil {
		return Result{}, err
	}

	after, err := metadataSnapshot(workspace)
	if err != nil || before != after {
		return Result{}, errChangedGitMetadata
	}

	head, err := workspaceGitCommand(ctx, workspace, "rev-parse", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(head)) != task.BaseSHA {
		return Result{}, errChangedBaseCommit
	}

	key, err := providerCredential(input.Profile.credentialPath)
	if err != nil {
		return Result{}, err
	}

	result, resultErr := providerResult(providerDirectory, key, task)
	if resultErr != nil && ResultDiagnostic(resultErr) == "" {
		return Result{}, resultErr
	}

	if err := checkProviderOutput(ctx, workspace, input, result, key); err != nil {
		return Result{}, err
	}

	if resultErr != nil {
		return result, resultErr
	}

	result.LogPath = filepath.Join(outputDirectory, "execution.log")

	if task.Purpose == Remediate {
		result.PatchPath, err = canonicalPatch(ctx, workspace, task.BaseSHA, outputDirectory)
		if err != nil {
			return Result{}, err
		}
	}

	return result, nil
}

func dockerCommand(ctx context.Context, arguments ...string) *exec.Cmd {
	// A Linux procfs directory cannot contain user-supplied client configuration.
	arguments = append([]string{"--config", "/proc/self", "--host", localDockerSocket}, arguments...)
	command := exec.CommandContext(ctx, "docker", arguments...)
	command.Env = dockerEnvironment()

	return command
}

func dockerUser() string {
	return fmt.Sprintf("%d:%d", os.Geteuid(), os.Getegid())
}

// dockerEnvironment keeps ambient client settings and job credentials out of
// the local Docker CLI. Each container's own environment is set explicitly.
func dockerEnvironment() []string {
	allowed := map[string]bool{
		"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "SHELL": true,
		"LANG": true, "LC_ALL": true, "XDG_RUNTIME_DIR": true, "TMPDIR": true,
	}
	environment := make([]string, 0, len(allowed))

	for _, value := range os.Environ() {
		name, _, _ := strings.Cut(value, "=")
		if allowed[name] || strings.HasPrefix(name, "SNAPFORGE_TEST_") {
			environment = append(environment, value)
		}
	}

	return environment
}

func workspaceGitCommand(ctx context.Context, workspace string, arguments ...string) *exec.Cmd {
	arguments = append([]string{"-c", "safe.directory=" + workspace, "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.attributesFile=/dev/null"}, arguments...)
	command := exec.CommandContext(ctx, "git", arguments...)
	command.Dir = workspace
	command.Env = GitEnvironment()

	return command
}

func directoryContains(root, path string) bool {
	relative, err := filepath.Rel(root, path)

	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
