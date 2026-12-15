package repair

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
)

var errStageInterrupted = errors.New("staging interrupted")

var errRemoteUnavailable = errors.New("remote unavailable")

type stagingFixture struct {
	upstream string
	fork     string
	base     string
	patch    string
	stager   GitHubStager
}

func stagingTestFixture(t *testing.T) stagingFixture {
	t.Helper()
	root := t.TempDir()
	f := stagingFixture{upstream: filepath.Join(root, "upstream"), fork: filepath.Join(root, "fork.git"), patch: filepath.Join(root, "change.patch")}
	gitTest(t, "", "init", f.upstream)
	gitTest(t, f.upstream, "config", "user.name", "Test")
	gitTest(t, f.upstream, "config", "user.email", "test@example.invalid")
	writeTestFile(t, filepath.Join(f.upstream, "app.txt"), "before\n")
	gitTest(t, f.upstream, "add", "app.txt")
	gitTest(t, f.upstream, "-c", "commit.gpgsign=false", "commit", "-m", "base")
	f.base = strings.TrimSpace(gitTest(t, f.upstream, "rev-parse", "HEAD"))
	writeTestFile(t, filepath.Join(f.upstream, "app.txt"), "after\n")
	writeTestFile(t, f.patch, gitTest(t, f.upstream, "diff", "--binary", "HEAD"))
	gitTest(t, "", "init", "--bare", f.fork)
	f.stager = GitHubStager{Owner: "operator", WorkspaceRoot: filepath.Join(root, "staging")}
	f.stager.command = func(ctx context.Context, directory, name string, args ...string) (string, error) {
		if name == "gh" {
			switch strings.Join(args, " ") {
			case "repo view snapcrafters/example --json defaultBranchRef --jq .defaultBranchRef.name":
				return "main", nil
			case "api repos/snapcrafters/example/git/ref/heads/main --jq .object.sha":
				return gitTest(t, f.upstream, "rev-parse", "HEAD"), nil
			case "api repos/operator/example --jq .parent.full_name":
				return "snapcrafters/example", nil
			default:
				return "example", nil
			}
		}

		args = append([]string(nil), args...)
		if len(args) > 2 && args[0] == "clone" {
			args[2] = f.upstream
		}

		if len(args) == 4 && args[0] == "remote" && args[1] == "add" {
			args[3] = f.fork
		}

		return outputWithEnvironment(ctx, isolatedGitEnvironment(), directory, name, args...)
	}

	return f
}

func (f stagingFixture) input(t *testing.T) StageInput {
	t.Helper()
	gitTest(t, f.upstream, "add", "--all")
	tree := strings.TrimSpace(gitTest(t, f.upstream, "write-tree"))
	gitTest(t, f.upstream, "reset", "--mixed", "HEAD")

	return StageInput{
		Repository: "snapcrafters/example", FindingID: "finding-1", PatchPath: f.patch, BaseSHA: f.base, ExpectedTreeSHA: tree,
		Commits: []operation.RepairCommit{{Subject: "fix: repair", Body: "Explain the repair.", Paths: []string{"app.txt"}}},
	}
}

// isolatedGitEnvironment keeps test git processes away from the enclosing
// repository and from system and user configuration.
func isolatedGitEnvironment() []string {
	var environment []string

	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "GIT_") {
			environment = append(environment, value)
		}
	}

	return append(environment, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
}

func gitTest(t *testing.T, directory string, args ...string) string {
	t.Helper()

	result, err := outputWithEnvironment(t.Context(), isolatedGitEnvironment(), directory, "git", args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}

	return result
}

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()

	writeFileErr := os.WriteFile(path, []byte(body), 0o600)
	if writeFileErr != nil {
		t.Fatalf("write fixture %s: %v", path, writeFileErr)
	}
}

func TestStageRestartsInterruptedPreparationAndPublication(t *testing.T) {
	for _, point := range []string{"clone", "fetch", "checkout", "apply", "commit"} {
		t.Run(point, func(t *testing.T) {
			f := stagingTestFixture(t)
			run := f.stager.command
			interrupted := false
			f.stager.command = func(ctx context.Context, dir, name string, args ...string) (string, error) {
				result, err := run(ctx, dir, name, args...)
				if err == nil && !interrupted && name == "git" && strings.Contains(" "+strings.Join(args, " ")+" ", " "+point+" ") {
					interrupted = true

					return "", fmt.Errorf("%w: after %s", errStageInterrupted, point)
				}

				return result, err
			}

			_, stageErr := f.stager.Stage(t.Context(), f.input(t))
			if stageErr == nil {
				t.Fatal("interrupted staging unexpectedly succeeded")
			}

			if !interrupted {
				t.Fatalf("did not exercise interruption after %s", point)
			}

			result, err := f.stager.Stage(t.Context(), f.input(t))
			if err != nil {
				t.Fatalf("retry staging after %s: %v", point, err)
			}

			verifyStaged(t, f, result, "after\n")

			entries, err := os.ReadDir(f.stager.WorkspaceRoot)
			if err != nil || len(entries) != 0 {
				t.Fatalf("temporary staging entries=%v error=%v", entries, err)
			}
		})
	}
}

func verifyStaged(t *testing.T, f stagingFixture, result StageResult, want string) {
	t.Helper()

	const wantIdentity = "clwsgruk <clwsgruk@agentmail.to>"
	for _, format := range []string{"%an <%ae>", "%cn <%ce>"} {
		if got := strings.TrimSpace(gitTest(t, f.fork, "show", "-s", "--format="+format, result.CommitSHA)); got != wantIdentity {
			t.Fatalf("staged identity (%s)=%q want=%q", format, got, wantIdentity)
		}
	}

	if got := gitTest(t, f.fork, "show", result.CommitSHA+":app.txt"); got != want {
		t.Fatalf("staged content=%q want=%q", got, want)
	}

	if parent := strings.TrimSpace(gitTest(t, f.fork, "show", "-s", "--format=%P", result.CommitSHA)); parent != f.base {
		t.Fatalf("staged parent=%q want=%q", parent, f.base)
	}
}

func TestStageBindsChangedPatchAndBaseToDifferentBranches(t *testing.T) {
	f := stagingTestFixture(t)

	first, err := f.stager.Stage(t.Context(), f.input(t))
	if err != nil {
		t.Fatalf("stage first patch: %v", err)
	}

	retry, err := f.stager.Stage(t.Context(), f.input(t))
	if err != nil || retry != first {
		t.Fatalf("idempotent retry=%+v first=%+v error=%v", retry, first, err)
	}

	writeTestFile(t, filepath.Join(f.upstream, "app.txt"), "revised\n")
	writeTestFile(t, f.patch, gitTest(t, f.upstream, "diff", "--binary", "HEAD"))

	revised, err := f.stager.Stage(t.Context(), f.input(t))
	if err != nil || revised.Branch == first.Branch {
		t.Fatalf("revised staging=%+v first=%+v error=%v", revised, first, err)
	}

	verifyStaged(t, f, revised, "revised\n")
	writeTestFile(t, filepath.Join(f.upstream, "new.txt"), "new base\n")
	gitTest(t, f.upstream, "add", "new.txt")
	gitTest(t, f.upstream, "-c", "commit.gpgsign=false", "commit", "-m", "new base")
	f.base = strings.TrimSpace(gitTest(t, f.upstream, "rev-parse", "HEAD"))

	newBase, err := f.stager.Stage(t.Context(), f.input(t))
	if err != nil || newBase.Branch == revised.Branch {
		t.Fatalf("changed base staging=%+v error=%v", newBase, err)
	}

	verifyStaged(t, f, newBase, "revised\n")
}

func TestStageLeaseRejectsConcurrentBranchCreation(t *testing.T) {
	f := stagingTestFixture(t)
	gitTest(t, f.fork, "fetch", f.upstream, f.base)
	run := f.stager.command
	f.stager.command = func(ctx context.Context, dir, name string, args ...string) (string, error) {
		result, err := run(ctx, dir, name, args...)
		if err == nil && name == "git" && len(args) > 0 && args[0] == "ls-remote" {
			gitTest(t, f.fork, "update-ref", args[len(args)-1], f.base)
		}

		return result, err
	}

	_, stageErr := f.stager.Stage(t.Context(), f.input(t))
	if stageErr == nil {
		t.Fatal("staging overwrote concurrently created branch")
	}

	f.stager.command = run

	_, stageErr2 := f.stager.Stage(t.Context(), f.input(t))
	if stageErr2 == nil || !strings.Contains(stageErr2.Error(), "does not match") {
		t.Fatalf("retry accepted wrong remote identity: %v", stageErr2)
	}
}

func TestStageRemoteReadFailureNeverPushes(t *testing.T) {
	f := stagingTestFixture(t)
	run := f.stager.command
	pushes := 0
	f.stager.command = func(ctx context.Context, dir, name string, args ...string) (string, error) {
		if name == "git" && len(args) > 0 {
			if args[0] == "ls-remote" {
				return "", errRemoteUnavailable
			}

			if args[0] == "push" {
				pushes++
			}
		}

		return run(ctx, dir, name, args...)
	}

	_, stageErr := f.stager.Stage(t.Context(), f.input(t))
	if stageErr == nil || pushes != 0 {
		t.Fatalf("remote failure error=%v pushes=%d", stageErr, pushes)
	}
}

func TestStageSeparatesRepairAndWorkflowFix(t *testing.T) {
	f := stagingTestFixture(t)
	writeTestFile(t, filepath.Join(f.upstream, "workflow.yml"), "fixed trigger\n")
	gitTest(t, f.upstream, "add", "--intent-to-add", "workflow.yml")
	writeTestFile(t, f.patch, gitTest(t, f.upstream, "diff", "--binary", "HEAD"))
	input := f.input(t)
	input.Commits = []operation.RepairCommit{
		{Subject: "fix(app): guard disabled logging", Body: "Skip the missing channel when logging is disabled.", Paths: []string{"app.txt"}},
		{Subject: "ci: correct workflow trigger", Body: "Remove the invalid trigger filter caught by actionlint.", Paths: []string{"workflow.yml"}},
	}

	staged, err := f.stager.Stage(t.Context(), input)
	if err != nil {
		t.Fatalf("stage repair and workflow commits: %v", err)
	}

	first := strings.TrimSpace(gitTest(t, f.fork, "rev-parse", staged.CommitSHA+"^"))
	for i, sha := range []string{first, staged.CommitSHA} {
		if got := strings.TrimSpace(gitTest(t, f.fork, "show", "-s", "--format=%B", sha)); got != input.Commits[i].Subject+"\n\n"+input.Commits[i].Body {
			t.Fatalf("commit %d message=%q", i, got)
		}

		if got := strings.TrimSpace(gitTest(t, f.fork, "diff-tree", "--no-commit-id", "--name-only", "-r", sha)); got != input.Commits[i].Paths[0] {
			t.Fatalf("commit %d files=%q", i, got)
		}
	}

	if parent := strings.TrimSpace(gitTest(t, f.fork, "rev-parse", first+"^")); parent != f.base {
		t.Fatalf("first parent=%q want=%q", parent, f.base)
	}

	if got := gitTest(t, f.fork, "show", staged.CommitSHA+":app.txt"); got != "after\n" {
		t.Fatalf("final repair=%q", got)
	}

	retry, err := f.stager.Stage(t.Context(), input)
	if err != nil || retry != staged {
		t.Fatalf("retry=%+v want=%+v error=%v", retry, staged, err)
	}

	input.Commits[1].Body = "Clarify the actionlint repair."

	revised, err := f.stager.Stage(t.Context(), input)
	if err != nil || revised.Branch == staged.Branch {
		t.Fatalf("revised plan=%+v error=%v", revised, err)
	}
}

func stagingPlanTestFixture(t *testing.T) stagingFixture {
	t.Helper()
	f := stagingTestFixture(t)
	writeTestFile(t, filepath.Join(f.upstream, "workflow.yml"), "fixed trigger\n")
	gitTest(t, f.upstream, "add", "--intent-to-add", "workflow.yml")
	writeTestFile(t, f.patch, gitTest(t, f.upstream, "diff", "--binary", "HEAD"))

	return f
}

func TestStageAcceptsCompleteCommitPlan(t *testing.T) {
	f := stagingPlanTestFixture(t)
	input := f.input(t)
	input.Commits = []operation.RepairCommit{{Subject: "fix: repair", Body: "Explain repair.", Paths: []string{"app.txt", "workflow.yml"}}}

	staged, err := f.stager.Stage(t.Context(), input)
	if err != nil {
		t.Fatalf("Stage(valid plan) failed: %v", err)
	}

	head := strings.TrimSpace(gitTest(t, f.fork, "rev-parse", "refs/heads/"+staged.Branch))
	if head != staged.CommitSHA {
		t.Errorf("published commit = %q, want staged SHA %q", head, staged.CommitSHA)
	}
}

func TestStageRejectsInvalidCommitPlansBeforePushing(t *testing.T) {
	tests := []struct {
		name      string
		subject   string
		body      string
		paths     []string
		wantError error
	}{
		{
			name:      "empty plan",
			wantError: errIncompleteStagingInput,
		},
		{
			name:      "unassigned file",
			subject:   "fix: repair",
			body:      "Explain repair.",
			paths:     []string{"app.txt"},
			wantError: errIncompleteCommitPlan,
		},
		{
			name:      "missing file",
			subject:   "fix: repair",
			body:      "Explain repair.",
			paths:     []string{"other.txt", "workflow.yml"},
			wantError: errInvalidCommitPath,
		},
		{
			name:      "duplicate file",
			subject:   "fix: repair",
			body:      "Explain repair.",
			paths:     []string{"app.txt", "app.txt", "workflow.yml"},
			wantError: errInvalidCommitPath,
		},
		{
			name:      "invalid subject",
			subject:   "workflow failed",
			body:      "Explain repair.",
			paths:     []string{"app.txt", "workflow.yml"},
			wantError: errInvalidPlannedCommit,
		},
		{
			name:      "long subject",
			subject:   "fix: " + strings.Repeat("a", 95),
			body:      "Explain repair.",
			paths:     []string{"app.txt", "workflow.yml"},
			wantError: errInvalidPlannedCommit,
		},
		{
			name:      "long token",
			subject:   "fix: repair",
			body:      strings.Repeat("a", 100),
			paths:     []string{"app.txt", "workflow.yml"},
			wantError: errCommitTokenTooWide,
		},
		{
			name:      "missing description",
			subject:   "fix: repair",
			paths:     []string{"app.txt", "workflow.yml"},
			wantError: errInvalidPlannedCommit,
		},
		{
			name:      "escaping path",
			subject:   "fix: repair",
			body:      "Explain repair.",
			paths:     []string{"../app.txt", "workflow.yml"},
			wantError: errInvalidCommitPath,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := stagingPlanTestFixture(t)
			input := f.input(t)

			input.Commits = nil
			if tc.subject != "" {
				input.Commits = []operation.RepairCommit{{Subject: tc.subject, Body: tc.body, Paths: tc.paths}}
			}

			_, err := f.stager.Stage(t.Context(), input)
			if !errors.Is(err, tc.wantError) {
				t.Errorf("Stage() error = %v, want %v", err, tc.wantError)
			}

			if refs := gitTest(t, f.fork, "for-each-ref", "refs/heads/"); strings.TrimSpace(refs) != "" {
				t.Errorf("invalid plan pushed branch: %s", refs)
			}
		})
	}
}

func TestStageWrapsPublishedCommitMessages(t *testing.T) {
	f := stagingTestFixture(t)
	input := f.input(t)
	input.Commits = []operation.RepairCommit{{Subject: "fix: repair logging", Body: strings.Repeat("word ", 20) + "end\n\nExplain the repair.", Paths: []string{"app.txt"}}}

	staged, err := f.stager.Stage(t.Context(), input)
	if err != nil {
		t.Fatalf("stage wrapped commit: %v", err)
	}

	want := "fix: repair logging\n\n" + strings.TrimSpace(strings.Repeat("word ", 20)) + "\nend\n\nExplain the repair."
	if got := strings.TrimSpace(gitTest(t, f.fork, "show", "-s", "--format=%B", staged.CommitSHA)); got != want {
		t.Fatalf("published message=%q want=%q", got, want)
	}
	// An agent's equivalent pre-wrapped plan must reuse the same branch.
	input.Commits[0].Body = strings.TrimPrefix(want, "fix: repair logging\n\n")

	retry, err := f.stager.Stage(t.Context(), input)
	if err != nil || retry != staged {
		t.Fatalf("pre-wrapped retry=%+v want=%+v error=%v", retry, staged, err)
	}
}

func TestTrustedStageChecksPlanAndReconcilesLostPush(t *testing.T) {
	t.Parallel()

	fixture := stagingTestFixture(t)
	input := fixture.input(t)
	input.Commits = []operation.RepairCommit{{Subject: "fix: repair", Body: "Repair the package.", Paths: []string{"app.txt"}}}

	run := fixture.stager.command
	ghCalls, pushes := 0, 0
	base := input.BaseSHA
	fixture.stager.command = func(ctx context.Context, directory, name string, args ...string) (string, error) {
		if name == "gh" {
			ghCalls++

			switch strings.Join(args, " ") {
			case "repo view snapcrafters/example --json defaultBranchRef --jq .defaultBranchRef.name":
				return "main", nil
			case "api repos/snapcrafters/example/git/ref/heads/main --jq .object.sha":
				return base, nil
			case "api repos/operator/example --jq .parent.full_name":
				return input.Repository, nil
			default:
				return "example", nil
			}
		}

		result, err := run(ctx, directory, name, args...)
		if err == nil && args[0] == "push" {
			pushes++

			return "", errStageInterrupted
		}

		return result, err
	}

	wrongTree := input

	wrongTree.ExpectedTreeSHA = strings.Repeat("0", 40)
	if _, err := fixture.stager.Stage(t.Context(), wrongTree); !errors.Is(err, errStagingTreeMismatch) || ghCalls != 0 {
		t.Fatalf("wrong tree reached GitHub before rejection: calls=%d, error=%v", ghCalls, err)
	}

	wrongPlan := input

	wrongPlan.Commits = []operation.RepairCommit{{Subject: "fix: wrong path", Body: "An invalid plan.", Paths: []string{"other.file"}}}
	if _, err := fixture.stager.Stage(t.Context(), wrongPlan); !errors.Is(err, errInvalidCommitPath) || ghCalls != 0 {
		t.Fatalf("wrong plan reached GitHub before rejection: calls=%d, error=%v", ghCalls, err)
	}

	base = strings.Repeat("d", 40)

	if _, err := fixture.stager.Stage(t.Context(), input); !errors.Is(err, errChangedTargetBranch) || ghCalls != 2 || pushes != 0 {
		t.Fatalf("a stale base did not stop before fork access: calls=%d, pushes=%d, error=%v", ghCalls, pushes, err)
	}

	base = input.BaseSHA

	staged, err := fixture.stager.Stage(t.Context(), input)
	if err != nil || pushes != 1 {
		t.Fatalf("lost push response was not reconciled: pushes=%d, error=%v", pushes, err)
	}

	verifyStaged(t, fixture, staged, "after\n")

	replay, err := fixture.stager.Stage(t.Context(), input)
	if err != nil || replay != staged || pushes != 1 {
		t.Fatalf("trusted staging replay pushes=%d, result=%+v, error=%v", pushes, replay, err)
	}
}

func TestStageAuthorizationBeforeEachWrite(t *testing.T) {
	for _, tc := range []struct {
		name          string
		forks, pushes int
		want          error
	}{
		{"before fork", 0, 0, ErrStagingObsolete},
		{"before push", 1, 0, ErrStagingObsolete},
		{"current", 1, 1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := stagingTestFixture(t)
			input := f.input(t)
			revoked := false
			input.BeforeWrite = func(context.Context) error {
				if revoked {
					return ErrStagingObsolete
				}

				return nil
			}
			forks, pushes := 0, 0
			run := f.stager.command
			f.stager.command = func(ctx context.Context, dir, name string, args ...string) (string, error) {
				switch {
				case name == "gh" && args[0] == "repo" && args[1] == "view" && args[2] == "operator/example" && forks == 0:
					revoked = tc.name == "before fork"

					return "", errRemoteUnavailable
				case name == "gh" && args[0] == "repo" && args[1] == "fork":
					forks++
				case name == "git" && args[0] == "push":
					pushes++
				}

				output, err := run(ctx, dir, name, args...)
				if name == "git" && args[0] == "ls-remote" && err == nil && output == "" {
					revoked = tc.name == "before push"
				}

				return output, err
			}

			_, err := f.stager.Stage(t.Context(), input)
			if !errors.Is(err, tc.want) || forks != tc.forks || pushes != tc.pushes {
				t.Fatalf("forks=%d pushes=%d err=%v", forks, pushes, err)
			}
		})
	}
}
