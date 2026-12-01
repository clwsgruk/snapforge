// Package measurement records data-branch size, growth and snapshot-fetch metrics.
package measurement

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

var (
	errMeasureInput   = errors.New("measurement requires GitHub and a controller repository")
	measureRepository = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	measureCommitSHA  = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
)

// GitHub reads one pinned data head and its raw dashboard snapshot.
type GitHub interface {
	Get(context.Context, string, any) error
	RawContents(context.Context, string, string, string) ([]byte, error)
}

// Git runs the local Git operations needed to measure reachable history.
type Git interface {
	Run(context.Context, string, ...string) error
	Output(context.Context, string, ...string) ([]byte, error)
}

// Request identifies the branch to measure. CloneURL defaults to the public
// controller repository; tests may provide a local remote without credentials.
type Request struct {
	Repository    string
	CloneURL      string
	WorkDirectory string
	SnapshotPath  string
}

// Result binds measurements to the exact data commit inspected throughout.
type Result struct {
	HeadSHA string
	Measure operation.Measure
}

// Service measures the pinned data head without maintaining local runtime state.
type Service struct {
	github GitHub
	git    Git
	now    func() time.Time
}

// New constructs a measurement service. Nil Git uses the git executable and a
// nil clock uses time.Now.
func New(github GitHub, git Git, now func() time.Time) *Service {
	if git == nil {
		git = systemGit{}
	}

	if now == nil {
		now = time.Now
	}

	return &Service{github: github, git: git, now: now}
}

// Measure resolves the data head once, times only the raw dashboard fetch at
// that SHA, and measures all Git objects reachable from the same commit. A
// concurrent fast-forward does not mix revisions or inflate the measurement:
// the fresh bare repository fetches only the pinned commit and its ancestors.
func (s *Service) Measure(ctx context.Context, request Request) (Result, error) {
	if s.github == nil || !measureRepository.MatchString(request.Repository) {
		return Result{}, errMeasureInput
	}

	measuredAt := s.now().UTC()

	reader := databranch.Reader{Repository: request.Repository, SnapshotPath: request.SnapshotPath}

	sha, err := reader.Resolve(ctx, s.github)
	if err != nil {
		return Result{}, err
	}

	fetchStarted := s.now()

	data, err := reader.FetchPinned(ctx, s.github, sha)
	if err != nil {
		return Result{}, err
	}

	fetchMilliseconds := max(s.now().Sub(fetchStarted).Milliseconds(), 0)

	if _, err := snapshot.DecodeDashboard(data); err != nil {
		return Result{}, fmt.Errorf("validate snapshot at %s: %w", sha, err)
	}

	cloneURL := request.CloneURL
	if cloneURL == "" {
		cloneURL = "https://github.com/" + request.Repository + ".git"
	}

	temporary, err := os.MkdirTemp(request.WorkDirectory, "snapforge-measure-")
	if err != nil {
		return Result{}, fmt.Errorf("create measurement directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(temporary) }() // Fresh clones are disposable; cleanup is best effort after measurement.

	repository := filepath.Join(temporary, "data.git")
	if err := s.git.Run(ctx, "", "init", "--bare", "--quiet", repository); err != nil {
		return Result{}, fmt.Errorf("initialize data history repository: %w", err)
	}

	// Keep objects packed even for small histories, so the byte metric
	// does not change representation as the branch crosses the unpack limit.
	if err := s.git.Run(ctx, repository, "-c", "fetch.unpackLimit=1", "fetch", "--quiet", "--no-tags", "--", cloneURL, sha); err != nil {
		return Result{}, fmt.Errorf("fetch pinned data history at %s: %w", sha, err)
	}

	result, err := s.measureClone(ctx, repository, sha, measuredAt)
	if err != nil {
		return Result{}, err
	}

	result.HeadSHA = sha
	result.Measure.DashboardBytes = int64(len(data))
	result.Measure.SnapshotFetchMilliseconds = fetchMilliseconds

	return result, nil
}

func (s *Service) measureClone(ctx context.Context, repository, sha string, measuredAt time.Time) (Result, error) {
	history, err := s.count(ctx, repository, "rev-list", "--objects", "--disk-usage", sha)
	if err != nil {
		return Result{}, fmt.Errorf("measure reachable history: %w", err)
	}

	commits, err := s.count(ctx, repository, "rev-list", "--count", sha)
	if err != nil {
		return Result{}, fmt.Errorf("count reachable commits: %w", err)
	}

	treeData, err := s.git.Output(ctx, repository, "ls-tree", "-r", "-l", "-z", sha)
	if err != nil {
		return Result{}, fmt.Errorf("list data tree: %w", err)
	}

	treeBytes, files, err := parseTree(treeData)
	if err != nil {
		return Result{}, fmt.Errorf("parse data tree: %w", err)
	}

	result := Result{Measure: operation.Measure{
		TreeBytes: treeBytes, ReachableHistoryBytes: history, FileCount: files, CommitCount: commits,
	}}

	baselineData, err := s.git.Output(ctx, repository, "rev-list", "-1", "--before="+measuredAt.Add(-7*24*time.Hour).Format(time.RFC3339), sha)
	if err != nil {
		return Result{}, fmt.Errorf("find weekly growth baseline: %w", err)
	}

	baseline, err := parseOptionalSHA(baselineData)
	if err != nil {
		return Result{}, fmt.Errorf("find weekly growth baseline: %w", err)
	}

	if baseline == "" {
		// The entire reachable history was created within the measurement window.
		result.Measure.WeeklyGrowthBytes = history

		return result, nil
	}

	baselineBytes, err := s.count(ctx, repository, "rev-list", "--objects", "--disk-usage", baseline)
	if err != nil {
		return Result{}, fmt.Errorf("measure weekly growth baseline: %w", err)
	}

	result.Measure.WeeklyGrowthBytes = max(history-baselineBytes, 0)

	return result, nil
}

func (s *Service) count(ctx context.Context, repository string, arguments ...string) (int64, error) {
	data, err := s.git.Output(ctx, repository, arguments...)
	if err != nil {
		return 0, err
	}

	return parseCount(data)
}
