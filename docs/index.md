# Documentation

The repository keeps its durable design and operational contracts here. The
root [README](../README.md) remains the product and development entry point;
`AGENTS.md` files contain concise instructions for automated contributors.

## Design

- [Architecture](architecture.md) explains the feature-first package layout,
  dependency direction, naming, and test placement.
- [Safety model](safety-model.md) documents the implemented write boundaries,
  live revalidation, approvals, and audit evidence.
- [Action history](action-history.md) defines which completed service and
  operator actions appear in the Audit Log.
- [Dashboard design](dashboard-design.md) records the LXD visual references,
  Pragma integration, and configuration editing patterns.

## Operations

- [Hermes maintenance runner](hermes-runner.md) defines the host contract for
  the isolated runner. The private `clwsgruk/workspace` repository remains the
  source of truth for live deployment configuration and procedures.
