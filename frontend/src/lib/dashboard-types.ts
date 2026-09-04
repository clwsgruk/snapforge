export type WorkflowRun = {
  repo: string;
  id: number;
  name: string;
  display_title?: string;
  path?: string;
  role: string;
  status?: string;
  conclusion?: string;
  run_attempt?: number;
  created_at?: string;
  updated_at?: string;
  html_url?: string;
  first_observed_at?: string;
  first_failed_at?: string;
  failure_streak?: number;
};

export type Workflow = {
  repo: string;
  name: string;
  path: string;
  expected_path?: string;
  role?: string;
  state: string;
  html_url?: string;
};

export type PullRequest = {
  repo: string;
  number: number;
  title: string;
  url: string;
  baseRefName?: string;
  headRefName?: string;
  isDraft?: boolean;
  updatedAt?: string;
};

export type Issue = {
  repo: string;
  number: number;
  title: string;
  url: string;
  createdAt?: string;
  updatedAt?: string;
};

export type Classification = {
  repo: string;
  run_url: string;
  workflow_role: string;
  root_cause_summary: string;
  class: string;
  confidence: string;
  recommended_action: string;
  safe_to_automate: boolean;
  evidence: string[];
  needs_human: boolean;
};

export type Action = {
  repo: string;
  action: string;
  status: string;
  workflow_role?: string;
  recorded_at?: string;
  run_url?: string;
  message?: string;
};

export type AuditEntry = {
  id: number;
  cycle_id?: number;
  recorded_at: string;
  repo: string;
  action: string;
  mode: string;
  status: string;
  dedupe_key?: string;
  url?: string;
  issue_number?: string;
  pr_number?: string;
  error_code?: string;
  reason?: string;
};

export type Finding = {
  id: string;
  repository: string;
  kind: string;
  status: "open" | "resolved" | "superseded";
  summary: string;
  source_url?: string;
  first_seen_at: string;
  last_seen_at: string;
};

export type ClassificationRevision = {
  id: string;
  finding_id: string;
  repository: string;
  revision: number;
  classifier_id: string;
  disposition: "transient" | "non-transient" | "blocked" | "unknown";
  confidence: number;
  summary: string;
  evidence: string[];
  authoritative: boolean;
  created_at: string;
};

export type ActionItem = {
  id: string;
  kind: string;
  repository: string;
  finding_id?: string;
  execution_id?: string;
  proposal_id?: string;
  title: string;
  summary: string;
  state: "pending" | "approved" | "rejected" | "revision-requested" | "acknowledged" | "invalidated";
  binding_hash: string;
  nonce: string;
  created_at: string;
  expires_at?: string;
};

export type Execution = {
  id: string;
  parent_id?: string;
  kind: string;
  repository: string;
  finding_id?: string;
  status: "queued" | "running" | "retrying" | "succeeded" | "failed" | "cancelled" | "unknown";
  attempts: number;
  created_at: string;
  updated_at: string;
  started_at?: string;
  completed_at?: string;
  error?: string;
  queue?: string;
  schedule_name?: string;
  outcome?: string;
  disposition?: string;
};

export type ExecutionStep = {
  id: number;
  name: string;
  output?: unknown;
  child_execution_id?: string;
  started_at?: string;
  completed_at?: string;
  error?: string;
};

export type ExecutionArtifact = {
  id: string;
  kind: "patch" | "agent-log" | "validation-log";
  label: string;
  size: number;
  created_at: string;
  url: string;
  repository?: string;
  execution_id?: string;
  summary?: string;
  disposition?: string;
};

export type ExecutionDetail = Execution & {
  workflow_name: string;
  executor_id?: string;
  application_version?: string;
  github_run?: GitHubRun;
  steps: ExecutionStep[];
  artifacts?: ExecutionArtifact[];
  related_artifacts?: ExecutionArtifact[];
};

export type GitHubRun = {
  id: number;
  name?: string;
  url?: string;
  triggering_attempt: number;
  current_attempt: number;
  rerun_count: number;
  requested?: boolean;
  requested_attempt?: number;
  status?: string;
  conclusion?: string;
  updated_at?: string;
  refreshed_at?: string;
};

export type ExecutionRun = {
  root: Execution;
  executions: Execution[];
  status: "in-flight" | "failed" | "completed" | "cancelled" | "unknown";
  artifacts: ExecutionArtifact[];
};

export type ExecutionPage = {
  latest?: ExecutionRun;
  runs: ExecutionRun[];
  page: number;
  page_size: number;
  has_previous: boolean;
  has_next: boolean;
};

export type ActionEvent = {
  id: number;
  occurred_at: string;
  action: string;
  actor_type: "snapforge" | "operator";
  actor_identity: string;
  execution_id: string;
  repository?: string;
  branch?: string;
  commit_sha?: string;
  external_url?: string;
  external_label?: string;
};

export type ActionEventPage = {
  events: ActionEvent[];
  page: number;
  page_size: number;
  has_previous: boolean;
  has_next: boolean;
  facets: {
    repositories: string[];
    actions: string[];
    actors: string[];
  };
};

export type Dashboard = {
  schema_version: number;
  collected_at: string;
  repository_source: string;
  repositories: string[];
  failed_runs: WorkflowRun[];
  in_progress_runs: WorkflowRun[];
  disabled_workflows: Workflow[];
  workflow_filename_drift: Workflow[];
  pull_requests: PullRequest[];
  testing_issues: Issue[];
  config_errors: Array<{ source?: string; scope?: string; message: string; url?: string }>;
  classifications: Classification[];
  actions: Action[];
  audit_log: AuditEntry[];
  findings?: Finding[];
  classification_history?: ClassificationRevision[];
  action_items?: ActionItem[];
  executions?: Execution[];
  csrf_token?: string;
  configuration: Record<string, string | number | boolean | null>;
  monitor: {
    running: boolean;
    last_started?: string;
    last_finished?: string;
    last_error?: string;
    last_cycle?: string;
  };
  summary: {
    repository_count: number;
    failed_count: number;
    in_progress_count: number;
    needs_review_count: number;
    health: "healthy" | "attention" | "degraded";
  };
};
