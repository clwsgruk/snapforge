import { repositoryName } from "@monitor/lib/repository";

type ExecutionPresentation = {
  title: string;
  description: string;
};

const runDescriptions: Record<string, ExecutionPresentation> = {
  "maintenance.discovery": {
    title: "Discover repositories",
    description: "Reads the inventory and starts an inspection for each repository.",
  },
  "maintenance.scheduled-discovery": {
    title: "Run scheduled discovery",
    description: "Starts the regular inventory scan from the DBOS cron schedule.",
  },
  "maintenance.snapcraft-cleanup": {
    title: "Clean up Snapcraft containers",
    description: "Removes old stopped Snapcraft build containers left by interrupted validation runs.",
  },
  "repository-scan": {
    title: "Repository activity",
    description: "Summarizes this repository inspection and any follow-up work it started.",
  },
  finding: {
    title: "Handle finding",
    description: "Classifies one observed problem and coordinates its next maintenance action.",
  },
  "automatic-rerun": {
    title: "Rerun failed jobs",
    description: "Requests the single automatic retry allowed for a transient GitHub failure.",
  },
  "github-fyi": {
    title: "Check GitHub FYI",
    description: "Checks whether an FYI mention is enabled and needed before attempting a comment.",
  },
  remediation: {
    title: "Coordinate remediation",
    description: "Coordinates agent work, snap validation, staging, and approval for one finding.",
  },
  "agent-remediation": {
    title: "Generate proposed fix",
    description: "Invokes the configured coding agent in its isolated container.",
  },
  "snap-validation": {
    title: "Build and test snap",
    description: "Builds the changed snap and runs its validation commands.",
  },
};

const stepDescriptions: Record<string, ExecutionPresentation> = {
  "discover-tokenator-repositories": {
    title: "Read repository inventory",
    description: "Loads the repositories managed by Snapforge from tokenator.",
  },
  "collect-expired-artifacts": {
    title: "Clean up expired artifacts",
    description: "Removes execution artifacts whose retention period has elapsed.",
  },
  "remove-stale-snapcraft-containers": {
    title: "Remove stale build containers",
    description: "Checks the Snapcraft LXD project and deletes old stopped build instances.",
  },
  "collect-repository": {
    title: "Collect repository state",
    description: "Checks GitHub Actions, issues, pull requests, and repository settings.",
  },
  "publish-repository-findings": {
    title: "Publish repository findings",
    description: "Records any issues found during this repository inspection.",
  },
  "maintenance.finding": {
    title: "Classify detected issue",
    description: "Classifies the issue and starts the appropriate follow-up work.",
  },
  "classify-finding": {
    title: "Classify finding",
    description: "Runs the matching classifiers and records the selected disposition.",
  },
  "queue-classification-review": {
    title: "Request classification decision",
    description: "Adds an operator decision when classification is not authoritative.",
  },
  "record-human-classification": {
    title: "Record operator classification",
    description: "Persists the operator's decision as the authoritative classification.",
  },
  "queue-blocked-notification": {
    title: "Queue blocked-failure notice",
    description: "Adds an acknowledgement item for a failure blocked outside the repository.",
  },
  "participation-aware-fyi": {
    title: "Check and send FYI",
    description: "Mentions the operator only when they are not already participating on GitHub.",
  },
  "rerun-failed-jobs": {
    title: "Rerun failed GitHub jobs",
    description: "Requests one retry of the failed jobs in the original GitHub Actions run.",
  },
  "rerun-github-workflow": {
    title: "Re-run GitHub workflow",
    description: "Requests an operator-approved rerun of every job in the failed or cancelled GitHub Actions run.",
  },
  "resolve-remediation-base": {
    title: "Resolve remediation base",
    description: "Pins the exact source revision the proposed fix will be based on.",
  },
  "invoke-remediation-agent": {
    title: "Invoke remediation agent",
    description: "Runs the configured coding agent and collects its proposed patch.",
  },
  "build-and-test-snap": {
    title: "Build and test snap",
    description: "Builds the proposed snap and runs the repository's snap tests.",
  },
  "submit-approved-pull-request": {
    title: "Open approved pull request",
    description: "Submits the staged change to GitHub after explicit operator approval.",
  },
  "maintenance.agent-remediation": {
    title: "Start remediation agent run",
    description: "Delegates patch generation to a child Snapforge run.",
  },
  "maintenance.snap-validation": {
    title: "Start snap validation run",
    description: "Delegates the build and test work to a child Snapforge run.",
  },
  "maintenance.rerun": {
    title: "Rerun failed GitHub jobs",
    description: "Retries the jobs from the original failed GitHub Actions run.",
  },
};

const humanize = (value: string): string => {
  const words = value.replace(/^maintenance[.-]/, "").replaceAll(/[._-]+/g, " ");

  return words.length === 0 ? "Run maintenance work" : words[0].toUpperCase() + words.slice(1);
};

export const describeExecution = (kind: string): ExecutionPresentation =>
  runDescriptions[kind] ?? {
    title: humanize(kind),
    description: `Executes the durable ${kind} workflow for this repository.`,
  };

export const executionOutcomeText = (execution: { kind: string; outcome?: string; status: string }): string => {
  if (execution.kind === "github-fyi") {
    if (execution.outcome === "disabled") return "skipped — GitHub writes were disabled";

    if (execution.outcome === "not-needed") return "not needed";

    if (execution.outcome === "comment-sent") return "comment sent";

    if (execution.status === "succeeded") return "check complete";
  }

  if (execution.outcome) return humanize(execution.outcome).toLowerCase();

  return execution.status === "running" ? "in progress" : execution.status;
};

export const describeExecutionScope = (kind: string, repository: string): string => {
  if (repository) return repositoryName(repository);

  if (kind === "maintenance.scheduled-discovery") return "Scheduled discovery";

  if (kind === "maintenance.snapcraft-cleanup") return "Host cleanup";

  return "Harness";
};

export const describeStep = (name: string): ExecutionPresentation => {
  const known = stepDescriptions[name];

  if (known) return known;

  if (/^stage-remediation-\d+$/.test(name)) {
    return { title: "Stage proposed fix", description: "Commits the patch to a branch in the operator-owned fork." };
  }

  if (/^persist-agent-artifacts-\d+$/.test(name)) {
    return { title: "Store agent artifacts", description: "Stores the patch and agent log outside the DBOS journal." };
  }

  if (/^persist-validation-\d+$/.test(name)) {
    return {
      title: "Store validation evidence",
      description: "Stores validation results and command logs for review.",
    };
  }

  if (/^queue-remediation-approval-\d+$/.test(name)) {
    return {
      title: "Request pull request approval",
      description: "Queues the validated proposal for operator approval.",
    };
  }

  if (/^persist-no-change-remediation-\d+$/.test(name)) {
    return { title: "Record no-change result", description: "Preserves the agent result when no patch was produced." };
  }

  return { title: humanize(name), description: `Executes the durable ${name} step.` };
};
