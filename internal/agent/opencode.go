package agent

import (
	"errors"
	"path/filepath"
	"strings"
	"time"
)

const openCodeEntrypoint = "/usr/local/bin/snapforge-opencode"

var errOpenCodeImage = errors.New("OpenCode agent image must select the published GHCR image by SHA-256 digest")

// OpenCodeOptions configures the trusted OpenCode image and private key directory.
type OpenCodeOptions struct {
	Image               string
	CredentialDirectory string
	Timeout             time.Duration
}

// NewOpenCodeProfile returns the Actions OpenCode profile. Repair and
// classification use independently pinned models defined by the image.
func NewOpenCodeProfile(options OpenCodeOptions) (Profile, error) {
	digest, found := strings.CutPrefix(options.Image, sandboxAgentRepo+"@")
	if !found || !sandboxDigest.MatchString(digest) {
		return Profile{}, errOpenCodeImage
	}

	directory, err := sandboxDirectory(options.CredentialDirectory)
	if err != nil {
		return Profile{}, err
	}

	if options.Timeout <= 0 {
		options.Timeout = 45 * time.Minute
	}

	return Profile{
		Name: "opencode", Image: options.Image, Command: []string{openCodeEntrypoint},
		Capabilities: []Purpose{Classify, Remediate},
		Credentials:  []CredentialMount{{Source: filepath.Join(directory, sandboxKeyFile), Target: providerKeyMount}},
		Environment: map[string]string{
			"OPENCODE_DISABLE_MODELS_FETCH": "1",
		},
		CPUs: "4", Memory: "8g", PIDs: 512, Timeout: options.Timeout,
	}, nil
}
