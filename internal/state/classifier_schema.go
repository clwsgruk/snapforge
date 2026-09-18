package state

var classifierSchema = []string{
	`CREATE TABLE IF NOT EXISTS analytics_completed_attempts (
		repository TEXT NOT NULL, run_id INTEGER NOT NULL, run_attempt INTEGER NOT NULL,
		policy_revision TEXT NOT NULL,
		PRIMARY KEY(repository,run_id,run_attempt,policy_revision))`,
	`CREATE TABLE IF NOT EXISTS failure_attempts (
 id TEXT PRIMARY KEY, repository TEXT NOT NULL, failed_at TEXT NOT NULL,
 payload TEXT NOT NULL CHECK(json_valid(payload)))`,
	`CREATE INDEX IF NOT EXISTS failure_attempts_repository_time ON failure_attempts(repository,failed_at,id)`,
	`CREATE INDEX IF NOT EXISTS failure_attempts_time ON failure_attempts(failed_at,id)`,
	`CREATE TABLE IF NOT EXISTS classifier_evaluations (
 sequence INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL UNIQUE,
 attempt_id TEXT NOT NULL REFERENCES failure_attempts(id), origin TEXT NOT NULL,
 scope TEXT NOT NULL, canonical INTEGER NOT NULL, status TEXT NOT NULL,
 complete INTEGER NOT NULL, excluded_reason TEXT NOT NULL,
 recorded_at TEXT NOT NULL, policy_revision TEXT NOT NULL,
 payload TEXT NOT NULL CHECK(json_valid(payload)), input TEXT NOT NULL CHECK(json_valid(input)),
 input_expired INTEGER NOT NULL DEFAULT 0)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS classifier_canonical ON classifier_evaluations(attempt_id,scope) WHERE canonical=1`,
	`CREATE INDEX IF NOT EXISTS classifier_evaluations_attempt ON classifier_evaluations(attempt_id,sequence)`,
	`CREATE INDEX IF NOT EXISTS classifier_evaluations_population ON classifier_evaluations(canonical,origin,sequence,attempt_id)`,
	`CREATE TABLE IF NOT EXISTS classifier_matches (
 id INTEGER PRIMARY KEY AUTOINCREMENT, evaluation_id TEXT NOT NULL REFERENCES classifier_evaluations(id),
 classifier TEXT NOT NULL, family TEXT NOT NULL, producer TEXT NOT NULL, disposition TEXT NOT NULL,
 role TEXT NOT NULL, payload TEXT NOT NULL CHECK(json_valid(payload)), UNIQUE(evaluation_id,classifier))`,
	`CREATE INDEX IF NOT EXISTS classifier_matches_classifier ON classifier_matches(classifier,evaluation_id)`,
	`CREATE INDEX IF NOT EXISTS classifier_matches_evaluation ON classifier_matches(evaluation_id,id)`,
	`CREATE TABLE IF NOT EXISTS analytics_ingestion (
 key TEXT PRIMARY KEY, payload TEXT NOT NULL CHECK(json_valid(payload)))`,
}
