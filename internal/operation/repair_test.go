package operation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"hegel.dev/go/hegel"
)

func testRepairCandidate() RepairCandidate {
	run := Run{Repository: "clwsgruk/snapforge", Workflow: MonitorWorkflow, ID: 90210, Attempt: 2}
	commands := func(name string) []RepairCommandEvidence {
		return []RepairCommandEvidence{{
			Name: name, ExitCode: 0, DurationMS: 25,
			LogPath: "evidence/" + name + ".log", LogDigest: "sha256:" + strings.Repeat("b", 64),
		}}
	}

	validators := []RepairValidatorEvidence{}
	for _, id := range RequiredRepairValidators() {
		validators = append(validators, RepairValidatorEvidence{
			ValidatorID: id, Status: "passed", Architecture: "amd64", Commands: commands(id),
			UnvalidatedArchitectures: []string{},
		})
	}

	return RepairCandidate{
		SchemaVersion: RepairCandidateSchemaVersion, OperationID: "op-repair-1", Run: run, RepairIteration: 2,
		Repository: "snapcrafters/example", FindingID: "finding-1",
		BaseSHA: strings.Repeat("a", 40), TreeSHA: strings.Repeat("b", 40),
		PatchDigest: "sha256:" + strings.Repeat("c", 64), SnapDigest: "sha256:" + strings.Repeat("d", 64),
		PRTitle: "fix(build): repair native snap build", Summary: "Repair native snap build.",
		Commits:    []RepairCommit{{Subject: "fix(build): repair native snap build", Body: "Explain the native build repair.", Paths: []string{"snap/snapcraft.yaml"}}},
		Agent:      RepairAgentStats{Model: "openrouter/example/model"},
		Validators: validators,
	}
}

func testRepairEnvelope(candidate RepairCandidate, bundleDigest string) Envelope {
	run := candidate.Run

	return Envelope{
		SchemaVersion: SchemaVersion, EventID: "evt-repair-1", OperationID: candidate.OperationID, Kind: KindRepair,
		Run: &run, RepairIteration: candidate.RepairIteration, Status: StatusSucceeded, Outcome: OutcomeValidated,
		OccurredAt: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC),
		Subject:    Subject{Repository: candidate.Repository, FindingID: candidate.FindingID}, OperatorRetryAllowed: false,
		Evidence: []EvidenceRef{{
			Name: "repair-candidate-op-repair-1", Kind: "repair-candidate", Digest: bundleDigest,
			RunID: run.ID, RunAttempt: run.Attempt, ExpiresAt: time.Date(2027, 1, 29, 0, 0, 0, 0, time.UTC), Redacted: true,
		}},
	}
}

func TestRepairCandidateRoundTripAndEnvelopeBinding(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		candidate := testRepairCandidate()
		candidate.Summary = Diagnostic("repair " + hegel.Draw(ht, hegel.Text().MaxSize(80)))
		candidate.IssueSummary = Diagnostic(hegel.Draw(ht, hegel.Text().MaxSize(80)))
		candidate.HowToTest = Diagnostic(hegel.Draw(ht, hegel.Text().MaxSize(80)))
		candidate.Agent.InputTokens = hegel.Draw(ht, hegel.Integers[int64](0, 1_000_000))
		candidate.Agent.OutputTokens = hegel.Draw(ht, hegel.Integers[int64](0, 1_000_000))
		candidate.Agent.RunnerSeconds = hegel.Draw(ht, hegel.Integers[int64](0, 10_000))

		bundleDigest := "sha256:" + strings.Repeat("e", 64)
		envelope := testRepairEnvelope(candidate, bundleDigest)

		if err := candidate.ValidateForEnvelope(envelope, bundleDigest); err != nil {
			ht.Fatalf("valid candidate was rejected: %v", err)
		}

		encoded, err := candidate.Encode()
		if err != nil {
			ht.Fatalf("encode candidate: %v", err)
		}

		decoded, err := DecodeRepairCandidate(encoded)
		if err != nil {
			ht.Fatalf("decode candidate: %v", err)
		}

		reencoded, err := decoded.Encode()
		if err != nil {
			ht.Fatalf("re-encode candidate: %v", err)
		}

		if decoded.IssueSummary != candidate.IssueSummary || decoded.HowToTest != candidate.HowToTest || !bytes.Equal(encoded, reencoded) || !bytes.HasSuffix(encoded, []byte("}\n")) {
			ht.Fatal("candidate JSON did not round-trip canonically")
		}
	}, hegel.WithTestCases(40))
}

func TestRepairCandidateEncodingLimit(t *testing.T) {
	candidate := testRepairCandidate()

	// JSON escapes ampersands to six bytes. Leave room for the final path
	// to set the exact wire length including indentation and the newline.
	paths := []string{"src/é"}
	for i := range 199 {
		paths = append(paths, fmt.Sprintf("src/%03d/%s", i, strings.Repeat("&", 870)))
	}

	candidate.Commits[0].Paths = paths

	base, err := json.MarshalIndent(candidate, "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	for _, size := range []int{MaxRepairCandidateBytes - 1, MaxRepairCandidateBytes, MaxRepairCandidateBytes + 1} {
		padding := size - len(base) - 1
		paths[0] = "src/é" + strings.Repeat("&", padding/6) + strings.Repeat("x", padding%6)

		data, err := candidate.Encode()
		if size > MaxRepairCandidateBytes {
			if !errors.Is(err, errRepairCandidateTooLarge) || data != nil {
				t.Fatalf("oversized manifest encoded %d bytes, error %v", len(data), err)
			}

			// A stored, compact manifest can still fit even when the
			// indented form would exceed the publication limit.
			compact, err := json.Marshal(candidate)
			if err != nil {
				t.Fatal(err)
			}

			if _, err := DecodeRepairCandidate(compact); err != nil {
				t.Fatalf("compact manifest of %d bytes rejected: %v", len(compact), err)
			}

			continue
		}

		if err != nil || len(data) != size || data[size-1] != '\n' {
			t.Fatalf("manifest size = %d, want %d with final newline, error %v", len(data), size, err)
		}

		decoded, err := DecodeRepairCandidate(data)
		if err != nil || decoded.Commits[0].Paths[0] != paths[0] {
			t.Fatalf("manifest at %d bytes did not round-trip: %v", size, err)
		}
	}
}

func TestRepairCandidateRejectsBindingMutations(t *testing.T) {
	digest := PayloadDigest([]byte("candidate"))

	for _, tc := range []struct {
		name   string
		mutate func(*RepairCandidate)
	}{
		{"operation", func(c *RepairCandidate) { c.OperationID = "op-other" }},
		{"run", func(c *RepairCandidate) { c.Run.ID++ }},
		{"attempt", func(c *RepairCandidate) { c.Run.Attempt++ }},
		{"iteration", func(c *RepairCandidate) { c.RepairIteration = MaxRepairIterations + 1 }},
		{"repository", func(c *RepairCandidate) { c.Repository = "snapcrafters/other" }},
		{"finding", func(c *RepairCandidate) { c.FindingID = "finding-other" }},
		{"base", func(c *RepairCandidate) { c.BaseSHA = "not-a-base" }},
		{"tree", func(c *RepairCandidate) { c.TreeSHA = "not-a-tree" }},
		{"patch", func(c *RepairCandidate) { c.PatchDigest = "" }},
		{"snap", func(c *RepairCandidate) { c.SnapDigest = "" }},
		{"validator", func(c *RepairCandidate) { c.Validators[0].Status = "failed" }},
		{"log path", func(c *RepairCandidate) { c.Validators[0].Commands[0].LogPath = "../runner.log" }},
		{"log digest", func(c *RepairCandidate) { c.Validators[0].Commands[0].LogDigest = "" }},
		{"title", func(c *RepairCandidate) { c.PRTitle = "repair this somehow" }},
		{"issue", func(c *RepairCandidate) { c.IssueSummary = "token=private" }},
		{"test instructions", func(c *RepairCandidate) { c.HowToTest = strings.Repeat("é", MaxDiagnosticRunes+1) }},
		{"duplicate path", func(c *RepairCandidate) { c.Commits[0].Paths = append(c.Commits[0].Paths, c.Commits[0].Paths[0]) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testRepairCandidate()
			e := testRepairEnvelope(c, digest)
			tc.mutate(&c)

			if err := c.ValidateForEnvelope(e, digest); !errors.Is(err, ErrInvalidRepairCandidate) {
				t.Fatalf("mutation error = %v, want ErrInvalidRepairCandidate", err)
			}
		})
	}
}

func TestRepairCandidateRequiresExactBundleDigest(t *testing.T) {
	c := testRepairCandidate()
	digest := PayloadDigest([]byte("candidate"))

	e := testRepairEnvelope(c, digest)
	if err := c.ValidateForEnvelope(e, digest); err != nil {
		t.Fatal(err)
	}

	if err := c.ValidateForEnvelope(e, PayloadDigest([]byte("other"))); !errors.Is(err, ErrInvalidRepairCandidate) || !strings.Contains(err.Error(), "this exact bundle") {
		t.Fatalf("bundle mismatch error = %v, want ErrInvalidRepairCandidate", err)
	}
}

func TestRepairCandidateAllowsPureGoArchitectureEvidence(t *testing.T) {
	candidate := testRepairCandidate()

	candidate.Validators[1].Commands = []RepairCommandEvidence{}
	if err := candidate.Validate(); err != nil {
		t.Fatalf("pure-Go architecture validator required a synthetic command: %v", err)
	}
}

func TestRepairCandidateParitySupportsEmptyWorkflowAndRecoveredPack(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		candidate := testRepairCandidate()
		candidate.Validators[0].Commands = nil
		build := &candidate.Validators[2]
		pack := build.Commands[0]
		pack.Name = "snapcraft pack --use-lxd"
		pack.ExitCode = hegel.Draw(ht, hegel.Integers[int](1, 255))
		clean, retry := pack, pack
		clean.Name, clean.LogPath, clean.ExitCode = "snapcraft clean --use-lxd", "evidence/lxd-clean.log", 0
		retry.Name, retry.LogPath, retry.ExitCode = "snapcraft pack --use-lxd (retry)", "evidence/lxd-retry.log", 0
		build.Commands = []RepairCommandEvidence{pack, clean, retry}

		if err := candidate.Validate(); err != nil {
			ht.Fatalf("legitimate recovered build rejected: %v", err)
		}

		index := hegel.Draw(ht, hegel.Integers[int](1, 2))

		build.Commands[index].ExitCode = hegel.Draw(ht, hegel.Integers[int](1, 255))
		if err := candidate.Validate(); err == nil {
			ht.Fatal("unsuccessful recovery accepted")
		}
	}, hegel.WithTestCases(40))
}

func TestDecodeRepairCandidateRejectsUnknownFields(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		candidate := testRepairCandidate()

		encoded, err := json.Marshal(candidate)
		if err != nil {
			ht.Fatalf("marshal candidate: %v", err)
		}

		var object map[string]any
		if err := json.Unmarshal(encoded, &object); err != nil {
			ht.Fatalf("prepare candidate object: %v", err)
		}

		object["unexpected_"+hegel.Draw(ht, hegel.FromRegex(`[a-z]{1,12}`, true))] = hegel.Draw(ht, hegel.Text().MaxSize(40))

		mutated, err := json.Marshal(object)
		if err != nil {
			ht.Fatalf("marshal mutated candidate: %v", err)
		}

		if _, err := DecodeRepairCandidate(mutated); err == nil {
			ht.Fatal("candidate decoder accepted an unknown field")
		}
	}, hegel.WithTestCases(40))
}
