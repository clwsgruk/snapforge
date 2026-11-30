// Package ledger owns the Git-backed operation records on the controller
// repository's data branch.
//
// The data branch is the durable record of the GitHub Actions pipeline. Only
// the publisher advances it: every accepted transition appends its records and
// audit event and regenerates dashboard.json in one commit whose sole parent
// is the observed head, updated as a fast-forward. On contention the
// publisher reloads, deduplicates by event and operation ID, rechecks bindings
// and reduces again.
//
// The package is a skeleton: it fixes the vocabulary the reducer and the Git
// tree/ref writer will share. It must not depend on DBOS, SQLite or the host
// runner.
package ledger
