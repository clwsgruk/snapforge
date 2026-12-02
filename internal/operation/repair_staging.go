package operation

import (
	"regexp"
	"strings"
)

// RepairStaging records a distinct target staging transition for an already
// validated repair. ValidationAttempt refers to its immutable candidate, even
// if the staging job was rerun as a later attempt of the same workflow run.
type RepairStaging struct {
	ValidationEventID string          `json:"validation_event_id"`
	ValidationAttempt int             `json:"validation_attempt"`
	CandidateDigest   string          `json:"candidate_digest"`
	Proposal          *StagedProposal `json:"proposal,omitempty"`
}

// StagedProposal binds a verified candidate to the exact fork branch and
// commit that will be offered for operator approval.
type StagedProposal struct {
	BaseSHA           string `json:"base_sha"`
	TreeSHA           string `json:"tree_sha"`
	PatchDigest       string `json:"patch_digest"`
	StagingRepository string `json:"staging_repository"`
	StagingBranch     string `json:"staging_branch"`
	StagingCommitSHA  string `json:"staging_commit_sha"`
	PRTitle           string `json:"pr_title"`
	CompareURL        string `json:"compare_url,omitempty"`
}

var stagingBranch = regexp.MustCompile(`^maintenance/[A-Za-z0-9._-]+-[0-9a-f]{16}$`)

func validateRepairStaging(event Envelope, p *problems) {
	stage := event.Staging
	if stage == nil {
		p.check(event.Outcome != OutcomeStaged, "staged repairs require a staging result")

		return
	}

	p.check(event.Kind == KindRepair && event.Run != nil && repairResultWorkflow(event.Run.Workflow) && event.RecordedBy == nil &&
		event.RepairIteration > 0, "staging must report one repair workflow's validated iteration")
	p.check(identifier.MatchString(stage.ValidationEventID) && stage.ValidationEventID != event.EventID &&
		stage.ValidationAttempt > 0 && (event.Run == nil || stage.ValidationAttempt <= event.Run.Attempt),
		"staging must bind a separate validation event and attempt")
	p.check(digest.MatchString(stage.CandidateDigest), "staging must bind an exact candidate digest")
	p.check(len(event.Evidence) == 0 && event.RepairAttempts == nil, "staging cannot replace validation evidence or repair attempts")
	p.check(event.Outcome == OutcomeStaged || event.Outcome == OutcomeSkippedNoWriteCredential || event.Outcome == OutcomeWorkerError,
		"invalid staging outcome")
	p.check((stage.Proposal != nil) == (event.Outcome == OutcomeStaged), "a proposal requires successful staging")

	if stage.Proposal == nil {
		return
	}

	proposal := stage.Proposal
	_, slug, _ := strings.Cut(event.Subject.Repository, "/")

	p.check(gitObjectID.MatchString(proposal.BaseSHA) && gitObjectID.MatchString(proposal.TreeSHA) && gitObjectID.MatchString(proposal.StagingCommitSHA),
		"staging proposal requires exact base, tree and staging commit SHAs")
	p.check(digest.MatchString(proposal.PatchDigest), "staging proposal requires a patch digest")
	p.check(slug != "" && proposal.StagingRepository == "clwsgruk/"+slug && proposal.StagingRepository != event.Subject.Repository,
		"staging proposal must identify the controller-owned fork")
	p.check(stagingBranch.MatchString(proposal.StagingBranch) && !strings.Contains(proposal.StagingBranch, ".."), "staging proposal branch is invalid")
	p.check(validRepairCommitSubject(proposal.PRTitle), "staging proposal requires a redacted conventional PR title")
	compare := "https://github.com/" + proposal.StagingRepository + "/compare/" + proposal.BaseSHA + "..." + proposal.StagingCommitSHA
	p.check(proposal.CompareURL == compare || event.Run.Workflow == "repair.yml" && proposal.CompareURL == "",
		"staging compare link must name the exact base and fork commit")
}
