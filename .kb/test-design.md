# Preface

Use these rules when choosing tests and fixtures for Go or TypeScript changes.

IMPORTANT: Read the `.kb/agents.md` file.


# Laws

## §1 - Test ownership

Name the failure Snapforge can cause. Colocate a test with the smallest layer that can observe
the outcome. Remove an example when a stronger check covers the same input and outcome through
the same boundary. Keep another layer when it can detect a different failure.
[Examples from the scan and dashboard](../docs/architecture.md#tests-and-generated-assets)

## §2 - Properties and regressions

Use Hegel for parsing, decoding, validation and redaction, including frontend link handling. Use
`hegel.dev/go/hegel` for Go and `@hegeldev/hegel` for TypeScript. Generate valid inputs and
realistic near-valid mutations, exercise exact boundaries, and derive expected results
independently. Enumerate small fixed sets. Keep named examples for past regressions and behavior
the property misses.

Use the `hegel` skill when writing property tests and `hegel-review` when reviewing them. If the
relevant skill is unavailable locally, read its `SKILL.md` and referenced technique guides at
the
[pinned upstream revision](https://github.com/hegeldev/hegel-skill/tree/88dc42e0751539d8c68208a8210f70f34f3e275d/skills).

## §3 - Fixture lifetime

Give each fixture a current consumer and include only the fields its contract requires. Put
shared fixtures in `fixtures/`. Retire fixtures and mocks when their last consumer goes away.
