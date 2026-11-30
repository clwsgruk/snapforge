package agent

import (
	"errors"
	"net/url"
	"regexp"
	"time"
)

const openCodeEntrypoint = "/usr/local/bin/snapforge-opencode"

var (
	openCodeImageDigest = regexp.MustCompile(`^[^\s@]+@sha256:[0-9a-f]{64}$`)
	errOpenCodeImage    = errors.New("OpenCode agent image must be pinned by a full sha256 digest")
	errOpenCodeProxy    = errors.New("OpenCode proxy must be a credential-free HTTP URL")
	errOpenCodeProvider = errors.New("OpenCode provider gateway must be a credential-free HTTP URL ending in /api/v1")
)

// OpenCodeOptions configures the trusted OpenCode profile without exposing any
// provider secret. Network names a rootless internal Podman network, ProviderURL
// addresses the OpenRouter gateway and ProxyURL addresses the mirror proxy.
type OpenCodeOptions struct {
	Image       string
	ProviderURL string
	Network     string
	ProxyURL    string
	Timeout     time.Duration
}

// NewOpenCodeProfile returns the repair/classification profile used on Actions.
// Model selection lives in the image's trusted system configuration, with
// independently pinned repair and triage model IDs.
func NewOpenCodeProfile(options OpenCodeOptions) (Profile, error) {
	if !openCodeImageDigest.MatchString(options.Image) {
		return Profile{}, errOpenCodeImage
	}

	provider, valid := openCodeHTTPURL(options.ProviderURL)
	if !valid || provider.Path != "/api/v1" {
		return Profile{}, errOpenCodeProvider
	}

	environment := map[string]string{
		"HOME":                     "/tmp/opencode/home",
		"XDG_CONFIG_HOME":          "/tmp/opencode/config",
		"XDG_DATA_HOME":            "/tmp/opencode/data",
		"XDG_CACHE_HOME":           "/tmp/opencode/cache",
		"XDG_STATE_HOME":           "/tmp/opencode/state",
		"OPENCODE_DB":              ":memory:",
		"SNAPFORGE_OPENROUTER_URL": provider.String(),
	}

	if options.ProxyURL != "" {
		if _, valid := openCodeHTTPURL(options.ProxyURL); !valid {
			return Profile{}, errOpenCodeProxy
		}

		for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
			environment[key] = options.ProxyURL
		}

		environment["NO_PROXY"], environment["no_proxy"] = provider.Hostname(), provider.Hostname()
	}

	if options.Timeout <= 0 {
		options.Timeout = 45 * time.Minute
	}

	return Profile{
		Name: "opencode", Image: options.Image, Command: []string{openCodeEntrypoint},
		Capabilities: []Purpose{Classify, Remediate},
		Environment:  environment, Network: options.Network,
		CPUs: "4", Memory: "8g", PIDs: 512, Timeout: options.Timeout,
	}, nil
}

func openCodeHTTPURL(value string) (*url.URL, bool) {
	parsed, err := url.Parse(value)

	return parsed, err == nil && parsed.Scheme == "http" && parsed.Hostname() != "" && parsed.User == nil &&
		parsed.RawQuery == "" && parsed.Fragment == ""
}
