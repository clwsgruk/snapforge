package databranch

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

func TestGitCount(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		value := hegel.Draw(ht, hegel.Integers[int64](0, math.MaxInt64))
		if parsed, err := parseCount([]byte(strconv.FormatInt(value, 10) + "\n")); err != nil || parsed != value {
			ht.Fatalf("parseCount() = %d, %v, want %d", parsed, err, value)
		}
	})

	for _, invalid := range []string{"", "-1", " 1", "1 ", "1\n2", "1\r\n", "not-a-number", "9223372036854775808"} {
		if _, err := parseCount([]byte(invalid)); !errors.Is(err, errGitOutput) {
			t.Fatalf("parseCount(%q) error = %v", invalid, err)
		}
	}
}

func TestOptionalGitBaseline(t *testing.T) {
	t.Parallel()

	if empty, err := parseOptionalSHA(nil); err != nil || empty != "" {
		t.Fatalf("empty baseline = %q, %v", empty, err)
	}

	hegel.Test(t, func(ht *hegel.T) {
		sha := hegel.Draw(ht, hegel.FromRegex(`[0-9a-fA-F]{40}`, true))
		if baseline, err := parseOptionalSHA([]byte(sha + "\n")); err != nil || baseline != strings.ToLower(sha) {
			ht.Fatalf("parseOptionalSHA(%q) = %q, %v", sha, baseline, err)
		}

		for _, invalid := range []string{" " + sha, sha[:39], sha + "a"} {
			if _, err := parseOptionalSHA([]byte(invalid + "\n")); !errors.Is(err, errGitOutput) {
				ht.Fatalf("parseOptionalSHA(%q) error = %v", invalid, err)
			}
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
	})

	for _, invalid := range []string{
		"not-a-tree-record\x00",
		"100644 blob " + strings.Repeat("a", 40) + " -1\tfile\x00",
		"100644 blob " + strings.Repeat("a", 40) + " 1\x00",
		"\x00\x00",
	} {
		if _, _, err := parseTree([]byte(invalid)); !errors.Is(err, errGitOutput) {
			t.Fatalf("parseTree(%q) error = %v", invalid, err)
		}
	}
}
