#!/usr/bin/env bash
# Protected phase=plan predecessor only. Call normally from a reviewed,
# short-lived workflow revision in the data-publisher environment, inside its
# existing snapforge-data-writer slot. Local rehearsals must never invoke this.
set -euo pipefail
: "${GH_TOKEN:?publisher App installation token required}"
: "${RUNNER_TEMP:?}"
[[ ${GITHUB_ACTIONS:-} == true && ${GITHUB_REPOSITORY:-} == clwsgruk/snapforge ]]
[[ ${GITHUB_WORKFLOW_REF:-} == clwsgruk/snapforge/.github/workflows/monitor.yaml@refs/heads/gha ]]
[[ ${GITHUB_REF:-} == refs/heads/gha && ${GITHUB_EVENT_NAME:-} == workflow_dispatch && ${GITHUB_RUN_ATTEMPT:-} == 1 ]]
[[ ${GITHUB_ACTOR:-} == clwsgruk && ${GITHUB_TRIGGERING_ACTOR:-} == clwsgruk ]]
[[ "$(git rev-parse HEAD)" == "$GITHUB_SHA" ]]
src=$(cd "$(dirname "$0")" && pwd)
case "${ADMIT_REVIEWED_FYI:?commissioning must set a literal true or false}" in
  true) effects="ten reviewed effects";;
  false) effects="nine workflow controls";;
  *) exit 1;;
esac
api=repos/clwsgruk/snapforge
work=$(mktemp -d "$RUNNER_TEMP/snapforge-readmission.XXXXXX")
# Fetch public history into a distinct ref in the disposable checkout. An
# actions/checkout depth=1 source checkout can fetch this full, disjoint branch.
git fetch --quiet --no-tags https://github.com/clwsgruk/snapforge.git refs/heads/data:refs/snapforge/reviewed-data
export ADMISSION_HEAD
ADMISSION_HEAD=$(git rev-parse refs/snapforge/reviewed-data)
# The helper uses the repository's production data validators.
mkdir -p .cutover403
cp "$src/admit.go" .cutover403/main.go
go build -o "$work/admit" ./.cutover403
export ADMISSION_VALIDATOR="$work/admit"
python3 "$src/verify.py"
"$ADMISSION_VALIDATOR" > "$work/tree.json"
tree=$(gh api --method POST "$api/git/trees" --input "$work/tree.json" --jq .sha)
[[ "$tree" =~ ^[0-9a-f]{40}$ ]]
jq -n --arg parent "$ADMISSION_HEAD" --arg tree "$tree" --arg run "$GITHUB_RUN_ID" --arg scope "$effects" '{
  message:("chore(data): transfer " + $scope + " after pre-write 403s in 47150097848 to " + $run),
  parents:[$parent],tree:$tree}' > "$work/commit.json"
next=$(gh api --method POST "$api/git/commits" --input "$work/commit.json" --jq .sha)
[[ "$next" =~ ^[0-9a-f]{40}$ ]]
gh api "$api/commits/$next" | jq -e --arg head "$ADMISSION_HEAD" --arg tree "$tree" '
  .commit.verification.verified and .author.id == 363120791 and .committer.id == 19864447 and
  [.parents[].sha] == [$head] and .commit.tree.sha == $tree' > /dev/null
# All selected effects were checked by the generator and remain
# independently guarded by the real worker before each target-side write.
[[ "$(gh api "$api/git/ref/heads/data" --jq .object.sha)" == "$ADMISSION_HEAD" ]]
[[ "$(gh api "$api/actions/runs/47150097848" --jq '[.status,.run_attempt] | @tsv')" == $'completed\t1' ]]
[[ "$(gh api --method PATCH "$api/git/refs/heads/data" -f sha="$next" -F force=false --jq .object.sha)" == "$next" ]]
echo "Signed admission for $effects in $next"
