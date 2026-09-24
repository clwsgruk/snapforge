package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
)

var (
	errInvalidProfileNames      = errors.New("runner profiles require unique non-empty names")
	errSocketPathOccupied       = errors.New("runner socket path exists and is not a Unix socket")
	errInvalidRoot              = errors.New("runner root must be a non-empty directory other than the filesystem root")
	errInvalidSharedPermissions = errors.New("shared directory must grant its group read, write, and traverse access")
	errInvalidProjectPath       = errors.New("snapcraft project path must identify a directory")
	errEscapingValidationPath   = errors.New("tracked validation path escapes worktree")
	errNonRegularValidationFile = errors.New("tracked validation file is not regular")
	errInvalidAgentTask         = errors.New("agent task requires repository and base SHA")
)

// ServerConfig constrains all runner-owned paths and profiles.
// Root must be non-empty and must not resolve to the filesystem root.
// Relative roots are resolved against the process working directory, supporting
// callers that configure a relative state directory.
type ServerConfig struct {
	Socket   string
	Root     string
	Profiles []agent.Profile
}

// Serve runs the local runner until ctx is cancelled. Cancellation allows up to
// 15 seconds for active requests to finish, then closes their connections.
// A graceful shutdown deadline is returned as an error.
func Serve(ctx context.Context, config ServerConfig) error {
	root, err := prepareRoot(config.Root)
	if err != nil {
		return err
	}

	profiles := map[string]agent.Profile{}
	for _, profile := range config.Profiles {
		if profile.Name == "" || profiles[profile.Name].Name != "" {
			return errInvalidProfileNames
		}

		profiles[profile.Name] = profile
	}

	preflightErr := (agent.Podman{}).Preflight(ctx)
	if preflightErr != nil {
		return preflightErr
	}

	mkdirAllErr := os.MkdirAll(filepath.Dir(config.Socket), 0o700)
	if mkdirAllErr != nil {
		return mkdirAllErr
	}

	lstatInfo, lstatStatErr := os.Lstat(config.Socket)
	if lstatStatErr == nil {
		if lstatInfo.Mode()&os.ModeSocket == 0 {
			return errSocketPathOccupied
		}

		removeErr := os.Remove(config.Socket)
		if removeErr != nil {
			return removeErr
		}
	} else if !errors.Is(lstatStatErr, fs.ErrNotExist) {
		return lstatStatErr
	}

	listener, err := net.Listen("unix", config.Socket)
	if err != nil {
		return err
	}

	defer func() { _ = listener.Close() }() // Shutdown or serving errors determine the result.

	chmodErr := os.Chmod(config.Socket, 0o660)
	if chmodErr != nil {
		return errors.Join(chmodErr, listener.Close())
	}

	h := &server{root: root, profiles: profiles, podman: agent.Podman{}, commands: localCommands{}, agentSlot: make(chan struct{}, 1)}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/agent", h.agent)
	mux.HandleFunc("POST /v1/command", h.command)
	mux.HandleFunc("POST /v1/check-tools", h.checkTools)
	mux.HandleFunc("POST /v1/snapcraft-cleanup", h.snapcraftCleanup)
	httpServer := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}

	return serveHTTP(ctx, httpServer, listener, 15*time.Second)
}

func prepareRoot(path string) (string, error) {
	if path == "" {
		return "", errInvalidRoot
	}

	root, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve runner root: %w", err)
	}

	if root == string(filepath.Separator) {
		return "", errInvalidRoot
	}

	mkdirAllErr := os.MkdirAll(root, 0o770)
	if mkdirAllErr != nil {
		return "", mkdirAllErr
	}

	chmodErr := os.Chmod(root, 0o770|os.ModeSetgid)
	if chmodErr != nil {
		return "", chmodErr
	}

	return root, nil
}

type server struct {
	root      string
	profiles  map[string]agent.Profile
	podman    agent.Podman
	commands  localCommands
	agentSlot chan struct{}
}

func (s *server) agent(writer http.ResponseWriter, request *http.Request) {
	var input agentRequest
	if !decodeRequest(writer, request, &input) {
		return
	}

	profile, ok := s.profiles[input.Profile]
	if !ok || !s.allowed(input.Workspace) || !s.allowed(input.Output) {
		writeFailure(writer, http.StatusBadRequest, "unknown profile or path outside runner root")

		return
	}

	if input.Options != nil {
		var err error

		profile, err = input.Options.Apply(profile)
		if err != nil {
			writeFailure(writer, http.StatusBadRequest, err.Error())

			return
		}
	}

	prepareWorkspaceErr := prepareWorkspace(request.Context(), input.Task, input.Workspace)
	if prepareWorkspaceErr != nil {
		writeFailure(writer, http.StatusUnprocessableEntity, prepareWorkspaceErr.Error())

		return
	}

	prepareSharedDirectoryErr := prepareSharedDirectory(input.Output)
	if prepareSharedDirectoryErr != nil {
		writeFailure(writer, http.StatusUnprocessableEntity, prepareSharedDirectoryErr.Error())

		return
	}

	select {
	case s.agentSlot <- struct{}{}:
		defer func() { <-s.agentSlot }()
	case <-request.Context().Done():
		writeFailure(writer, http.StatusRequestTimeout, "agent request was cancelled while queued")

		return
	}

	result, err := s.podman.Run(request.Context(), agent.RunInput{
		Profile: profile, Task: input.Task, Workspace: input.Workspace, OutputDirectory: input.Output,
	})
	if err != nil {
		writeFailure(writer, http.StatusUnprocessableEntity, err.Error())

		return
	}

	writeResult(writer, result)
}

func prepareSharedDirectory(path string) error {
	_, statErr := os.Stat(path)

	created := errors.Is(statErr, fs.ErrNotExist)
	if statErr != nil && !created {
		return statErr
	}

	mkdirAllErr := os.MkdirAll(path, 0o770)
	if mkdirAllErr != nil {
		return mkdirAllErr
	}

	if created {
		chmodErr := os.Chmod(path, 0o770|os.ModeSetgid)
		if chmodErr != nil {
			return chmodErr
		}
	}

	info, err := os.Stat(path)
	if err != nil {
		return err
	}

	if !info.IsDir() || info.Mode().Perm()&0o070 != 0o070 {
		return errInvalidSharedPermissions
	}

	return nil
}

func (s *server) command(writer http.ResponseWriter, request *http.Request) {
	var input Command
	if !decodeRequest(writer, request, &input) {
		return
	}

	if !s.validationCommandAllowed(input) {
		writeFailure(writer, http.StatusBadRequest, "command or path is not allowed")

		return
	}

	if input.Name == "snapcraft" {
		prepareSnapcraftDirectoryErr := prepareSnapcraftDirectory(request.Context(), input.Directory)
		if prepareSnapcraftDirectoryErr != nil {
			writeFailure(writer, http.StatusUnprocessableEntity, prepareSnapcraftDirectoryErr.Error())

			return
		}
	}

	exitCode, duration, err := s.commands.Run(request.Context(), input)
	if err != nil {
		writeFailure(writer, http.StatusUnprocessableEntity, err.Error())

		return
	}

	writeResult(writer, commandResult{ExitCode: exitCode, DurationMS: duration.Milliseconds()})
}

func prepareSnapcraftDirectory(ctx context.Context, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("inspect Snapcraft project directory: %w", err)
	}

	if !info.IsDir() {
		return errInvalidProjectPath
	}

	mode := info.Mode().Perm() | info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) | 0o001

	chmodErr := os.Chmod(path, mode)
	if chmodErr != nil {
		return fmt.Errorf("allow LXD to traverse Snapcraft project directory: %w", chmodErr)
	}

	return normalizeGitWorktreeModes(ctx, path)
}

func normalizeGitWorktreeModes(ctx context.Context, path string) error {
	// A workflow may select a project below the checkout root. Restore Git
	// modes from that owning checkout before LXD copies the selected project.
	for {
		_, err := os.Stat(filepath.Join(path, ".git"))
		if err == nil {
			break
		}

		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("inspect validation Git worktree: %w", err)
		}

		parent := filepath.Dir(path)
		if parent == path {
			return nil
		}

		path = parent
	}

	validateWorkspaceErr := agent.ValidateWorkspace(ctx, path)
	if validateWorkspaceErr != nil {
		return validateWorkspaceErr
	}

	root, err := os.OpenRoot(path)
	if err != nil {
		return fmt.Errorf("open validation worktree: %w", err)
	}

	defer func() { _ = root.Close() }() // Permission updates finish before return.

	command := exec.CommandContext(ctx, "git", gitArguments(path, "ls-files", "--stage", "-z")...)
	command.Dir = path
	command.Env = agent.GitEnvironment()

	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("list tracked validation files: %w: %s", err, output)
	}

	for entry := range bytes.SplitSeq(output, []byte{0}) {
		metadata, name, ok := bytes.Cut(entry, []byte{'\t'})

		fields := bytes.Fields(metadata)
		if !ok || len(fields) == 0 || len(name) == 0 {
			continue
		}

		var mode fs.FileMode

		switch string(fields[0]) {
		case "100644":
			mode = 0o644
		case "100755":
			mode = 0o755
		default:
			continue
		}

		target := filepath.Join(path, filepath.FromSlash(string(name)))

		relative, relErr := filepath.Rel(path, target)
		if relErr != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return fmt.Errorf("%w: %q", errEscapingValidationPath, name)
		}

		info, err := root.Lstat(relative)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}

		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("%w: %q", errNonRegularValidationFile, relative)
		}

		chmodErr := root.Chmod(relative, mode)
		if chmodErr != nil {
			return fmt.Errorf("restore Git mode for %q: %w", relative, chmodErr)
		}
	}

	return nil
}

func (s *server) allowed(value string) bool {
	if !filepath.IsAbs(value) || value != filepath.Clean(value) {
		return false
	}

	absolute, err := filepath.Abs(value)
	if err != nil {
		return false
	}

	relative, err := filepath.Rel(s.root, absolute)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return false
	}

	for current := absolute; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err == nil && info.Mode()&os.ModeSymlink != 0 || err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false
		}

		if current == s.root || current == filepath.Dir(current) {
			return true
		}
	}
}

func prepareWorkspace(ctx context.Context, task agent.Task, workspace string) error {
	if task.Repository == "" || task.BaseSHA == "" {
		return errInvalidAgentTask
	}

	remote, err := agent.RepositoryURL(task.Repository)
	if err != nil {
		return err
	}

	_, statErr := os.Stat(filepath.Join(workspace, ".git"))
	if errors.Is(statErr, fs.ErrNotExist) {
		prepareSharedDirectoryErr := prepareSharedDirectory(filepath.Dir(workspace))
		if prepareSharedDirectoryErr != nil {
			return prepareSharedDirectoryErr
		}

		runErr := run(ctx, "git", "clone", "--filter=blob:none", remote, workspace)
		if runErr != nil {
			return runErr
		}
	}

	validateRepositoryErr := agent.ValidateRepository(ctx, workspace, task.Repository)
	if validateRepositoryErr != nil {
		return validateRepositoryErr
	}

	runGitInErr := runGitIn(ctx, workspace, "fetch", "origin", task.BaseSHA)
	if runGitInErr != nil {
		return runGitInErr
	}

	return runGitIn(ctx, workspace, "checkout", "--detach", task.BaseSHA)
}

func decodeRequest(writer http.ResponseWriter, request *http.Request, target any) bool {
	request.Body = http.MaxBytesReader(writer, request.Body, 1<<20)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()

	decodeErr := decoder.Decode(target)
	if decodeErr != nil {
		writeFailure(writer, http.StatusBadRequest, "invalid request")

		return false
	}

	return true
}

func writeFailure(writer http.ResponseWriter, status int, message string) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(map[string]string{"error": message}) // The response status is already committed.
}

func writeResult(writer http.ResponseWriter, value any) {
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(value) // The response body cannot be recovered after a partial write.
}

type localCommands struct{}

func (localCommands) Run(ctx context.Context, input Command) (int, time.Duration, error) {
	started := time.Now()

	log, err := openCommandLog(input.LogPath)
	if err != nil {
		return 1, 0, err
	}

	chmodErr := log.Chmod(0o644)
	if chmodErr != nil {
		return 1, 0, errors.Join(chmodErr, log.Close())
	}

	command := exec.CommandContext(ctx, input.Name, input.Arguments...)
	command.Dir, command.Stdout, command.Stderr = input.Directory, log, log
	runErr := command.Run()
	closeErr := log.Close()
	exitCode := 0

	if exitError, ok := errors.AsType[*exec.ExitError](runErr); ok {
		exitCode, runErr = exitError.ExitCode(), nil
	} else if runErr != nil {
		exitCode = 1
	}

	return exitCode, time.Since(started), errors.Join(runErr, closeErr)
}
