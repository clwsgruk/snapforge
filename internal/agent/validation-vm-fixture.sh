#!/bin/bash
set -euo pipefail

worker=$1
fixture=$(mktemp -d /var/tmp/snapforge-validation-fixture.XXXXXXXX)
trap 'rm -rf -- "$fixture"' EXIT

print_fixture_report() {
    jq -c '{outcome, validators: [.validators[] | {id: .validator_id, status, diagnostic,
        commands: [(.commands // [])[] | {name, exit_code}]}]}' "$1"
}

mkdir -p "$fixture/workspace/.github/workflows"
cat >"$fixture/workspace/.github/workflows/check.yml" <<'YAML'
name: Candidate check fixture
on: workflow_dispatch
jobs:
  check:
    runs-on: ubuntu-24.04
    steps:
      - run: 'true'
YAML
printf 'host-only canary\n' > "$fixture/runner-only"
cat >"$fixture/workspace/snapcraft.yaml" <<EOF
name: snapforge-validation-fixture
base: core24
version: git
summary: Isolated validator fixture
description: Fixture exercising the native repair validator boundary.
grade: stable
confinement: strict
parts:
  fixture:
    plugin: nil
    override-build: |
      test ! -e '$fixture/runner-only'
      test ! -e /run/provider-key
      test -z "\${GITHUB_TOKEN:-}\${ACTIONS_RUNTIME_TOKEN:-}\${OPENROUTER_API_KEY:-}"
      install -Dm0644 /dev/stdin "\$CRAFT_PART_INSTALL/usr/share/applications/snapforge-fixture.desktop" <<'DESKTOP'
      [Desktop Entry]
      Type=Application
      Name=Snapforge Fixture
      Exec=true
      DESKTOP
EOF

mkdir -p "$fixture/workspace/spread/general/guest"
cat >"$fixture/workspace/snapcraft-test.yaml" <<'YAML'
backends:
  craft:
    systems: [ubuntu-24.04]
suites:
  spread/general/:
    summary: Run against the exact native artifact
YAML
cat >"$fixture/workspace/spread/general/guest/task.yaml" <<'YAML'
summary: Verify the built artifact reaches an isolated guest
execute: |
  test -s "$CRAFT_ARTIFACT"
  test ! -e /run/provider-key
YAML

git -C "$fixture/workspace" init --quiet
git -C "$fixture/workspace" add snapcraft.yaml snapcraft-test.yaml spread .github/workflows/check.yml
git -C "$fixture/workspace" -c user.name=Fixture -c user.email=fixture@example.invalid \
    -c commit.gpgsign=false commit --quiet -m 'test: add isolated validation fixture'
git -C "$fixture/workspace" tag v1.0.0
base=$(git -C "$fixture/workspace" rev-parse HEAD)
GITHUB_TOKEN=fixture ACTIONS_RUNTIME_TOKEN=fixture OPENROUTER_API_KEY=fixture \
    "$worker" repair validate --validation-vm-template=snapforge-validator-template \
    --workspace="$fixture/workspace" --target-repository=fixture/validator --base-sha="$base" --workflow=.github/workflows/check.yml \
    --output-dir="$fixture/evidence" --output="$fixture/result.json"
print_fixture_report "$fixture/result.json"
if ! jq -e '.outcome == "validated" and (.validators | length == 4)' "$fixture/result.json"; then
    for log in "$fixture/evidence"/validator-*-command-*.log; do
        [ -f "$log" ] || continue
        printf '%s\n' "Redacted fixture command output $(basename "$log")"
        head -c 2000 -- "$log"
        printf '\n'
    done
    exit 1
fi

printf 'repack: ""\n' >> "$fixture/workspace/snapcraft-test.yaml"
git -C "$fixture/workspace" add snapcraft-test.yaml
"$worker" repair validate --validation-vm-template=snapforge-validator-template \
    --workspace="$fixture/workspace" --target-repository=fixture/validator --base-sha="$base" --workflow=.github/workflows/check.yml \
    --output-dir="$fixture/refused" --output="$fixture/refused.json"
print_fixture_report "$fixture/refused.json"
jq -e '.outcome == "validator-unavailable" and
    (.validators[] | select(.validator_id == "snapcraft-native-lxd") |
    (.commands | length == 0) and (.diagnostic | contains("spread configuration requires manual validation")))' "$fixture/refused.json"
