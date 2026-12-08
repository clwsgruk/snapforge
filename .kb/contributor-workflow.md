# Preface

These rules apply across Snapforge, from the first source edit through verification on the
operator host.

IMPORTANT: Read the `.kb/agents.md` file.


# Laws

## §1 - Code ownership

Organize backend code by capability under `internal/<capability>` and dashboard routes under
`frontend/src/views/<feature>`. Share a package when it has a distinct contract and concrete
consumers. [Architecture](../docs/architecture.md#layout)

## §2 - Structural limits

Keep new and substantially refactored files under 750 lines and functions under 75 lines. Limit
control flow to two levels within each function, counting its body as level zero. Apply stricter
language and feature limits where present.
[Go conventions](../internal/.kb/backend-development.md) ·
[Dashboard development](../frontend/.kb/dashboard-development.md)

## §3 - Working files

Keep task reports, implementation plans, proposal mockups and review captures outside the
checkout. Keep credentials, runtime artifacts, generated assets and local worktrees out of Git.
When handing off a plan at the user's request, give its absolute path and list the remaining
work, including any checks still pending.

## §4 - Source checks

Use the project’s Workshop commands for development and CI. Generate the embedded bundle before
checking or testing a clean checkout. For dashboard changes, also run the production and visual
suites. Inside a Workshop shell, run the corresponding Bun scripts from `frontend/`. Before
committing, run `git diff --check` and inspect the status of the affected paths.
[Development commands](../README.md#development) ·
[Workshop actions](../.workshop/snapforge-dev.yaml)

## §5 - Commits and integration

When the user requests an agent team, the coordinator reviews each contributor's diff against
the assigned outcome and resolves review findings before integration. Run the applicable
source checks on the combined revision.

Use Conventional Commits with `feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `build`, `ci`,
`chore`, `revert` or `style`. Fold related fixups into atomic, unsigned commits. Rebase team
branches onto the latest `origin/main` and integrate with `git merge --ff-only`. Push after
source checks pass. If the remote advances, rebase and verify the combined revision before
pushing.

If a GitHub HTTPS push in Workshop prompts for a username or reports `could not read Username`,
check the active GitHub CLI account with `gh auth status --hostname github.com`.
If the intended account is signed in, use its credential helper for that push. For an
integrated `main` branch, run

```sh
git -c credential.helper= -c 'credential.helper=!gh auth git-credential' push origin main
```

The first `-c` clears the inherited helper list for this command. The second tells Git to
use the existing GitHub CLI login.

## §6 - Release verification

In the completion message for a delivery, give the branch, commit and push status. Report
image publication and operator-host deployment separately when relevant. Identify which stages
you verified and which are pending or unverified. Push CI
publishes the tested dashboard as `ghcr.io/clwsgruk/snapforge-dashboard:latest`. Verify a
deployment on the operator host by checking health and loading the JavaScript and CSS referenced
by its served index. [Worker revisions](../docs/actions-pipeline.md#worker-revisions) ·
[Dashboard startup](../docs/dashboard.md#configuration-and-startup)
