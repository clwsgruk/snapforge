// Package ledger verifies worker results, reserves work and publishes state on
// the data branch. Each update commits the records, audit events and dashboard
// together. If the head advances, the publisher reloads it, deduplicates events
// and rechecks claims before retrying.
package ledger
