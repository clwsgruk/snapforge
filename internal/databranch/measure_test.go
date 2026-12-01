package databranch

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/snapshot"
)

type fakeMeasurementGitHub struct {
	sha  string
	data []byte
}

func (f fakeMeasurementGitHub) Get(_ context.Context, endpoint string, target any) error {
	if endpoint != "repos/clwsgruk/snapforge/git/ref/heads/data" {
		return &unexpectedMeasurementRequest{endpoint}
	}

	data, err := json.Marshal(map[string]any{"object": map[string]any{"type": "commit", "sha": f.sha}})
	if err != nil {
		return err
	}

	return json.Unmarshal(data, target)
}

func (f fakeMeasurementGitHub) RawContents(_ context.Context, repository, path, sha string) ([]byte, error) {
	if repository != "clwsgruk/snapforge" || path != "dashboard.json" || sha != f.sha {
		return nil, &unexpectedMeasurementRequest{repository + " " + path + " " + sha}
	}

	return f.data, nil
}

type unexpectedMeasurementRequest struct{ value string }

func (e *unexpectedMeasurementRequest) Error() string { return "unexpected request: " + e.value }

func TestMeasureRealGitHistoryAndPinnedSnapshot(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git executable is required for the measurement integration fixture")
	}

	source := filepath.Join(t.TempDir(), "source")
	if err := os.MkdirAll(source, 0o700); err != nil {
		t.Fatalf("create source repository: %v", err)
	}

	gitTestCommand(t, source, nil, "init", "--quiet", "--initial-branch=data")

	first := measurementDashboard(t, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))
	writeMeasurementDashboard(t, source, first)
	gitTestCommand(t, source, nil, "add", "dashboard.json")
	gitTestCommand(t, source, []string{"GIT_AUTHOR_DATE=2026-11-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-11-01T00:00:00Z"}, "commit", "--quiet", "-m", "first")

	second := measurementDashboard(t, time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC))
	writeMeasurementDashboard(t, source, second)
	gitTestCommand(t, source, nil, "add", "dashboard.json")
	gitTestCommand(t, source, []string{"GIT_AUTHOR_DATE=2026-11-29T00:00:00Z", "GIT_COMMITTER_DATE=2026-11-29T00:00:00Z"}, "commit", "--quiet", "-m", "second")

	head := strings.TrimSpace(gitTestCommand(t, source, nil, "rev-parse", "HEAD"))

	// The remote ref advanced after the dashboard API returned its pinned
	// head. The extra generation must not change any measured metric.
	third := measurementDashboard(t, time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC))
	writeMeasurementDashboard(t, source, third)
	gitTestCommand(t, source, nil, "add", "dashboard.json")
	gitTestCommand(t, source, []string{"GIT_AUTHOR_DATE=2026-11-30T00:00:00Z", "GIT_COMMITTER_DATE=2026-11-30T00:00:00Z"}, "commit", "--quiet", "-m", "third")

	measuredAt := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	times := []time.Time{measuredAt, measuredAt, measuredAt.Add(125 * time.Millisecond)}
	clock := func() time.Time {
		value := times[0]
		times = times[1:]

		return value
	}
	service := NewMeasurer(fakeMeasurementGitHub{sha: head, data: second}, nil, clock)

	result, err := service.Measure(t.Context(), MeasureRequest{
		Repository: "clwsgruk/snapforge", CloneURL: source, WorkDirectory: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("Measure(): %v", err)
	}

	measure := result.Measure
	if result.HeadSHA != head || measure.TreeBytes != int64(len(second)) || measure.DashboardBytes != int64(len(second)) ||
		measure.FileCount != 1 || measure.CommitCount != 2 || measure.SnapshotFetchMilliseconds != 125 {
		t.Fatalf("Measure() = %+v, head %s", measure, result.HeadSHA)
	}

	if measure.WeeklyGrowthBytes <= 0 || measure.ReachableHistoryBytes <= measure.WeeklyGrowthBytes {
		t.Fatalf("reachable history and weekly growth were not measured: %+v", measure)
	}

	if measure.SnapshotOverThreshold() || measure.HistoryOverThreshold() {
		t.Fatalf("small fixture raised a threshold flag: %+v", measure)
	}

	recent := time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)
	firstHead := strings.TrimSpace(gitTestCommand(t, source, nil, "rev-parse", head+"^"))
	initial := NewMeasurer(fakeMeasurementGitHub{sha: firstHead, data: first}, nil, func() time.Time { return recent })

	firstResult, err := initial.Measure(t.Context(), MeasureRequest{
		Repository: "clwsgruk/snapforge", CloneURL: source, WorkDirectory: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("Measure() before first full week: %v", err)
	}

	firstMeasure := firstResult.Measure
	if firstMeasure.WeeklyGrowthBytes != firstMeasure.ReachableHistoryBytes || firstMeasure.ReachableHistoryBytes <= 0 {
		t.Fatalf("first week's growth was not measured from zero: %+v", firstMeasure)
	}
}

func measurementDashboard(t *testing.T, generatedAt time.Time) []byte {
	t.Helper()

	dashboard := snapshot.Dashboard{
		SchemaVersion: snapshot.DashboardSchemaVersion, GeneratedAt: generatedAt, ApplicationVersion: generatedAt.Format("2006-01-02"),
		Schedule: snapshot.MonitorSchedule(), Observations: snapshot.EmptySnapshot(), Settings: map[string]json.RawMessage{},
	}

	data, err := dashboard.Encode()
	if err != nil {
		t.Fatalf("encode dashboard fixture: %v", err)
	}

	return data
}

func writeMeasurementDashboard(t *testing.T, source string, data []byte) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(source, "dashboard.json"), data, 0o600); err != nil {
		t.Fatalf("write dashboard fixture: %v", err)
	}
}

func gitTestCommand(t *testing.T, directory string, environment []string, arguments ...string) string {
	t.Helper()

	command := exec.CommandContext(t.Context(), "git", arguments...)
	command.Dir = directory

	command.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Snapforge Test", "GIT_AUTHOR_EMAIL=snapforge@example.invalid",
		"GIT_COMMITTER_NAME=Snapforge Test", "GIT_COMMITTER_EMAIL=snapforge@example.invalid",
	)
	command.Env = append(command.Env, environment...)

	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", arguments, err, output)
	}

	return string(output)
}
