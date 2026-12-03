package databranch

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

// fixtureDocument returns a fresh, mutable JSON object of the fixture.
func fixtureDocument(ht *hegel.T, data []byte) map[string]any {
	var document map[string]any
	if err := json.Unmarshal(data, &document); err != nil {
		ht.Fatalf("parse fixture: %v", err)
	}

	return document
}

func decodeDocument(ht *hegel.T, document map[string]any) error {
	data, err := json.Marshal(document)
	if err != nil {
		ht.Fatalf("marshal document: %v", err)
	}

	_, err = DecodeDashboard(data)

	return err
}

func readFixtureBytes(t *testing.T) []byte {
	t.Helper()

	data, err := os.ReadFile(dashboardFixture)
	if err != nil {
		t.Fatalf("read dashboard fixture: %v", err)
	}

	return data
}

// drawToken draws a credential that redaction recognises without context.
func drawToken(ht *hegel.T) string {
	switch hegel.Draw(ht, hegel.Integers(0, 4)) {
	case 0:
		return "ghp_" + hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9]{36}`, true))
	case 1:
		return "github_pat_" + hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9_]{40,60}`, true))
	case 2:
		return "sk-or-v1-" + hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{64}`, true))
	case 3:
		return "eyJ" + hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9_-]{8,20}\.[A-Za-z0-9_-]{8,20}\.[A-Za-z0-9_-]{8,20}`, true))
	default:
		return "AKIA" + hegel.Draw(ht, hegel.FromRegex(`[0-9A-Z]{16}`, true))
	}
}

// drawText draws free text that is sometimes already redacted and sometimes
// carries a credential or control characters.
func drawText(ht *hegel.T) string {
	text := hegel.Draw(ht, hegel.Text().MaxSize(80))

	switch hegel.Draw(ht, hegel.Integers(0, 3)) {
	case 0:
		return operation.Diagnostic(text)
	case 1:
		return text + " " + drawToken(ht)
	default:
		return text
	}
}

func dashboardWithConfigError(t *testing.T) Dashboard {
	t.Helper()

	dashboard, err := DecodeDashboard(readFixtureBytes(t))
	if err != nil {
		t.Fatalf("DecodeDashboard(fixture): %v", err)
	}

	dashboard.Observations.ConfigErrors = []observation.ConfigError{{
		Source: "tokenator.yaml", Scope: "repository", Message: "invalid entry", URL: "https://github.com/o/r",
	}}

	return dashboard
}

// A trial changes one field on its test's fixture and restores it before the
// next trial, including when Hegel replays a failing case during shrinking.
func checkPublishedField(t testing.TB, dashboard *Dashboard, field publishedField, value string, allowed bool) {
	t.Helper()

	original := field.value.String()

	field.value.SetString(value)
	defer field.value.SetString(original)

	err := dashboard.Validate()
	if allowed && err != nil || !allowed && !errors.Is(err, ErrInvalidDashboard) {
		t.Fatalf("%s = %q: Validate error = %v, want accepted=%t", field.name, value, err, allowed)
	}
}

func TestFreeTextMustBeRedacted(t *testing.T) {
	t.Parallel()
	dashboard := dashboardWithConfigError(t)
	fields := slices.DeleteFunc(publishedTextFields(&dashboard), func(f publishedField) bool { return f.link })

	hegel.Test(t, func(ht *hegel.T) {
		field := hegel.Draw(ht, hegel.SampledFrom(fields))

		text := drawText(ht)
		if text == "" {
			// A receipt also requires its repository field to be non-empty.
			text = "x"
		}

		checkPublishedField(ht, &dashboard, field, text, operation.IsDiagnostic(text))
	}, hegel.WithTestCases(20))
}

// drawLink draws an HTTPS link of the allowed shape.
func drawLink(ht *hegel.T) string {
	host := hegel.Draw(ht, hegel.SampledFrom([]string{"github.com", "raw.githubusercontent.com"}))
	path := hegel.Draw(ht, hegel.FromRegex(`(/[A-Za-z0-9_~-]{1,10}){0,4}`, true))
	link := "https://" + host + path

	var query []string
	if hegel.Draw(ht, hegel.Booleans()) {
		query = append(query, "pr="+hegel.Draw(ht, hegel.FromRegex(`[0-9]{1,10}`, true)))
	}

	if hegel.Draw(ht, hegel.Booleans()) {
		query = append(query, "check_suite_focus=true")
	}

	if hegel.Draw(ht, hegel.Booleans()) {
		slices.Reverse(query)
	}

	if len(query) > 0 {
		link += "?" + strings.Join(query, "&")
	}

	if hegel.Draw(ht, hegel.Booleans()) {
		link += "#" + hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9_:-]{1,20}`, true))
	}

	return link
}

// linkViolations gives each forbidden URL shape exactly one entry. Both the
// exhaustive field matrix and generated trials use this same list.
type linkInputs struct {
	user, token, key, value, invalidPR, invalidAnchor, invalidFocus, foreignHost string
	port                                                                         int
}

func (v linkInputs) violations(link string) []string {
	rest := strings.TrimPrefix(link, "https://")
	base, _, _ := strings.Cut(rest, "#")
	base, _, _ = strings.Cut(base, "?")
	host, path, _ := strings.Cut(base, "/")

	return []string{
		"https://" + v.user + ":" + v.token + "@" + rest,
		"http://" + rest,
		"https://" + base + "?" + v.key + "=" + v.value,
		"https://" + base + "?pr=" + v.invalidPR,
		"https://" + base + "#" + v.invalidAnchor,
		"https://" + base + "#" + v.token,
		"https://" + base + "/" + v.token,
		fmt.Sprintf("https://%s/%%%02X%s", base, v.token[0], v.token[1:]),
		"https://" + base + "?check_suite_focus=" + v.invalidFocus,
		"https://" + base + "?",
		"https://" + base + "#%73tep",
		"https://" + v.foreignHost + "/" + path,
		fmt.Sprintf("https://%s:%d/%s", host, v.port, path),
		"https://" + host + ":/" + path,
	}
}

func drawLinkInputs(ht *hegel.T) linkInputs {
	return linkInputs{
		user:          hegel.Draw(ht, hegel.FromRegex(`[a-z-]{1,16}`, true)),
		token:         drawToken(ht),
		key:           hegel.Draw(ht, hegel.Filter(hegel.FromRegex(`[a-z_]{1,16}`, true), func(v string) bool { return v != "pr" && v != "check_suite_focus" })),
		value:         hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9]{0,20}`, true)),
		invalidPR:     hegel.Draw(ht, hegel.Filter(hegel.FromRegex(`[A-Za-z0-9_]{1,20}`, true), func(v string) bool { return strings.Trim(v, "0123456789") != "" })),
		invalidAnchor: hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9]{0,8}[?#/ %][A-Za-z0-9]{0,8}`, true)),
		invalidFocus:  hegel.Draw(ht, hegel.Filter(hegel.FromRegex(`[A-Za-z0-9_]{1,20}`, true), func(v string) bool { return v != "true" })),
		foreignHost:   hegel.Draw(ht, hegel.Filter(hegel.FromRegex(`[a-z0-9-]{1,12}(\.[a-z0-9-]{1,12}){1,2}`, true), func(v string) bool { return v != "github.com" && v != "raw.githubusercontent.com" })),
		port:          hegel.Draw(ht, hegel.Integers(1, 65535)),
	}
}

func TestPublishedFieldsEnforceTextAndLinkRules(t *testing.T) {
	t.Parallel()
	dashboard := dashboardWithConfigError(t)

	fields := publishedTextFields(&dashboard)
	if len(fields) < 33 {
		t.Fatalf("derived only %d published text and link fields", len(fields))
	}

	const allowedURL = "https://github.com/org/project?pr=42#step"

	inputs := linkInputs{
		user: "user", token: "ghp_" + strings.Repeat("a", 36), key: "tracking", value: "example",
		invalidPR: "abc", invalidAnchor: "unsafe fragment", invalidFocus: "false", foreignHost: "example.org", port: 443,
	}
	broken := inputs.violations(allowedURL)

	for _, field := range fields {
		if field.link {
			checkPublishedField(t, &dashboard, field, allowedURL, true)

			for _, link := range broken {
				checkPublishedField(t, &dashboard, field, link, false)
			}
		} else {
			checkPublishedField(t, &dashboard, field, "Reviewed [redacted]", true)
			checkPublishedField(t, &dashboard, field, "credential "+inputs.token, false)
			checkPublishedField(t, &dashboard, field, "unexpected\x00control", false)
		}
	}
}

func TestLinksAreSafe(t *testing.T) {
	t.Parallel()
	dashboard := dashboardWithConfigError(t)
	fields := slices.DeleteFunc(publishedTextFields(&dashboard), func(f publishedField) bool { return !f.link })

	hegel.Test(t, func(ht *hegel.T) {
		field := hegel.Draw(ht, hegel.SampledFrom(fields))
		link := drawLink(ht)
		checkPublishedField(ht, &dashboard, field, link, true)

		for _, broken := range drawLinkInputs(ht).violations(link) {
			checkPublishedField(ht, &dashboard, field, broken, false)
		}
	}, hegel.WithTestCases(20))
}

type documentViolation struct {
	name       string
	want       string
	decodeOnly bool
	mutate     func(*hegel.T, map[string]any)
}

// documentViolations each break one structural rule of the snapshot.
var documentViolations = []documentViolation{
	{name: "schema version", want: "schema_version", mutate: func(ht *hegel.T, d map[string]any) {
		d["schema_version"] = hegel.Draw(ht, hegel.Filter(hegel.Text().MaxSize(30), func(v string) bool { return v != DashboardSchemaVersion }))
	}},
	{name: "unknown field", want: "unknown field", decodeOnly: true, mutate: func(ht *hegel.T, d map[string]any) {
		targets := []map[string]any{d, lastScan(d), repair(d), attempts(d)[0].(map[string]any)["usage"].(map[string]any)}
		target := targets[hegel.Draw(ht, hegel.Integers(0, len(targets)-1))]
		field := hegel.Draw(ht, hegel.Filter(hegel.FromRegex(`(cost|price|x)_[a-z]{1,8}`, true), func(v string) bool { return target[v] == nil }))
		target[field] = hegel.Draw(ht, hegel.Integers(0, 1000))
	}},
	{name: "outcome contradicts status", want: "does not match status", mutate: func(ht *hegel.T, d map[string]any) {
		status := hegel.Draw(ht, hegel.SampledFrom([]operation.Status{operation.StatusSucceeded, operation.StatusSkipped, operation.StatusCancelled, operation.StatusUnknown}))
		repair(d)["status"] = string(status)
	}},
	{name: "attempt order", want: ".iteration must be", mutate: func(ht *hegel.T, d map[string]any) {
		attempts(d)[0].(map[string]any)["iteration"] = hegel.Draw(ht, hegel.Filter(hegel.Integers(-10, 10), func(v int) bool { return v != 1 }))
	}},
	{name: "receipt effect", want: "requires a known effect", mutate: func(ht *hegel.T, d map[string]any) {
		receipt(d)["effect"] = hegel.Draw(ht, hegel.FromRegex(`unknown-[a-z]{1,12}`, true))
	}},
	{name: "email actor", want: ".actor", mutate: func(ht *hegel.T, d map[string]any) { audit(d)["actor"] = hegel.Draw(ht, hegel.Emails()) }},
	{name: "submitted without request", want: "is submitted without request_id", mutate: func(_ *hegel.T, d map[string]any) { submitted(d)["request_id"] = "" }},
	{name: "application version", want: "application_version is required", mutate: func(ht *hegel.T, d map[string]any) {
		d["application_version"] = hegel.Draw(ht, hegel.OneOf(hegel.Just(""), hegel.FromRegex(`[a-z0-9.]{0,8} [a-z0-9.]{0,8}`, true)))
	}},
	{name: "evidence", want: ".evidence", mutate: func(ht *hegel.T, d map[string]any) {
		ref := firstEvidence(d)
		if hegel.Draw(ht, hegel.Booleans()) {
			ref = operationEvidence(d)
		}

		breakDocumentEvidence(ht, ref)
	}},
}

func breakDocumentEvidence(ht *hegel.T, ref map[string]any) {
	switch hegel.Draw(ht, hegel.Integers(0, 3)) {
	case 0:
		ref["name"] = hegel.Draw(ht, hegel.FromRegex(`[a-z]{1,8}-`, true)) + drawToken(ht)
	case 1:
		ref["kind"] = drawToken(ht)
	case 2:
		ref["redacted"] = false
	default:
		ref["digest"] = hegel.Draw(ht, hegel.FromRegex(`(md5|sha1):[0-9a-f]{0,40}`, true))
	}
}

// TestEvidenceIsValidatedAtBothLevels checks operation and attempt references
// independently, so neither location can lose the evidence contract.
func TestEvidenceIsValidatedAtBothLevels(t *testing.T) {
	t.Parallel()

	data := readFixtureBytes(t)
	levels := []struct {
		name string
		ref  func(map[string]any) map[string]any
	}{
		{name: "operation", ref: operationEvidence},
		{name: "attempt", ref: firstEvidence},
	}

	hegel.Test(t, func(ht *hegel.T) {
		for _, level := range levels {
			document := fixtureDocument(ht, data)
			breakDocumentEvidence(ht, level.ref(document))

			if err := decodeDocument(ht, document); !errors.Is(err, ErrInvalidDashboard) {
				ht.Fatalf("%s evidence: DecodeDashboard error = %v, want ErrInvalidDashboard", level.name, err)
			}
		}
	})
}

// TestStructuralViolationsAreRejected checks that breaking any one structural
// rule of the fixture makes DecodeDashboard fail.
func TestStructuralViolationsAreRejected(t *testing.T) {
	t.Parallel()

	data := readFixtureBytes(t)

	hegel.Test(t, func(ht *hegel.T) {
		document := fixtureDocument(ht, data)
		violation := hegel.Draw(ht, hegel.SampledFrom(documentViolations))
		ht.Note("violation: " + violation.name)
		violation.mutate(ht, document)

		err := decodeDocument(ht, document)
		if err == nil {
			ht.Fatalf("DecodeDashboard accepted a broken %s", violation.name)
		}

		if !strings.Contains(err.Error(), violation.want) {
			ht.Fatalf("%s: DecodeDashboard error = %v, want the %q rule", violation.name, err, violation.want)
		}

		if !violation.decodeOnly && !errors.Is(err, ErrInvalidDashboard) {
			ht.Fatalf("%s: DecodeDashboard error = %v, want ErrInvalidDashboard", violation.name, err)
		}
	})
}

// TestDecodeDashboardRejectsMalformedInput checks that truncated encodings,
// trailing data and arbitrary bytes never decode to an invalid snapshot.
func TestDecodeDashboardRejectsMalformedInput(t *testing.T) {
	t.Parallel()

	data := readFixtureBytes(t)

	hegel.Test(t, func(ht *hegel.T) {
		switch hegel.Draw(ht, hegel.Integers(0, 2)) {
		case 0:
			if _, err := DecodeDashboard(data[:hegel.Draw(ht, hegel.Integers(0, len(data)-2))]); err == nil {
				ht.Fatal("DecodeDashboard accepted a truncated snapshot")
			}
		case 1:
			trailing := append(append([]byte{}, data...), []byte(hegel.Draw(ht, hegel.SampledFrom([]string{"{}", "null", "[]", "1"})))...)
			if _, err := DecodeDashboard(trailing); err == nil {
				ht.Fatal("DecodeDashboard accepted trailing data")
			}
		default:
			input := hegel.Draw(ht, hegel.Binary(0, 512))
			if dashboard, err := DecodeDashboard(input); err == nil && dashboard.Validate() != nil {
				ht.Fatalf("DecodeDashboard(%q) returned an invalid snapshot", input)
			}
		}
	})
}

// TestRegressionEmptyObjectIsInvalidDashboard keeps the empty-object finding:
// valid JSON is still an invalid snapshot and must use the contract error.
func TestRegressionEmptyObjectIsInvalidDashboard(t *testing.T) {
	t.Parallel()

	if _, err := DecodeDashboard([]byte("{}")); !errors.Is(err, ErrInvalidDashboard) {
		t.Fatalf("DecodeDashboard({}) error = %v, want ErrInvalidDashboard", err)
	}
}

// TestScanOverdue checks the overdue rule for any completion time, poll time
// and configured window: overdue when no scan completed or the last one is
// older than the window, which defaults to four hours when unset.
func TestScanOverdue(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		completed := time.Unix(hegel.Draw(ht, hegel.Integers[int64](1_700_000_000, 1_900_000_000)), 0).UTC()
		incomplete := completed.Add(time.Duration(hegel.Draw(ht, hegel.Integers[int64](1, 200_000))) * time.Second)

		dashboard := Dashboard{LastScan: &Scan{Status: ScanIncomplete, CompletedAt: incomplete}}
		if !dashboard.ScanOverdue(incomplete) {
			ht.Fatal("incomplete coverage hid the absence of a recorded completion")
		}

		dashboard.LastCompletedScanAt = completed
		for _, seconds := range []int64{0, hegel.Draw(ht, hegel.Integers[int64](1, 100_000))} {
			dashboard.Schedule.OverdueAfterSeconds = seconds

			window := time.Duration(seconds) * time.Second
			if seconds == 0 {
				window = 4 * time.Hour
			}

			for _, offset := range []time.Duration{-time.Nanosecond, 0, time.Nanosecond} {
				now := completed.Add(window + offset)
				if got, want := dashboard.ScanOverdue(now), offset > 0; got != want {
					ht.Fatalf("ScanOverdue(completed=%s, window=%s, offset=%s) = %t, want %t", completed, window, offset, got, want)
				}
			}
		}
	})
}

// TestRegressionReviewFindings keeps the review reproductions that once
// passed snapshot validation: credentials in evidence (R1), in links and
// unchecked fields (R2), an email actor (A7), and the GitHub link forms that
// must stay accepted (N1).
func TestRegressionReviewFindings(t *testing.T) {
	t.Parallel()

	data := readFixtureBytes(t)
	rejected := map[string]func(map[string]any){
		"R1 evidence name": func(d map[string]any) { firstEvidence(d)["name"] = "log-ghp_abcdefghijklmnopqrstuvwxyz0123456789" },
		"R1 evidence kind": func(d map[string]any) { firstEvidence(d)["kind"] = "sk-or-v1-0123456789abcdef0123" },
		"R2 audit url": func(d map[string]any) {
			audit(d)["url"] = "https://u:ghp_abcdefghijklmnopqrstuvwxyz0123@github.com/o/r"
		},
		"R2 failed validator": func(d map[string]any) {
			attempts(d)[0].(map[string]any)["failed_validator"] = "ghp_abcdefghijklmnopqrstuvwxyz0123"
		},
		"R2 scan trigger":      func(d map[string]any) { lastScan(d)["trigger"] = "Bearer abcdefghijklmnop" },
		"A7 email actor":       func(d map[string]any) { audit(d)["actor"] = "jnsgruk@example.com" },
		"N1 token query":       func(d map[string]any) { receipt(d)["url"] = "https://github.com/o/r/pull/1?pr=12&token=abc" },
		"R3 zero-width splits": func(d map[string]any) { repair(d)["reason"] = "ghp_abcdefgh\u200bijklmnopqrstuvwxyz0123" },
		"B1 fragment token": func(d map[string]any) {
			audit(d)["url"] = "https://github.com/o/r#ghp_abcdefghijklmnopqrstuvwxyz0123456789"
		},
		"B1 labelled fragment token": func(d map[string]any) {
			audit(d)["url"] = "https://github.com/o/r#token:ghp_abcdefghijklmnopqrstuvwxyz0123456789"
		},
		"B1 fragment access key": func(d map[string]any) {
			audit(d)["url"] = "https://github.com/o/r#AKIAIOSFODNN7EXAMPLE"
		},
		"B1 fragment JSON token": func(d map[string]any) {
			audit(d)["url"] = "https://github.com/o/r#eyJhbGciOiJIUzI1NiJ9"
		},
		"B1 encoded path token": func(d map[string]any) {
			audit(d)["url"] = "https://github.com/o/r/%67hp_abcdefghijklmnopqrstuvwxyz0123456789"
		},
		"D2 non-GitHub host": func(d map[string]any) {
			audit(d)["url"] = "https://example.com/o/r"
		},
		"D2 explicit port": func(d map[string]any) {
			audit(d)["url"] = "https://github.com:443/o/r"
		},
		"D2 empty explicit port": func(d map[string]any) {
			audit(d)["url"] = "https://github.com:/o/r"
		},
	}

	for name, mutate := range rejected {
		var document map[string]any
		if err := json.Unmarshal(data, &document); err != nil {
			t.Fatalf("parse fixture: %v", err)
		}

		mutate(document)

		encoded, err := json.Marshal(document)
		if err != nil {
			t.Fatalf("marshal %s: %v", name, err)
		}

		if _, err := DecodeDashboard(encoded); !errors.Is(err, ErrInvalidDashboard) {
			t.Errorf("%s: DecodeDashboard() error = %v, want ErrInvalidDashboard", name, err)
		}
	}

	for _, link := range []string{
		"https://github.com/snapcrafters/obs-studio/actions/runs/554100?pr=42&check_suite_focus=true",
		"https://github.com/snapcrafters/obs-studio/actions/runs/554100/job/88001#step:4:12",
	} {
		var p problems
		if p.link("url", link); len(p) != 0 {
			t.Errorf("N1: link(%q) = %v, want accepted", link, p)
		}
	}
}
