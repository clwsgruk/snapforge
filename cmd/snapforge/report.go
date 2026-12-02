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
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

var errUnverifiedReport = errors.New("monitor report requires a verified publisher data head")

func newMonitorReportCommand(dependencies workerDependencies) *cobra.Command {
	var (
		actions      *actionsContext
		scanAttempt  int
		dashboardURL string
	)

	command := &cobra.Command{
		Use: "report-monitor", Short: "Read and report the committed outcomes for one monitor run", Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			run, err := actions.run(command)
			if err != nil {
				return err
			}

			return runMonitorReport(command, dependencies, run, scanAttempt, dashboardURL)
		},
	}
	actions = bindRunFlags(command, operation.MonitorWorkflow, "", 1)
	command.Flags().IntVar(&scanAttempt, "scan-attempt", 0, "Producing scan attempt; zero indicates no scan handoff")
	command.Flags().StringVar(&dashboardURL, "dashboard-url", os.Getenv("SNAPFORGE_DASHBOARD_URL"), "Dashboard base URL for operation evidence links")

	return command
}

func runMonitorReport(command *cobra.Command, dependencies workerDependencies, run operation.Run, scanAttempt int, dashboardURL string) error {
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

	report, err := ledger.ReadMonitorReport(run, scanAttempt, revision.SHA, revision.Dashboard, func(path string) ([]byte, error) {
		data, err := client.RawContents(ctx, run.Repository, path, revision.SHA)
		if failure, ok := errors.AsType[*api.HTTPError](err); ok && failure.StatusCode == http.StatusNotFound {
			return nil, nil
		}

		return data, err
	})
	if err != nil {
		return err
	}

	var summary strings.Builder
	writeMonitorReport(&summary, report, dashboardURL)

	if _, err := io.WriteString(command.OutOrStdout(), summary.String()); err != nil {
		return err
	}

	return workerprocess.AppendGitHubSummary(summary.String())
}

func writeMonitorReport(w *strings.Builder, report ledger.MonitorReport, dashboardURL string) {
	heading := fmt.Sprintf("### [Verified data revision](https://github.com/%s/tree/%s)\n\n", report.Run.Repository, report.DataSHA)
	w.WriteString(heading)
	writeScanCoverage(w, report.Scan, report.ScanAccepted)
	writePlanCounts(w, report.Plan)
	writeFindingRoutes(w, report)
	writeOperationOutcomes(w, report, dashboardURL)
	writeStagedProposals(w, report, dashboardURL)
}

func writeScanCoverage(w *strings.Builder, event *operation.Envelope, accepted bool) {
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

	if !accepted {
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

func writePlanCounts(w *strings.Builder, plan *ledger.MonitorPlan) {
	if plan == nil {
		w.WriteString("### Remediation plan\n\nNo durable plan was found for this run.\n\n")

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
		fmt.Fprintf(w, "Showing %d findings. [Read the archived observations](https://github.com/%s/tree/%s/scans/%s/result/attempt-%d).\n\n",
			len(report.Findings), report.Run.Repository, report.DataSHA, report.Scan.ScanResult.ID, report.Scan.Run.Attempt)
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

		var outcomeSb214 strings.Builder

		for _, phase := range item.Phases {
			if item.Owner.Owns(phase.Run) && (phase.Run.Attempt > source.Attempt ||
				(phase.Run.Attempt == source.Attempt && phase.Run.JobID > 0)) {
				source = phase.Run
			}

			if phase.Step == "staging" {
				outcomeSb214.WriteString(" · Staging " + reportText(string(phase.Status)))
			}
		}

		outcome += outcomeSb214.String()

		var outcomeSb245 strings.Builder
		for _, phase := range report.Receipts[item.ID] {
			outcomeSb245.WriteString(committedPhaseLink(report, phase))
		}

		outcome += outcomeSb245.String()

		link := monitorRunURL(source)
		fmt.Fprintf(w, "| %s | [%s › %s](%s)%s | %s |\n",
			item.Subject.Repository, claimRoute(item), item.ID, link, reportEvidenceLink(report, item, dashboardURL), outcome)
	}

	w.WriteString("\n")
}

func committedPhaseLink(report ledger.MonitorReport, phase ledger.MonitorPhaseReceipt) string {
	receipt := phase.Receipt

	label := string(receipt.Handoff.Phase) + " receipt"
	if receipt.Handoff.Phase == ledger.PhaseStage {
		label = "Staging " + string(receipt.Outcome)
	}

	return fmt.Sprintf(" · [%s](https://github.com/%s/blob/%s/%s)", reportText(label), report.Run.Repository, report.DataSHA, phase.Path)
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
			item.Repository, reportText(string(item.State)), compare, dashboardOperationLink(dashboardURL, item.OperationID))
	}

	w.WriteString("\n")
}

func reportEvidenceLink(report ledger.MonitorReport, item snapshot.Operation, dashboardURL string) string {
	if link := dashboardOperationLink(dashboardURL, item.ID); link != "" {
		return link
	}

	for _, evidence := range item.PublicEvidence {
		if evidence.Ref.Kind == operation.PublicEvidencePatch {
			path := operation.EvidencePath(item.ID, evidence.EventID, evidence.Member)

			return fmt.Sprintf(" · [validated patch](https://github.com/%s/blob/%s/%s)", report.Run.Repository, report.DataSHA, path)
		}
	}

	return ""
}

func dashboardOperationLink(base, id string) string {
	target, err := url.Parse(base)
	if err != nil || target.Host == "" || target.User != nil || (target.Scheme != "https" && target.Scheme != "http") ||
		target.RawQuery != "" || target.Fragment != "" || !operation.ValidIdentifier(id) {
		return ""
	}

	return fmt.Sprintf(" · [dashboard evidence](<%s>)", target.JoinPath("workflows", "operations", id))
}

func claimRoute(item snapshot.Operation) string {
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
