#!/usr/bin/env bash
set -Eeuo pipefail

source_dir=""
keep_images=2
skip_local_checks=false
ssh_target="${DEPLOY_STAGING_SSH_TARGET:-jon@snapforge-staging.tailnet-d5da.ts.net}"
ssh_identity="${DEPLOY_STAGING_SSH_IDENTITY:-/home/jon/.ssh/snapforge_staging_codex}"
deploy_dir="${DEPLOY_STAGING_CONFIG_DIR:-/home/jon/.config/snapcrafters-monitor-staging}"
endpoint="${DEPLOY_STAGING_ENDPOINT:-https://snapforge-staging.tailnet-d5da.ts.net}"

usage() {
  cat <<'EOF'
Usage: deploy.sh [options]

Deploy the current committed Snapcrafters Monitor revision to snapforge-staging.

Options:
  --source DIR          Source checkout (default: current Git worktree)
  --keep-images N       Retain N staging images including active (default: 2)
  --skip-local-checks   Skip mise tasks only when they already passed for HEAD
  --ssh-target TARGET   SSH destination
  --identity FILE       SSH private key
  --help                Show this help

Environment overrides:
  DEPLOY_STAGING_SSH_TARGET
  DEPLOY_STAGING_SSH_IDENTITY
  DEPLOY_STAGING_CONFIG_DIR
  DEPLOY_STAGING_ENDPOINT
EOF
}

while (($#)); do
  case "$1" in
    --source)
      source_dir=${2:?--source requires a directory}
      shift 2
      ;;
    --keep-images)
      keep_images=${2:?--keep-images requires a count}
      shift 2
      ;;
    --skip-local-checks)
      skip_local_checks=true
      shift
      ;;
    --ssh-target)
      ssh_target=${2:?--ssh-target requires a destination}
      shift 2
      ;;
    --identity)
      ssh_identity=${2:?--identity requires a file}
      shift 2
      ;;
    --help|-h)
      usage
      exit 0
      ;;
    *)
      printf 'Unknown option: %s\n' "$1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

if [[ ! $keep_images =~ ^[1-9][0-9]*$ ]]; then
  printf '%s\n' '--keep-images must be a positive integer' >&2
  exit 2
fi
if [[ ! -f $ssh_identity ]]; then
  printf 'SSH identity does not exist: %s\n' "$ssh_identity" >&2
  exit 2
fi
if [[ ! $deploy_dir =~ ^/[A-Za-z0-9._/-]+$ ]]; then
  printf 'Unsafe staging configuration path: %s\n' "$deploy_dir" >&2
  exit 2
fi
if [[ ! $endpoint =~ ^https://[A-Za-z0-9.-]+/?$ ]]; then
  printf 'Unsafe staging endpoint: %s\n' "$endpoint" >&2
  exit 2
fi

if [[ -z $source_dir ]]; then
  source_dir=$(git rev-parse --show-toplevel)
else
  source_dir=$(git -C "$source_dir" rev-parse --show-toplevel)
fi

branch=$(git -C "$source_dir" branch --show-current)
revision=$(git -C "$source_dir" rev-parse HEAD)
short_revision=$(git -C "$source_dir" rev-parse --short=12 HEAD)
image="snapcrafters-monitor:staging-${short_revision}"

if [[ $branch != main ]]; then
  printf 'Refusing to deploy branch %q; staging deploys main only.\n' "$branch" >&2
  exit 1
fi
if [[ -n $(git -C "$source_dir" status --porcelain=v1 --untracked-files=all) ]]; then
  printf '%s\n' 'Refusing to deploy a dirty worktree:' >&2
  git -C "$source_dir" status --short >&2
  exit 1
fi
git -C "$source_dir" diff --check

printf 'Verifying origin/main contains %s...\n' "$revision"
origin_revision=$(git -C "$source_dir" ls-remote --exit-code origin refs/heads/main | awk '{print $1}')
if [[ $origin_revision != "$revision" ]]; then
  printf 'Refusing to deploy: HEAD is %s but origin/main is %s.\n' "$revision" "$origin_revision" >&2
  exit 1
fi

if [[ $skip_local_checks == false ]]; then
  printf '%s\n' 'Running canonical local checks...'
  (
    cd "$source_dir"
    mise run install
    mise run generate
    mise run check
    mise run test
  )
  git -C "$source_dir" diff --check
  if [[ -n $(git -C "$source_dir" status --porcelain=v1 --untracked-files=all) ]]; then
    printf '%s\n' 'Checks changed the source worktree; refusing to deploy:' >&2
    git -C "$source_dir" status --short >&2
    exit 1
  fi
else
  printf 'Skipping local checks for %s by explicit request.\n' "$revision"
fi

ssh_options=(
  -i "$ssh_identity"
  -o BatchMode=yes
  -o ConnectTimeout=15
  -o StrictHostKeyChecking=yes
)

printf '%s\n' 'Checking staging host and deployment configuration...'
ssh "${ssh_options[@]}" "$ssh_target" \
  "bash -lc 'test -f \"$deploy_dir/compose.yaml\" && test -f \"$deploy_dir/.env\" && grep -Eq \"^SNAPCRAFTERS_MONITOR_WRITE_ACTIONS=(true|false)$\" \"$deploy_dir/.env\" && docker info >/dev/null'"

remote_context=$(ssh "${ssh_options[@]}" "$ssh_target" \
  "mktemp -d /tmp/snapcrafters-monitor-deploy-${short_revision}.XXXXXX")
if [[ ! $remote_context =~ ^/tmp/snapcrafters-monitor-deploy-[0-9a-f]+\.[A-Za-z0-9]+$ ]]; then
  printf 'Unexpected remote build context: %s\n' "$remote_context" >&2
  exit 1
fi
cleanup_context() {
  ssh "${ssh_options[@]}" "$ssh_target" "rm -rf -- '$remote_context'" >/dev/null 2>&1 || true
}
trap cleanup_context EXIT

printf 'Pushing tracked source for %s to the private build context...\n' "$revision"
git -C "$source_dir" archive --format=tar HEAD | \
  ssh "${ssh_options[@]}" "$ssh_target" "tar -xf - -C '$remote_context'"

printf 'Building %s on snapforge-staging...\n' "$image"
ssh "${ssh_options[@]}" "$ssh_target" \
  "docker build --progress=plain --build-arg 'APP_REVISION=$revision' --label 'org.opencontainers.image.revision=$revision' --tag '$image' '$remote_context'"

printf 'Activating and validating %s...\n' "$image"
ssh "${ssh_options[@]}" "$ssh_target" \
  "bash -s -- '$deploy_dir' '$image' '$revision' '$endpoint' '$keep_images'" <<'REMOTE_SCRIPT'
set -Eeuo pipefail

deploy_dir=$1
image=$2
revision=$3
endpoint=$4
keep_images=$5
container=snapcrafters-monitor-staging

cd "$deploy_dir"
previous_image=$(docker inspect "$container" --format '{{.Config.Image}}' 2>/dev/null || true)
write_actions=$(sed -n 's/^SNAPCRAFTERS_MONITOR_WRITE_ACTIONS=//p' .env)
env_backup=$(mktemp /tmp/snapcrafters-monitor-env.XXXXXX)
env_next=$(mktemp "$deploy_dir/.env.deploy.XXXXXX")
cp .env "$env_backup"

rollback_needed=true
rollback() {
  failure_status=${1:-1}
  trap - ERR INT TERM
  if [[ $rollback_needed == true ]]; then
    printf 'Validation failed; restoring previous image selection %s...\n' "$previous_image" >&2
    cp "$env_backup" "$env_next"
    chmod --reference=.env "$env_next"
    mv "$env_next" .env
    if [[ -n $previous_image ]]; then
      docker compose up -d --no-build --force-recreate >&2 || \
        printf '%s\n' 'Automatic rollback recreation also failed.' >&2
    fi
  fi
  rm -f "$env_backup" "$env_next"
  exit "$failure_status"
}
trap 'rollback $?' ERR
trap 'rollback 130' INT
trap 'rollback 143' TERM

awk -v image="$image" '
  BEGIN { found = 0 }
  /^SNAPCRAFTERS_MONITOR_IMAGE=/ { print "SNAPCRAFTERS_MONITOR_IMAGE=" image; found = 1; next }
  { print }
  END { if (!found) print "SNAPCRAFTERS_MONITOR_IMAGE=" image }
' .env >"$env_next"
chmod --reference=.env "$env_next"
mv "$env_next" .env

docker compose up -d --no-build --force-recreate

healthy=false
for _ in $(seq 1 36); do
  state=$(docker inspect "$container" --format '{{.State.Status}}' 2>/dev/null || true)
  health=$(docker inspect "$container" --format '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' 2>/dev/null || true)
  if [[ $state == running && $health == healthy ]]; then
    healthy=true
    break
  fi
  if [[ $state == exited || $state == dead ]]; then
    break
  fi
  sleep 5
done
if [[ $healthy != true ]]; then
  docker compose ps >&2 || true
  docker compose logs --tail=100 snapcrafters-monitor >&2 || true
  false
fi

running_image=$(docker inspect "$container" --format '{{.Config.Image}}')
running_revision=$(docker image inspect "$running_image" --format '{{index .Config.Labels "org.opencontainers.image.revision"}}')
[[ $running_image == "$image" ]]
[[ $running_revision == "$revision" ]]

docker exec "$container" snapcrafters-monitor \
  --config /etc/snapcrafters-monitor/staging.yaml healthcheck
curl --fail --silent --show-error --retry 4 --retry-delay 2 \
  http://127.0.0.1:8080/api/v1/health >/dev/null
curl --fail --silent --show-error --retry 4 --retry-delay 2 \
  "$endpoint/api/v1/health" >/dev/null

local_html=$(mktemp /tmp/snapcrafters-monitor-local-html.XXXXXX)
served_html=$(mktemp /tmp/snapcrafters-monitor-served-html.XXXXXX)
curl --fail --silent --show-error http://127.0.0.1:8080/ >"$local_html"
curl --fail --silent --show-error --retry 4 --retry-delay 2 "$endpoint/" >"$served_html"
cmp "$local_html" "$served_html"
rm -f "$local_html" "$served_html"

rollback_needed=false
trap - ERR INT TERM
rm -f "$env_backup"

active_id=$(docker image inspect "$image" --format '{{.Id}}')
declare -A retained_ids=(["$active_id"]=1)
retained_count=1
removed_count=0
rollback_image=none

mapfile -t staging_images < <(
  docker image ls --filter 'reference=snapcrafters-monitor:staging-*' \
    --format '{{.Repository}}:{{.Tag}} {{.ID}}'
)
for entry in "${staging_images[@]}"; do
  ref=${entry%% *}
  full_id=$(docker image inspect "$ref" --format '{{.Id}}')
  if [[ -n ${retained_ids[$full_id]:-} ]]; then
    continue
  fi
  if ((retained_count < keep_images)); then
    retained_ids["$full_id"]=1
    ((retained_count += 1))
    if [[ $rollback_image == none ]]; then
      rollback_image=$ref
    fi
    continue
  fi
  if docker image rm "$ref"; then
    ((removed_count += 1))
  else
    printf 'Warning: could not remove stale image tag %s; continuing.\n' "$ref" >&2
  fi
done

printf 'DEPLOYMENT_REVISION=%s\n' "$revision"
printf 'DEPLOYMENT_IMAGE=%s\n' "$image"
printf 'CONTAINER_HEALTH=healthy\n'
printf 'LOCAL_HEALTH_ENDPOINT=ok\n'
printf 'TAILNET_HEALTH_ENDPOINT=ok\n'
printf 'TAILNET_FRONTEND_MATCH=ok\n'
printf 'WRITE_ACTIONS=%s (unchanged)\n' "$write_actions"
printf 'STALE_IMAGE_TAGS_REMOVED=%s\n' "$removed_count"
printf 'ROLLBACK_IMAGE=%s\n' "$rollback_image"
REMOTE_SCRIPT

printf '%s\n' 'Source worktree after deployment:'
git -C "$source_dir" status --short --branch
printf 'Staging deployment complete: %s (%s)\n' "$image" "$revision"
