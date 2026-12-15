# Preface

Choose tests and fixtures for Go and TypeScript changes.

IMPORTANT: Read the `.kb/agents.md` file.


# Laws

## §1 - Test ownership

Name the failure. Test at the smallest layer that can observe it. Keep a second
layer only for distinct failures. Remove redundant examples when a stronger check
covers the same input and outcome. [Examples](../docs/architecture.md#tests-and-generated-assets)

## §2 - Properties and regressions

Use Hegel (`hegel.dev/go/hegel`, `@hegeldev/hegel`) for parsing, decoding,
validation, redaction and frontend links. Generate valid inputs and near misses,
check exact boundaries and derive expectations independently. Enumerate small
sets. Keep named regressions and examples for gaps in coverage.

Use `hegel` to write properties and `hegel-review` to review them. If unavailable,
read the relevant skill and technique guides at the
[pinned revision](https://github.com/hegeldev/hegel-skill/tree/88dc42e0751539d8c68208a8210f70f34f3e275d/skills).

## §3 - Fixture lifetime

Keep only fields the test needs. Put shared fixtures in [fixtures](../fixtures).
Remove fixtures and mocks with their last consumer.
