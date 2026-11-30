#!/bin/bash
set -euo pipefail

worker=$1
fixture=$(mktemp -d /var/tmp/snapforge-validation-fixture.XXXXXXXX)
trap 'rm -rf -- "$fixture"' EXIT
mkdir "$fixture/workspace"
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

git -C "$fixture/workspace" init --quiet
git -C "$fixture/workspace" add snapcraft.yaml
git -C "$fixture/workspace" -c user.name=Fixture -c user.email=fixture@example.invalid \
    -c commit.gpgsign=false commit --quiet -m 'test: add isolated validation fixture'
git -C "$fixture/workspace" tag v1.0.0
base=$(git -C "$fixture/workspace" rev-parse HEAD)
GITHUB_TOKEN=fixture ACTIONS_RUNTIME_TOKEN=fixture OPENROUTER_API_KEY=fixture \
    "$worker" validate --validation-vm-template=snapforge-validator-template \
    --workspace="$fixture/workspace" --repository=fixture/validator --base-sha="$base" \
    --output-dir="$fixture/evidence" --output="$fixture/result.json"
jq -e '.outcome == "validated" and (.validators | length == 4)' "$fixture/result.json"
