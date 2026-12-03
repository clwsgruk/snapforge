package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const (
	maxGitAPIResponseBytes = 140 << 20
	publicationCursorPath  = "publication/cursor.json"
)

var (
	// ErrNoDataBranch reports that publication requires the one-time data root.
	ErrNoDataBranch = errors.New("refs/heads/data does not exist; run snapforge state bootstrap")
	// ErrBranchExists protects the independent bootstrap root from replacement.
	ErrBranchExists = errors.New("refs/heads/data already exists")
	// ErrPublicationNotConfirmed reports exhausted retries without durable receipts.
	ErrPublicationNotConfirmed = errors.New("data publication could not be confirmed")

	errGitRepository    = errors.New("repository must be owner/name")
	errGitToken         = errors.New("git data API requires an explicit token")
	errDashboardMissing = errors.New("data branch has no dashboard.json")
	errFileTooLarge     = errors.New("data-branch file exceeds the raw contents limit")

	gitRepository = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
)

// APIError is a bounded GitHub REST status failure. Response bodies and tokens
// are deliberately not included in errors or logs.
type APIError struct {
	Method     string
	Path       string
	StatusCode int
}

// Error implements error.
func (e *APIError) Error() string {
	return fmt.Sprintf("GitHub API %s %s returned %d", e.Method, e.Path, e.StatusCode)
}

// GitAPI accesses only the Git Data and reference endpoints used by the publisher.
type GitAPI struct {
	repository string
	token      string
	baseURL    string
	http       *http.Client
}

// GitAPIOptions configures an explicit App installation token and API endpoint.
// BaseURL is intended for GitHub Enterprise and httptest fakes.
type GitAPIOptions struct {
	Repository string
	Token      string
	BaseURL    string
	HTTPClient *http.Client
}

// NewGitAPI constructs a Git Data API client without consulting gh configuration.
func NewGitAPI(options GitAPIOptions) (*GitAPI, error) {
	if !gitRepository.MatchString(options.Repository) {
		return nil, fmt.Errorf("%w: %q", errGitRepository, options.Repository)
	}

	if options.Token == "" {
		return nil, errGitToken
	}

	if options.BaseURL == "" {
		options.BaseURL = "https://api.github.com"
	}

	if options.HTTPClient == nil {
		options.HTTPClient = &http.Client{Timeout: 60 * time.Second}
	}

	return &GitAPI{
		repository: options.Repository, token: options.Token,
		baseURL: strings.TrimRight(options.BaseURL, "/"), http: options.HTTPClient,
	}, nil
}

type gitRef struct {
	Object struct {
		SHA string `json:"sha"`
	} `json:"object"`
}

type gitCommit struct {
	SHA  string `json:"sha"`
	Tree struct {
		SHA string `json:"sha"`
	} `json:"tree"`
	Parents []struct {
		SHA string `json:"sha"`
	} `json:"parents"`
}

func (a *GitAPI) currentHead(ctx context.Context) (Head, error) {
	var ref gitRef

	err := a.do(ctx, http.MethodGet, a.repoPath("/git/ref/heads/data"), nil, &ref)
	if isStatus(err, http.StatusNotFound) {
		return Head{}, ErrNoDataBranch
	}

	if err != nil {
		return Head{}, err
	}

	return a.commitHead(ctx, ref.Object.SHA)
}

func (a *GitAPI) commitHead(ctx context.Context, sha string) (Head, error) {
	var commit gitCommit
	if err := a.do(ctx, http.MethodGet, a.repoPath("/git/commits/")+url.PathEscape(sha), nil, &commit); err != nil {
		return Head{}, err
	}

	return Head{CommitSHA: commit.SHA, TreeSHA: commit.Tree.SHA}, nil
}

// Load reads the dashboard and only affected records by path at one commit.
// It never requests a recursive tree, so growth in audit history cannot
// truncate reads. It implements Loader.
func (a *GitAPI) Load(ctx context.Context, head Head, events []operation.Envelope) (State, error) {
	if head.TreeSHA == "" {
		observed, err := a.commitHead(ctx, head.CommitSHA)
		if err != nil {
			return State{}, err
		}

		head = observed
	}

	dashboardData, err := a.fileAtPath(ctx, databranch.DashboardPath, head.CommitSHA)
	if isStatus(err, http.StatusNotFound) {
		return State{}, errDashboardMissing
	}

	if err != nil {
		return State{}, err
	}

	dashboard, err := databranch.DecodeDashboard(dashboardData)
	if err != nil {
		return State{}, err
	}

	state := NewState(head, dashboard)

	paths := map[string]bool{publicationCursorPath: true}
	for _, event := range events {
		paths[databranch.OperationPath(event.OperationID)] = true

		paths[auditIndexPath(event.EventID)] = true
		if event.Scan != nil {
			paths[scanPath(event.Scan.ID)] = true

			paths[scanBatchIndexPath(event.Scan.ID)] = true
			for _, batch := range event.Scan.Batches {
				paths[scanBatchPath(event.Scan.ID, batch.ID)] = true
			}
		}

		if event.ScanBatch != nil {
			paths[scanPath(event.ScanBatch.ScanID)] = true
			paths[scanBatchIndexPath(event.ScanBatch.ScanID)] = true
			paths[scanBatchPath(event.ScanBatch.ScanID, event.ScanBatch.BatchID)] = true
		}
	}

	loaded := make(map[string]bool)

	for len(paths) > 0 {
		for path := range paths {
			delete(paths, path)

			if loaded[path] {
				continue
			}

			loaded[path] = true

			data, err := a.fileAtPath(ctx, path, head.CommitSHA)
			if isStatus(err, http.StatusNotFound) {
				continue
			}

			if err != nil {
				return State{}, err
			}

			if err := loadRecord(&state, path, data); err != nil {
				return State{}, fmt.Errorf("load %s: %w", path, err)
			}

			if strings.HasSuffix(path, "/batches/index.json") {
				index, err := DecodeScanBatchIndex(data)
				if err != nil {
					return State{}, err
				}

				for _, id := range index.BatchIDs {
					paths[scanBatchPath(index.ScanID, id)] = true
				}
			}
		}
	}

	for _, record := range state.Scans {
		for _, attempt := range record.Attempts {
			for _, batch := range attempt.Scan.Batches {
				path := scanBatchPath(record.ScanID, batch.ID)
				if loaded[path] {
					continue
				}

				loaded[path] = true

				data, err := a.fileAtPath(ctx, path, head.CommitSHA)
				if isStatus(err, http.StatusNotFound) {
					continue
				}

				if err != nil {
					return State{}, err
				}

				if err := loadRecord(&state, path, data); err != nil {
					return State{}, err
				}
			}
		}
	}

	return state, nil
}

func loadRecord(state *State, path string, data []byte) error {
	switch {
	case path == publicationCursorPath:
		record, err := DecodePublicationCursor(data)
		if err != nil {
			return err
		}

		state.Cursor = &record
	case strings.HasPrefix(path, "operations/"):
		record, err := databranch.DecodeOperationRecord(data)
		if err != nil {
			return err
		}

		if databranch.OperationPath(record.Operation.ID) != path {
			return fmt.Errorf("%w: operation identity differs from %s", databranch.ErrInvalidRecord, path)
		}
		state.Operations[record.Operation.ID] = record
	case strings.HasPrefix(path, "events/"):
		record, err := databranch.DecodeAuditRecord(data)
		if err != nil {
			return err
		}

		if databranch.EventPath(record.EventID) != path {
			return fmt.Errorf("%w: event identity differs from %s", databranch.ErrInvalidRecord, path)
		}
		if record.Accepted {
			state.Events[record.EventID] = record
		}
	case strings.HasSuffix(path, "/batches/index.json"):
		if _, err := DecodeScanBatchIndex(data); err != nil {
			return err
		}
	case strings.Contains(path, "/batches/"):
		record, err := DecodeScanBatchRecord(data)
		if err != nil {
			return err
		}

		state.ScanBatches[scanBatchKey(record.ScanID, record.BatchID)] = record
	case strings.HasPrefix(path, "scans/"):
		record, err := DecodeScanRecord(data)
		if err != nil {
			return err
		}

		state.Scans[record.ScanID] = record
	}

	return nil
}

func (a *GitAPI) fileAtPath(ctx context.Context, path, sha string) ([]byte, error) {
	escaped := make([]string, 0, strings.Count(path, "/")+1)
	for segment := range strings.SplitSeq(path, "/") {
		escaped = append(escaped, url.PathEscape(segment))
	}

	requestPath := a.repoPath("/contents/") + strings.Join(escaped, "/") + "?ref=" + url.QueryEscape(sha)

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, a.baseURL+requestPath, nil)
	if err != nil {
		return nil, err
	}

	request.Header.Set("Accept", "application/vnd.github.raw+json")
	request.Header.Set("Authorization", "Bearer "+a.token)
	request.Header.Set("X-Github-Api-Version", "2022-11-28")
	request.Header.Set("User-Agent", "snapforge-publisher")

	response, err := a.http.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }() // The response is bounded and fully consumed below.

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 32<<10))

		return nil, &APIError{Method: http.MethodGet, Path: requestPath, StatusCode: response.StatusCode}
	}

	data, err := io.ReadAll(io.LimitReader(response.Body, databranch.MaxDashboardBytes+1))
	if err != nil {
		return nil, err
	}

	if len(data) > databranch.MaxDashboardBytes {
		return nil, fmt.Errorf("%w: %s", errFileTooLarge, path)
	}

	return data, nil
}

func (a *GitAPI) repoPath(suffix string) string {
	parts := strings.SplitN(a.repository, "/", 2)

	return "/repos/" + url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1]) + suffix
}

func (a *GitAPI) do(ctx context.Context, method, path string, body, target any) error {
	var payload io.Reader

	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}

		payload = bytes.NewReader(encoded)
	}

	request, err := http.NewRequestWithContext(ctx, method, a.baseURL+path, payload)
	if err != nil {
		return err
	}

	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("Authorization", "Bearer "+a.token)
	request.Header.Set("X-Github-Api-Version", "2022-11-28")
	request.Header.Set("User-Agent", "snapforge-publisher")

	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := a.http.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 32<<10))

		return &APIError{Method: method, Path: path, StatusCode: response.StatusCode}
	}

	if target == nil {
		_, err = io.Copy(io.Discard, response.Body)

		return err
	}

	decoder := json.NewDecoder(io.LimitReader(response.Body, maxGitAPIResponseBytes))
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode GitHub API response: %w", err)
	}

	return nil
}

func isStatus(err error, statuses ...int) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}

	return slices.Contains(statuses, apiErr.StatusCode)
}

// Get reads bounded GitHub metadata for a data-branch trust check.
func (a *GitAPI) Get(ctx context.Context, path string, target any) error {
	return a.do(ctx, http.MethodGet, "/"+path, nil, target)
}

// RawContents reads a file at one pinned commit in the controller repository.
func (a *GitAPI) RawContents(ctx context.Context, repository, path, sha string) ([]byte, error) {
	if repository != a.repository {
		return nil, errGitRepository
	}

	return a.fileAtPath(ctx, path, sha)
}
