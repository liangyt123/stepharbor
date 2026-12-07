#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(cd "$root/../../.." && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
cp "$root/"{Dockerfile.sandbox,package.json,host.mjs,guarded.mjs} "$tmp/"
docker --host unix:///var/run/docker.sock build --iidfile "$tmp/image" -f "$tmp/Dockerfile.sandbox" "$tmp"
cd "$repo"
STEPHARBOR_SANDBOX_IMAGE="$(cat "$tmp/image")" go test -count=1 -timeout=3m -v -run 'TestDockerIsolation|TestSandboxWorkspace' ./plugins/executor ./plugins/harness/deepseek
