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

export type AuditEntry = {
  id: number;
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

export type ApprovalReview = {
  summary: string;
  failure_url?: string;
  compare_url: string;
  branch_url: string;
  base_commit_url: string;
  staged_commit_url: string;
  base_sha: string;
  staging_commit_sha: string;
  staging_repository: string;
  staging_branch: string;
};

export type Execution = {
  id: string;
  parent_id?: string;
  kind: string;
  repository: string;
  finding_id?: string;
  retry_of?: string;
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

export type SnapshotSchedule = {
  cron: string;
  label: string;
  overdue_after_seconds: number;
};

export type RepositoryCoverage = {
  repository: string;
  collected_at?: string;
  scan_id?: string;
  stale: boolean;
};

export type OperationRun = {
  repository: string;
  workflow: string;
  run_id: number;
  run_attempt: number;
  job_id?: number;
};

export type OperationPhase = {
  name: string;
  job: string;
  step?: string;
  status: string;
  run: OperationRun;
  iteration?: number;
  started_at?: string;
  completed_at?: string;
};

export type OperationEvidence = {
  name: string;
  kind?: string;
  digest: string;
  run_id: number;
  run_attempt: number;
  artifact_id?: number;
  expires_at: string;
  redacted: boolean;
};

export type OperationAttempt = {
  iteration: number;
  status: string;
  failed_validator?: string;
  diagnostic?: string;
  patch_digest?: string;
  validations?: Array<{ name: string; status: string }>;
  usage?: { model?: string; input_tokens: number; output_tokens: number; runner_seconds: number };
  started_at?: string;
  completed_at?: string;
  evidence?: OperationEvidence[];
};

export type OperationReceipt = {
  effect: string;
  repository: string;
  url?: string;
  number?: number;
  target_run?: { repository: string; run_id: number; run_attempt: number };
  recorded_at: string;
};

export type BranchMeasurement = {
  measured_at: string;
  measure: {
    tree_bytes: number;
    dashboard_bytes: number;
    reachable_history_bytes: number;
    weekly_growth_bytes: number;
    file_count: number;
    commit_count: number;
    snapshot_fetch_ms: number;
  };
  snapshot_over_limit: boolean;
  history_over_limit: boolean;
};

export type SnapshotOperation = {
  id: string;
  kind: "scan" | "classify" | "repair" | "decision" | "apply" | "sweep" | "measure";
  status: string;
  outcome?: string;
  reason?: string;
  label: string;
  subject?: { repository?: string; finding_id?: string; proposal_id?: string; action_id?: string };
  lineage?: { parent_operation_id?: string; retry_of?: string };
  request_id?: string;
  intent?: { action: OperatorControlAction; subject_id: string; expected_binding?: string };
  created_at: string;
  updated_at: string;
  completed_at?: string;
  operator_retry_allowed: boolean;
  budget?: { max_iterations: number; used_iterations: number };
  phases: OperationPhase[];
  attempts?: OperationAttempt[];
  receipts?: OperationReceipt[];
  evidence?: OperationEvidence[];
};

export type SnapshotProposalReview = {
  base_sha: string;
  staging_repository: string;
  staging_branch: string;
  staging_commit_sha: string;
  patch_digest: string;
  failure_url?: string;
};

export type PendingSnapshotAction = {
  id: string;
  kind: string;
  repository: string;
  finding_id?: string;
  operation_id?: string;
  proposal_id?: string;
  title: string;
  summary: string;
  state: "pending" | "submitted" | "approved" | "rejected" | "revision-requested" | "acknowledged" | "invalidated";
  request_id?: string;
  submitted_at?: string;
  binding_hash: string;
  created_at: string;
  expires_at?: string;
  evidence_stale?: boolean;
  review?: SnapshotProposalReview;
  effect?: {
    run?: { repository: string; run_id: number; run_attempt: number };
    head_sha?: string;
    issue_number?: number;
    issue_kind?: "issue" | "pull-request";
  };
};

export type SnapshotControl = {
  action: OperatorControlAction;
  subject_id?: string;
  binding_hash?: string;
  enabled: boolean;
  reason?: string;
};

export type OperatorControlAction =
  | "scan-now"
  | "approve"
  | "reject"
  | "revise"
  | "retry"
  | "rerun"
  | "cancel"
  | "notify";

export type Dashboard = {
  schema_version: number;
  application_version: string;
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
  audit_log: AuditEntry[];
  findings?: Finding[];
  classification_history?: ClassificationRevision[];
  action_items?: ActionItem[];
  action_source_urls?: Record<string, string>;
  approval_reviews?: Record<string, ApprovalReview>;
  executions?: Execution[];
  snapshot_schema_version?: string;
  snapshot_generated_at?: string;
  data_sha?: string;
  controller_repository?: string;
  schedule?: SnapshotSchedule;
  scan_overdue?: boolean;
  latest_measurement?: BranchMeasurement;
  coverage?: RepositoryCoverage[];
  operations?: SnapshotOperation[];
  pending_actions?: PendingSnapshotAction[];
  allowed_controls?: SnapshotControl[];
  trusted?: boolean;
  trust_warning?: string;
  stale?: boolean;
  fetch_error?: string;
  mutations_enabled?: boolean;
  writes_enabled?: boolean;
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
    health: "starting" | "healthy" | "attention" | "degraded";
  };
};

export type ConfigurationSetting = {
  key: string;
  section: "harness" | "agent" | "tokenator";
  label: string;
  description: string;
  type: "boolean" | "integer" | "duration" | "string";
  baseline: unknown;
  override?: unknown;
  effective: unknown;
  editable: boolean;
};

export type ConfigurationSnapshot = {
  revision: number;
  settings: ConfigurationSetting[];
  csrf_token?: string;
  recovery_error?: string;
};
