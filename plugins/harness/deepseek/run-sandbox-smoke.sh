#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(cd "$root/../../.." && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
cp "$root/"{package.json,host.mjs,guarded.mjs} "$tmp/"
cp "$root/testdata/Dockerfile" "$tmp/Dockerfile"
docker --host unix:///var/run/docker.sock build --iidfile "$tmp/image" -f "$tmp/Dockerfile" "$tmp"
cd "$repo"
STEPHARBOR_SANDBOX_IMAGE="$(cat "$tmp/image")" go test -count=1 -timeout=3m -v -run '^TestSandboxWorkspace$' ./plugins/harness/deepseek
