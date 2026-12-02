# Backend package rules

- Organize each capability under `internal/<capability>`. Place interfaces with consumers and keep shared contracts independent of concrete adapters. Use [architecture.md](../docs/architecture.md) and the dependency assertions in `internal/architecture/dependencies_test.go` when changing boundaries.
- Keep production Go files at or below 500 lines and colocate their tests. Use short lowercase package names and consistent one- or two-letter receivers.
- Document exported contracts, edge cases and expected errors. Propagate errors with context and explain deliberately best-effort diagnostics or cleanup.
