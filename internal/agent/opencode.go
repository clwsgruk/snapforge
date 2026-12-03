package agent

import (
	"errors"
	"path/filepath"
	"regexp"
	"time"
)

const openCodeEntrypoint = "/usr/local/bin/snapforge-opencode"

var (
	localImageID     = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	errOpenCodeImage = errors.New("OpenCode agent image must be a full local SHA-256 image ID")
)

// Profile holds the job-specific settings for an OpenCode attempt.
// Construct it with NewOpenCodeProfile.
type Profile struct {
	image          string
	credentialPath string
	timeout        time.Duration
}

// NewOpenCodeProfile requires the full image ID from the controller build and a private job
// directory. A nonpositive timeout selects the 45-minute repair default.
func NewOpenCodeProfile(image, credentialDirectory string, timeout time.Duration) (Profile, error) {
	if !localImageID.MatchString(image) {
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
