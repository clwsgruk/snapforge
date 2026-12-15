package main

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestReportErrorRedactsCredentials(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		secret := "ghp_" + hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9]{36}`, true))

		var output bytes.Buffer

		reportError(&output, fmt.Errorf("%w: %s", io.ErrUnexpectedEOF, secret))

		text := output.String()
		if strings.Contains(text, secret) {
			ht.Fatal("credential survived process error reporting")
		}

		if !operation.IsDiagnostic(strings.TrimSuffix(text, "\n")) {
			ht.Fatal("process error is not a redaction fixed point")
		}
	})
}

func captureWorkerCommand(t *testing.T, args []string) (string, string, error) {
	t.Helper()

	command := newRootCommand(workerDependencies{})

	var stdout, stderr bytes.Buffer

	command.SetOut(&stdout)
	command.SetErr(&stderr)
	command.SetArgs(args)

	err := command.ExecuteContext(t.Context())
	if err != nil {
		reportError(&stderr, err)
	}

	return stdout.String(), stderr.String(), err
}
