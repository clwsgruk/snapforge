package operation

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

func TestSessionPatchPreservesSingleFileHunks(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		name := hegel.Draw(ht, hegel.FromRegex(`[a-z]{1,12}/[a-z]{1,12}\.yaml`, true))
		lines := hegel.Draw(ht, hegel.Integers(1, 25))
		word := hegel.Draw(ht, hegel.Text().Alphabet("ab Ω").MaxSize(15))
		eol := hegel.Draw(ht, hegel.SampledFrom([]string{"", "\n"}))
		hunks := fmt.Sprintf("@@ -2,%d +2,1 @@ section\n%s+after  \n", lines, strings.Repeat("-"+word+"\n", lines)) + "\\ No newline at end of file" + eol
		header := "--- /workspace/" + name + "\n+++ /workspace/" + name + "\n"

		file, ok := SessionFilePatch(2, name, header+hunks)
		if !ok || file != (SessionPatch{Call: 2, File: name, Diff: hunks}) {
			ht.Fatal("valid tool diff lost its file, call, whitespace or hunk lines")
		}

		for _, raw := range []string{
			strings.Replace(header, "+++ /workspace/"+name, "+++ /workspace/other", 1) + hunks,
			header + hunks + "\n" + header + hunks,
			header + strings.Replace(hunks, fmt.Sprintf("-2,%d", lines), fmt.Sprintf("-2,%d", lines+1), 1),
			header + "@@ -1,0 +1,0 @@\n" + hunks,
			header + "@@ -1 +1 @@\n-password=very-private\n+new",
			header + "@@ -1 +1 @@\n-old\n+build_ghp_" + strings.Repeat("a", 33),
		} {
			if _, ok := SessionFilePatch(2, name, raw); ok {
				ht.Fatal("mismatched, malformed or private diff accepted")
			}
		}
	})
}

func TestSessionPatchByteLimitsAndOwnership(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		const prefix = "@@ -0,0 +1 @@\n+"

		n := hegel.Draw(ht, hegel.Integers(maxFilePatchBytes-3, maxFilePatchBytes+3))
		diff := prefix + strings.Repeat("界", (n-len(prefix))/3) + strings.Repeat("x", (n-len(prefix))%3)
		count := hegel.Draw(ht, hegel.Integers(1, 5))

		var (
			transcript strings.Builder
			patches    []SessionPatch
		)

		for i := range count {
			name := fmt.Sprintf("part-%d", i)
			fmt.Fprintf(&transcript, "Assistant: message\n\tTool: edit completed\nTool: shell completed\nTool: edit completed\n\t%s\n", name)
			patches = append(patches, SessionPatch{Call: 2*i + 2, File: name, Diff: diff})
		}

		record := AgentSession{Model: "model", Status: "completed", TranscriptFormat: IndentedTranscript, Transcript: strings.TrimSpace(transcript.String()), Patches: patches}
		check := func(want bool) {
			data, err := json.Marshal(record)
			if err != nil || PublicSessionSafe(data) != want {
				ht.Fatalf("unexpected admission: count=%d, bytes=%d, want %v", count, n, want)
			}
		}
		check(n <= maxFilePatchBytes && count*(n+len("part-0")) <= MaxSessionPatchBytes)

		record.Patches = []SessionPatch{patches[0]}
		record.Patches[0].Call--

		check(false)

		record.Patches[0].Call++
		record.Patches[0].File = "other"

		check(false)

		record.Patches = []SessionPatch{patches[0], patches[0]}

		check(false)

		if count > 1 {
			record.Patches = []SessionPatch{patches[1], patches[0]}

			check(false)
		}

		record.Patches = nil
		record.TranscriptFormat = ""

		check(true)
	})
}

func TestPublishedPatchRejectsEmbeddedCredentials(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		token := "ghp_" + hegel.Draw(ht, hegel.Text().Alphabet("ABCDEF0123456789").MinSize(16).MaxSize(64))
		hunks := "@@ -1 +1 @@\n-old\n+build_" + token
		record := AgentSession{Model: "model", Status: "completed", TranscriptFormat: IndentedTranscript, Transcript: "Tool: edit completed\n\tfile", Patches: []SessionPatch{{Call: 1, File: "file", Diff: hunks}}}

		data, err := json.Marshal(record)
		if err != nil || PublicSessionSafe(data) {
			ht.Fatal("public edit patch contains an embedded credential")
		}
	})
}

func TestRedactionNeverRenumbersSurvivingEdits(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		count := hegel.Draw(ht, hegel.Integers(2, 12))
		call := "Tool: patch completed\n"
		original := "Assistant: -----BEGIN PRIVATE KEY-----\n" + call + "Assistant: -----END PRIVATE KEY-----\n" + strings.Repeat(call, count)
		published := TranscriptText(original)

		patch := SessionPatch{Call: 2, File: "file", Diff: "@@ -1 +1 @@\n-old\n+new\n"}
		if !strings.Contains(published, "[redacted private key]") || len(RecordedPatches(original, published, []SessionPatch{patch})) != 0 {
			ht.Fatal("diff was attached after whole-transcript redaction removed its original call position")
		}

		original = strings.Repeat(call, count+2)

		published = strings.Repeat(call, count) + truncationMarker
		if got := RecordedPatches(original, published, []SessionPatch{patch}); len(got) != 1 || got[0] != patch {
			ht.Fatal("plain truncation lost an intact call")
		}
	})
}
