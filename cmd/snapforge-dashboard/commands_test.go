package main

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/dashboard"
)

func TestDashboardLoggerFormatsUTC(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer

	logger := newLogger(&output, slog.LevelInfo)
	localTime := time.Date(2026, time.December, 1, 15, 30, 12, 345000000, time.FixedZone("fixture", 2*60*60))
	record := slog.NewRecord(localTime, slog.LevelInfo, "information", 0)

	if err := logger.Handler().Handle(t.Context(), record); err != nil {
		t.Fatalf("write dashboard log record: %v", err)
	}

	if want := "time=2026-12-01T13:30:12Z level=INFO msg=information\n"; output.String() != want {
		t.Fatalf("dashboard log = %q, want %q", output.String(), want)
	}
}

func TestDashboardQuietControlsCommandLogger(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name       string
		flags      []string
		loggedInfo bool
	}{
		{name: "default", flags: []string{}, loggedInfo: true},
		{name: "quiet", flags: []string{"--quiet"}},
		{name: "explicit default", flags: []string{"--quiet=false"}, loggedInfo: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			var (
				output bytes.Buffer
				level  slog.LevelVar
			)

			logger := newLogger(&output, &level)
			command := newRootCommand(logger, &level)
			command.SetArgs(test.flags)
			command.SetOut(io.Discard)
			command.SetErr(&output)

			if err := command.ExecuteContext(t.Context()); !errors.Is(err, dashboard.ErrConfig) {
				t.Fatalf("snapforge-dashboard error = %v, want config error", err)
			}

			logger.DebugContext(t.Context(), "debug")
			logger.InfoContext(t.Context(), "information")
			logger.WarnContext(t.Context(), "warning")
			logger.ErrorContext(t.Context(), "error")

			log := output.String()
			if strings.Contains(log, "level=INFO") != test.loggedInfo || strings.Contains(log, "level=WARN") != test.loggedInfo ||
				strings.Contains(log, "level=DEBUG") || !strings.Contains(log, "level=ERROR") {
				t.Fatalf("unexpected dashboard log levels: %q", log)
			}
		})
	}
}

func TestDashboardCommandHelpAndStartupFailures(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name     string
		args     []string
		exit     int
		help     bool
		contains string
	}{
		{name: "help", args: []string{"--help"}, help: true, contains: "--quiet"},
		{name: "short help", args: []string{"-h"}, help: true, contains: "--quiet"},
		{name: "missing config", args: []string{}, exit: 1, contains: "--config is required"},
		{name: "quiet missing config", args: []string{"--quiet"}, exit: 1, contains: "--config is required"},
		{name: "unknown flag", args: []string{"--typo"}, exit: 1, contains: "unknown flag: --typo"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer

			if exit := executeCommand(t.Context(), test.args, &stdout, &stderr); exit != test.exit {
				t.Fatalf("exit = %d, want %d (stderr %q)", exit, test.exit, stderr.String())
			}

			if test.help {
				if !strings.Contains(stdout.String(), test.contains) || stderr.Len() != 0 {
					t.Fatalf("help stdout = %q, stderr = %q", stdout.String(), stderr.String())
				}

				return
			}

			log := stderr.String()
			if stdout.Len() != 0 || !strings.Contains(log, "level=ERROR") || !strings.Contains(log, test.contains) ||
				strings.Count(log, "\n") != 1 {
				t.Fatalf("startup stdout = %q, stderr = %q", stdout.String(), log)
			}
		})
	}
}

func TestDashboardQuietLogsInvalidAppKeyOnStartup(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	keyPath := filepath.Join(directory, "operator-key")
	configPath := filepath.Join(directory, "dashboard.yaml")

	const fixture = "malformed private-key fixture"

	if err := os.WriteFile(keyPath, []byte(fixture), 0o600); err != nil {
		t.Fatalf("write fixture key: %v", err)
	}

	config := "github-app-key-file: " + strconv.Quote(keyPath) + "\n"
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatalf("write fixture config: %v", err)
	}

	var stdout, stderr bytes.Buffer

	if exit := executeCommand(t.Context(), []string{"--quiet", "--config", configPath}, &stdout, &stderr); exit != 1 {
		t.Fatalf("startup exit = %d, want 1", exit)
	}

	log := stderr.String()
	if stdout.Len() != 0 || !strings.Contains(log, "level=ERROR") ||
		!strings.Contains(log, "expected one PEM private key") || strings.Contains(log, fixture) {
		t.Fatalf("startup stdout = %q, stderr = %q", stdout.String(), log)
	}
}
