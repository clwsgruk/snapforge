package repair

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/checkout"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/validation"
)

var errUnreachableFakePatch = errors.New("unreachable fake patch generation")

var errAgentFilesInValidation = errors.New("transient agent files were passed to validation")

type fakeRepairAgent struct {
	workspace string
	baseSHA   string
	output    string
	inputs    []Input
}

func (f *fakeRepairAgent) Remediate(ctx context.Context, input Input) (Result, error) {
	f.inputs = append(f.inputs, input)
	if err := os.WriteFile(filepath.Join(f.workspace, ".git", "info", "exclude"), []byte("transient.txt\n"), 0o600); err != nil {
		return Result{}, err
	}

	if err := os.WriteFile(filepath.Join(f.workspace, "transient.txt"), []byte("agent scratch data\n"), 0o600); err != nil {
		return Result{}, err
	}

	iteration := len(f.inputs)
	if err := os.WriteFile(filepath.Join(f.workspace, "fix.txt"), []byte(fmt.Sprintf("candidate-%d\n", iteration)), 0o600); err != nil {
		return Result{}, err
	}

	paths := []string{"fix.txt"}

	if iteration == 2 {
		if err := os.WriteFile(filepath.Join(f.workspace, "blob.bin"), []byte{0, 1, 2, 0xff, 0}, 0o600); err != nil {
			return Result{}, err
		}

		paths = append(paths, "blob.bin")
	}

	for _, args := range [][]string{{"add", "--intent-to-add", "--all"}, {"diff", "--no-ext-diff", "--no-textconv", "--binary", "--full-index", f.baseSHA, "--"}} {
		command := checkout.Command(ctx, f.workspace, args...)

		if args[0] == "add" {
			if output, err := command.CombinedOutput(); err != nil {
				return Result{}, fmt.Errorf("stage fake candidate: %w: %s", err, output)
			}

			continue
		}

		patch, err := command.Output()
		if err != nil {
			return Result{}, err
		}

		patchPath := filepath.Join(f.output, fmt.Sprintf("attempt-%d.patch", iteration))
		if err := os.WriteFile(patchPath, patch, 0o600); err != nil {
			return Result{}, err
		}

		return Result{
			IssueSummary: "Invalid input.", HowToTest: "Check the build with token=private.",
			Status: agent.ResultCompleted, Summary: "Correct the native build input.", PRTitle: "fix(build): correct native build input",
			Commits:   []agent.Commit{{Subject: "fix(build): correct native build input", Body: "Correct the input used by the native build.", Paths: paths}},
			Workspace: f.workspace, OutputDirectory: f.output, PatchPath: patchPath,
			Model: "openrouter/example/repair", InputTokens: 100 * int64(iteration), OutputTokens: 20 * int64(iteration), RunnerSeconds: int64(iteration),
		}, nil
	}

	return Result{}, errUnreachableFakePatch
}

type fakeRepairValidators struct {
	failures int
	calls    int
}

func (*fakeRepairValidators) Preflight(context.Context, []string) error { return nil }

func (f *fakeRepairValidators) Validate(ctx context.Context, input validation.Input) ([]validation.Result, error) {
	f.calls++

	if _, err := os.Lstat(filepath.Join(input.Workspace, "transient.txt")); !errors.Is(err, os.ErrNotExist) {
		return nil, errAgentFilesInValidation
	}

	git := checkout.Command(ctx, input.Workspace, "describe", "--tags", "HEAD")

	if output, err := git.CombinedOutput(); err != nil || strings.TrimSpace(string(output)) != "v1.0.0" {
		return nil, fmt.Errorf("candidate Git version ancestry missing: %q, %w", output, err)
	}

	contents, err := os.ReadFile(filepath.Join(input.Workspace, "fix.txt"))
	if err != nil || string(contents) != fmt.Sprintf("candidate-%d\n", f.calls) {
		return nil, fmt.Errorf("unexpected exact candidate contents %q: %w", contents, err)
	}

	if err := os.MkdirAll(input.OutputDir, 0o750); err != nil {
		return nil, err
	}

	failed := f.calls <= f.failures
	results := []validation.Result{}

	for index, id := range operation.RequiredRepairValidators() {
		status := "passed"
		exitCode := 0

		diagnostic := ""
		if failed && index == 0 {
			status, exitCode, diagnostic = "failed", 1, "actionlint rejected the preceding candidate"
		}

		logPath := filepath.Join(input.OutputDir, id+".log")

		log := "accepted candidate\n"
		if failed && index == 0 {
			log = "workflow diagnostics for rejected candidate\n"
		}

		if err := os.WriteFile(logPath, []byte(log), 0o600); err != nil {
			return nil, err
		}

		result := validation.Result{
			ValidatorID: id, Status: status, Diagnostic: diagnostic, Architecture: "amd64",
			Commands:                 []validation.CommandResult{{Name: id, ExitCode: exitCode, DurationMS: 10, LogPath: logPath}},
			UnvalidatedArchitectures: []string{},
		}
		if id == "snapcraft-native-lxd" {
			result.SnapDigest = "sha256:" + strings.Repeat("d", 64)
		}

		results = append(results, result)
		if failed && index == 0 {
			return results, &validation.Failure{Reason: diagnostic}
		}
	}

	return results, nil
}

func newRepairFixture(t *testing.T) (LoopRequest, *fakeRepairAgent, *fakeRepairValidators) {
	t.Helper()

	workspace := t.TempDir()
	for _, args := range [][]string{{"init", "--quiet"}, {"config", "user.name", "Fixture"}, {"config", "user.email", "fixture@example.invalid"}} {
		runRepairGit(t, workspace, args...)
	}

	if err := os.WriteFile(filepath.Join(workspace, "README.md"), []byte("fixture\n"), 0o600); err != nil {
		t.Fatalf("write fixture source: %v", err)
	}

	runRepairGit(t, workspace, "add", "README.md")
	runRepairGit(t, workspace, "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "test: fixture base")
	runRepairGit(t, workspace, "tag", "v1.0.0")
	base := strings.TrimSpace(runRepairGit(t, workspace, "rev-parse", "HEAD"))
	output := t.TempDir()
	agentRunner := &fakeRepairAgent{workspace: workspace, baseSHA: base, output: output}
	validators := &fakeRepairValidators{}
	request := LoopRequest{
		OperationID: "op-repair-test", Run: operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1},
		Finding:        observation.Finding{ID: "finding-test", Repository: "snapcrafters/example", Summary: "Native build failed"},
		Classification: observation.Classification{FindingID: "finding-test", Summary: "Source input is incorrect"},
		BaseSHA:        base, FailedHeadSHA: strings.Repeat("f", 40), WorkflowPath: ".github/workflows/native.yml",
		WorkspaceRoot: t.TempDir(), OutputRoot: output, Deadline: time.Now().Add(time.Hour), ValidationReserve: time.Minute,
		CandidatePath: filepath.Join(output, "candidate.zip"),
	}

	return request, agentRunner, validators
}

func runRepairGit(t *testing.T, workspace string, arguments ...string) string {
	t.Helper()
	command := checkout.Command(t.Context(), workspace, arguments...)

	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", arguments, err, output)
	}

	return string(output)
}

func TestRepairFeedbackProducesBoundCorrectedBinaryCandidate(t *testing.T) {
	request, agentRunner, validators := newRepairFixture(t)
	validators.failures = 1

	result, err := (Loop{Agent: agentRunner, Validators: validators}).Run(t.Context(), request)
	if err != nil {
		t.Fatalf("run repair loop: %v", err)
	}

	if result.Outcome != operation.OutcomeValidated || result.RepairIteration != 2 || result.Candidate == nil {
		t.Fatalf("unexpected repair result: %#v", result)
	}

	if len(agentRunner.inputs) != 2 || agentRunner.inputs[0].PreviousPatchPath != "" || agentRunner.inputs[0].FailedHeadSHA != request.FailedHeadSHA {
		t.Fatalf("agent calls or initial feedback are wrong: %#v", agentRunner.inputs)
	}

	second := agentRunner.inputs[1]
	if second.PreviousPatchPath == "" || len(second.ValidatorDiagnostics) == 0 ||
		!strings.Contains(strings.Join(second.ValidatorDiagnostics, "\n"), "actionlint rejected") {
		t.Fatalf("second attempt did not receive patch and diagnostics: %#v", second)
	}

	patch, err := os.ReadFile(second.PreviousPatchPath)
	if err != nil || !strings.Contains(string(patch), "candidate-1") {
		t.Fatalf("previous complete patch was not retained: %q, %v", patch, err)
	}

	candidateData, patchData := readCandidateTestMembers(t, result.CandidatePath)

	candidate, err := operation.DecodeRepairCandidate(candidateData)
	if err != nil {
		t.Fatalf("decode emitted candidate: %v", err)
	}

	if candidate.IssueSummary != "Invalid input." || candidate.HowToTest != "Check the build with token=[redacted]" {
		t.Fatalf("candidate reviewer text = %q, %q", candidate.IssueSummary, candidate.HowToTest)
	}

	if operation.PayloadDigest(patchData) != candidate.PatchDigest || !strings.Contains(string(patchData), "candidate-2") ||
		!strings.Contains(string(patchData), "GIT binary patch") {
		t.Fatal("candidate patch is not the corrected binary-capable patch")
	}

	workspace := agentRunner.workspace
	runRepairGit(t, workspace, "add", "--all")
	expectedTree := strings.TrimSpace(runRepairGit(t, workspace, "write-tree"))

	// Apply each complete patch to the original base using ordinary Git commands.
	runRepairGit(t, workspace, "reset", "--hard", request.BaseSHA)
	runRepairGit(t, workspace, "apply", "--index", second.PreviousPatchPath)

	if paths := runRepairGit(t, workspace, "diff", "--cached", "--name-only"); paths != "fix.txt\n" {
		t.Fatalf("rejected paths: %q", paths)
	}

	finalPatch := filepath.Join(t.TempDir(), "candidate.patch")
	if err := os.WriteFile(finalPatch, patchData, 0o600); err != nil {
		t.Fatal(err)
	}

	runRepairGit(t, workspace, "reset", "--hard", request.BaseSHA)
	runRepairGit(t, workspace, "apply", "--index", finalPatch)
	tree := strings.TrimSpace(runRepairGit(t, workspace, "write-tree"))

	paths := runRepairGit(t, workspace, "diff", "--cached", "--name-only")
	if tree != candidate.TreeSHA || tree != expectedTree || paths != "blob.bin\nfix.txt\n" {
		t.Fatalf("candidate tree %s paths %q, want %s", tree, paths, expectedTree)
	}

	for _, validator := range candidate.Validators {
		for _, command := range validator.Commands {
			log := readCandidateTestMember(t, result.CandidatePath, command.LogPath)
			if operation.PayloadDigest(log) != command.LogDigest {
				t.Fatalf("evidence %s is not bound to its archived bytes", command.LogPath)
			}
		}
	}

	if len(result.Attempts) != 2 || result.Attempts[0].Status != "rejected" || result.Attempts[1].Status != "passed" ||
		result.Attempts[1].Agent.RunnerSeconds != 2 || result.Outcome != operation.OutcomeValidated {
		t.Fatalf("unexpected attempt summaries: %#v", result.Attempts)
	}
}

func TestThirdRejectionHasVisibleFailureAndNoCandidate(t *testing.T) {
	request, agentRunner, validators := newRepairFixture(t)
	validators.failures = operation.MaxRepairIterations

	result, err := (Loop{Agent: agentRunner, Validators: validators}).Run(t.Context(), request)
	if err != nil {
		t.Fatalf("run exhausted repair: %v", err)
	}

	if result.Outcome != operation.OutcomeValidationExhausted || result.RepairIteration != operation.MaxRepairIterations ||
		result.Candidate != nil || result.CandidatePath != "" || len(agentRunner.inputs) != operation.MaxRepairIterations {
		t.Fatalf("unexpected exhausted result: %#v", result)
	}

	if _, err := os.Stat(request.CandidatePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("third rejection left a staging candidate: %v", err)
	}

	if attempts := repairAttemptSummaries(result); len(attempts) != operation.MaxRepairIterations || !slices.ContainsFunc(attempts[len(attempts)-1].Validators, func(v operation.RepairValidatorSummary) bool {
		return strings.Contains(v.Diagnostic, "actionlint rejected")
	}) {
		t.Fatalf("exhausted attempt missing its validation evidence: %+v", attempts)
	}
}

type preflightTimeoutValidators struct{ fakeRepairValidators }

func (*preflightTimeoutValidators) Preflight(ctx context.Context, _ []string) error {
	<-ctx.Done()

	return ctx.Err()
}

func TestCancelledPreflightNeverStartsRepair(t *testing.T) {
	request, runner, _ := newRepairFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := (Loop{Agent: runner, Validators: &preflightTimeoutValidators{}}).Run(ctx, request)
	if !errors.Is(err, context.Canceled) || len(runner.inputs) != 0 {
		t.Fatalf("cancelled preflight: %v calls %d", err, len(runner.inputs))
	}
}

func TestPreflightTimeoutProducesTimeBudgetExhausted(t *testing.T) {
	request, agentRunner, _ := newRepairFixture(t)
	request.Deadline = time.Now().Add(20 * time.Millisecond)
	request.ValidationReserve = time.Millisecond
	validators := &preflightTimeoutValidators{}

	result, err := (Loop{Agent: agentRunner, Validators: validators}).Run(t.Context(), request)
	if err != nil {
		t.Fatalf("run preflight timeout repair: %v", err)
	}

	if result.Outcome != operation.OutcomeTimeBudgetExhausted || len(agentRunner.inputs) != 0 {
		t.Fatalf("preflight did not respect the repair deadline: %#v", result)
	}
}

func TestNearTimeoutProducesTimeBudgetExhausted(t *testing.T) {
	request, agentRunner, validators := newRepairFixture(t)
	now := time.Now()
	request.Deadline = now.Add(time.Minute)
	request.ValidationReserve = 2 * time.Minute

	result, err := (Loop{Agent: agentRunner, Validators: validators, Now: func() time.Time { return now }}).Run(t.Context(), request)
	if err != nil {
		t.Fatalf("run near-timeout repair: %v", err)
	}

	if result.Outcome != operation.OutcomeTimeBudgetExhausted || result.RepairIteration != 0 || len(agentRunner.inputs) != 0 {
		t.Fatalf("unexpected time-budget result: %#v", result)
	}
}

func TestCandidateEvidenceRedactionProperty(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		secret := "sk-or-v1-" + hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{64}`, true))

		logPath := filepath.Join(t.TempDir(), "validator.log")
		if err := os.WriteFile(logPath, []byte("provider output "+secret+"\n"), 0o600); err != nil {
			ht.Fatalf("write secret log: %v", err)
		}

		validators, members, err := repairEvidence([]validation.Result{{
			ValidatorID: "github-workflow", Status: "passed", Architecture: "amd64",
			Commands: []validation.CommandResult{{Name: "actionlint", ExitCode: 0, LogPath: logPath}},
		}})
		if err != nil {
			ht.Fatalf("redact evidence: %v", err)
		}

		const want = "provider output [redacted]\n"
		if len(members) != 1 || string(members[0].data) != want || len(validators) != 1 || len(validators[0].Commands) != 1 || validators[0].Commands[0].LogDigest != operation.PayloadDigest([]byte(want)) {
			ht.Fatalf("log redaction did not preserve safe text and digest: %+v %v", validators, members)
		}
	}, hegel.WithTestCases(40))
}

func readCandidateTestMembers(t *testing.T, filename string) ([]byte, []byte) {
	t.Helper()

	return readCandidateTestMember(t, filename, operation.RepairCandidateManifestPath),
		readCandidateTestMember(t, filename, operation.RepairCandidatePatchPath)
}

func readCandidateTestMember(t *testing.T, filename, name string) []byte {
	t.Helper()

	archive, err := zip.OpenReader(filename)
	if err != nil {
		t.Fatalf("open candidate ZIP: %v", err)
	}

	defer func() { _ = archive.Close() }()

	for _, member := range archive.File {
		if member.Name != name {
			continue
		}

		reader, err := member.Open()
		if err != nil {
			t.Fatalf("open candidate member: %v", err)
		}

		data, readErr := io.ReadAll(reader)

		closeErr := reader.Close()
		if err := errors.Join(readErr, closeErr); err != nil {
			t.Fatalf("read candidate member: %v", err)
		}

		return data
	}

	t.Fatalf("candidate member %s is missing", name)

	return nil
}

func TestDirectRepairPublishesBoundRoundEvidenceAndExactFinalPatch(t *testing.T) {
	request, agentRunner, validators := newRepairFixture(t)
	request.Run.Workflow = operation.MonitorWorkflow
	resultDir := filepath.Join(t.TempDir(), "result")
	request.PublicEvidenceDir = filepath.Join(resultDir, "public")
	validators.failures = 1

	result, err := (Loop{Agent: agentRunner, Validators: validators}).Run(t.Context(), request)
	if err != nil || result.Outcome != operation.OutcomeValidated {
		t.Fatalf("inline repair outcome=%s, err=%v", result.Outcome, err)
	}

	worker := Request{OperationID: request.OperationID, Run: request.Run, Finding: request.Finding}
	now := time.Now().UTC()

	raw := filepath.Join(t.TempDir(), "repair-raw.json")
	if err := writeRepairResult(worker, result, raw, now); err != nil {
		t.Fatal(err)
	}

	// The fake agent bypasses Docker's recorder. Supply its two round records
	// to exercise the real worker's evidence collection and envelope binding.
	for _, round := range []string{"round-1", "round-2"} {
		prompt := []byte("Instructions" + operation.PromptTaskSeparator + operation.OmittedPromptTask)

		session := []byte(`{"model":"repair","cost_usd":0.125,"status":"completed","result":"Updated the manifest","transcript":"Tool: edit completed"}`)
		for name, data := range map[string][]byte{round + "-prompt.txt": prompt, round + "-session.json": session} {
			if err := os.WriteFile(filepath.Join(request.PublicEvidenceDir, name), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	if err := WriteResult(worker, ResultFiles{
		RawEnvelope: raw, Candidate: result.CandidatePath, Directory: resultDir,
		StepOutcome: operation.StepSuccess,
	}, now); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(filepath.Join(resultDir, "envelope.json"))
	if err != nil {
		t.Fatal(err)
	}

	envelope, err := operation.Decode(data)
	if err != nil || len(envelope.RepairAttempts) != 2 || envelope.RepairAttempts[0].Outcome != operation.RepairAttemptRejected {
		t.Fatalf("missing rejected and validated round summaries: %+v, err=%v", envelope.RepairAttempts, err)
	}

	expected := map[string]bool{
		"round-1-session.json": false, "round-2-session.json": false,
		"round-1-agent.log": false, "round-1-candidate.patch": false, "round-1-validator-01-command-01.log": false, "round-2-agent.log": false,
	}

	for _, ref := range envelope.PublicEvidence {
		contents, err := os.ReadFile(filepath.Join(resultDir, ref.MemberPath()))
		if err != nil || len(contents) != ref.Size || operation.PayloadDigest(contents) != ref.Digest {
			t.Fatalf("evidence %s missing or differs from its binding: %v", ref.Name, err)
		}

		if _, ok := expected[ref.Name]; ok {
			expected[ref.Name] = true
		}
	}

	for name, exists := range expected {
		if !exists {
			t.Errorf("missing %s", name)
		}
	}

	data, err = os.ReadFile(filepath.Join(resultDir, "candidate.zip"))
	if err != nil {
		t.Fatal(err)
	}

	bundle, err := operation.DecodeCandidateBundle(data, envelope)
	if err != nil || bundle.Manifest.TreeSHA != result.Candidate.TreeSHA ||
		operation.PayloadDigest(bundle.Members[operation.RepairCandidatePatchPath]) != result.Candidate.PatchDigest {
		t.Fatalf("direct result lost the exact validated tree or patch: %v", err)
	}
}

type privatePatchAgent struct{ *fakeRepairAgent }

func (f privatePatchAgent) Remediate(ctx context.Context, input Input) (Result, error) {
	result, err := f.fakeRepairAgent.Remediate(ctx, input)
	if err != nil {
		return result, err
	}

	return result, os.WriteFile(result.PatchPath, []byte("synthetic test: sk-or-v1-"+strings.Repeat("a", 64)), 0o600)
}

func TestDirectRepairWithholdsCredentialShapedPatchBeforeValidation(t *testing.T) {
	request, runner, validators := newRepairFixture(t)
	request.Run.Workflow = operation.MonitorWorkflow

	result, err := (Loop{Agent: privatePatchAgent{runner}, Validators: validators}).Run(t.Context(), request)
	if err != nil || result.Outcome != operation.OutcomeRepairEvidenceWithheld || result.Candidate != nil || validators.calls != 0 {
		t.Fatalf("unsafe patch reached validation or candidate creation: %+v, calls=%d, err=%v", result, validators.calls, err)
	}

	if _, err := os.Stat(request.CandidatePath); !os.IsNotExist(err) {
		t.Fatalf("unsafe candidate bundle exists: %v", err)
	}
}

type terminalRepairAgent struct {
	patchPath string
	status    string
	err       error
}

func (a terminalRepairAgent) Remediate(context.Context, Input) (Result, error) {
	return Result{Status: a.status, Summary: "The checked-out commit already contains the fix.", PatchPath: a.patchPath, InputTokens: 7}, a.err
}

func TestTerminalAgentOutcomesRecordOneAttempt(t *testing.T) {
	request, _, _ := newRepairFixture(t)

	for _, tc := range []struct {
		name        string
		agent       terminalRepairAgent
		outcome     operation.Outcome
		status      string
		inputTokens int64
	}{
		{
			name: "provider refusal", agent: terminalRepairAgent{status: agent.ResultProviderRefusal},
			outcome: operation.OutcomeProviderRefusal, status: "agent-completed", inputTokens: 7,
		},
		{
			name: "provider unavailable", agent: terminalRepairAgent{status: agent.ResultProviderUnavailable},
			outcome: operation.OutcomeProviderUnavailable, status: "agent-completed", inputTokens: 7,
		},
		{
			name: "already fixed", agent: terminalRepairAgent{status: agent.ResultNoChange},
			outcome: operation.OutcomeNoChange, status: "no-change", inputTokens: 7,
		},
		{
			name: "no change with edits", agent: terminalRepairAgent{status: agent.ResultNoChange, patchPath: "unexpected.patch"},
			outcome: operation.OutcomeNoPatch, status: "no-patch", inputTokens: 7,
		},
		{
			name: "no patch", agent: terminalRepairAgent{status: agent.ResultCompleted},
			outcome: operation.OutcomeNoPatch, status: "no-patch", inputTokens: 7,
		},
		{
			name: "withheld output", agent: terminalRepairAgent{err: agent.ErrProviderOutputCredential},
			outcome: operation.OutcomeRepairEvidenceWithheld, status: "withheld",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			validators := &fakeRepairValidators{}

			result, err := (Loop{Agent: tc.agent, Validators: validators}).Run(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}

			if result.Outcome != tc.outcome || len(result.Attempts) != 1 || validators.calls != 0 {
				t.Fatalf("outcome=%s, attempts=%d, validator calls=%d", result.Outcome, len(result.Attempts), validators.calls)
			}

			if tc.outcome == operation.OutcomeNoChange {
				envelope, err := newRepairEnvelope(workerRequestFixture(), result, time.Now().UTC())
				if err != nil || envelope.Status != operation.StatusSkipped || envelope.OperatorRetryAllowed || envelope.Staging != nil ||
					len(envelope.Evidence) != 0 || envelope.Reason != "The checked-out commit already contains the fix." {
					t.Fatalf("invalid no-change receipt: %+v, %v", envelope, err)
				}
			}

			attempt := result.Attempts[0]
			if attempt.Status != tc.status || attempt.Agent.InputTokens != tc.inputTokens || attempt.CompletedAt.IsZero() {
				t.Fatalf("unexpected attempt record: %+v", attempt)
			}
		})
	}
}

func TestUnvalidatedCandidateRemainsReadableWithoutStagingAuthority(t *testing.T) {
	for _, outcome := range []operation.Outcome{operation.OutcomeValidatorUnavailable, operation.OutcomeTimeBudgetExhausted} {
		t.Run(string(outcome), func(t *testing.T) {
			patch := []byte("+version: 2\n")

			path := filepath.Join(t.TempDir(), "candidate.patch")
			if err := os.WriteFile(path, patch, 0o600); err != nil {
				t.Fatal(err)
			}

			round := repairIteration{attempt: Attempt{Iteration: 1}, outcome: outcome}

			dir := t.TempDir()
			if err := round.retainUnvalidatedPatch(dir, path); err != nil {
				t.Fatal(err)
			}

			refs, err := collectRoundEvidence(dir, []operation.RepairAttemptSummary{{Iteration: 1, Outcome: operation.RepairAttemptOutcome(outcome), PatchDigest: round.attempt.PatchDigest}})
			if err != nil || len(refs) != 1 || refs[0].Digest != operation.PayloadDigest(patch) || round.candidate != nil {
				t.Fatalf("unvalidated patch lost its evidence or became stageable: %+v, %v", refs, err)
			}
		})
	}
}

type unavailableValidators struct{ fakeRepairValidators }

func (*unavailableValidators) Validate(ctx context.Context, input validation.Input) ([]validation.Result, error) {
	suite, err := validation.New(validation.ArchitectureValidator{})
	if err != nil {
		return nil, err
	}

	return suite.Validate(ctx, input)
}

func TestUnavailableParityStopsWithoutInventingResults(t *testing.T) {
	request, runner, _ := newRepairFixture(t)

	result, err := (Loop{Agent: runner, Validators: &unavailableValidators{}}).Run(t.Context(), request)
	if err != nil || result.Outcome != operation.OutcomeValidatorUnavailable || len(runner.inputs) != 1 || len(result.Attempts) != 1 || len(result.Attempts[0].Validators) != 0 || result.Candidate != nil {
		t.Fatalf("unavailable suite: %+v, %v", result, err)
	}
}
