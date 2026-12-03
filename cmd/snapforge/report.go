package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/spf13/cobra"
)

var (
	errReportedWorkerFailure = errors.New("one or more monitor workers could not complete")
	errUnverifiedReport      = errors.New("monitor report requires a verified publisher data head")
	errMissingReportRecords  = errors.New("monitor publication reported success but its durable record is missing")
)

type reportOptions struct {
	scanAttempt              int
	dashboardURL             string
	requireScan, requirePlan bool
}

func newMonitorReportCommand(dependencies workerDependencies) *cobra.Command {
	var actions *actionsContext

	var options reportOptions

	command := &cobra.Command{
		Use: "report-monitor", Short: "Read and report the committed outcomes for one monitor run", Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			run, err := actions.run(command)
			if err != nil {
				return err
			}

			return runMonitorReport(command, dependencies, run, options)
		},
	}
	actions = bindRunFlags(command, operation.MonitorWorkflow, "", 1)
	command.Flags().IntVar(&options.scanAttempt, "scan-attempt", 0, "Producing scan attempt; zero indicates no scan handoff")
	command.Flags().StringVar(&options.dashboardURL, "dashboard-url", os.Getenv("SNAPFORGE_DASHBOARD_URL"), "Dashboard base URL for operation evidence links")

	command.Flags().BoolVar(&options.requireScan, "require-scan", false, "Fail if the successful scan publication has no durable receipt")
	command.Flags().BoolVar(&options.requirePlan, "require-plan", false, "Fail if successful planning has no durable plan")

	return command
}

func runMonitorReport(command *cobra.Command, dependencies workerDependencies, run operation.Run, options reportOptions) error {
	ctx, cancel := context.WithTimeout(command.Context(), 8*time.Minute)
	defer cancel()

	client, err := dependencies.client()
	if err != nil {
		return err
	}

	reader := databranch.Reader{Repository: run.Repository}

	revision, err := reader.Current(ctx, client)
	if err != nil {
		return err
	}

	if !revision.Trusted {
		return errUnverifiedReport
	}

	report, err := ledger.ReadMonitorReport(run, options.scanAttempt, revision.SHA, revision.Dashboard, func(path string) ([]byte, error) {
		data, err := client.RawContents(ctx, run.Repository, path, revision.SHA)
		if failure, ok := errors.AsType[*api.HTTPError](err); ok && failure.StatusCode == http.StatusNotFound {
			return nil, nil
		}

		return data, err
	})
	if err != nil {
		return err
	}

	jobLookupIssues := report.ReadJobLinks(ctx, client)

	return outputMonitorReport(command.OutOrStdout(), report, options, jobLookupIssues)
}

func outputMonitorReport(output io.Writer, report ledger.MonitorReport, options reportOptions, jobLookupIssues int) error {
	var summary strings.Builder
	writeMonitorReport(&summary, report, options.dashboardURL)

	if jobLookupIssues > 0 {
		fmt.Fprintf(&summary, "Job metadata unavailable for %d attempts. The report links those operations to their run attempts.\n", jobLookupIssues)
	}

	if _, err := io.WriteString(output, summary.String()); err != nil {
		return err
	}

	if err := writeMonitorSummary(summary.String()); err != nil {
		return err
	}

	if options.requireScan && report.Scan == nil {
		return fmt.Errorf("%w: scan receipt", errMissingReportRecords)
	}

	if options.requirePlan && report.Plan == nil {
		return fmt.Errorf("%w: remediation plan", errMissingReportRecords)
	}

	for _, phases := range report.Receipts {
		for _, phase := range phases {
			if phase.Receipt.Accepted && phase.Receipt.Outcome == operation.OutcomeWorkerError {
				return errReportedWorkerFailure
			}
		}
	}

	return nil
}

// Report rows already escape published text. Keep the intentional table
// formatting and bound the per-step attachment to the Actions summary limit.
func writeMonitorSummary(summary string) error {
	const limit = (1 << 20) - 96

	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return nil
	}

	if len(summary) > limit {
		end := strings.LastIndexByte(summary[:limit], '\n')
		summary = summary[:end+1] + "\nThe full report is available in this job's log.\n"
	}

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}

	_, err = io.WriteString(file, summary)

	return errors.Join(err, file.Close())
}

func writeMonitorReport(w *strings.Builder, report ledger.MonitorReport, dashboardURL string) {
	fmt.Fprintf(w, "### [Verified data revision](%s)\n\n", reportDataURL(report, "tree", ""))
	writeScanCoverage(w, report)
	writePlanCounts(w, report.Plan)
	writeFindingRoutes(w, report)
	writeOperationOutcomes(w, report, dashboardURL)
	writeStagedProposals(w, report, dashboardURL)
}

func writeScanCoverage(w *strings.Builder, report ledger.MonitorReport) {
	event := report.Scan
	if event == nil {
		w.WriteString("### Scan coverage\n\nNo durable scan receipt was found for the specified producing attempt.\n\n")

		return
	}

	scan := event.ScanResult
	byName := make(map[string]operation.ScanRepositoryRef, len(scan.Repositories))

	var complete int

	for _, item := range scan.Repositories {
		byName[item.Repository] = item
		if item.Complete {
			complete++
		}
	}

	fmt.Fprintf(w, "### Scan coverage\n\n**%s** in [attempt %d](%s). %d of %d repositories complete, %d returned.\n\n",
		event.Outcome, event.Run.Attempt, monitorRunURL(*event.Run), complete, len(scan.ExpectedRepositories), len(scan.Repositories))

	if collect := report.LinkedJob(*event.Run, "Scan pinned inventory"); collect.JobID > 0 {
		fmt.Fprintf(w, "[Collector job](%s)\n\n", monitorRunURL(collect))
	}

	if !report.ScanAccepted {
		w.WriteString("The audit archived this attempt as a protected terminal replay.\n\n")
	}

	if event.Reason != "" {
		fmt.Fprintf(w, "%s\n\n", reportText(event.Reason))
	}

	if scan.Inventory.Digest != "" {
		fmt.Fprintf(w, "Inventory pinned at %s (`%s`).\n\n", reportTime(scan.Inventory.FetchedAt), scan.Inventory.Digest)
	}

	if len(scan.ExpectedRepositories) == 0 {
		return
	}

	w.WriteString("| Repository | Coverage | Collected |\n| --- | --- | --- |\n")

	for _, repository := range scan.ExpectedRepositories {
		item, returned := byName[repository]
		status := "Missing"

		switch {
		case item.Complete:
			status = "Complete"
		case returned:
			status = "Incomplete. " + reportText(item.Reason)
		}

		fmt.Fprintf(w, "| [%s](https://github.com/%s) | %s | %s |\n", repository, repository, status, reportTime(item.CollectedAt))
	}

	w.WriteString("\n")
}

func writePlanCounts(w *strings.Builder, plan *databranch.MonitorPlan) {
	if plan == nil {
		w.WriteString("### Remediation plan\n\nNo durable plan was found for this run.\n\n")

		return
	}

	if d := plan.DeferredRepair; d != nil {
		fmt.Fprintf(w, "Automatic repair %s is deferred while [the upstream pull request](%s) is open.\n\n", reportText(d.OperationID), d.PullRequest)
	}

	if plan.Held != nil {
		w.WriteString("### Remediation plan\n\nAdmission held. The following candidates remain unreserved.\n\n")

		for _, item := range plan.Held.Include {
			fmt.Fprintf(w, "- %s · %s · %s\n", reportText(item.Repository), reportText(item.Route), reportText(item.ID))
		}

		w.WriteString("\n")

		return
	}

	fmt.Fprintf(w, "### Remediation plan\n\nNew claims **%d repairs** and **%d quick effects**. Already owned **%d**. Deferred **%d**. Missing agent verdicts at planning **%d**.\n\n",
		len(plan.Repairs.Include), len(plan.Effects.Include), plan.AlreadyOwned, plan.Deferred, plan.MissingVerdict)
}

func writeFindingRoutes(w *strings.Builder, report ledger.MonitorReport) {
	if report.Scan == nil || report.Scan.ScanResult.Inventory.Digest == "" {
		return
	}

	fmt.Fprintf(w, "### Findings and routes\n\n%d findings from complete repository observations.\n\n", report.FindingCount)

	if report.FindingCount > len(report.Findings) {
		path := "/" + databranch.ScanObservationsPath(report.Scan.Run.ID, report.Scan.Run.Attempt)
		fmt.Fprintf(w, "Showing %d findings. [Read the archived observations](%s).\n\n", len(report.Findings), reportDataURL(report, "blob", path))
	}

	if len(report.Findings) == 0 {
		return
	}

	w.WriteString("| Finding | Deterministic assessment | Claim and owner |\n| --- | --- | --- |\n")

	for _, row := range report.Findings {
		finding := reportText(row.Finding.Repository + " · " + row.Finding.Summary)
		if row.Finding.SourceURL != "" {
			finding = fmt.Sprintf("[%s](<%s>)", finding, row.Finding.SourceURL)
		}

		assessments := make([]string, 0, len(row.Classifications))
		for _, classification := range row.Classifications {
			assessments = append(assessments, reportText(string(classification.Disposition)+". "+classification.Summary))
		}

		owners := make([]string, 0, len(row.Operations))
		for _, item := range row.Operations {
			owners = append(owners, fmt.Sprintf("[%s › %s](%s)", claimRoute(item), item.ID, monitorRunURL(item.Owner.Run)))
		}

		fmt.Fprintf(w, "| %s | %s | %s |\n", finding, reportItems(assessments, "No deterministic assessment"), reportItems(owners, "No new claim recorded"))
	}

	w.WriteString("\n")
}

func writeOperationOutcomes(w *strings.Builder, report ledger.MonitorReport, dashboardURL string) {
	w.WriteString("### Owned operation outcomes\n\n")

	if len(report.Operations) == 0 {
		w.WriteString("No operations are owned by this run.\n\n")

		return
	}

	w.WriteString("| Repository | Operation | Published outcome |\n| --- | --- | --- |\n")

	for _, item := range report.Operations {
		outcome := "No terminal result published"
		if item.Outcome != "" {
			outcome = reportText(string(item.Outcome) + ". " + item.Reason)
		}

		if verdict := item.ClassificationResult; verdict != nil {
			outcome += " Verdict: " + reportText(string(verdict.Disposition))
		}

		source := item.Owner.Run

		label := string(item.Kind)
		if item.Kind == operation.KindApply {
			label = "effect"
		}

		var staging bool
		for _, phase := range item.Phases {
			staging = staging || phase.Step == "staging"
			if phase.Step != "staging" && item.Owner.Owns(phase.Run) && (phase.Run.Attempt > source.Attempt ||
				(phase.Run.Attempt == source.Attempt && phase.Run.JobID > 0)) {
				source = phase.Run
			}
		}

		link := monitorRunURL(report.LinkedJob(source, label+" ["+item.ID+"]"))
		fmt.Fprintf(w, "| %s | [%s › %s](%s)%s | %s",
			item.Subject.Repository, claimRoute(item), item.ID, link, reportEvidenceLink(report, item, dashboardURL), outcome)

		for _, phase := range report.Receipts[item.ID] {
			w.WriteString(committedPhaseLink(report, phase))
			staging = staging && phase.Receipt.Handoff.Phase != databranch.PhaseStage
		}

		if staging {
			w.WriteString(" · Staging outcome unconfirmed")
		}

		w.WriteString(" |\n")
	}

	w.WriteString("\n")
}

func committedPhaseLink(report ledger.MonitorReport, phase ledger.MonitorPhaseReceipt) string {
	receipt := phase.Receipt

	label := string(receipt.Handoff.Phase) + " receipt"
	job := ""

	if receipt.Handoff.Phase == databranch.PhaseStage {
		label = "Staging " + string(receipt.Outcome)
		run := report.Run
		run.Attempt = receipt.Handoff.RunAttempt

		link := report.LinkedJob(run, "Stage ["+receipt.Handoff.OperationID+"]")
		if link.JobID > 0 {
			job = fmt.Sprintf(" ([job](%s))", monitorRunURL(link))
		}
	}

	return fmt.Sprintf(" · [%s](%s)%s", reportText(label), reportDataURL(report, "blob", "/"+phase.Path), job)
}

func writeStagedProposals(w *strings.Builder, report ledger.MonitorReport, dashboardURL string) {
	if len(report.Proposals) == 0 {
		return
	}

	w.WriteString("### Staged proposals\n\n")

	for _, item := range report.Proposals {
		review := item.Review
		compare := fmt.Sprintf("https://github.com/%s/compare/%s...%s", review.StagingRepository, review.BaseSHA, review.StagingCommitSHA)
		fmt.Fprintf(w, "- %s · %s · [exact fork compare](%s)%s\n",
			item.Repository, reportText(string(item.State)), compare, dashboardOperationLink(dashboardURL, item.OperationID, report.DataSHA))
	}

	w.WriteString("\n")
}

func reportEvidenceLink(report ledger.MonitorReport, item databranch.Operation, dashboardURL string) string {
	if link := dashboardOperationLink(dashboardURL, item.ID, report.DataSHA); link != "" {
		return link
	}

	for _, evidence := range item.PublicEvidence {
		if evidence.Ref.Kind == operation.PublicEvidencePatch {
			path := databranch.EvidencePath(item.ID, evidence.EventID, evidence.Member)

			return fmt.Sprintf(" · [validated patch](%s)", reportDataURL(report, "blob", "/"+path))
		}
	}

	return ""
}

func reportDataURL(report ledger.MonitorReport, kind, path string) string {
	return fmt.Sprintf("https://github.com/%s/%s/%s%s", report.Run.Repository, kind, report.DataSHA, path)
}

func dashboardOperationLink(base, id, sha string) string {
	target, err := url.Parse(base)
	if err != nil || target.Host == "" || target.User != nil || (target.Scheme != "https" && target.Scheme != "http") ||
		target.RawQuery != "" || target.Fragment != "" || !operation.ValidIdentifier(id) {
		return ""
	}

	target = target.JoinPath("workflows", "operations", id)
	target.RawQuery = url.Values{"revision": {sha}}.Encode()

	return fmt.Sprintf(" · [dashboard evidence](<%s>)", target)
}

func claimRoute(item databranch.Operation) string {
	if item.Intent != nil && item.Kind == operation.KindApply {
		return reportText(string(item.Intent.Action))
	}

	return reportText(string(item.Kind))
}

func monitorRunURL(run operation.Run) string {
	path := fmt.Sprintf("https://github.com/%s/actions/runs/%d", run.Repository, run.ID)
	if run.JobID > 0 {
		return fmt.Sprintf("%s/job/%d", path, run.JobID)
	}

	return fmt.Sprintf("%s/attempts/%d", path, run.Attempt)
}

func reportTime(at time.Time) string {
	if at.IsZero() {
		return "—"
	}

	return at.UTC().Format(time.RFC3339)
}

func reportItems(items []string, empty string) string {
	if len(items) == 0 {
		return empty
	}

	return strings.Join(items, "<br>")
}

var reportEscape = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", "|", "&#124;", "[", "&#91;", "]", "&#93;",
	"`", "&#96;", "\n", " ", "\r", " ", "*", "&#42;", "_", "&#95;",
)

func reportText(value string) string { return reportEscape.Replace(value) }
