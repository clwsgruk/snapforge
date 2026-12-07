package dashboard

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gh "github.com/clwsgruk/snapforge/internal/github"
	"go.yaml.in/yaml/v3"
	"hegel.dev/go/hegel"
)

func TestConfigYAMLRoundTrip(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		port := hegel.Draw(ht, hegel.Integers(1, 65535))
		want := defaultConfig()
		want.Listen = fmt.Sprintf("0.0.0.0:%d", port)
		want.Repository = hegel.Draw(ht, hegel.SampledFrom([]string{"clwsgruk/snapforge", "example-owner/repository"}))
		want.AllowedHosts = []string{fmt.Sprintf("localhost:%d", port)}
		want.PublicURL = fmt.Sprintf("http://localhost:%d", port)
		want.GitHubAppID = hegel.Draw(ht, hegel.Integers[int64](1, 1<<31))
		want.GitHubAppInstallationID = hegel.Draw(ht, hegel.Integers[int64](1, 1<<31))
		want.GitHubAppKeyFile = filepath.Join(ht.TempDir(), "operator.pem")

		encoded, err := yaml.Marshal(want)
		if err != nil {
			ht.Fatalf("marshal generated config: %v", err)
		}

		got, err := decodeConfig(encoded)
		if err != nil {
			ht.Fatalf("decode generated config: %v", err)
		}

		if err := got.validate(); err != nil {
			ht.Fatalf("validate generated config: %v", err)
		}

		reencoded, err := yaml.Marshal(got)
		if err != nil || !bytes.Equal(encoded, reencoded) {
			ht.Fatalf("config round trip changed YAML:\n%s\n%s", encoded, reencoded)
		}
	})
}

func TestAllowedHostRejectsURLDelimiters(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		host := hegel.Draw(ht, hegel.Text().MaxSize(64))
		if validateAllowedHost(host) != nil {
			return
		}

		if host == "" || host != strings.TrimSpace(host) || strings.ContainsAny(host, "/\\@?#") {
			ht.Fatalf("accepted invalid host %q", host)
		}
	})
}

func TestPublicURLValidationUsesAnExplicitOriginOracle(t *testing.T) {
	cases := []struct {
		value string
		valid bool
	}{
		{value: "", valid: true},
		{value: "http://localhost:8080", valid: true},
		{value: "https://dashboard.example", valid: true},
		{value: "https://dashboard.example/", valid: true},
		{value: "ftp://dashboard.example", valid: false},
		{value: "dashboard.example", valid: false},
		{value: "https://user@dashboard.example", valid: false},
		{value: "https://dashboard.example/path", valid: false},
		{value: "https://dashboard.example?x=1", valid: false},
		{value: "https://dashboard.example#fragment", valid: false},
	}

	for _, tc := range cases {
		if err := validatePublicURL(tc.value); (err == nil) != tc.valid {
			t.Errorf("validatePublicURL(%q) error = %v, want valid=%t", tc.value, err, tc.valid)
		}
	}
}

func TestKeyFileFailuresNeverExposeKeyMaterial(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		secret := hegel.Draw(ht, hegel.Text().MinSize(32).MaxSize(80))
		assertHidden := func(err error) {
			ht.Helper()

			if err == nil {
				ht.Fatal("key failure unexpectedly succeeded")
			}

			if strings.Contains(err.Error(), secret) {
				ht.Fatalf("key failure contains key material: %v", err)
			}
		}
		writeConfig := func(directory, keyPath string) string {
			ht.Helper()

			configPath := filepath.Join(directory, "dashboard.yaml")

			data := []byte("github-app-key-file: " + fmt.Sprintf("%q", keyPath) + "\n")
			if err := os.WriteFile(configPath, data, 0o600); err != nil {
				ht.Fatalf("write test config: %v", err)
			}

			return configPath
		}

		missingDirectory := ht.TempDir()

		missingKey := filepath.Join(missingDirectory, "operator.pem")
		if err := os.WriteFile(missingKey, []byte(secret), 0o600); err != nil {
			ht.Fatalf("write missing-key fixture: %v", err)
		}

		if err := os.Remove(missingKey); err != nil {
			ht.Fatalf("remove missing-key fixture: %v", err)
		}

		_, err := LoadConfig(writeConfig(missingDirectory, missingKey))
		assertHidden(err)

		unreadableDirectory := ht.TempDir()

		unreadableKey := filepath.Join(unreadableDirectory, "operator-directory")
		if err := os.Mkdir(unreadableKey, 0o700); err != nil {
			ht.Fatalf("create unreadable-key directory: %v", err)
		}

		if err := os.WriteFile(filepath.Join(unreadableKey, "operator.pem"), []byte(secret), 0o600); err != nil {
			ht.Fatalf("write unreadable-key fixture: %v", err)
		}

		_, err = LoadConfig(writeConfig(unreadableDirectory, unreadableKey))
		assertHidden(err)

		malformedDirectory := ht.TempDir()

		malformedKey := filepath.Join(malformedDirectory, "operator.pem")
		if err := os.WriteFile(malformedKey, []byte(secret), 0o600); err != nil {
			ht.Fatalf("write malformed key: %v", err)
		}

		cfg, err := LoadConfig(writeConfig(malformedDirectory, malformedKey))
		if err != nil {
			ht.Fatalf("load malformed-key config: %v", err)
		}

		_, err = gh.NewAppAuth(gh.AppOptions{
			AppID: defaultAppID, InstallationID: defaultInstallID, Repository: defaultRepository, PrivateKey: cfg.appKey,
		})
		assertHidden(err)
	})
}

func TestLoadConfigTreatsMissingKeyAsConfigError(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		name := hegel.Draw(ht, hegel.Text().MinSize(1).MaxSize(12))
		directory := ht.TempDir()
		configPath := filepath.Join(directory, "dashboard.yaml")
		keyPath := filepath.Join(directory, "missing", name)

		data := []byte("github-app-key-file: " + fmt.Sprintf("%q", keyPath) + "\n")
		if err := os.WriteFile(configPath, data, 0o600); err != nil {
			ht.Fatalf("write test config: %v", err)
		}

		_, err := LoadConfig(configPath)
		if !errors.Is(err, ErrConfig) {
			ht.Fatalf("LoadConfig error = %v, want config error", err)
		}
	})
}

func TestWorkflowRefUsesTheTrustedControllerBranch(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		ref := hegel.Draw(ht, hegel.OneOf(hegel.SampledFrom([]string{"main", "gha", "refs/heads/gha", "refs/heads/main"}), hegel.Text()))

		encoded, err := yaml.Marshal(map[string]string{"workflow-ref": ref})
		if err != nil {
			ht.Fatal(err)
		}

		cfg, err := decodeConfig(encoded)
		if err != nil {
			ht.Fatal(err)
		}

		switch ref {
		case "main":
			if cfg.WorkflowRef != "main" || cfg.validate() != nil {
				ht.Fatalf("workflow ref %q resolved to %q", ref, cfg.WorkflowRef)
			}
		default:
			if !errors.Is(cfg.validate(), ErrConfig) {
				ht.Fatalf("accepted unsupported dispatch ref %q", ref)
			}
		}
	})
}
