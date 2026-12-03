package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/cli/go-gh/v2/pkg/api"
)

// RawContentsLimit is the largest file the Contents API serves with the raw media type.
const RawContentsLimit = 100 << 20

// GitHub labels the response with the requested media type even for a ZIP.
// The +json variant makes go-gh sanitize the payload as JSON and changes bytes.
const rawContentsMediaType = "application/vnd.github.raw"

var (
	errRawContentsUnavailable = errors.New("raw contents require a client created by NewWithToken")
	errRawContentsTooLarge    = errors.New("GitHub file contents exceed the 100 MiB limit")
	errInvalidContentsRequest = errors.New("invalid GitHub contents request")
	contentsRepository        = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?/[A-Za-z0-9_.-]{1,100}$`)
)

// RawContents returns the bytes of the file at path in repository at ref.
// Ref is a commit SHA, branch or tag; callers pin related reads to one commit SHA.
// It uses the Contents API raw media type, which serves files up to 100 MiB.
// GitHub error responses are returned as *api.HTTPError, so a missing file can
// be identified by its 404 status.
func (c *Client) RawContents(ctx context.Context, repository, path, ref string) ([]byte, error) {
	return c.RawContentsBounded(ctx, repository, path, ref, RawContentsLimit)
}

// RawContentsBounded stops reading once a caller's trusted byte limit is exceeded.
func (c *Client) RawContentsBounded(ctx context.Context, repository, path, ref string, limit int64) ([]byte, error) {
	if limit < 0 || limit > RawContentsLimit {
		return nil, errInvalidContentsRequest
	}

	if c.http == nil {
		return nil, errRawContentsUnavailable
	}

	endpoint, err := rawContentsPath(repository, path, ref)
	if err != nil {
		return nil, err
	}

	return c.rawContents(ctx, endpoint, limit)
}

func (c *Client) rawContents(ctx context.Context, endpoint string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build GitHub contents request: %w", err)
	}

	request.Header.Set("Accept", rawContentsMediaType)

	response, err := c.http.Do(request)
	if err != nil {
		return nil, fmt.Errorf("fetch GitHub contents: %w", err)
	}

	defer func() { _ = response.Body.Close() }() // The body is fully consumed or abandoned with the request.

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, api.HandleHTTPError(response)
	}

	if response.ContentLength > limit {
		return nil, errRawContentsTooLarge
	}

	contents, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read GitHub contents: %w", err)
	}

	if int64(len(contents)) > limit {
		return nil, errRawContentsTooLarge
	}

	return contents, nil
}

func validContentsRepository(repository string) bool {
	_, name, found := strings.Cut(repository, "/")

	return found && contentsRepository.MatchString(repository) && name != "." && name != ".."
}

func rawContentsPath(repository, path, ref string) (string, error) {
	if !validContentsRepository(repository) {
		return "", fmt.Errorf("%w: repository %q must be owner/name", errInvalidContentsRequest, repository)
	}

	if ref == "" {
		return "", fmt.Errorf("%w: ref must not be empty", errInvalidContentsRequest)
	}

	segments := strings.Split(path, "/")
	for index, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return "", fmt.Errorf("%w: path %q must be a relative file path", errInvalidContentsRequest, path)
		}

		segments[index] = url.PathEscape(segment)
	}

	return fmt.Sprintf("repos/%s/contents/%s?ref=%s", repository, strings.Join(segments, "/"), url.QueryEscape(ref)), nil
}
