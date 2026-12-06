package operation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

func TestPrivateKeyAcrossPromptEntriesWithholdsPayload(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		source := hegel.Draw(ht, hegel.Text().MinSize(1).MaxSize(90))
		rows := []string{"-----BEGIN PRIVATE KEY-----", source, "-----END PRIVATE KEY-----"}

		task := AgentTask{Context: rows}
		if hegel.Draw(ht, hegel.Booleans()) {
			task = AgentTask{Feedback: &AgentFeedback{Diagnostics: rows}}
		}

		original, err := json.Marshal(task)
		if err != nil {
			ht.Fatal(err)
		}

		header := []byte("Instructions" + PromptTaskSeparator)

		published, err := task.PublicJSON()
		if err != nil || string(published) != OmittedPromptTask || PublicPromptSafe(append(bytes.Clone(header), original...)) || !PublicPromptSafe(append(header, published...)) {
			ht.Fatalf("split private material accepted: %v", err)
		}
	})
}

func TestAgentEvidenceBindsKindAndScope(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		round := hegel.Draw(ht, hegel.Integers(1, MaxRepairIterations))
		job := hegel.Draw(ht, hegel.Integers[int64](1, 1<<62))

		suffix := hegel.Draw(ht, hegel.SampledFrom([]string{"prompt.txt", "session.json", "retry-session.json"}))

		kind := PublicEvidenceSession
		if suffix == "prompt.txt" {
			kind = PublicEvidencePrompt
		}

		ref := PublicEvidenceRef{Kind: kind, Name: fmt.Sprintf("job-%d-%s", job, suffix), Size: 100, Digest: PayloadDigest([]byte("test"))}
		if ref.Validate() != nil || !ref.ForOperation(KindClassify) || ref.ForOperation(KindRepair) {
			ht.Fatal("job evidence lost its scope")
		}

		ref.Iteration = round
		if ref.Validate() == nil {
			ht.Fatal("job evidence accepted as round evidence")
		}

		ref.Name = fmt.Sprintf("round-%d-%s", round, strings.TrimPrefix(suffix, "retry-"))
		if ref.Validate() != nil || !ref.ForOperation(KindRepair) || ref.ForOperation(KindClassify) {
			ht.Fatal("repair evidence lost its scope")
		}

		otherKind := ref

		otherKind.Kind = PublicEvidenceLog
		if otherKind.Validate() == nil {
			ht.Fatal("reserved filename bypassed its content checks")
		}

		ref.Iteration = round%MaxRepairIterations + 1
		if ref.Validate() == nil {
			ht.Fatal("wrong round accepted")
		}
	})
}

func TestPublicPromptBounds(t *testing.T) {
	header := "Instructions" + PromptTaskSeparator

	for _, length := range []int{MaxDiagnosticRunes - 1, MaxDiagnosticRunes, MaxDiagnosticRunes + 1} {
		task := AgentTask{Guidance: strings.Repeat("界", length)}

		wire, err := json.Marshal(task)
		if err != nil {
			t.Fatal(err)
		}

		if got := PublicPromptSafe(append([]byte(header), wire...)); got != (length <= MaxDiagnosticRunes) {
			t.Fatalf("guidance length %d accepted=%t", length, got)
		}
	}

	body := PromptTaskSeparator + OmittedPromptTask
	for _, delta := range []int{-1, 0, 1} {
		data := []byte(strings.Repeat("x", MaxPublicPromptBytes-len(body)+delta) + body)
		if got := PublicPromptSafe(data); got != (delta <= 0) {
			t.Fatalf("file length %d accepted=%t", len(data), got)
		}
	}
}
