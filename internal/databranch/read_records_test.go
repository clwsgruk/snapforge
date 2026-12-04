package databranch_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestResultAtRequiresExactProducingHandoff(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		id := hegel.Draw(ht, hegel.FromRegex(`op-[a-z]{1,10}`, true))
		sha := hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{40}`, true))
		handoff := databranch.ResultHandoff{OperationID: id, Phase: databranch.PhaseRepair, RunID: hegel.Draw(ht, hegel.Integers[int64](1, 9999)), RunAttempt: hegel.Draw(ht, hegel.Integers(1, 20)), ArtifactID: hegel.Draw(ht, hegel.Integers[int64](1, 9999)), PayloadDigest: operation.PayloadDigest([]byte(id))}
		receipt := databranch.ResultReceipt{SchemaVersion: databranch.RecordSchemaVersion, Handoff: handoff, EventID: "evt-result", Accepted: true}
		request := handoff

		mutate := hegel.Draw(ht, hegel.Integers(0, 8))
		switch mutate {
		case 1:
			receipt.Handoff.Phase = databranch.PhaseStage
		case 2:
			receipt.Handoff.OperationID = id + "-other"
		case 3:
			receipt.Handoff.RunID++
		case 4:
			receipt.Handoff.RunAttempt++
		case 5:
			receipt.Handoff.ArtifactID++
		case 6:
			receipt.Handoff.PayloadDigest = operation.PayloadDigest([]byte(id + "-other"))
		case 7:
			receipt.CommitSHA = sha
		case 8:
			request.ArtifactID, request.PayloadDigest = 0, ""
		}

		read := client{raw: func(repository, path, ref string) ([]byte, error) {
			if repository != "owner/controller" || path != request.ReceiptPath() || ref != sha {
				ht.Fatalf("unpinned lookup: %s %s %s", repository, path, ref)
			}

			return json.Marshal(receipt)
		}}

		got, err := (databranch.Reader{Repository: "owner/controller"}).ResultAt(t.Context(), read, sha, request)
		if mutate == 0 || mutate == 8 {
			if err != nil || got.Handoff != handoff {
				ht.Fatalf("lost trusted handoff: %v %v", got, err)
			}
		} else if err == nil {
			ht.Fatalf("accepted different handoff: %v", got)
		}
	})
}

func TestEventAndOperationAtRequireIdentityFromRequestedPath(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		id := hegel.Draw(ht, hegel.FromRegex(`id-[a-z]{1,10}`, true))
		sha := hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{40}`, true))
		same := hegel.Draw(ht, hegel.Booleans())

		stored := id
		if !same {
			stored += "-other"
		}

		reader := databranch.Reader{Repository: "owner/controller"}
		read := client{raw: func(repository, path, ref string) ([]byte, error) {
			if ref != sha || repository != reader.Repository {
				ht.Fatalf("unpinned lookup: %s %s", repository, ref)
			}

			switch path {
			case "operations/" + id + "/state.json":
				return json.Marshal(databranch.OperationRecord{SchemaVersion: databranch.RecordSchemaVersion, Operation: databranch.Operation{ID: stored}})
			case "events/" + id + ".json":
				return json.Marshal(databranch.AuditRecord{SchemaVersion: databranch.RecordSchemaVersion, EventID: stored, PayloadDigest: "sha256:" + strings.Repeat("a", 64), Entry: databranch.AuditEntry{EventID: stored}})
			}

			ht.Fatalf("unexpected lookup: %s", path)

			return nil, nil
		}}
		_, opErr := reader.OperationAt(t.Context(), read, sha, id)

		_, eventErr := reader.EventAt(t.Context(), read, sha, id)
		if same != (opErr == nil) || same != (eventErr == nil) {
			ht.Fatalf("read %s as %s: operation=%v, event=%v", stored, id, opErr, eventErr)
		}
	})
}

func TestMonitorPlanAdmitsOnlyBoundedAndExclusiveActualOrHeldWork(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		run := operation.Run{Repository: "owner/controller", Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}
		repairs := hegel.Draw(ht, hegel.Integers(0, 6))
		effects := hegel.Draw(ht, hegel.Integers(0, 11))
		held := hegel.Draw(ht, hegel.Booleans())

		plan := databranch.MonitorPlan{SchemaVersion: databranch.RecordSchemaVersion, Owner: operation.ClaimOwner{Run: run, Ref: "refs/heads/main"}, Repairs: databranch.Matrix{Include: []databranch.WorkItem{}}, Effects: databranch.Matrix{Include: []databranch.WorkItem{}}}
		for i := range repairs {
			plan.Repairs.Include = append(plan.Repairs.Include, databranch.WorkItem{ID: fmt.Sprintf("repair-%d", i), Repository: "owner/repo", Route: "repair"})
		}

		effectRoute := hegel.Draw(ht, hegel.SampledFrom([]string{"rerun", "enable-workflow", "notify"}))
		for i := range effects {
			plan.Effects.Include = append(plan.Effects.Include, databranch.WorkItem{
				ID: fmt.Sprintf("effect-%d", i), Repository: "owner/repo", Route: effectRoute,
			})
		}

		if held {
			plan.Held = &databranch.Matrix{Include: append(slices.Clone(plan.Repairs.Include), plan.Effects.Include...)}
			plan.Repairs.Include, plan.Effects.Include = []databranch.WorkItem{}, []databranch.WorkItem{}
		}

		mutation := hegel.Draw(ht, hegel.SampledFrom([]string{
			"none", "nil effects", "nil held", "held with active work",
			"repair in effects", "effect in repairs", "invalid held route", "duplicate ID",
		}))
		repair := databranch.WorkItem{ID: "extra", Repository: "owner/repo", Route: "repair"}
		effect := databranch.WorkItem{ID: "extra", Repository: "owner/repo", Route: effectRoute}

		switch mutation {
		case "nil effects":
			plan.Effects.Include = nil
		case "nil held":
			plan.Held = &databranch.Matrix{Include: nil}
		case "held with active work":
			plan.Held = &databranch.Matrix{Include: []databranch.WorkItem{}}
			plan.Repairs.Include = []databranch.WorkItem{repair}
		case "repair in effects":
			plan.Held = nil
			plan.Effects.Include = append(plan.Effects.Include, repair)
		case "effect in repairs":
			plan.Held = nil
			plan.Repairs.Include = append(plan.Repairs.Include, effect)
		case "invalid held route":
			route := hegel.Draw(ht, hegel.SampledFrom([]string{"cancel", "approve", "unknown", "", " repair"}))
			plan.Repairs.Include, plan.Effects.Include = []databranch.WorkItem{}, []databranch.WorkItem{}
			plan.Held = &databranch.Matrix{Include: []databranch.WorkItem{
				{ID: "extra", Repository: "owner/repo", Route: route},
			}}
		case "duplicate ID":
			plan.Held = nil
			plan.Repairs.Include = append(plan.Repairs.Include, repair)
			plan.Effects.Include = append(plan.Effects.Include, effect)
		}

		data, err := json.Marshal(plan)
		if err != nil {
			ht.Fatal(err)
		}

		_, err = databranch.DecodeMonitorPlan(data, run)

		valid := mutation == "none" && repairs <= 5 && effects <= 10
		if valid != (err == nil) {
			ht.Fatalf("plan (held %t, %d repairs, %d effects, mutation %q), error %v", held, repairs, effects, mutation, err)
		}
	}, hegel.WithTestCases(1000))
}
