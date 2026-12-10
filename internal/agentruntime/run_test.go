package agentruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"hegel.dev/go/hegel"
)

func TestOpenCodeStopsToolsBeforeInspectingOutput(t *testing.T) {
	// In the image the launcher is PID 1. An isolated subreaper reproduces
	// its orphan-adoption behavior without Docker or affecting other tests.
	if os.Getenv("SNAPFORGE_TEST_SUBREAPER") != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestOpenCodeStopsToolsBeforeInspectingOutput$")

		cmd.Env = append(os.Environ(), "SNAPFORGE_TEST_SUBREAPER=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("subreaper fixture: %v: %s", err, out)
		}

		return
	}

	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name     string
		cancel   bool
		wantExit int
	}{
		{"success", false, 0}, {"process failure", false, 9}, {"cancellation", true, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			ready := filepath.Join(dir, "started")
			t.Setenv("SNAPFORGE_TEST_READY", ready)
			t.Setenv("SNAPFORGE_TEST_EXIT", strconv.Itoa(tc.wantExit))
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

			script := `#!/bin/sh
sleep 10 &
printf '%s %s' "$$" "$!" > "$SNAPFORGE_TEST_READY.tmp"
mv "$SNAPFORGE_TEST_READY.tmp" "$SNAPFORGE_TEST_READY"
if [ "$SNAPFORGE_TEST_EXIT" = "-1" ]; then wait; fi
exit "$SNAPFORGE_TEST_EXIT"
`
			if err := os.WriteFile(filepath.Join(dir, "opencode"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}

			events := testFile(t, dir, "events")
			stderr := testFile(t, dir, "stderr")
			r := invocation{profile: "repair", model: "openrouter/test", key: []byte("fixture-secret")}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			done := make(chan error, 1)
			go func() { done <- r.openCode(ctx, events, stderr) }()

			pids := readProcessIDs(ctx, t, ready)

			if tc.cancel {
				cancel()
			}

			err := <-done
			code := 0

			if err != nil {
				exit, ok := errors.AsType[*exec.ExitError](err)
				if !ok {
					t.Fatal(err)
				}

				code = exit.ExitCode()
			}

			if code != tc.wantExit {
				t.Fatalf("OpenCode exit %d, want %d", code, tc.wantExit)
			}

			for _, pid := range pids {
				if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
					t.Fatalf("OpenCode session process %d was not reaped", pid)
				}
			}
		})
	}
}

func readProcessIDs(ctx context.Context, t *testing.T, ready string) [2]int {
	t.Helper()

	for {
		data, err := os.ReadFile(ready)
		if err == nil {
			var ids [2]int
			if n, err := fmt.Sscanf(string(data), "%d %d", &ids[0], &ids[1]); err != nil || n != 2 || ids[0] <= 1 || ids[1] <= 1 {
				t.Fatalf("invalid process IDs %q", data)
			}

			return ids
		}

		select {
		case <-ctx.Done():
			t.Fatal("OpenCode fixture failed to start")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func testFile(t *testing.T, dir, name string) *os.File {
	t.Helper()

	file, err := createPrivate(dir, name)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = file.Close() })

	return file
}

func TestPrivateOutputReplacesLinks(t *testing.T) {
	dir := t.TempDir()

	original := filepath.Join(dir, "fixture")
	if err := os.WriteFile(original, []byte("unchanged"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, link := range []func(string, string) error{os.Symlink, os.Link} {
		name := filepath.Join(dir, "result.json")
		if err := link(original, name); err != nil {
			t.Fatal(err)
		}

		if err := writePrivate(dir, "result.json", []byte("private")); err != nil {
			t.Fatal(err)
		}

		source, err := os.ReadFile(original)

		info, statErr := os.Lstat(name)
		if err != nil || string(source) != "unchanged" || statErr != nil || info.Mode() != 0o600 {
			t.Fatalf("output write affected link target or made output public: %v, %v", err, statErr)
		}

		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProviderFailurePrecedence(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MAINTENANCE_OUTPUT", dir)
	task, config, key := filepath.Join(dir, "task"), filepath.Join(dir, "config"), filepath.Join(dir, "key")
	t.Setenv("MAINTENANCE_TASK", task)
	t.Setenv("SNAPFORGE_OPENCODE_CONFIG", config)
	t.Setenv("SNAPFORGE_OPENROUTER_KEY_FILE", key)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	files := map[string]string{
		task:                             `{"purpose":"remediate","output_contract":"maintenance-agent-result-v2"}`,
		config:                           `{"agents":{"repair":{"model":"openrouter/test"}},"providers":{"openrouter":{"settings":{"baseURL":"https://fixture.invalid"}}}}`,
		key:                              "fixture-secret\n",
		filepath.Join(dir, "prompt.txt"): "a private repair prompt",
		filepath.Join(dir, "opencode"): `#!/bin/sh
printf '%s\n' '{"type":"error","error":{"type":"internal"}}' '{"type":"error","error":{"type":"provider.auth"}}' '{"type":"error","error":{"message":"content\u005fpolicy"}}'
echo "$OPENROUTER_API_KEY" >&2
exit 42
`,
	}
	for name, data := range files {
		if err := os.WriteFile(name, []byte(data), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	var diagnostic bytes.Buffer
	if status := Run(t.Context(), &diagnostic); status != 0 || diagnostic.Len() != 0 {
		t.Fatalf("status=%d, public diagnostic=%q", status, diagnostic.String())
	}

	data, err := os.ReadFile(filepath.Join(dir, "result.json"))

	var result map[string]string
	if err != nil || json.Unmarshal(data, &result) != nil || result["status"] != "provider-refusal" || strings.Contains(string(data), "fixture-secret") {
		t.Fatalf("unexpected provider failure %s, %v", data, err)
	}
}

func TestUsageCountsFirstStepPerInvocation(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		input := hegel.Draw(ht, hegel.Integers(0, 9999))
		output := hegel.Draw(ht, hegel.Integers(0, 9999))
		repeats := hegel.Draw(ht, hegel.Integers(1, 5))
		id := hegel.Draw(ht, hegel.SampledFrom([]string{"one", "two", ""}))

		part, err := json.Marshal(map[string]any{"id": id, "tokens": map[string]any{"input": float64(input) + 0.25, "output": output}})
		if err != nil {
			ht.Fatal(err)
		}

		var total usage

		for range 2 {
			seen := make(map[string]bool)
			for range repeats {
				if err := total.add(part, seen); err != nil {
					ht.Fatal(err)
				}
			}
		}

		if total.InputTokens != int64(input)*2 || total.OutputTokens != int64(output)*2 {
			ht.Fatalf("total=%+v for input=%d, output=%d and %d duplicate events", total, input, output, repeats)
		}
	})
}

func TestUsageRejectsOverflow(t *testing.T) {
	total := usage{InputTokens: math.MaxInt64}

	err := total.add(json.RawMessage(`{"id":"id","tokens":{"input":1}}`), map[string]bool{})
	if !errors.Is(err, errUsageOverflow) || total.InputTokens != math.MaxInt64 {
		t.Fatalf("overflowed usage total: %+v, %v", total, err)
	}
}

func TestAgentTaskAndCredentialFailuresStayPrivate(t *testing.T) {
	for _, tc := range []struct {
		name, purpose, contract string
		code                    int
	}{
		{"unrecognized contract", "classify", "fixture-private-invalid", 64},
		{"unrecognized purpose", "fixture-private-invalid", "maintenance-agent-result-v1", 64},
		{"unreadable key", "classify", "maintenance-agent-result-v2", 66},
		{"empty key", "remediate", "maintenance-agent-result-v2", 66},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			task := filepath.Join(dir, "task.json")

			data, err := json.Marshal(map[string]string{"purpose": tc.purpose, "output_contract": tc.contract})
			if err != nil {
				t.Fatal(err)
			}

			if err := os.WriteFile(task, data, 0o600); err != nil {
				t.Fatal(err)
			}

			key := filepath.Join(dir, "key")
			if tc.name == "empty key" {
				if err := os.WriteFile(key, []byte("\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			t.Setenv("SNAPFORGE_OPENROUTER_KEY_FILE", key)
			t.Setenv("MAINTENANCE_TASK", task)
			t.Setenv("MAINTENANCE_OUTPUT", dir)

			var log bytes.Buffer
			if status := Run(t.Context(), &log); status != tc.code || log.Len() == 0 || strings.Contains(log.String(), "fixture-private") {
				t.Fatalf("status=%d, diagnostic=%q", status, log.String())
			}

			if _, err := os.Stat(filepath.Join(dir, "transcript.jsonl")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("invalid setup started an invocation")
			}
		})
	}
}
