export type Attempt = {
  id: string;
  repository: string;
  run_id: number;
  run_attempt: number;
  job_id: string;
  job_name: string;
  head_sha: string;
  workflow_path: string;
  job_url: string;
  attempt_url: string;
  failed_at: string;
  time_source: string;
};

export type Match = {
  id: number;
  classifier: string;
  family: string;
  producer: string;
  disposition: string;
  confidence: number;
  role: string;
  summary: string;
  evidence: string[];
  references: { Kind: string; Line: number; Segment: number; Annotation: number }[] | null;
  recovery: string;
  validation: string[] | null;
};

export type MatchRow = Match & {
  attempt: Attempt;
  evaluation_id: string;
  policy_revision: string;
  origin: string;
  complete: boolean;
  recorded_at: string;
};

export type Group = { key: string; matches: number; jobs: number };
export type Coverage = {
  key: string;
  repository: string;
  status: string;
  since: string;
  through: string;
  error?: string;
  skipped: number;
};
export type Overview = {
  health?: {
    unmatched_jobs: number;
    excluded_jobs: number;
    failed_evaluations: number;
    recent_errors: Evaluation[];
  };
  as_of: number;
  matches: number;
  jobs: number;
  repositories: number;
  incomplete: number;
  days: Group[];
  classifiers: Group[];
  repository_facets: string[];
  classifier_facets: string[];
  policies: Group[];
  coverage: Coverage[];
};
export type MatchPage = { as_of: number; items: MatchRow[]; next_cursor: number };
export type Decision = {
  ClassifierID: string;
  Disposition: string;
  Summary: string;
  Authoritative: boolean;
  ReviewRequired: boolean;
  Recovery: string;
  Constraints: string[] | null;
};
export type Evaluation = {
  id: string;
  attempt: Attempt;
  policy_revision: string;
  application_revision: string;
  evidence_version: number;
  digest: string;
  origin: string;
  profile: string;
  recorded_at: string;
  execution_id: string;
  complete: boolean;
  incomplete_reasons: string[];
  excluded_reason: string;
  status: string;
  error?: string;
  job_decision: Decision;
  run_decision: Decision;
  input: {
    lines: string[] | null;
    annotations: string[] | null;
    line_sources: { line: number; segment: number }[] | null;
  } | null;
  input_expired: boolean;
  redacted: boolean;
  matches: Match[];
};
export type MatchDetail = { match_id: number; evaluation: Evaluation; history: Evaluation[] };
