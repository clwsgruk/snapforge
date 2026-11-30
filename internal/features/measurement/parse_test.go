package measurement

import (
	"strconv"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestGitCountAndBaselineParsingProperties(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		value := hegel.Draw(ht, hegel.Integers[int64](0, 1<<60))

		parsed, err := parseCount([]byte(strconv.FormatInt(value, 10) + "\n"))
		if err != nil || parsed != value {
			ht.Fatalf("parseCount() = %d, %v, want %d", parsed, err, value)
		}

		mutation := hegel.Draw(ht, hegel.SampledFrom([]string{"", "-1", " 1", "1 ", "1\n2", "1\r\n", "not-a-number", "9223372036854775808"}))
		if _, err := parseCount([]byte(mutation)); err == nil {
			ht.Fatalf("parseCount(%q) unexpectedly succeeded", mutation)
		}

		sha := strings.Repeat(hegel.Draw(ht, hegel.SampledFrom([]string{"a", "b", "c", "0", "1", "9"})), 40)

		baseline, err := parseOptionalSHA([]byte(sha + "\n"))
		if err != nil || baseline != sha {
			ht.Fatalf("parseOptionalSHA() = %q, %v", baseline, err)
		}

		if empty, err := parseOptionalSHA(nil); err != nil || empty != "" {
			ht.Fatalf("empty baseline = %q, %v", empty, err)
		}

		if _, err := parseOptionalSHA([]byte(" " + sha + "\n")); err == nil {
			ht.Fatal("baseline with injected whitespace was accepted")
		}
	})
}

func TestTreeParsingProperties(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		count := hegel.Draw(ht, hegel.Integers(0, 20))

		var (
			input     strings.Builder
			wantBytes int64
		)

		for index := range count {
			size := hegel.Draw(ht, hegel.Integers[int64](0, 1<<30))
			wantBytes += size

			input.WriteString("100644 blob ")
			input.WriteString(strings.Repeat("a", 40))
			input.WriteString(" ")
			input.WriteString(strconv.FormatInt(size, 10))
			input.WriteString("\tstats/2026/11/measure-")
			input.WriteString(strconv.Itoa(index))
			input.WriteString(".json\x00")
		}

		bytes, files, err := parseTree([]byte(input.String()))
		if err != nil || bytes != wantBytes || files != int64(count) {
			ht.Fatalf("parseTree() = %d bytes, %d files, %v; want %d, %d", bytes, files, err, wantBytes, count)
		}

		if count > 0 {
			mutation := hegel.Draw(ht, hegel.SampledFrom([]string{
				"not-a-tree-record\x00",
				"100644 blob " + strings.Repeat("a", 40) + " -1\tfile\x00",
				"100644 blob " + strings.Repeat("a", 40) + " 1\x00",
				"\x00\x00",
			}))
			if _, _, err := parseTree([]byte(mutation)); err == nil {
				ht.Fatalf("parseTree accepted malformed input %q", mutation)
			}
		}
	})
}

func TestMeasurementThresholdBoundaries(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		measure := operation.Measure{
			DashboardBytes:        operation.SnapshotThresholdBytes + hegel.Draw(ht, hegel.Integers[int64](-1, 1)),
			ReachableHistoryBytes: operation.HistoryThresholdBytes + hegel.Draw(ht, hegel.Integers[int64](-1, 1)),
		}

		if got, want := measure.SnapshotOverThreshold(), measure.DashboardBytes > operation.SnapshotThresholdBytes; got != want {
			ht.Fatalf("SnapshotOverThreshold() = %t at %d, want %t", got, measure.DashboardBytes, want)
		}

		if got, want := measure.HistoryOverThreshold(), measure.ReachableHistoryBytes > operation.HistoryThresholdBytes; got != want {
			ht.Fatalf("HistoryOverThreshold() = %t at %d, want %t", got, measure.ReachableHistoryBytes, want)
		}
	})
}
