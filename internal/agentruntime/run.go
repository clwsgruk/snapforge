package agentruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"golang.org/x/sys/unix"
)

type invocation struct {
	rejection                       operation.ClassificationRejection
	task                            operation.AgentTask
	output, profile, model, baseURL string
	key, prompt                     []byte
	usage                           usage
}

// Run reads the container's trusted task, prompt, configuration and provider
// key. It writes private attempt files and returns the exit code consumed by
// the host. Cancellation covers OpenCode and the optional correction together.
func Run(ctx context.Context, stderr io.Writer) int {
	r := invocation{output: envOr("MAINTENANCE_OUTPUT", "/output")}

	task, err := readRegularFile(envOr("MAINTENANCE_TASK", "/output/task.json"))
	if err != nil || json.Unmarshal(task, &r.task) != nil ||
		(r.task.OutputContract != operation.ResultContract && r.task.OutputContract != "maintenance-agent-result-v1") {
		return report(stderr, "unsupported agent output contract", 64)
	}

	switch r.task.Purpose {
	case "classify":
		r.profile = "triage"
	case "remediate":
		r.profile = "repair"
	default:
		return report(stderr, "unsupported agent purpose", 64)
	}

	key, err := readRegularFile(envOr("SNAPFORGE_OPENROUTER_KEY_FILE", "/run/agent-credentials/openrouter"))
	if err != nil {
		return report(stderr, "OpenRouter key is unreadable by the agent user", 66)
	}

	r.key = bytes.TrimRight(key, "\n")
	if len(r.key) == 0 {
		return report(stderr, "OpenRouter key file is empty", 66)
	}

	if bytes.IndexByte(r.key, 0) >= 0 {
		return report(stderr, "invalid OpenRouter key file", 66)
	}

	if !r.loadConfig() {
		return report(stderr, "invalid OpenCode configuration", 70)
	}

	for _, directory := range []string{"home", "config", "data", "cache", "state"} {
		if err := os.MkdirAll(filepath.Join("/tmp/opencode", directory), 0o700); err != nil {
			return report(stderr, "cannot prepare OpenCode directories", 70)
		}
	}

	r.prompt, err = readRegularFile(filepath.Join(r.output, "prompt.txt"))
	if err != nil {
		return report(stderr, "cannot read the rendered prompt", 70)
	}

	code := r.run(ctx)
	// Account for both invocations, including provider errors and rejected answers.
	r.usage.Model = r.model
	if err := writeJSON(r.output, "usage.json", r.usage); err != nil {
		return report(stderr, "cannot record agent usage", 70)
	}

	return code
}

func (r *invocation) loadConfig() bool {
	var config struct {
		Agents    map[string]struct{ Model string }
		Providers struct {
			OpenRouter struct{ Settings struct{ BaseURL string } }
		}
	}

	data, err := readRegularFile(envOr("SNAPFORGE_OPENCODE_CONFIG", "/etc/opencode/opencode.json"))
	if err != nil || json.Unmarshal(data, &config) != nil {
		return false
	}

	r.model, r.baseURL = config.Agents[r.profile].Model, config.Providers.OpenRouter.Settings.BaseURL

	return strings.HasPrefix(r.model, "openrouter/") && r.baseURL != ""
}

func (r *invocation) run(ctx context.Context) int {
	first, err := createPrivate(r.output, "transcript.jsonl")
	if err != nil {
		return 70
	}
	defer func() { _ = first.Close() }()

	code := r.attempt(ctx, first, nil)
	if ctx.Err() != nil || code < 67 || code > 69 {
		return code
	}

	// The marker closes the first session and identifies the format issue
	// preceding the independently recorded, provider-only correction.
	if _, err := first.Seek(0, io.SeekEnd); err != nil {
		return 70
	}

	if _, err := fmt.Fprintf(first, "\n{\"type\":\"snapforge_format_retry\",\"code\":%d}\n", code); err != nil {
		return 70
	}

	retry, err := createPrivate(r.output, "retry-events.jsonl")
	if err != nil {
		return 70
	}
	defer func() { _ = retry.Close() }()

	return r.attempt(ctx, retry, first)
}

func (r *invocation) attempt(ctx context.Context, events, first *os.File) int {
	stderrName := "provider-error.log"
	if first != nil {
		stderrName = "retry-provider-error.log"
	}

	stderr, err := createPrivate(r.output, stderrName)
	if err != nil {
		return 70
	}
	defer func() { _ = stderr.Close() }()

	var status int

	if first != nil {
		if _, err := first.Seek(0, io.SeekStart); err != nil {
			return 70
		}

		status = correctClassification(ctx, r.model, r.baseURL, r.prompt, first, r.rejection, r.key, events)
	} else if err := r.openCode(ctx, events, stderr); err != nil {
		// Only a completed OpenCode process may explain its nonzero exit
		// through a provider error. Failed setup or cleanup is terminal.
		if _, ok := errors.AsType[*exec.ExitError](err); !ok {
			return 70
		}

		status = 70
	}

	observed, err := inspect(ctx, events, stderr, &r.usage)
	if err != nil || ctx.Err() != nil {
		return 70
	}

	if first != nil && status == 71 {
		return 71
	}

	switch {
	case observed.refusal:
		return r.providerFailure("provider-refusal")
	case observed.unavailable:
		return r.providerFailure("provider-unavailable")
	case status != 0 || observed.failed:
		return 70
	case r.profile == "repair":
		// Repair writes its own result. Missing or malformed output is retried
		// by the host in a new container with a read-only workspace.
		return 0
	}

	return r.classify(events)
}

func (r *invocation) openCode(ctx context.Context, events, stderr *os.File) error {
	cmd := exec.CommandContext(ctx, "opencode", "--standalone", "--log-level", "warn", "run", "--format", "json", "--agent", r.profile, "--model", r.model)
	cmd.Env = append(os.Environ(), "OPENROUTER_API_KEY="+string(r.key))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(r.prompt), events, stderr
	// A surviving tool may inherit stdin after OpenCode exits. Bound the
	// wait for the Go stdin-copy goroutine as well as the process group.
	cmd.WaitDelay = time.Second

	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}

	pid := cmd.Process.Pid
	// Observe the exit without reaping the leader. Its PID still reserves the
	// process group ID, so the cleanup signal cannot reach a reused group.
	// CommandContext kills the leader on cancellation and wakes this wait.
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}

		if err != nil {
			// A failed wait cannot establish group ownership. Kill the leader
			// via its Go process handle and discard unverified output.
			_ = cmd.Process.Kill()
			_ = cmd.Wait()

			return err
		}

		break
	}

	killErr := unix.Kill(-pid, unix.SIGKILL)
	waitErr := cmd.Wait()

	if killErr != nil && !errors.Is(killErr, unix.ESRCH) {
		return killErr
	}

	if err := reapGroupChildren(pid); err != nil {
		return err
	}

	return waitErr
}

// As PID 1 in the agent container, the launcher adopts orphaned tools. Other
// callers may have none to reap. Restrict waits to this invocation's group.
func reapGroupChildren(pgid int) error {
	for {
		_, err := unix.Wait4(-pgid, nil, 0, nil)
		switch {
		case errors.Is(err, unix.ECHILD):
			return nil
		case err != nil && !errors.Is(err, unix.EINTR):
			return err
		}
	}
}

func (r *invocation) providerFailure(status string) int {
	result := map[string]string{"status": status, "summary": "The model provider did not produce a candidate."}
	if err := writeJSON(r.output, "result.json", result); err != nil {
		return 70
	}

	return 0
}

func (r *invocation) classify(events *os.File) int {
	if _, err := events.Seek(0, io.SeekStart); err != nil {
		return 70
	}

	answer, rejection, status := ClassificationAnswer(events, r.task.OutputContract, r.key)
	r.rejection = rejection

	if len(answer) > 0 {
		answer = append(answer, '\n')
	}

	if err := writePrivate(r.output, "result.json", answer); err != nil {
		return 70
	}

	name := filepath.Base(events.Name()) + ".rejection.json"

	var diagnostic any
	if rejection.Reason != "" {
		diagnostic = rejection
	}

	if err := writeJSON(r.output, name, diagnostic); err != nil {
		return 70
	}

	return status
}

func envOr(name, fallback string) string {
	if s := os.Getenv(name); s != "" {
		return s
	}

	return fallback
}

func report(w io.Writer, message string, code int) int {
	_, _ = fmt.Fprintln(w, message) // Only fixed diagnostics leave the private attempt.

	return code
}
