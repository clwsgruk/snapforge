package scan

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"testing"
	"time"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestScanBoundsSerializedRepository(t *testing.T) {
	original := assessedRepository(t)

	const budget = 24 << 10
	for _, size := range []int{budget - 1, budget, budget + 1} {
		checkRepositorySize(t, original, 30, size, budget)
	}

	hegel.Test(t, func(ht *hegel.T) {
		count := hegel.Draw(ht, hegel.Integers(25, 35))

		distance := hegel.Draw(ht, hegel.Integers(2, 1000))
		if hegel.Draw(ht, hegel.Booleans()) {
			distance = -distance
		}

		checkRepositorySize(ht, original, count, budget+distance, budget)
	})
}

func TestScanOverflowCannotRepairInvalidIdentity(t *testing.T) {
	result, _ := repositoryOfSize(t, assessedRepository(t), 30, (24<<10)+1)
	invalid := result

	invalid.Repository = ""
	if _, _, err := prepareScanRepository(invalid); err == nil {
		t.Fatal("accepted a scan without a repository")
	}

	result.CollectedAt = time.Time{}
	if _, _, err := prepareScanRepository(result); err == nil {
		t.Fatal("accepted a scan without a collection time")
	}
}

func checkRepositorySize(t testing.TB, original RepositoryResult, count, size, budget int) {
	t.Helper()
	result, projected := repositoryOfSize(t, original, count, size)
	wantComplete := len(projected) <= budget

	ref, data, err := prepareScanRepository(result)
	if err != nil || len(data) > budget {
		t.Fatalf("serialized repository size = %d, error = %v", len(data), err)
	}

	if ref.Repository != result.Repository || !ref.CollectedAt.Equal(result.CollectedAt) ||
		ref.Digest != fmt.Sprintf("sha256:%x", sha256.Sum256(data)) || ref.Complete != wantComplete {
		t.Fatalf("reference for %d-byte repository = %+v", len(projected), ref)
	}

	member, err := operation.DecodeScanRepository(data, ref)
	if err != nil || member.Complete != wantComplete || member.Reason != ref.Reason {
		t.Fatalf("decode %d-byte repository: complete=%t reason=%q ref=%+v error=%v", len(projected), member.Complete, member.Reason, ref, err)
	}

	if wantComplete && !bytes.Equal(data, projected) {
		t.Fatalf("complete member did not preserve %d-byte projection", len(projected))
	}

	if !wantComplete && (member.Reason == "" || member.Observation != nil || len(member.Findings) != 0 ||
		len(member.Classifications) != 0 || len(member.ClassificationSources) != 0) {
		t.Fatalf("overflowing repository retained data or lacks a reason: %+v", member)
	}
}

func repositoryOfSize(t testing.TB, result RepositoryResult, count, size int) (RepositoryResult, []byte) {
	t.Helper()

	result.Observation = maps.Clone(result.Observation)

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

		member, err := projectRepository(result)
		if err != nil {
			t.Fatalf("project generated observation: %v", err)
		}

		data, err := json.Marshal(member)
		if err != nil {
			t.Fatalf("measure projection: %v", err)
		}

		return data
	}

	padding := size - len(project())
	if padding < 2*count {
		t.Fatalf("only %d bytes available for padding %d workflows", padding, count)
	}

	for index, workflow := range workflows {
		n := padding / (count - index)
		// JSON escapes each ampersand as six bytes. Include UTF-8 and
		// plain text so the limit is measured in encoded bytes, not runes.
		workflow["name"] = strconv.Itoa(index) + "λ" + strings.Repeat("&", (n-2)/6) + strings.Repeat("x", (n-2)%6)
		padding -= n
	}

	projected := project()
	if len(projected) != size {
		t.Fatalf("measured projection = %d bytes, want %d", len(projected), size)
	}

	return result, projected
}
