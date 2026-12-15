# Preface

Use these rules for repository changes and delivery.

IMPORTANT: Read the `.kb/agents.md` file.


# Laws

## §1 - Code ownership

Group Go code under `internal/<capability>` and views under `frontend/src/views/<feature>`.
Share code when it has a distinct contract and concrete consumers. [Code map](../docs/architecture.md#layout)

## §2 - Structural limits

Keep new or substantially refactored files under 750 lines and functions under 75.
Nest control flow at most two levels inside a function. Apply stricter
[Go](../internal/.kb/backend-development.md) and [frontend](../frontend/.kb/dashboard-development.md) limits.

## §3 - Working files

Keep reports, plans, mockups and review captures outside the checkout. Exclude
credentials, runtime artifacts, generated assets and worktrees from Git.
When handing off a requested plan, include its absolute path, remaining work and pending checks.

## §4 - Source checks

Run the [Workshop checks](../README.md#development), generating the embedded
bundle first. Include production and visual tests for dashboard changes.
Inside Workshop use the [underlying commands](../.workshop/snapforge-dev.yaml)
and run Bun from `frontend/`. Before committing, inspect affected paths and run
`git diff --check`.

## §5 - Commits and integration

For requested team work, the coordinator reviews each diff against its assignment,
resolves findings and checks the combined revision.

Use atomic unsigned Conventional Commits (`feat`, `fix`, `refactor`, `perf`, `test`,
`docs`, `build`, `ci`, `chore`, `revert`, `style`). Fold in related fixups.
Rebase team branches onto current `origin/main` and merge with `--ff-only`.
Push after checks pass. If the remote advances, rebase and verify again.

If HTTPS prompts for a username in Workshop, check `gh auth status --hostname github.com`.
With the intended account signed in, use its helper for this push from integrated `main`.

```sh
git -c credential.helper= -c 'credential.helper=!gh auth git-credential' push origin main
```

## §6 - Release verification

Report branch, commit, push and pending checks. Distinguish [image publication](../docs/actions-pipeline.md#worker-revisions)
from [host deployment](../docs/dashboard.md#configuration-and-startup).
Verify host health and the JS and CSS referenced by the served index.

## §7 - Documentation and comments

- Give each topic one home. Keep setup and entry points in the [README](../README.md),
  operator procedures in [docs](../docs/index.md) and reusable contributor rules in
  the nearest KB. From other pages, link directly to that section.
- Lead with the reader’s task. Use plain language, descriptive headings and short
  steps. State how to verify success. Keep warnings beside the affected step.
- Use tables for comparisons and Mermaid for branching flows when they save
  explanation. Avoid repeating a diagram in prose.
- Explain contracts, constraints and surprising choices in comments. Skip obvious
  mechanics and task history.
- When behaviour changes, revise the existing guidance in the same change.
  Remove stale advice and duplicates. Check commands, defaults and UI labels
  against the implementation. Verify links, anchors and affected indexes.
