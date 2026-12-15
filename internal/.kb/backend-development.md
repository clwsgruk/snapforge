# Preface

Apply to Go under `cmd/` and `internal/`.

IMPORTANT: Read the `.kb/agents.md` file.


# Laws

## §1 - Package boundaries

Follow the [package map](../../docs/architecture.md#layout). Define narrow
interfaces at the consumer. Keep shared contracts independent of adapters and
`ledger` independent of workers. Put envelopes in `operation`, pinned reads and
record paths in `databranch`, and [classification authority](../triage/.kb/classifier-changes.md) in `triage`.
Use `checkout` for unauthenticated Git reads and local candidate trees. Keep
authenticated fork and push operations in `repair`.

## §2 - Go style and size

Follow Google Go style. Use short lowercase packages, package-qualified names,
consistent one- or two-letter receivers and keyed non-trivial literals.
Keep production files under 500 lines. Run `workshop run snapforge-dev -- format-go`.
[Shared limits](../../.kb/contributor-workflow.md)

## §3 - Contracts and errors

Document packages and exports, including edge cases and expected errors. Add
context to returned errors. Explain best-effort cleanup and diagnostics.

Embed each [agent schema](../operation/schemas) once for prompts and validation.
Mark only the invocation that passed validation. Recheck bounded public answers
when admitting [session evidence](../../docs/data-branch.md#agent-prompts-and-activity).

## §4 - Tests for Go callers

Colocate tests and use `t.Context()`. For [guarded writes](../../docs/safety-model.md#target-write-admission),
give the actual caller stale approval and assert zero target calls.

Test [desktop icons](../../docs/remediators.md#validation) in exported launchers and
packaged source entries. Preserve extracted files when preparing XDG lint input.
[Test design](../../.kb/test-design.md)
