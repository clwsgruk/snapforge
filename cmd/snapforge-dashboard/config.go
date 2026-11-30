package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/clwsgruk/snapforge/internal/features/dashboard/branch"
	"go.yaml.in/yaml/v3"
)

const (
	defaultListen       = "0.0.0.0:8080"
	defaultRepository   = "clwsgruk/snapforge"
	defaultStateRef     = "refs/heads/data"
	defaultSnapshotPath = "dashboard.json"
	defaultWorkflowRef  = "gha"
	defaultAppID        = 5993321
	defaultInstallID    = 187507950
	defaultAppKeyFile   = "/run/secrets/snapforge-operator-key"
	defaultPublicURL    = "http://localhost:8080"
)

var (
	errConfig          = errors.New("invalid dashboard configuration")
	errMultipleYAML    = errors.New("configuration must contain one YAML document")
	repositoryPattern  = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	operatorPattern    = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)
	maxConfigBytes     = 1 << 20
	defaultAllowedHost = []string{"localhost:8080", "127.0.0.1:8080", "[::1]:8080"}
)

type config struct {
	Listen                  string   `yaml:"listen"`
	Repository              string   `yaml:"repository"`
	StateRef                string   `yaml:"state-ref"`
	SnapshotPath            string   `yaml:"snapshot-path"`
	WorkflowRef             string   `yaml:"workflow-ref"`
	GitHubAppID             int64    `yaml:"github-app-id"`
	GitHubAppInstallationID int64    `yaml:"github-app-installation-id"`
	GitHubAppKeyFile        string   `yaml:"github-app-key-file"`
	Operator                string   `yaml:"operator"`
	AgentImage              string   `yaml:"agent-image"`
	PublicURL               string   `yaml:"public-url"`
	AllowedHosts            []string `yaml:"allowed-hosts"`

	appKey []byte
}

func defaultConfig() config {
	return config{
		Listen: defaultListen, Repository: defaultRepository, StateRef: defaultStateRef, SnapshotPath: defaultSnapshotPath,
		WorkflowRef: defaultWorkflowRef, GitHubAppID: defaultAppID, GitHubAppInstallationID: defaultInstallID,
		GitHubAppKeyFile: defaultAppKeyFile, Operator: "jnsgruk", PublicURL: defaultPublicURL, AllowedHosts: append([]string{}, defaultAllowedHost...),
	}
}

func loadConfig(path string) (config, error) {
	if path == "" {
		return config{}, fmt.Errorf("%w: --config is required", errConfig)
	}

	file, err := os.Open(path)
	if err != nil {
		return config{}, fmt.Errorf("%w: open %s: %w", errConfig, path, err)
	}

	defer func() { _ = file.Close() }() // Read-only configuration has no cleanup error to act on.

	data, err := io.ReadAll(io.LimitReader(file, int64(maxConfigBytes)+1))
	if err != nil {
		return config{}, fmt.Errorf("%w: read %s: %w", errConfig, path, err)
	}

	if len(data) > maxConfigBytes {
		return config{}, fmt.Errorf("%w: %s exceeds %d bytes", errConfig, path, maxConfigBytes)
	}

	cfg, err := decodeConfig(data)
	if err != nil {
		return config{}, fmt.Errorf("%w: decode %s: %w", errConfig, path, err)
	}

	if err := cfg.validate(); err != nil {
		return config{}, err
	}

	cfg.appKey, err = os.ReadFile(cfg.GitHubAppKeyFile)
	if err != nil {
		return config{}, fmt.Errorf("%w: read operator App key %s: %w", errConfig, cfg.GitHubAppKeyFile, err)
	}

	return cfg, nil
}

func decodeConfig(data []byte) (config, error) {
	cfg := defaultConfig()
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)

	if err := decoder.Decode(&cfg); err != nil {
		return config{}, err
	}

	if err := ensureYAMLEOF(decoder); err != nil {
		return config{}, err
	}

	return cfg, nil
}

func ensureYAMLEOF(decoder *yaml.Decoder) error {
	var extra any

	err := decoder.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}

	if err == nil {
		return errMultipleYAML
	}

	return err
}

func (c config) validate() error {
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		return fmt.Errorf("%w: listen must be host:port: %w", errConfig, err)
	}

	_, portText, _ := net.SplitHostPort(c.Listen)

	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("%w: listen port must be between 1 and 65535", errConfig)
	}

	if !repositoryPattern.MatchString(c.Repository) {
		return fmt.Errorf("%w: repository must be owner/name", errConfig)
	}

	if !strings.HasPrefix(c.StateRef, "refs/heads/") || strings.TrimPrefix(c.StateRef, "refs/heads/") == "" {
		return fmt.Errorf("%w: state-ref must name a branch under refs/heads/", errConfig)
	}

	if err := validateSnapshotPath(c.SnapshotPath); err != nil {
		return err
	}

	if c.WorkflowRef == "" {
		return fmt.Errorf("%w: workflow-ref must not be empty", errConfig)
	}

	if c.GitHubAppID <= 0 || c.GitHubAppInstallationID <= 0 {
		return fmt.Errorf("%w: operator App and installation IDs must be positive", errConfig)
	}

	if c.GitHubAppKeyFile == "" {
		return fmt.Errorf("%w: github-app-key-file must not be empty", errConfig)
	}

	if !operatorPattern.MatchString(c.Operator) {
		return fmt.Errorf("%w: operator must be a GitHub handle", errConfig)
	}

	if c.AgentImage != "" && !branch.ValidAgentImage(c.AgentImage) {
		return fmt.Errorf("%w: agent-image must be a full GHCR reference pinned by a sha256 digest", errConfig)
	}

	if len(c.AllowedHosts) == 0 {
		return fmt.Errorf("%w: allowed-hosts must not be empty", errConfig)
	}

	for _, host := range c.AllowedHosts {
		if err := validateAllowedHost(host); err != nil {
			return err
		}
	}

	if err := validatePublicURL(c.PublicURL); err != nil {
		return err
	}

	return nil
}

func validateSnapshotPath(path string) error {
	if path == "" || strings.HasPrefix(path, "/") {
		return fmt.Errorf("%w: snapshot-path must be a relative file path", errConfig)
	}

	for segment := range strings.SplitSeq(path, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return fmt.Errorf("%w: snapshot-path must be a relative file path", errConfig)
		}
	}

	return nil
}

func validatePublicURL(value string) error {
	if value == "" {
		return nil
	}

	parsed, err := url.ParseRequestURI(value)
	if err != nil {
		return fmt.Errorf("%w: public-url must be an absolute HTTP(S) URL: %w", errConfig, err)
	}

	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil ||
		(parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("%w: public-url must be an HTTP(S) origin without credentials, path, query or fragment", errConfig)
	}

	return nil
}

func validateAllowedHost(host string) error {
	if host == "" || host != strings.TrimSpace(host) || strings.ContainsAny(host, "/\\@?#") {
		return fmt.Errorf("%w: allowed host %q must be a host or host:port, without a URL scheme", errConfig, host)
	}

	if strings.Contains(host, ":") {
		if _, _, err := net.SplitHostPort(host); err != nil {
			return fmt.Errorf("%w: allowed host %q: %w", errConfig, host, err)
		}
	}

	return nil
}
