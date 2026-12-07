package dashboard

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

	"github.com/clwsgruk/snapforge/internal/operation"
	"go.yaml.in/yaml/v3"
)

const (
	defaultListen       = "0.0.0.0:8080"
	defaultRepository   = "clwsgruk/snapforge"
	defaultStateRef     = "refs/heads/data"
	defaultSnapshotPath = "dashboard.json"
	defaultAppID        = 5993321
	defaultInstallID    = 187507950
	defaultAppKeyFile   = "/run/secrets/snapforge-operator-key"
	defaultPublicURL    = "http://localhost:8080"
)

var (
	// ErrConfig identifies configuration or App credential errors.
	ErrConfig          = errors.New("invalid dashboard configuration")
	errMultipleYAML    = errors.New("configuration must contain one YAML document")
	repositoryPattern  = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	operatorPattern    = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)
	maxConfigBytes     = 1 << 20
	defaultAllowedHost = []string{"localhost:8080", "127.0.0.1:8080", "[::1]:8080"}
)

// Config holds the server settings and its loaded operator App credentials.
type Config struct {
	Listen                  string   `yaml:"listen"`
	Repository              string   `yaml:"repository"`
	StateRef                string   `yaml:"state-ref"`
	SnapshotPath            string   `yaml:"snapshot-path"`
	WorkflowRef             string   `yaml:"workflow-ref"`
	GitHubAppID             int64    `yaml:"github-app-id"`
	GitHubAppInstallationID int64    `yaml:"github-app-installation-id"`
	GitHubAppKeyFile        string   `yaml:"github-app-key-file"`
	Operator                string   `yaml:"operator"`
	PublicURL               string   `yaml:"public-url"`
	AllowedHosts            []string `yaml:"allowed-hosts"`

	appKey []byte
}

func defaultConfig() Config {
	return Config{
		Listen: defaultListen, Repository: defaultRepository, StateRef: defaultStateRef, SnapshotPath: defaultSnapshotPath,
		WorkflowRef: operation.ControllerBranch, GitHubAppID: defaultAppID, GitHubAppInstallationID: defaultInstallID,
		GitHubAppKeyFile: defaultAppKeyFile, Operator: "jnsgruk", PublicURL: defaultPublicURL, AllowedHosts: append([]string{}, defaultAllowedHost...),
	}
}

// LoadConfig reads an explicit YAML file and the operator App key that it names.
func LoadConfig(path string) (Config, error) {
	if path == "" {
		return Config{}, fmt.Errorf("%w: --config is required", ErrConfig)
	}

	file, err := os.Open(path)
	if err != nil {
		return Config{}, fmt.Errorf("%w: open %s: %w", ErrConfig, path, err)
	}

	defer func() { _ = file.Close() }() // Read-only configuration has no cleanup error to act on.

	data, err := io.ReadAll(io.LimitReader(file, int64(maxConfigBytes)+1))
	if err != nil {
		return Config{}, fmt.Errorf("%w: read %s: %w", ErrConfig, path, err)
	}

	if len(data) > maxConfigBytes {
		return Config{}, fmt.Errorf("%w: %s exceeds %d bytes", ErrConfig, path, maxConfigBytes)
	}

	cfg, err := decodeConfig(data)
	if err != nil {
		return Config{}, fmt.Errorf("%w: decode %s: %w", ErrConfig, path, err)
	}

	if err := cfg.validate(); err != nil {
		return Config{}, err
	}

	cfg.appKey, err = os.ReadFile(cfg.GitHubAppKeyFile)
	if err != nil {
		return Config{}, fmt.Errorf("%w: read operator App key %s: %w", ErrConfig, cfg.GitHubAppKeyFile, err)
	}

	return cfg, nil
}

func decodeConfig(data []byte) (Config, error) {
	cfg := defaultConfig()
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)

	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, err
	}

	if err := ensureYAMLEOF(decoder); err != nil {
		return Config{}, err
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

func (c Config) validate() error {
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		return fmt.Errorf("%w: listen must be host:port: %w", ErrConfig, err)
	}

	_, portText, _ := net.SplitHostPort(c.Listen)

	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("%w: listen port must be between 1 and 65535", ErrConfig)
	}

	if !repositoryPattern.MatchString(c.Repository) {
		return fmt.Errorf("%w: repository must be owner/name", ErrConfig)
	}

	if !strings.HasPrefix(c.StateRef, "refs/heads/") || strings.TrimPrefix(c.StateRef, "refs/heads/") == "" {
		return fmt.Errorf("%w: state-ref must name a branch under refs/heads/", ErrConfig)
	}

	if err := validateSnapshotPath(c.SnapshotPath); err != nil {
		return err
	}

	if c.WorkflowRef != operation.ControllerBranch {
		return fmt.Errorf("%w: workflow-ref must be %s", ErrConfig, operation.ControllerBranch)
	}

	if c.GitHubAppID <= 0 || c.GitHubAppInstallationID <= 0 {
		return fmt.Errorf("%w: operator App and installation IDs must be positive", ErrConfig)
	}

	if c.GitHubAppKeyFile == "" {
		return fmt.Errorf("%w: github-app-key-file must not be empty", ErrConfig)
	}

	if !operatorPattern.MatchString(c.Operator) {
		return fmt.Errorf("%w: operator must be a GitHub handle", ErrConfig)
	}

	if len(c.AllowedHosts) == 0 {
		return fmt.Errorf("%w: allowed-hosts must not be empty", ErrConfig)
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
		return fmt.Errorf("%w: snapshot-path must be a relative file path", ErrConfig)
	}

	for segment := range strings.SplitSeq(path, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return fmt.Errorf("%w: snapshot-path must be a relative file path", ErrConfig)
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
		return fmt.Errorf("%w: public-url must be an absolute HTTP(S) URL: %w", ErrConfig, err)
	}

	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil ||
		(parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("%w: public-url must be an HTTP(S) origin without credentials, path, query or fragment", ErrConfig)
	}

	return nil
}

func validateAllowedHost(host string) error {
	if host == "" || host != strings.TrimSpace(host) || strings.ContainsAny(host, "/\\@?#") {
		return fmt.Errorf("%w: allowed host %q must be a host or host:port, without a URL scheme", ErrConfig, host)
	}

	if strings.Contains(host, ":") {
		if _, _, err := net.SplitHostPort(host); err != nil {
			return fmt.Errorf("%w: allowed host %q: %w", ErrConfig, host, err)
		}
	}

	return nil
}
