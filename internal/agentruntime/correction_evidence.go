package agentruntime

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

type correctionObservation struct {
	Path    string `json:"path"`
	Excerpt string `json:"excerpt"`
}

func correctionObservations(ctx context.Context, transcript io.Reader, key string) ([]correctionObservation, error) {
	reads := []correctionObservation{}
	scanner := bufio.NewScanner(io.LimitReader(transcript, 64<<20))
	scanner.Buffer(nil, 8<<20)
	scanner.Split(correctionEventLine)

	for len(reads) < 8 && ctx.Err() == nil && scanner.Scan() {
		if entry, ok := correctionRead(asJSONObject(scanner.Bytes()), key); ok {
			reads = append(reads, entry)
		}
	}

	// An oversized or incomplete final record ends the bounded sample.
	if err := scanner.Err(); err != nil && !errors.Is(err, bufio.ErrTooLong) {
		return nil, err
	}

	return reads, ctx.Err()
}

func correctionEventLine(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return i + 1, data[:i], nil
	}

	if atEOF {
		return 0, nil, bufio.ErrFinalToken
	}

	return 0, nil, nil
}

func correctionRead(event jsonObject, key string) (correctionObservation, bool) {
	if event.string("type") != "tool_use" {
		return correctionObservation{}, false
	}

	part := asJSONObject(event["part"])
	if part.string("tool") != "read" {
		return correctionObservation{}, false
	}

	state := asJSONObject(part["state"])
	if state.string("status") != "completed" {
		return correctionObservation{}, false
	}

	input := asJSONObject(state["input"])

	pathKey := "path"
	if _, ok := input[pathKey]; !ok {
		pathKey = "filePath"
	}

	path := input.string(pathKey)
	if path == "" || utf8.RuneCountInString(path) > 512 || !correctionWorkspacePath(path) {
		return correctionObservation{}, false
	}

	output := state.string("output")
	if output == "" || strings.Contains(path, key) || strings.Contains(output, key) {
		return correctionObservation{}, false
	}

	chars := 0
	for i := range output {
		if chars == 2048 {
			output = output[:i]

			break
		}

		chars++
	}

	return correctionObservation{Path: path, Excerpt: output}, true
}

func correctionWorkspacePath(path string) bool {
	parts := strings.Split(path, "/")
	if slices.Contains(parts, "..") || slices.Contains(parts, ".git") {
		return false
	}

	if strings.HasPrefix(path, "/") {
		return path == "/workspace" || strings.HasPrefix(path, "/workspace/")
	}

	return true
}
