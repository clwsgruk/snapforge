package remediation

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	errCommitTokenTooWide   = errors.New("commit body contains a token that cannot fit within 99 columns")
	errCommitIndentTooWide  = errors.New("commit body indentation exceeds 99 columns")
	errInvalidPlannedCommit = errors.New("each planned commit requires a Conventional Commit subject, description, and paths")
	errInvalidCommitPath    = errors.New("commit path must identify an unassigned changed file")
	errIncompleteCommitPlan = errors.New("commit plan must assign every changed file exactly once")
	errCommitTreeMismatch   = errors.New("planned commits do not reproduce the validated tree")
)

const commitMessageWidth = 99

var subjectPattern = regexp.MustCompile(`^(feat|fix|refactor|perf|test|docs|build|ci|chore|revert|style)(\([a-zA-Z0-9._/-]+\))?!?: [^\s].*$`)

func conventionalSubject(subject string) bool {
	return !strings.ContainsAny(subject, "\r\n\t") && utf8.RuneCountInString(subject) <= commitMessageWidth && subjectPattern.MatchString(subject)
}

// wrapCommitBody preserves existing line breaks and indentation while wrapping
// prose at word boundaries. Tokens such as URLs are never silently split.
func wrapCommitBody(body string) (string, error) {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")

	var wrapped []string

	for _, line := range lines {
		line = strings.ReplaceAll(line, "\t", "        ")
		if utf8.RuneCountInString(line) <= commitMessageWidth {
			wrapped = append(wrapped, line)

			continue
		}

		indent := line[:len(line)-len(strings.TrimLeft(line, " "))]

		current := indent
		for word := range strings.FieldsSeq(line) {
			if utf8.RuneCountInString(indent+word) > commitMessageWidth {
				return "", errCommitTokenTooWide
			}

			switch {
			case current == indent:
				current += word
			case utf8.RuneCountInString(current+" "+word) <= commitMessageWidth:
				current += " " + word
			default:
				wrapped = append(wrapped, current)
				current = indent + word
			}
		}

		if utf8.RuneCountInString(current) > commitMessageWidth {
			return "", errCommitIndentTooWide
		}

		wrapped = append(wrapped, current)
	}

	return strings.Join(wrapped, "\n"), nil
}

func (s GitHubStager) commitChanges(ctx context.Context, workspace string, input StageInput, tree string) error {
	commit := func(subject, body string) error {
		args := []string{"-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false", "commit", "-m", subject}
		if body != "" {
			args = append(args, "-m", body)
		}

		_, err := s.run(ctx, workspace, "git", args...)

		return err
	}
	// Retain compatibility with results from agents using the original contract.
	if len(input.Commits) == 0 {
		return commit(input.Summary, "")
	}

	changed, err := s.run(ctx, workspace, "git", "diff", "--cached", "--name-only", "--no-renames", "-z")
	if err != nil {
		return err
	}

	unassigned := make(map[string]bool)
	for filename := range strings.SplitSeq(strings.TrimSuffix(changed, "\x00"), "\x00") {
		unassigned[filename] = true
	}

	for _, c := range input.Commits {
		if !conventionalSubject(c.Subject) || strings.TrimSpace(c.Body) == "" || len(c.Paths) == 0 {
			return errInvalidPlannedCommit
		}

		for _, filename := range c.Paths {
			if filename == "." || path.IsAbs(filename) || path.Clean(filename) != filename || strings.HasPrefix(filename, "../") || strings.ContainsRune(filename, '\x00') || !unassigned[filename] {
				return fmt.Errorf("%w: %q", errInvalidCommitPath, filename)
			}

			delete(unassigned, filename)
		}
	}

	if len(unassigned) != 0 {
		return errIncompleteCommitPlan
	}

	_, runErr := s.run(ctx, workspace, "git", "reset", "--mixed", input.BaseSHA)
	if runErr != nil {
		return runErr
	}

	for _, c := range input.Commits {
		args := append([]string{"--literal-pathspecs", "add", "--all", "--"}, c.Paths...)

		_, runErr2 := s.run(ctx, workspace, "git", args...)
		if runErr2 != nil {
			return runErr2
		}

		commitErr := commit(c.Subject, c.Body)
		if commitErr != nil {
			return commitErr
		}
	}

	final, err := s.run(ctx, workspace, "git", "rev-parse", "HEAD^{tree}")
	if err != nil {
		return err
	}

	if strings.TrimSpace(final) != tree {
		return errCommitTreeMismatch
	}

	return nil
}
