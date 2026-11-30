package collection

import (
	"fmt"
	"testing"

	"hegel.dev/go/hegel"
)

func TestLoadBatchArtifactsMatchesDecodingOracle(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		manifest := twoBatchManifest(t)
		directory := t.TempDir()

		type expectedArtifact struct {
			batchID    string
			attempt    int
			withDetail bool
		}

		expected := map[expectedArtifact]int{}

		var malformedInput []byte

		for index := range hegel.Draw(ht, hegel.Integers(1, 4)) {
			batch := manifest.Batches[hegel.Draw(ht, hegel.Integers(0, len(manifest.Batches)-1))]
			attempt := hegel.Draw(ht, hegel.Integers(1, 4))
			detailMode := hegel.Draw(ht, hegel.Integers(0, 2))
			artifact := archivedArtifact(t, manifest, batch.ID, attempt)

			envelopeData, err := EncodeEnvelope(artifact.Envelope)
			if err != nil {
				ht.Fatalf("encode artifact envelope: %v", err)
			}

			prefix := fmt.Sprintf("%s/artifact-%d", directory, index)
			writeTestFile(t, prefix+"/envelope.json", envelopeData)
			malformedInput = append(malformedInput[:0], envelopeData...)

			if detailMode != 1 {
				detailData, err := artifact.Detail.Encode()
				if err != nil {
					ht.Fatalf("encode artifact detail: %v", err)
				}

				if detailMode == 2 {
					detailData = append(detailData, ' ')
				}

				writeTestFile(t, prefix+"/batch-detail.json", detailData)
			}

			expected[expectedArtifact{batchID: batch.ID, attempt: attempt, withDetail: detailMode == 0}]++
		}

		malformedInput = append(malformedInput, []byte(" {}")...)
		writeTestFile(t, directory+"/malformed/envelope.json", malformedInput)

		artifacts, err := LoadBatchArtifacts(directory)
		if err != nil {
			ht.Fatalf("load generated artifacts: %v", err)
		}

		if len(artifacts) != 0 {
			for _, artifact := range artifacts {
				key := expectedArtifact{
					batchID:    artifact.Envelope.ScanBatch.BatchID,
					attempt:    artifact.Envelope.ScanBatch.RunAttempt,
					withDetail: artifact.Detail != nil,
				}
				expected[key]--
			}
		}

		for key, count := range expected {
			if count != 0 {
				ht.Fatalf("artifact decoding mismatch for %+v: count delta %d", key, count)
			}
		}
	})
}
