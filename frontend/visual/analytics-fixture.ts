import type { Evaluation, Match, MatchDetail, MatchPage, Overview } from "@monitor/views/analytics/analytics-types";

const match: Match = {
  id: 1,
  classifier: "external-transport",
  family: "external-service",
  producer: "deterministic",
  disposition: "transient",
  confidence: 0.95,
  role: "representative",
  summary: "A remote dependency download failed with a transport error.",
  evidence: ["curl: (28) Failed to connect to archive.ubuntu.com port 443: Connection timed out"],
  references: [{ Kind: "log", Line: 41, Segment: 1, Annotation: 0 }],
  recovery: "",
  validation: [],
};

const evaluation: Evaluation = {
  id: "example-evaluation",
  attempt: {
    id: "example-attempt",
    repository: "snapcrafters/audacity",
    run_id: 12345,
    run_attempt: 2,
    job_id: "67890",
    job_name: "Build snap (arm64)",
    head_sha: "a1b2c3d4e5f67890123456789012345678901234",
    workflow_path: ".github/workflows/release-to-candidate.yml",
    job_url: "https://github.com/snapcrafters/audacity/actions/runs/12345/job/67890",
    attempt_url: "https://github.com/snapcrafters/audacity/actions/runs/12345/attempts/2",
    failed_at: "2026-09-18T09:12:00Z",
    time_source: "job-completed-at",
  },
  policy_revision: "triage-v14",
  application_revision: "example",
  evidence_version: 1,
  digest: "97b4a265c4dd1978d57ad4359cbd948015ac83f1c48d4339e73b8e65831d5587",
  origin: "live",
  profile: "rules",
  recorded_at: "2026-09-18T10:00:00Z",
  execution_id: "finding:example:2:observe:triage-v14",
  complete: true,
  incomplete_reasons: [],
  excluded_reason: "",
  status: "ok",
  job_decision: {
    ClassifierID: "external-transport",
    Disposition: "transient",
    Summary: match.summary,
    Authoritative: true,
    ReviewRequired: false,
    Recovery: "",
    Constraints: [""],
  },
  run_decision: {
    ClassifierID: "job-consensus",
    Disposition: "transient",
    Summary: "All failed jobs agree: transient.",
    Authoritative: true,
    ReviewRequired: false,
    Recovery: "",
    Constraints: [""],
  },
  input: {
    lines: [
      "curl https://archive.ubuntu.com/ubuntu?redacted",
      match.evidence[0],
      "<script>alert('untrusted log')</script>",
    ],
    annotations: ["Process completed with exit code 28."],
    line_sources: [
      { line: 40, segment: 1 },
      { line: 41, segment: 1 },
      { line: 87, segment: 2 },
    ],
  },
  input_expired: false,
  redacted: true,
  matches: [match],
};

export const analyticsDetail: MatchDetail = { match_id: 1, evaluation, history: [evaluation] };
export const analyticsPage: MatchPage = {
  as_of: 42,
  next_cursor: 0,
  items: [
    {
      ...match,
      attempt: evaluation.attempt,
      evaluation_id: evaluation.id,
      policy_revision: "triage-v14",
      origin: "live",
      complete: true,
      recorded_at: evaluation.recorded_at,
    },
    {
      ...match,
      id: 2,
      classifier: "github-platform",
      evidence: ["The runner has received a shutdown signal."],
      attempt: { ...evaluation.attempt, repository: "snapcrafters/obs-studio", job_name: "Build snap (amd64)" },
      evaluation_id: "other",
      policy_revision: "triage-v14",
      origin: "live",
      complete: false,
      recorded_at: evaluation.recorded_at,
    },
  ],
};
export const analyticsOverview: Overview = {
  as_of: 42,
  matches: 99,
  jobs: 87,
  repositories: 7,
  incomplete: 5,
  days: Array.from({ length: 30 }, (_, index) => {
    const day = new Date(Date.UTC(2026, 7, 20 + index)).toISOString().slice(0, 10);

    return { key: day, jobs: (index * 7) % 11, matches: ((index * 7) % 11) + 1 };
  }),
  classifiers: [
    { key: "external-transport", matches: 48, jobs: 48 },
    { key: "github-platform", matches: 29, jobs: 29 },
    { key: "snapcraft-service", matches: 22, jobs: 22 },
  ],
  repository_facets: ["snapcrafters/audacity", "snapcrafters/obs-studio"],
  classifier_facets: ["external-transport", "github-platform", "snapcraft-service", "retired-rule"],
  policies: [{ key: "triage-v14", matches: 99, jobs: 87 }],
  coverage: [
    {
      key: "history:snapcrafters/audacity",
      repository: "snapcrafters/audacity",
      status: "partial",
      since: "2026-09-11T00:00:00Z",
      through: "2026-09-18T10:00:00Z",
      error: "A historical job log has expired; this period is not a complete census.",
      skipped: 0,
    },
  ],
};
