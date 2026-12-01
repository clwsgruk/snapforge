package workerprocess

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	outputKey       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)
	errGitHubOutput = errors.New("GitHub step outputs require an identifier and a single-line value")
)

// AppendGitHubOutputs appends single-line values in Actions environment-file
// format. Put multiline payloads in artifacts. An empty path disables output.
func AppendGitHubOutputs(path string, values map[string]string) error {
	if path == "" {
		return nil
	}

	keys := make([]string, 0, len(values))
	for key, value := range values {
		if !outputKey.MatchString(key) || strings.ContainsAny(value, "\r\n\x00") {
			return errGitHubOutput
		}

		keys = append(keys, key)
	}

	sort.Strings(keys)

	var output strings.Builder

	for _, key := range keys {
		output.WriteString(key + "=" + values[key] + "\n")
	}

	if err := appendGitHubFile(path, output.String()); err != nil {
		return fmt.Errorf("append GitHub outputs: %w", err)
	}

	return nil
}

// StartGitHubGroup opens an expandable Actions log group and returns a function
// that closes it. Use a trusted phase name. Outside Actions it does no logging.
func StartGitHubGroup(writer io.Writer, title string) (func(), error) {
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		return func() {}, nil
	}

	escaped := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(operation.Diagnostic(title))
	if _, err := fmt.Fprintln(writer, "::group::"+escaped); err != nil {
		return func() {}, fmt.Errorf("start GitHub log group: %w", err)
	}

	return func() {
		_, _ = fmt.Fprintln(writer, "::endgroup::") // Closing the log group is best effort.
	}, nil
}

// AppendGitHubSummary appends bounded, redacted Markdown to the Actions step
// summary. Use a trusted template and already redacted values. Outside Actions
// a missing GITHUB_STEP_SUMMARY disables summaries.
func AppendGitHubSummary(markdown string) error {
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" || markdown == "" {
		return nil
	}

	if err := appendGitHubFile(path, operation.Diagnostic(markdown)+"\n"); err != nil {
		return fmt.Errorf("append GitHub step summary: %w", err)
	}

	return nil
}

func appendGitHubFile(path, text string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}

	_, writeErr := io.WriteString(file, text)

	return errors.Join(writeErr, file.Close())
}
