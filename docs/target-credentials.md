# Configure target GitHub credentials

The **target-writes** environment in `clwsgruk/snapforge` holds three secrets.
Each protected worker takes the credential for its signed operation. An absent
credential records `skipped-no-write-credential`.

| Environment secret and purpose | Account, resource owner and selected repositories | Fine-grained repository permissions |
| --- | --- | --- |
| `SNAPFORGE_WORKFLOW_PAT` enables inactivity-disabled workflows, reruns failed jobs and cancels a bound run after operator approval | An organization member with write access to the affected snaps. Select **snapcrafters** as resource owner and the upstream repositories this member manages. | **Actions: Read and write** and the automatic **Metadata: Read-only**. Leave Contents and Workflows unset. These operations use the Actions API for existing workflows and runs. [Actions permissions](https://docs.github.com/en/rest/authentication/permissions-required-for-fine-grained-personal-access-tokens#repository-permissions-for-actions) |
| `SNAPFORGE_CONTRIBUTION_PAT` posts guarded FYI comments and finds or opens the exact approved upstream PR | Sign in as **clwsgruk**, a member of **snapcrafters**. Select **snapcrafters** as resource owner and the upstream snap repositories receiving comments or PRs. A Snapcrafters FYI receipt matches a comment by `clwsgruk` with the exact body `FYI @snapcrafters/reviewers`. | **Pull requests: Read and write** for PR lookup, creation and posting the issue-comment resource on issues or PRs. **Issues: Read-only** for issue participation checks and **Contents: Read-only** for branch references. Keep automatic **Metadata: Read-only**. [Comments](https://docs.github.com/en/rest/issues/comments#create-an-issue-comment) · [Issues](https://docs.github.com/en/rest/issues/issues#get-an-issue) · [PRs](https://docs.github.com/en/rest/pulls/pulls#create-a-pull-request) · [References](https://docs.github.com/en/rest/git/refs#get-a-reference) |
| `SNAPFORGE_TARGET_PAT` stages a validated commit on a personal fork | Sign in as **clwsgruk** and select **clwsgruk** as resource owner. Select its staging forks, for example `clwsgruk/example-snap` forked from `snapcrafters/example-snap`. | **Contents: Read and write** on selected existing forks and automatic **Metadata: Read-only**. The worker verifies the upstream parent and pushes a `maintenance/…` branch on the fork. [Contents permissions](https://docs.github.com/en/rest/authentication/permissions-required-for-fine-grained-personal-access-tokens#repository-permissions-for-contents) |

## Create or renew

1. In GitHub, open **Settings → Developer settings → Personal access tokens →
   Fine-grained tokens → Generate new token**. Give each token a distinct name
   and an expiry within organization policy. Select the **Resource owner** from
   the table, choose **Only select repositories**, then add the listed repository
   permissions. A fine-grained token has one resource owner. Its account must
   already have the access the worker needs. [Create a fine-grained token](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens#creating-a-fine-grained-personal-access-token)
2. For **snapcrafters** tokens, complete SSO when prompted and obtain any
   required organization approval. A pending token may still read public data.
   Record the expiry so a replacement can be approved before rotation.
   [Organization token policy](https://docs.github.com/en/organizations/managing-programmatic-access-to-your-organization/setting-a-personal-access-token-policy-for-your-organization) · [SSO](https://docs.github.com/en/authentication/authenticating-with-single-sign-on/authorizing-a-personal-access-token-for-use-with-single-sign-on)
3. For staging, the narrowest setup is to fork the upstream repository into
   **clwsgruk** first and select that fork on the personal token. If the fork is
   missing, the worker tries `gh repo fork`. GitHub lists **Repository creation:
   Write** plus **Contents: Read** or **Administration: Write** plus **Contents:
   Read** for fork creation. A newly created fork must also be covered for the
   push. The same job reads the upstream base with GitHub credentials configured.
   In December 2026 `snapcrafters` explicitly rejected an authenticated read
   using a classic PAT with HTTP 403. Verify upstream access during staging
   even when the personal token can write to the fork. [Fork creation](https://docs.github.com/en/rest/repos/forks#create-a-fork) · [Recorded policy rejection](https://github.com/clwsgruk/snapforge/actions/runs/47150097848/job/144412477872)
4. In **clwsgruk/snapforge → Settings → Environments → target-writes →
   Environment secrets**, add or update the matching name. Alternatively run the
   applicable command below and paste the value into the CLI's secret prompt.
   Keep the value out of shell history, workflow files, chat and logs.
   [Environment secrets](https://docs.github.com/en/actions/how-tos/write-workflows/choose-what-workflows-do/use-secrets#creating-secrets-for-an-environment) · [CLI secret prompt](https://cli.github.com/manual/gh_secret_set)

   ```sh
   gh secret set SNAPFORGE_WORKFLOW_PAT --repo clwsgruk/snapforge --env target-writes
   gh secret set SNAPFORGE_CONTRIBUTION_PAT --repo clwsgruk/snapforge --env target-writes
   gh secret set SNAPFORGE_TARGET_PAT --repo clwsgruk/snapforge --env target-writes
   gh secret list --repo clwsgruk/snapforge --env target-writes
   ```

## Verify the credential that ran

Check the name and update time in the environment. From a protected
`target-writes` job with the selected token in `GH_TOKEN`, `gh api user --jq
.login` verifies its account. With the staging token, `gh repo view
snapcrafters/SNAP --json defaultBranchRef` checks the authenticated upstream
read, and `gh api repos/clwsgruk/SNAP --jq .parent.full_name` checks the fork
parent. Substitute the selected repository. These GETs confirm identity and
visibility.

Verify write access against the next normally authorized action from a fresh
run on `main`. Match its signed receipt to the target workflow ID and state or
run attempt, FYI comment author and issue number, or fork commit and PR head
and base. Reconcile an uncertain result before retrying. Once the replacement
works, revoke the superseded PAT. [Reconciliation](observability.md)
