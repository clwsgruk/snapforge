package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestAgentCommand(t *testing.T) {
	t.Setenv("SNAPFORGE_OPENROUTER_KEY_FILE", "/missing-agent-key")
	t.Setenv("MAINTENANCE_TASK", "/missing-agent-task")

	for _, tc := range []struct {
		args   []string
		code   int
		output string
	}{
		{nil, 0, "Usage:"},
		{[]string{"-h"}, 0, "Usage:"},
		{[]string{"--help"}, 0, "Usage:"},
		{[]string{"help", "run"}, 0, "MAINTENANCE_OUTPUT"},
		{[]string{"run", "--help"}, 0, "SNAPFORGE_OPENROUTER_KEY_FILE"},
		{[]string{"version"}, 0, releaseVersion + "\n"},
		{[]string{"unknown"}, 64, "Usage:"},
		{[]string{"version", "extra"}, 64, "Usage:"},
		{[]string{"run"}, 64, "unsupported agent output contract"},
	} {
		t.Run(strings.Join(tc.args, "_"), func(t *testing.T) {
			var out, errOut bytes.Buffer

			code := command(tc.args, &out, &errOut)

			got, other := out.String(), errOut.String()
			if tc.code != 0 {
				got, other = other, got
			}

			matches := strings.Contains(got, tc.output)
			if tc.code == 0 && len(tc.args) == 1 && tc.args[0] == "version" {
				matches = got == tc.output
			}

			if code != tc.code || !matches || other != "" {
				t.Fatalf("command %q returned %d, stdout=%q stderr=%q", tc.args, code, out.String(), errOut.String())
			}
		})
	}
}
