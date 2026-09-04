# Backend feature rules

These instructions apply below `internal/features/`.

- Follow [the architecture guide](../../docs/architecture.md): one package per domain capability, with files split by cohesive responsibility.
- Keep interfaces in the consuming feature package. Depend on shared `internal/<capability>` packages, not concrete adapter types.
- Do not add horizontal `handlers`, `services`, `repositories`, `types`, `utils`, or `helpers` buckets.
- Add cross-feature imports deliberately and update `internal/architecture/dependencies_test.go`. Extract a narrow shared capability if an edge would become bidirectional.
- Keep production files at or below 500 lines and colocate `*_test.go` files with their source.
- Use short lowercase package names and let the package qualifier supply context for exported names.
- Document exported feature contracts, especially interface behavior, edge cases, and expected errors.
- Keep receiver names to a consistent one- or two-letter abbreviation of their type.
- Propagate feature-operation errors with useful context; explicitly document any best-effort cleanup or diagnostic write whose error is intentionally ignored.
