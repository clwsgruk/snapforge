package measurement

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

var errGitOutput = errors.New("unexpected git measurement output")

func parseCount(data []byte) (int64, error) {
	text := strings.TrimSuffix(string(data), "\n")
	if text == "" || strings.ContainsAny(text, " \t\r\n") {
		return 0, fmt.Errorf("%w: expected one non-negative integer", errGitOutput)
	}

	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil || value < 0 {
		return 0, fmt.Errorf("%w: expected one non-negative integer", errGitOutput)
	}

	return value, nil
}

func parseOptionalSHA(data []byte) (string, error) {
	text := strings.TrimSuffix(string(data), "\n")
	if text == "" {
		return "", nil
	}

	if !measureCommitSHA.MatchString(text) {
		return "", fmt.Errorf("%w: expected a full commit SHA or no baseline", errGitOutput)
	}

	return strings.ToLower(text), nil
}

func parseTree(data []byte) (int64, int64, error) {
	var total, files int64

	records := strings.Split(string(data), "\x00")
	for index, record := range records {
		if record == "" {
			if index != len(records)-1 {
				return 0, 0, fmt.Errorf("%w: empty ls-tree record", errGitOutput)
			}

			continue
		}

		header, _, found := strings.Cut(record, "\t")
		if !found {
			return 0, 0, fmt.Errorf("%w: ls-tree record has no path", errGitOutput)
		}

		fields := strings.Fields(header)
		if len(fields) != 4 {
			return 0, 0, fmt.Errorf("%w: malformed ls-tree header", errGitOutput)
		}

		if fields[1] != "blob" {
			continue
		}

		size, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil || size < 0 || total > math.MaxInt64-size {
			return 0, 0, fmt.Errorf("%w: invalid or overflowing blob size", errGitOutput)
		}

		total += size
		files++
	}

	return total, files, nil
}
