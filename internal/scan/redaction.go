package scan

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	// Removing userinfo from a command could turn an authenticated request into
	// evidence of an ordinary public lookup. Keep that URL unavailable to triage.
	credentialedAPIURL      = regexp.MustCompile(`(?i)https://[^/\s"'<>]*@api\.github\.com/[^\s"'<>]*`)
	fragmentAPIURL          = regexp.MustCompile(`(?i)https://api\.github\.com/repos/[^\s"'<>#]+/releases[^\s"'<>#]*#[^\s"'<>]*`)
	pullRequestQuery        = regexp.MustCompile(`^[0-9]+$`)
	embeddedGitHubToken     = regexp.MustCompile(`(?:gh[pousr]_[A-Za-z0-9_]{16,}|github_pat_[A-Za-z0-9_]{16,})`)
	privateKeyBegin         = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)
	privateKeyEnd           = regexp.MustCompile(`-----END [A-Z ]*PRIVATE KEY-----`)
	errObservationRedaction = errors.New("redact repository observation")
)

// redactObservation projects untrusted API and log strings to their published
// form, then fingerprints exactly the material that will leave the worker.
func redactObservation(observation map[string]any) (map[string]any, error) {
	delete(observation, "material_fingerprint")

	encoded, err := json.Marshal(observation)
	if err != nil {
		return nil, fmt.Errorf("encode observation for redaction: %w", err)
	}

	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()

	var generic any
	if err := decoder.Decode(&generic); err != nil {
		return nil, fmt.Errorf("decode observation for redaction: %w", err)
	}

	redacted, ok := redactJSONValue("", generic).(map[string]any)
	if !ok {
		return nil, errObservationRedaction
	}

	material, err := json.Marshal(redacted)
	if err != nil {
		return nil, fmt.Errorf("encode redacted observation fingerprint: %w", err)
	}

	digest := sha256.Sum256(material)
	redacted["material_fingerprint"] = hex.EncodeToString(digest[:])

	return redacted, nil
}

func redactJSONValue(key string, value any) any {
	switch item := value.(type) {
	case string:
		if sensitiveJSONKey(key) {
			return "[redacted]"
		}

		if isURLKey(key) {
			return publishedURL(item)
		}

		return redactedDiagnostic(item)
	case []any:
		result := make([]any, len(item))
		inPrivateKey := false

		for index, child := range item {
			line, isString := child.(string)
			if isString && privateKeyEnd.MatchString(line) && !inPrivateKey && !privateKeyBegin.MatchString(line) {
				for previous := range index {
					result[previous] = "[redacted private key]"
				}

				result[index] = "[redacted private key]"

				continue
			}

			if isString && privateKeyBegin.MatchString(line) {
				inPrivateKey = true
			}

			if inPrivateKey {
				result[index] = "[redacted private key]"
			} else {
				result[index] = redactJSONValue(key, child)
			}

			if isString && privateKeyEnd.MatchString(line) {
				inPrivateKey = false
			}
		}

		return result
	case map[string]any:
		result := make(map[string]any, len(item))
		for childKey, child := range item {
			if sensitiveJSONKey(childKey) {
				result[childKey] = "[redacted]"
			} else {
				result[childKey] = redactJSONValue(childKey, child)
			}
		}

		return result
	default:
		return value
	}
}

func redactedDiagnostic(value string) string {
	value = credentialedAPIURL.ReplaceAllString(value, "[credentialed GitHub API URL]")
	// Dropping a fragment can also hide shell expansions in a URL operand.
	value = fragmentAPIURL.ReplaceAllString(value, "[GitHub API URL with fragment]")
	value = embeddedGitHubToken.ReplaceAllString(value, "[redacted]")

	return operation.Diagnostic(value)
}

func sensitiveJSONKey(key string) bool {
	normalized := strings.NewReplacer("_", "", "-", "", " ", "").Replace(strings.ToLower(key))

	switch normalized {
	case "authorization", "proxyauthorization", "token", "accesstoken", "refreshtoken", "authtoken",
		"password", "passwd", "secret", "clientsecret", "apikey", "accesskey", "privatekey":
		return true
	default:
		return false
	}
}

func isURLKey(key string) bool {
	return key == "url" || strings.HasSuffix(key, "_url")
}

// publishedURL retains public HTTPS evidence links without userinfo, arbitrary
// queries or fragments. Invalid or credentialed links are omitted, never logged.
func publishedURL(value string) string {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Scheme != "https" || parsed.User != nil ||
		(parsed.Host != "github.com" && parsed.Host != "raw.githubusercontent.com") {
		return ""
	}

	for key, values := range parsed.Query() {
		allowed := key == "check_suite_focus" && len(values) == 1 && values[0] == "true"

		allowed = allowed || key == "pr" && len(values) == 1 && pullRequestQuery.MatchString(values[0])
		if !allowed {
			parsed.RawQuery = ""

			break
		}
	}

	parsed.Fragment = ""

	return parsed.String()
}
