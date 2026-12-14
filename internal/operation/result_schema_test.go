package operation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

const classificationJSON = `{"status":"completed","summary":"Reviewed","evidence":[],"disposition":"unknown","confidence":%s}`

func TestResultSchemaRoundTripAndMissingFields(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		message := hegel.Draw(ht, hegel.FromRegex(`[A-Z][a-z ]{0,25}[.]`, true))

		confidence := hegel.Draw(ht, hegel.Integers(0, 1000))
		for _, shape := range []struct {
			purpose AgentPurpose
			fields  map[string]any
		}{
			{"classify", map[string]any{"status": "completed", "summary": message, "evidence": []string{message}, "confidence": float64(confidence) / 1000, "disposition": "blocked"}},
			{"remediate", map[string]any{"status": "no-change", "summary": message, "verification": []string{message}}},
			{"remediate", map[string]any{"status": "completed", "summary": message, "verification": []string{message}, "pr_title": message, "commits": []any{map[string]any{"subject": message, "body": message, "paths": []string{"snap/snapcraft.yaml"}}}}},
		} {
			wire, err := json.Marshal(shape.fields)
			if err != nil {
				ht.Fatal(err)
			}

			answer, valid := CheckAnswer(shape.purpose, wire, nil)
			if !valid || !bytes.Equal(wire, answer) {
				ht.Fatalf("valid %s answer changed: %s", shape.purpose, wire)
			}

			session := AgentSession{ValidatedFor: shape.purpose, Answer: answer, Model: "example/model", Status: shape.fields["status"].(string)}

			record, err := json.Marshal(session)
			job := PublicEvidenceRef{Kind: PublicEvidenceSession}

			round := PublicEvidenceRef{Kind: PublicEvidenceSession, Iteration: 1}
			if err != nil || !PublicSessionSafe(record) || job.SafeContent(record) != (shape.purpose == "classify") || round.SafeContent(record) != (shape.purpose == "remediate") {
				ht.Fatalf("valid session rejected: %s", record)
			}

			for _, key := range slices.Sorted(maps.Keys(shape.fields)) {
				value := shape.fields[key]
				delete(shape.fields, key)

				mutated, _ := json.Marshal(shape.fields)
				if _, accepted := CheckAnswer(shape.purpose, mutated, nil); accepted {
					ht.Fatalf("accepted %s without %s", shape.purpose, key)
				}

				shape.fields[key] = value
			}
		}
	}, hegel.WithTestCases(35))
}

func TestClassificationConfidenceBoundaries(t *testing.T) {
	for token, want := range map[string]bool{
		"0": true, "-0": true, "1": true, "1.0000": true, "1000e-3": true, "0.99999999999999999": true,
		"1e-400": true, "-1e-400": false, "1.00000000000000001": false, "100001e-5": false, "1e400": false,
		"null": false, `"0.5"`: false, "true": false,
	} {
		wire := []byte(fmt.Sprintf(classificationJSON, token))

		answer, valid := CheckAnswer("classify", wire, nil)
		if valid != want || want && !bytes.Contains(answer, []byte(`"confidence":`+token+`,`)) {
			t.Fatalf("confidence %s: accepted=%v, public answer=%s", token, valid, answer)
		}
	}
}

func TestCanonicalAnswerPublication(t *testing.T) {
	wire := fmt.Sprintf(classificationJSON, "0.5")
	for _, invalid := range []string{
		strings.Replace(wire, `"summary":"Reviewed"`, `"summary":"first","summary":"Reviewed"`, 1),
		strings.Replace(wire, `"summary"`, `"extra":true,"summary"`, 1),
		strings.Replace(wire, `"unknown"`, `"invented"`, 1),
		strings.Replace(wire, `[]`, `[""]`, 1),
		strings.Replace(wire, "Reviewed", `\uD800`, 1),
	} {
		if _, valid := CheckAnswer("classify", []byte(invalid), nil); valid {
			t.Fatal("invalid result accepted", invalid)
		}
	}

	for _, summary := range []string{`private\u002dvalue`, strings.Repeat("a", maxSessionTextRunes), "-----BEGIN PRIVATE KEY-----"} {
		answer, valid := CheckAnswer("classify", []byte(strings.Replace(wire, "Reviewed", summary, 1)), []byte("private-value"))
		if !valid || answer != nil {
			t.Fatal("private or oversized result must remain valid without a public copy")
		}
	}

	answer, _ := CheckAnswer("classify", []byte(wire), nil)
	for _, s := range []AgentSession{
		{Answer: answer, Status: "completed"},
		{ValidatedFor: "classify", Answer: answer, Status: "no-change"},
		{ValidatedFor: "remediate", Answer: answer, Status: "completed"},
		{ValidatedFor: "classify", Status: "no-change"},
	} {
		s.Model = "example/model"

		record, _ := json.Marshal(s)
		if PublicSessionSafe(record) {
			t.Fatalf("accepted incompatible evidence: %s", record)
		}
	}
}

func TestRepairReviewerFields(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		size := hegel.Draw(ht, hegel.Integers(1, MaxDiagnosticRunes))
		field := hegel.Draw(ht, hegel.SampledFrom([]string{"issue_summary", "how_to_test"}))
		fields := map[string]any{
			"status": "completed", "summary": "Fix.", "verification": []string{"Checked."}, "pr_title": "fix: repair build",
			"commits": []any{map[string]any{"subject": "fix: repair build", "body": "Fix.", "paths": []string{"snap/snapcraft.yaml"}}},
		}

		for _, value := range []any{strings.Repeat("é", size), strings.Repeat("é", MaxDiagnosticRunes), strings.Repeat("é", MaxDiagnosticRunes+1), "", nil, 42} {
			fields[field] = value
			wire, _ := json.Marshal(fields)
			answer, valid := CheckAnswer("remediate", wire, nil)
			text, ok := value.(string)

			want := ok && len([]rune(text)) > 0 && len([]rune(text)) <= MaxDiagnosticRunes
			if valid != want || valid && !bytes.Equal(answer, wire) {
				ht.Fatalf("%s length %d (%T): accepted=%t, want=%t", field, len([]rune(text)), value, valid, want)
			}
		}

		noChange := fmt.Sprintf(`{"status":"no-change","summary":"Done.","verification":["Checked."],"%s":"Test."}`, field)
		if _, valid := CheckAnswer("remediate", []byte(noChange), nil); valid {
			ht.Fatalf("no-change accepted %s", field)
		}
	}, hegel.WithTestCases(40))
}
