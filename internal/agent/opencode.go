package agent

import (
	"errors"
	"path/filepath"
	"strings"
	"time"
)

const openCodeEntrypoint = "/usr/local/bin/snapforge-opencode"

var errOpenCodeImage = errors.New("OpenCode agent image must select the published GHCR image by SHA-256 digest")

// Profile holds the job-specific settings for an OpenCode attempt.
// Construct it with NewOpenCodeProfile.
type Profile struct {
	image          string
	credentialPath string
	timeout        time.Duration
}

// NewOpenCodeProfile requires the pinned agent image and a private job
// directory. A nonpositive timeout selects the 45-minute repair default.
func NewOpenCodeProfile(image, credentialDirectory string, timeout time.Duration) (Profile, error) {
	digest, found := strings.CutPrefix(image, sandboxAgentRepo+"@")
	if !found || !sandboxDigest.MatchString(digest) {
		return Profile{}, errOpenCodeImage
	}

	directory, err := sandboxDirectory(credentialDirectory)
	if err != nil {
		return Profile{}, err
	}

	if timeout <= 0 {
		timeout = 45 * time.Minute
	}

	return Profile{
		image: image, credentialPath: filepath.Join(directory, sandboxKeyFile), timeout: timeout,
	}, nil
}
