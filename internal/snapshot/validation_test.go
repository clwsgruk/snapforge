package snapshot

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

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

type textField struct {
	name string
	set  func(map[string]any, string)
}

func objects(value any) []map[string]any {
	var result []map[string]any
	for _, item := range value.([]any) {
		result = append(result, item.(map[string]any))
	}

	return result
}

// textFields are the published free-text fields that must be redacted.
var textFields = []textField{
	{name: "last_scan.reason", set: func(d map[string]any, v string) { lastScan(d)["reason"] = v }},
	{name: "last_scan.trigger", set: func(d map[string]any, v string) { lastScan(d)["trigger"] = v }},
	{name: "last_scan.inventory.source", set: func(d map[string]any, v string) { lastScan(d)["inventory"].(map[string]any)["source"] = v }},
	{name: "config_errors.message", set: func(d map[string]any, v string) {
		d["observations"].(map[string]any)["config_errors"] = []any{map[string]any{"message": v}}
	}},
	{name: "operation reason", set: func(d map[string]any, v string) { repair(d)["reason"] = v }},
	{name: "attempt diagnostic", set: func(d map[string]any, v string) { attempts(d)[0].(map[string]any)["diagnostic"] = v }},
	{name: "attempt failed_validator", set: func(d map[string]any, v string) { attempts(d)[0].(map[string]any)["failed_validator"] = v }},
	{name: "attempt model", set: func(d map[string]any, v string) {
		attempts(d)[0].(map[string]any)["usage"].(map[string]any)["model"] = v
	}},
	{name: "validation name", set: func(d map[string]any, v string) {
		attempts(d)[0].(map[string]any)["validations"].([]any)[0].(map[string]any)["name"] = v
	}},
	{name: "phase job", set: func(d map[string]any, v string) { objects(repair(d)["phases"])[0]["job"] = v }},
	{name: "finding summary", set: func(d map[string]any, v string) { objects(d["findings"])[0]["summary"] = v }},
	{name: "classification evidence", set: func(d map[string]any, v string) { objects(d["classification_history"])[0]["evidence"] = []any{v} }},
	{name: "pending action summary", set: func(d map[string]any, v string) { submitted(d)["summary"] = v }},
	{name: "control reason", set: func(d map[string]any, v string) { objects(d["allowed_controls"])[0]["reason"] = v }},
	{name: "audit reason", set: func(d map[string]any, v string) { audit(d)["reason"] = v }},
	{name: "string setting", set: func(d map[string]any, v string) { settings(d)["agent-profile"] = v }},
}

// TestFreeTextMustBeRedacted checks that each published free-text field is
// accepted exactly when its text is a fixed point of operation.Diagnostic.
func TestFreeTextMustBeRedacted(t *testing.T) {
	t.Parallel()

	data := readFixtureBytes(t)

	hegel.Test(t, func(ht *hegel.T) {
		document := fixtureDocument(ht, data)
		field := hegel.Draw(ht, hegel.SampledFrom(textFields))
		text := drawText(ht)
		field.set(document, text)

		err := decodeDocument(ht, document)
		if want := operation.IsDiagnostic(text); (err == nil) != want {
			ht.Fatalf("%s = %q: DecodeDashboard error = %v, want accepted=%t", field.name, text, err, want)
		}
	})
}

var linkFields = []textField{
	{name: "audit url", set: func(d map[string]any, v string) { audit(d)["url"] = v }},
	{name: "receipt url", set: func(d map[string]any, v string) { receipt(d)["url"] = v }},
	{name: "inventory url", set: func(d map[string]any, v string) { lastScan(d)["inventory"].(map[string]any)["url"] = v }},
	{name: "finding source", set: func(d map[string]any, v string) { objects(d["findings"])[0]["source_url"] = v }},
	{name: "review failure url", set: func(d map[string]any, v string) {
		for _, action := range objects(d["pending_actions"]) {
			if review, ok := action["review"].(map[string]any); ok {
				review["failure_url"] = v
			}
		}
	}},
}

// drawLink draws an HTTPS link of the allowed shape.
func drawLink(ht *hegel.T) string {
	link := "https://" + hegel.Draw(ht, hegel.FromRegex(`[a-z0-9]{1,10}(\.[a-z0-9]{1,10}){1,2}(/[A-Za-z0-9_~-]{1,10}){0,4}`, true))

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

// breakLink adds credentials, an insecure scheme, an unsupported query
// parameter or an unsafe anchor to an allowed link.
func breakLink(ht *hegel.T, link string) string {
	rest := strings.TrimPrefix(link, "https://")
	base, _, _ := strings.Cut(rest, "#")
	base, _, _ = strings.Cut(base, "?")

	switch hegel.Draw(ht, hegel.Integers(0, 10)) {
	case 0:
		return "https://" + hegel.Draw(ht, hegel.FromRegex(`[a-z-]{1,16}`, true)) + ":" + drawToken(ht) + "@" + rest
	case 1:
		return "http://" + rest
	case 2:
		key := hegel.Draw(ht, hegel.Filter(hegel.FromRegex(`[a-z_]{1,16}`, true), func(v string) bool { return v != "pr" && v != "check_suite_focus" }))

		return "https://" + base + "?" + key + "=" + hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9]{0,20}`, true))
	case 3:
		value := hegel.Draw(ht, hegel.Filter(hegel.FromRegex(`[A-Za-z0-9_]{1,20}`, true), func(v string) bool { return strings.Trim(v, "0123456789") != "" }))

		return "https://" + base + "?pr=" + value
	case 4:
		return "https://" + base + "#" + hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9]{0,8}[?#/ %][A-Za-z0-9]{0,8}`, true))
	case 5:
		return "https://" + base + "#" + drawToken(ht)
	case 6:
		return "https://" + base + "/" + drawToken(ht)
	case 7:
		token := drawToken(ht)

		return fmt.Sprintf("https://%s/%%%02X%s", base, token[0], token[1:])
	case 8:
		value := hegel.Draw(ht, hegel.Filter(hegel.FromRegex(`[A-Za-z0-9_]{1,20}`, true), func(v string) bool { return v != "true" }))

		return "https://" + base + "?check_suite_focus=" + value
	case 9:
		return "https://" + base + "?"
	default:
		// URL parsing decodes this fragment. Re-encoding must not silently
		// replace the original link with a different canonical spelling.
		return "https://" + base + "#%73tep"
	}
}

// TestLinksAreSafe checks that every published link field accepts allowed
// HTTPS links and rejects any credential, scheme, query or anchor violation.
func TestLinksAreSafe(t *testing.T) {
	t.Parallel()

	data := readFixtureBytes(t)

	hegel.Test(t, func(ht *hegel.T) {
		field := hegel.Draw(ht, hegel.SampledFrom(linkFields))
		link := drawLink(ht)

		document := fixtureDocument(ht, data)
		field.set(document, link)

		if err := decodeDocument(ht, document); err != nil {
			ht.Fatalf("%s = %q rejected: %v", field.name, link, err)
		}

		broken := breakLink(ht, link)
		field.set(document, broken)

		if err := decodeDocument(ht, document); !errors.Is(err, ErrInvalidDashboard) {
			ht.Fatalf("%s = %q: DecodeDashboard error = %v, want ErrInvalidDashboard", field.name, broken, err)
		}
	})
}

var forbiddenWords = []string{"token", "secret", "password", "credential", "private", "approver", "capability", "identity", "email", "key", "keys"}

type documentViolation struct {
	name   string
	mutate func(*hegel.T, map[string]any)
}

// documentViolations each break one structural rule of the snapshot.
var documentViolations = []documentViolation{
	{name: "schema version", mutate: func(ht *hegel.T, d map[string]any) {
		d["schema_version"] = hegel.Draw(ht, hegel.Filter(hegel.Text().MaxSize(30), func(v string) bool { return v != DashboardSchemaVersion }))
	}},
	{name: "unknown field", mutate: func(ht *hegel.T, d map[string]any) {
		targets := []map[string]any{d, lastScan(d), repair(d), attempts(d)[0].(map[string]any)["usage"].(map[string]any)}
		target := targets[hegel.Draw(ht, hegel.Integers(0, len(targets)-1))]
		field := hegel.Draw(ht, hegel.Filter(hegel.FromRegex(`(cost|price|x)_[a-z]{1,8}`, true), func(v string) bool { return target[v] == nil }))
		target[field] = hegel.Draw(ht, hegel.Integers(0, 1000))
	}},
	{name: "outcome contradicts status", mutate: func(ht *hegel.T, d map[string]any) {
		status := hegel.Draw(ht, hegel.SampledFrom([]operation.Status{operation.StatusSucceeded, operation.StatusSkipped, operation.StatusCancelled, operation.StatusUnknown}))
		repair(d)["status"] = string(status)
	}},
	{name: "attempt order", mutate: func(ht *hegel.T, d map[string]any) {
		attempts(d)[0].(map[string]any)["iteration"] = hegel.Draw(ht, hegel.Filter(hegel.Integers(-10, 10), func(v int) bool { return v != 1 }))
	}},
	{name: "receipt effect", mutate: func(ht *hegel.T, d map[string]any) {
		receipt(d)["effect"] = hegel.Draw(ht, hegel.Filter(hegel.Text().MaxSize(20), func(v string) bool { return !validEffect(v) }))
	}},
	{name: "email actor", mutate: func(ht *hegel.T, d map[string]any) { audit(d)["actor"] = hegel.Draw(ht, hegel.Emails()) }},
	{name: "forbidden setting key", mutate: func(ht *hegel.T, d map[string]any) {
		key := hegel.Draw(ht, hegel.FromRegex(`([a-z]{1,8}-)?`, true)) + hegel.Draw(ht, hegel.SampledFrom(forbiddenWords)) + hegel.Draw(ht, hegel.FromRegex(`(-[a-z]{1,8})?`, true))
		settings(d)[key] = hegel.Draw(ht, hegel.Integers(0, 10))
	}},
	{name: "structured setting", mutate: func(ht *hegel.T, d map[string]any) {
		settings(d)["agent-profile"] = map[string]any{hegel.Draw(ht, hegel.FromRegex(`[a-z]{1,8}`, true)): 1}
	}},
	{name: "submitted without request", mutate: func(_ *hegel.T, d map[string]any) { submitted(d)["request_id"] = "" }},
	{name: "application version", mutate: func(ht *hegel.T, d map[string]any) {
		d["application_version"] = hegel.Draw(ht, hegel.OneOf(hegel.Just(""), hegel.FromRegex(`[a-z0-9.]{0,8} [a-z0-9.]{0,8}`, true)))
	}},
	{name: "evidence", mutate: func(ht *hegel.T, d map[string]any) {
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

		if err := decodeDocument(ht, document); err == nil {
			ht.Fatalf("DecodeDashboard accepted a broken %s", violation.name)
		}
	})
}

// TestDashboardsRoundTripCanonically checks that any valid variation of the
// fixture, with redacted text and a subset of operations, encodes to a
// canonical form that decodes and re-encodes byte for byte.
func TestDashboardsRoundTripCanonically(t *testing.T) {
	t.Parallel()

	data := readFixtureBytes(t)

	hegel.Test(t, func(ht *hegel.T) {
		dashboard, err := DecodeDashboard(data)
		if err != nil {
			ht.Fatalf("DecodeDashboard(fixture): %v", err)
		}

		var kept []Operation

		for _, op := range dashboard.Operations {
			if hegel.Draw(ht, hegel.Booleans()) {
				op.Reason = operation.Diagnostic(hegel.Draw(ht, hegel.Text().MaxSize(200)))
				kept = append(kept, op)
			}
		}

		dashboard.Operations = kept
		dashboard.GeneratedAt = time.Unix(hegel.Draw(ht, hegel.Integers[int64](1_700_000_000, 1_900_000_000)), 0).UTC()
		dashboard.WritesEnabled = hegel.Draw(ht, hegel.Booleans())
		dashboard.Settings["batch-size"] = json.RawMessage(hegel.Draw(ht, hegel.FromRegex(`[1-9][0-9]{0,3}`, true)))

		encoded, err := dashboard.Encode()
		if err != nil {
			ht.Fatalf("Encode(): %v", err)
		}

		decoded, err := DecodeDashboard(encoded)
		if err != nil {
			ht.Fatalf("DecodeDashboard(encoded): %v", err)
		}

		again, err := decoded.Encode()
		if err != nil || !bytes.Equal(again, encoded) {
			ht.Fatalf("round trip is not stable: %v", err)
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

// TestScanOverdue checks the overdue rule for any completion time, poll time
// and configured window: overdue when no scan completed or the last one is
// older than the window, which defaults to two hours when unset.
func TestScanOverdue(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		var completed time.Time
		if hegel.Draw(ht, hegel.Booleans()) {
			completed = time.Unix(hegel.Draw(ht, hegel.Integers[int64](1_700_000_000, 1_900_000_000)), 0).UTC()
		}

		windowSeconds := hegel.Draw(ht, hegel.Integers[int64](-10, 100_000))

		window := time.Duration(windowSeconds) * time.Second
		if window <= 0 {
			window = ScanOverdueAfter
		}

		elapsed := time.Duration(hegel.Draw(ht, hegel.Integers[int64](-36_000, 36_000))) * time.Second
		if hegel.Draw(ht, hegel.Booleans()) {
			// Probe the boundary, where an inclusive comparison would differ.
			elapsed = window + time.Duration(hegel.Draw(ht, hegel.Integers[int64](-1, 1)))*time.Second
		}

		now := completed.Add(elapsed)

		dashboard := Dashboard{Schedule: Schedule{OverdueAfterSeconds: windowSeconds}, LastCompletedScanAt: completed}
		if got, want := dashboard.ScanOverdue(now), completed.IsZero() || elapsed > window; got != want {
			ht.Fatalf("ScanOverdue(completed=%s, elapsed=%s, window=%s) = %t, want %t", completed, elapsed, window, got, want)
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
