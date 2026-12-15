# Configure target GitHub credentials

Use three fine-grained PATs in **clwsgruk/snapforge → Settings → Environments →
target-writes**. The signed operation selects one token for its worker step.
[Admission checks](safety-model.md#target-write-admission) still apply.

| Secret | Account and selected repositories | Repository permissions beyond Metadata read |
| --- | --- | --- |
| `SNAPFORGE_WORKFLOW_PAT` | Member with write access to selected `snapcrafters` upstreams | Actions read/write for [reruns and cancellation](https://docs.github.com/en/rest/actions/workflow-runs) and [enablement](https://docs.github.com/en/rest/actions/workflows#enable-a-workflow). Leave Contents and Workflows unset. |
| `SNAPFORGE_CONTRIBUTION_PAT` | `clwsgruk` as a member of `snapcrafters`, selected upstreams | Pull requests read/write for [FYIs](https://docs.github.com/en/rest/issues/comments#create-an-issue-comment) and [PRs](https://docs.github.com/en/rest/pulls/pulls#create-a-pull-request). Issues read for [participation](https://docs.github.com/en/rest/issues/issues#get-an-issue) and Contents read for [refs](https://docs.github.com/en/rest/git/refs#get-a-reference). |
| `SNAPFORGE_TARGET_PAT` | `clwsgruk` on its own staging forks | Contents read/write for [fork branches](https://docs.github.com/en/rest/git/refs#create-a-reference). |

## Create or renew

1. [Create a fine-grained token](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens#creating-a-fine-grained-personal-access-token)
   with a distinct name and expiry. Choose **Only select repositories**.
   Set the resource owner to `snapcrafters` for upstream operations or `clwsgruk` for staging.
2. Complete SSO and [organization approval](https://docs.github.com/en/organizations/managing-programmatic-access-to-your-organization/setting-a-personal-access-token-policy-for-your-organization)
   as required. A pending token can still read public data. Record the expiry.
3. Prefer creating the fork first. For a missing fork the worker tries `gh repo fork`.
   [Fork creation](https://docs.github.com/en/rest/repos/forks#create-a-fork) requires
   Contents read plus Repository creation write or Administration write.
   The token must also cover the new fork for the push.
4. Update the matching environment secret in GitHub or use the corresponding
   [CLI prompt](https://cli.github.com/manual/gh_secret_set). Keep values out of
   commands, logs, chat and workflow files.

```sh
gh secret set SNAPFORGE_WORKFLOW_PAT --repo clwsgruk/snapforge --env target-writes
gh secret set SNAPFORGE_CONTRIBUTION_PAT --repo clwsgruk/snapforge --env target-writes
gh secret set SNAPFORGE_TARGET_PAT --repo clwsgruk/snapforge --env target-writes
gh secret list --repo clwsgruk/snapforge --env target-writes
```

## Verify the credential that ran

Check the secret name and update time. In the protected step with the selected
token in `GH_TOKEN`, use `gh api user --jq .login` to verify identity.
For staging, replace `SNAP` with the repository name. Check both the upstream
read and fork parent. If the first command returns 403, check organization token
policy even if the same account can push to the fork.

```sh
gh repo view snapcrafters/SNAP --json defaultBranchRef
gh api repos/clwsgruk/SNAP --jq .parent.full_name
```

Verify writes on the next normally authorized action from a fresh run on `main`.
Match the [receipt](action-history.md) to the workflow or attempt, comment author
and item, fork commit or PR head and base. [Reconcile uncertainty](observability.md)
before retrying. Revoke the old PAT once the replacement works.
