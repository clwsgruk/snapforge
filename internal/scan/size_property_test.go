package scan

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestScanBoundsSerializedRepository(t *testing.T) {
	original := assessedRepository(t)
	hegel.Test(t, func(ht *hegel.T) {
		count := hegel.Draw(ht, hegel.Integers(25, 35))
		distance := hegel.Draw(ht, hegel.Integers(2, 1000))
		for _, offset := range []int{-distance, -1, 0, 1, distance} {
			const budget = 24 << 10
			result, projected := repositoryOfSize(ht, original, count, budget+offset)
			wantComplete := len(projected) <= budget
			ref, data, err := prepareScanRepository(result)
			if err != nil || len(data) > budget {
				ht.Fatalf("serialized repository size = %d, error = %v", len(data), err)
			}

			if ref.Repository != result.Repository || !ref.CollectedAt.Equal(result.CollectedAt) ||
				ref.Digest != fmt.Sprintf("sha256:%x", sha256.Sum256(data)) || ref.Complete != wantComplete {
				ht.Fatalf("reference for %d-byte repository = %+v", len(projected), ref)
			}
			member, err := operation.DecodeScanRepository(data, ref)
			if err != nil || member.Complete != wantComplete || member.Reason != ref.Reason {
				ht.Fatalf("decode %d-byte repository: complete=%t reason=%q ref=%+v error=%v", len(projected), member.Complete, member.Reason, ref, err)
			}
			if wantComplete && !bytes.Equal(data, projected) {
				ht.Fatalf("complete member did not preserve %d-byte projection", len(projected))
			}
			if !wantComplete && (member.Reason == "" || member.Observation != nil || len(member.Findings) != 0 ||
				len(member.Classifications) != 0 || len(member.ClassificationSources) != 0) {
				ht.Fatalf("overflowing repository retained data or lacks a reason: %+v", member)
			}
		}
	})
}

func repositoryOfSize(ht *hegel.T, result RepositoryResult, count, size int) (RepositoryResult, []byte) {
	workflows := make([]map[string]any, count)
	for index := range workflows {
		workflows[index] = map[string]any{
			"repo": result.Repository, "id": index + 1000, "name": strconv.Itoa(index),
			"path": ".github/workflows/release.yml", "state": "active",
			"html_url": "https://github.com/snapcrafters/example/actions/workflows/release.yml",
		}
	}

	project := func() []byte {
		result.Observation["workflows"] = workflows
		redacted, err := redactObservation(result.Observation)
		if err != nil {
			ht.Fatalf("fingerprint generated observation: %v", err)
		}
		result.Observation = redacted
		member, err := projectRepository(result)
		if err != nil {
			ht.Fatalf("project generated observation: %v", err)
		}
		data, err := json.Marshal(member)
		if err != nil {
			ht.Fatalf("measure projection: %v", err)
		}
		return data
	}

	padding := size - len(project())
	for index, workflow := range workflows {
		n := padding / (count - index)
		workflow["name"] = strconv.Itoa(index) + strings.Repeat("x", n)
		padding -= n
	}

	projected := project()
	if len(projected) != size {
		ht.Fatalf("measured projection = %d bytes, want %d", len(projected), size)
	}
	return result, projected
}
