# Preface

These Go conventions cover worker and server entry points under `cmd/` and capability packages
under `internal/`.

IMPORTANT: Read the `.kb/agents.md` file.


# Laws

## §1 - Package boundaries

Put collection and classification policy in `scan` and `triage`. The triage resolver owns
authority and routing. Put target policy in `action` and `repair`. Keep `ledger` independent of
worker implementations. Put the signed checkpoint, persisted record paths and pinned readers in
`databranch`. Keep producer envelopes in `operation`. Define narrow interfaces with their consumers and keep shared contracts
independent of concrete adapters. [Package map](../../docs/architecture.md#layout) ·
[Classifier changes](../triage/.kb/classifier-changes.md)

## §2 - Go style and size

Follow the Google Go style guide. Use short lowercase package names, package-qualified names,
consistent one- or two-letter receivers, and keyed non-trivial struct literals. Keep production
Go files under 500 lines. Run `workshop run -- format-go`.
[Repository structural limits](../../.kb/contributor-workflow.md)

## §3 - Contracts and errors

Document packages and exported names, including edge cases and expected errors. Handle returned
errors deliberately, propagate them with context and explain best-effort diagnostics or cleanup.

Embed each agent result schema once in `internal/operation/schemas/`. Use it in both the published
prompt and worker validation. Carry validation only on the invocation that produced the accepted answer.
Recheck bounded public answer fields when admitting session evidence.

## §4 - Tests for Go callers

Colocate tests with their package and derive test contexts from `t.Context()`. Test a rejected
write at the caller capable of making it. Give that caller a stale approval and verify that the
target received zero calls. [Test design](../../.kb/test-design.md) ·
[Target-write admission](../../docs/safety-model.md#target-write-admission)

Test desktop icon validation against both the exported launcher and the packaged
source desktop entry. Preserve the extracted files when preparing input for
the XDG linter. [Repair validators](../../docs/remediators.md)
