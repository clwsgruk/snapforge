#!/usr/bin/env bash
set -Eeuo pipefail

run_fixtures=true
wait_ms=1500
output_dir=""
declare -a live_urls=()
declare -a viewports=("1440x1000" "864x900" "768x900" "390x844")

usage() {
  cat <<'EOF'
Usage: review.sh [options]

Run Snapforge visual fixtures and optionally capture live staging URLs.

Options:
  --live URL          Capture a staging URL; may be repeated
  --skip-fixtures     Do not run the deterministic Playwright fixture suite
  --viewport WxH      Replace default live viewports; may be repeated
  --output DIR        Directory under repository scratch/ (default: timestamped)
  --wait-ms N         Wait before each live capture (default: 1500)
  --help              Show this help
EOF
}

custom_viewports=false
while (($#)); do
  case "$1" in
    --live)
      live_urls+=("${2:?--live requires a URL}")
      shift 2
      ;;
    --skip-fixtures)
      run_fixtures=false
      shift
      ;;
    --viewport)
      if [[ $custom_viewports == false ]]; then
        viewports=()
        custom_viewports=true
      fi
      viewports+=("${2:?--viewport requires WIDTHxHEIGHT}")
      shift 2
      ;;
    --output)
      output_dir=${2:?--output requires a directory}
      shift 2
      ;;
    --wait-ms)
      wait_ms=${2:?--wait-ms requires milliseconds}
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

if [[ ! $wait_ms =~ ^[0-9]+$ ]] || ((wait_ms > 30000)); then
  printf '%s\n' '--wait-ms must be an integer from 0 to 30000' >&2
  exit 2
fi
for viewport in "${viewports[@]}"; do
  if [[ ! $viewport =~ ^[1-9][0-9]{1,3}x[1-9][0-9]{1,3}$ ]]; then
    printf 'Invalid viewport %q; expected WIDTHxHEIGHT.\n' "$viewport" >&2
    exit 2
  fi
done
for url in "${live_urls[@]}"; do
  if [[ ! $url =~ ^https://snapforge-staging\.tailnet-d5da\.ts\.net(/|$) ]]; then
    printf 'Refusing non-staging live URL: %s\n' "$url" >&2
    exit 2
  fi
done

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
repo_root=$(git -C "$script_dir" rev-parse --show-toplevel)
frontend_dir="$repo_root/frontend"
visual_defects=false

if [[ $run_fixtures == false && ${#live_urls[@]} -eq 0 ]]; then
  printf '%s\n' '--skip-fixtures requires at least one --live URL' >&2
  exit 2
fi

if [[ $run_fixtures == true ]]; then
  printf '%s\n' 'Running deterministic dashboard visual suite...'
  if visual_output=$(
    cd "$frontend_dir"
    bun run test:visual 2>&1
  ); then
    printf '%s\n' "$visual_output"
  else
    visual_status=$?
    printf '%s\n' "$visual_output" >&2
    exit "$visual_status"
  fi
  if grep -F '[console.error]' <<<"$visual_output" >/dev/null; then
    printf '%s\n' 'Visual suite emitted browser console errors; review them above.' >&2
    visual_defects=true
  fi
  printf 'Fixture screenshots: %s\n' "$frontend_dir/test-results"
fi

if ((${#live_urls[@]} == 0)); then
  if [[ $visual_defects == true ]]; then
    exit 1
  fi
  exit 0
fi

if [[ -z $output_dir ]]; then
  output_dir="$repo_root/scratch/dashboard-review-$(date -u +%Y%m%dT%H%M%SZ)"
elif [[ $output_dir != /* ]]; then
  output_dir="$repo_root/$output_dir"
fi
output_dir=$(realpath -m "$output_dir")
if [[ $output_dir != "$repo_root"/scratch/* ]]; then
  printf 'Live screenshot output must be under %s/scratch/.\n' "$repo_root" >&2
  exit 2
fi
mkdir -p "$output_dir"

curl --fail --silent --show-error --retry 3 \
  https://snapforge-staging.tailnet-d5da.ts.net/api/v1/health >/dev/null

capture_index=0
for url in "${live_urls[@]}"; do
  ((capture_index += 1))
  for viewport in "${viewports[@]}"; do
    width=${viewport%x*}
    height=${viewport#*x}
    destination=$(printf '%s/live-%02d-%sx%s.png' "$output_dir" "$capture_index" "$width" "$height")
    printf 'Capturing %s at %sx%s...\n' "$url" "$width" "$height"
    (
      cd "$frontend_dir"
      bunx playwright screenshot \
        --browser chromium \
        --full-page \
        --timeout 30000 \
        --wait-for-timeout "$wait_ms" \
        --viewport-size "$width,$height" \
        "$url" \
        "$destination"
    )
  done
done

printf 'Live screenshots: %s\n' "$output_dir"
if [[ $visual_defects == true ]]; then
  exit 1
fi
