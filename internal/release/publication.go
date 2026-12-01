package release

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	releasePageSize         = 100
	publicationReadAttempts = 4
	publicationReadDelay    = time.Second
)

var (
	errDraft          = errors.New("an unpublished draft exists for the release tag and needs review")
	errMismatch       = errors.New("published release does not match the verified release assets")
	errReleaseMissing = errors.New("published release could not be verified")
	errReleaseLookup  = errors.New("release history exceeds the lookup limit")
)

type remoteRelease struct {
	ID         int64  `json:"id"`
	Tag        string `json:"tag_name"`
	Draft      *bool  `json:"draft"`
	Prerelease *bool  `json:"prerelease"`
	Assets     []struct {
		Name   string `json:"name"`
		State  string `json:"state"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

// PreparePublication validates the local release and reserves its exact tag.
// It reports whether a publish step is necessary. Existing published releases
// are accepted only if their tag and all asset digests match.
func (s Source) PreparePublication(ctx context.Context, client TagWriter, directory string) (bool, error) {
	if err := s.validate(); err != nil {
		return false, err
	}

	expected, err := s.expectedAssets(directory)
	if err != nil {
		return false, err
	}

	record, err := s.findRelease(ctx, client)
	if err != nil {
		return false, err
	}

	if record != nil {
		return false, s.verifyPublished(ctx, client, *record, expected)
	}

	if err := s.bindTag(ctx, client); err != nil {
		return false, err
	}

	return true, nil
}

// VerifyPublication reconciles the result of the GitHub release command against
// the exact tag and the local release assets, including after a lost response.
func (s Source) VerifyPublication(ctx context.Context, client Reader, directory string) error {
	if err := s.validate(); err != nil {
		return err
	}

	expected, err := s.expectedAssets(directory)
	if err != nil {
		return err
	}

	return waitForPublication(ctx, func() error {
		record, err := s.findRelease(ctx, client)
		if err != nil {
			return err
		}

		if record == nil {
			return errReleaseMissing
		}

		return s.verifyPublished(ctx, client, *record, expected)
	})
}

func waitForPublication(ctx context.Context, confirm func() error) error {
	for attempt := 1; ; attempt++ {
		err := confirm()
		if !errors.Is(err, errReleaseMissing) || attempt >= publicationReadAttempts {
			return err
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for published release: %w", ctx.Err())
		case <-time.After(publicationReadDelay):
		}
	}
}

func (s Source) verifyPublished(ctx context.Context, client Reader, record remoteRelease, expected map[string]string) error {
	if *record.Draft {
		return errDraft
	}

	bound, err := s.tagBound(ctx, client)
	if err != nil {
		return err
	}

	if !bound || *record.Prerelease || len(record.Assets) != len(expected) {
		return errMismatch
	}

	seen := make(map[string]bool, len(expected))

	for _, asset := range record.Assets {
		hash := expected[asset.Name]
		if hash == "" || seen[asset.Name] || asset.State != "uploaded" || asset.Digest != "sha256:"+hash {
			return errMismatch
		}

		seen[asset.Name] = true
	}

	return nil
}

func (s Source) findRelease(ctx context.Context, client Reader) (*remoteRelease, error) {
	if record, err := s.publishedRelease(ctx, client); record != nil || err != nil {
		return record, err
	}

	// The tag endpoint only returns published releases. The publish job's
	// write token can list drafts as well, including after an interrupted upload.
	for page := 1; page <= 20; page++ {
		var releases []remoteRelease

		path := s.path(fmt.Sprintf("/releases?per_page=%d&page=%d", releasePageSize, page))
		if err := client.Get(ctx, path, &releases); err != nil {
			return nil, fmt.Errorf("list releases: %w", err)
		}

		if releases == nil {
			return nil, fmt.Errorf("list releases: %w", errResponse)
		}

		if record, err := findTag(releases, s.Tag); record != nil || err != nil {
			return record, err
		}

		if len(releases) < releasePageSize {
			return nil, nil
		}
	}

	return nil, errReleaseLookup
}

func findTag(releases []remoteRelease, tag string) (*remoteRelease, error) {
	var found *remoteRelease

	for index := range releases {
		record := &releases[index]
		if record.ID <= 0 || record.Tag == "" {
			return nil, fmt.Errorf("list releases: %w", errResponse)
		}

		if record.Tag != tag {
			continue
		}

		if found != nil || record.Draft == nil || record.Prerelease == nil {
			return nil, fmt.Errorf("read release by exact tag: %w", errResponse)
		}

		found = record
	}

	return found, nil
}
