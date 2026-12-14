package operation

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"hegel.dev/go/hegel"
)

func testRepairCandidate(ht *hegel.T) RepairCandidate {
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
		PRTitle: "fix(build): repair native snap build", Summary: Diagnostic("repair " + hegel.Draw(ht, hegel.Text().MaxSize(80))),
		IssueSummary: Diagnostic(hegel.Draw(ht, hegel.Text().MaxSize(80))),
		HowToTest:    Diagnostic(hegel.Draw(ht, hegel.Text().MaxSize(80))),
		Commits:      []RepairCommit{{Subject: "fix(build): repair native snap build", Body: "Explain the native build repair.", Paths: []string{"snap/snapcraft.yaml"}}},
		Agent: RepairAgentStats{
			Model: "openrouter/example/model", InputTokens: hegel.Draw(ht, hegel.Integers[int64](0, 1_000_000)),
			OutputTokens: hegel.Draw(ht, hegel.Integers[int64](0, 1_000_000)), RunnerSeconds: hegel.Draw(ht, hegel.Integers[int64](0, 10_000)),
		},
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
		candidate := testRepairCandidate(ht)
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

		if decoded.IssueSummary != candidate.IssueSummary || decoded.HowToTest != candidate.HowToTest || string(encoded) != string(reencoded) {
			ht.Fatal("candidate JSON did not round-trip canonically")
		}
	}, hegel.WithTestCases(40))
}

func TestRepairCandidateRejectsBindingMutations(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		candidate := testRepairCandidate(ht)
		bundleDigest := "sha256:" + strings.Repeat("e", 64)
		envelope := testRepairEnvelope(candidate, bundleDigest)

		switch hegel.Draw(ht, hegel.Integers(0, 16)) {
		case 0:
			candidate.OperationID = "op-other"
		case 1:
			candidate.Run.ID++
		case 2:
			candidate.Run.Attempt++
		case 3:
			candidate.RepairIteration = MaxRepairIterations + 1
		case 4:
			candidate.Repository = "snapcrafters/other"
		case 5:
			candidate.FindingID = "finding-other"
		case 6:
			candidate.BaseSHA = "not-a-base"
		case 7:
			candidate.TreeSHA = "not-a-tree"
		case 8:
			candidate.PatchDigest = ""
		case 9:
			candidate.SnapDigest = ""
		case 10:
			candidate.Validators[0].Status = "failed"
		case 11:
			candidate.Validators[0].Commands[0].LogPath = "../runner.log"
		case 12:
			candidate.Validators[0].Commands[0].LogDigest = ""
		case 13:
			candidate.PRTitle = "repair this somehow"
		case 14:
			candidate.IssueSummary = "token=private"
		case 15:
			candidate.HowToTest = strings.Repeat("é", MaxDiagnosticRunes+1)
		default:
			candidate.Commits[0].Paths = append(candidate.Commits[0].Paths, candidate.Commits[0].Paths[0])
		}

		if err := candidate.ValidateForEnvelope(envelope, bundleDigest); err == nil {
			ht.Fatal("mutated candidate binding was accepted")
		}

		wrongDigest := "sha256:" + strings.Repeat("f", 64)
		if err := candidate.ValidateForEnvelope(envelope, wrongDigest); err == nil {
			ht.Fatal("candidate accepted an envelope for a different bundle digest")
		}
	}, hegel.WithTestCases(40))
}

func TestRepairCandidateAllowsPureGoArchitectureEvidence(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		candidate := testRepairCandidate(ht)

		candidate.Validators[1].Commands = []RepairCommandEvidence{}
		if err := candidate.Validate(); err != nil {
			ht.Fatalf("pure-Go architecture validator required a synthetic command: %v", err)
		}
	}, hegel.WithTestCases(20))
}

func TestRepairCandidateParitySupportsEmptyWorkflowAndRecoveredPack(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		candidate := testRepairCandidate(ht)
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
		candidate := testRepairCandidate(ht)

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
