package runner

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestStaleSnapcraftInstance(t *testing.T) {
	cutoff := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	old := cutoff.Add(-time.Hour)
	recent := cutoff.Add(time.Hour)

	for _, test := range []struct {
		name     string
		instance lxdInstance
		want     bool
	}{
		{name: "stale stopped build", instance: lxdInstance{Name: "snapcraft-signal-desktop-amd64-123", Status: "Stopped", Type: "container", CreatedAt: old, LastUsed: old}, want: true},
		{name: "running build", instance: lxdInstance{Name: "snapcraft-signal-desktop-amd64-123", Status: "Running", Type: "container", CreatedAt: old, LastUsed: old}},
		{name: "recent build", instance: lxdInstance{Name: "snapcraft-signal-desktop-amd64-123", Status: "Stopped", Type: "container", CreatedAt: recent, LastUsed: recent}},
		{name: "recent use", instance: lxdInstance{Name: "snapcraft-signal-desktop-amd64-123", Status: "Stopped", Type: "container", CreatedAt: old, LastUsed: recent}},
		{name: "base image", instance: lxdInstance{Name: "base-instance-snapcraft-buildd-base-v71", Status: "Stopped", Type: "container", CreatedAt: old, LastUsed: old}},
		{name: "invalid name", instance: lxdInstance{Name: "snapcraft-../other", Status: "Stopped", Type: "container", CreatedAt: old, LastUsed: old}},
		{name: "VM", instance: lxdInstance{Name: "snapcraft-signal-desktop-amd64-123", Status: "Stopped", Type: "virtual-machine", CreatedAt: old, LastUsed: old}},
		{name: "missing creation", instance: lxdInstance{Name: "snapcraft-signal-desktop-amd64-123", Status: "Stopped", Type: "container"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := staleSnapcraftInstance(test.instance, cutoff); got != test.want {
				t.Errorf("staleSnapcraftInstance(%+v) = %t, want %t", test.instance, got, test.want)
			}
		})
	}
}

func TestCleanupSnapcraftContainersDeletesOnlyStaleStoppedBuilds(t *testing.T) {
	dir := t.TempDir()
	fixture := filepath.Join(dir, "instances.json")
	log := filepath.Join(dir, "deleted")

	instances := `[
		{"name":"snapcraft-old-amd64-1","status":"Stopped","type":"container","created_at":"2026-09-24T07:00:00Z","last_used_at":"2026-09-24T08:00:00Z"},
		{"name":"snapcraft-active-amd64-1","status":"Running","type":"container","created_at":"2026-09-24T07:00:00Z","last_used_at":"2026-09-24T08:00:00Z"},
		{"name":"snapcraft-recent-amd64-1","status":"Stopped","type":"container","created_at":"2026-09-24T11:00:00Z","last_used_at":"2026-09-24T11:00:00Z"},
		{"name":"base-instance-snapcraft-buildd-base-v71","status":"Stopped","type":"container","created_at":"2026-09-24T07:00:00Z","last_used_at":"2026-09-24T08:00:00Z"}
	]`
	if err := os.WriteFile(fixture, []byte(instances), 0o600); err != nil {
		t.Fatalf("write LXD fixture: %v", err)
	}

	script := "#!/bin/sh\nif [ \"$1 $2 $3\" = \"--project snapcraft list\" ]; then cat \"$SNAPCRAFT_CLEANUP_TEST_FIXTURE\"; exit; fi\n" +
		"if [ \"$1 $2 $3\" = \"--project snapcraft delete\" ]; then printf '%s\\n' \"$4\" >> \"$SNAPCRAFT_CLEANUP_TEST_LOG\"; exit; fi\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "lxc"), []byte(script), 0o700); err != nil {
		t.Fatalf("write fake LXD command: %v", err)
	}

	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SNAPCRAFT_CLEANUP_TEST_FIXTURE", fixture)
	t.Setenv("SNAPCRAFT_CLEANUP_TEST_LOG", log)

	result, err := cleanupSnapcraftContainers(t.Context(), time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC))
	if err != nil || !slices.Equal(result.Removed, []string{"snapcraft-old-amd64-1"}) || result.Skipped != 3 {
		t.Fatalf("cleanup = %+v, %v", result, err)
	}

	deleted, err := os.ReadFile(log)
	if err != nil || strings.TrimSpace(string(deleted)) != "snapcraft-old-amd64-1" {
		t.Fatalf("deleted = %q, %v", deleted, err)
	}
}
