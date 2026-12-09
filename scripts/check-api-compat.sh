#!/usr/bin/env bash
# Compare type-checked APIs, using independent exports from both revisions.
set -euo pipefail
if [[ $# != 3 ]]; then
  echo "usage: check-api-compat.sh BASELINE APIDIFF REPORT_DIR" >&2
  exit 2
fi
base=$1
checker=$2
report=$3
[[ "$base" =~ ^[0-9a-f]{40}$ ]]
[[ "$checker" = /* && -x "$checker" ]]
[[ "$report" = /* ]]
root=$(git rev-parse --show-toplevel)
cd "$root"
git merge-base --is-ancestor "$base" HEAD
mkdir -p "$report"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export GOWORK=off GOFLAGS=-mod=readonly
# Verify a compatible addition is not mistaken for an incompatible change,
# and that a removal produces a nonempty incompatible report.
mkdir -p "$tmp/probe/old" "$tmp/probe/add" "$tmp/probe/remove"
for stage in old add remove; do
  printf 'module example.com/contract\n\ngo 1.25.0\n' > "$tmp/probe/$stage/go.mod"
done
printf 'package contract\nfunc Keep() {}\n' > "$tmp/probe/old/api.go"
printf 'package contract\nfunc Keep() {}\nfunc Added() {}\n' > "$tmp/probe/add/api.go"
printf 'package contract\nfunc Added() {}\n' > "$tmp/probe/remove/api.go"
for stage in old add remove; do
  (cd "$tmp/probe/$stage" && "$checker" -m -w "$tmp/$stage.api" example.com/contract)
done
"$checker" -m -incompatible "$tmp/old.api" "$tmp/add.api" > "$tmp/add.txt"
"$checker" -m -incompatible "$tmp/old.api" "$tmp/remove.api" > "$tmp/remove.txt"
test ! -s "$tmp/add.txt"
test -s "$tmp/remove.txt"
mkdir "$tmp/baseline"
git archive "$base" | tar -x -C "$tmp/baseline"
module=github.com/liangyt123/stepharbor
failed=0
# Root facade and the public packages under src and plugins in the root
# module. Do not impose API stability on examples, commands or internal code.
for scope in root src plugins; do
  flags=()
  target="$module"
  if [[ "$scope" != root ]]; then
    flags=(-m)
    target="$module/$scope"
  fi
  (cd "$tmp/baseline" && "$checker" "${flags[@]}" -w "$tmp/$scope.old" "$target")
  (cd "$root" && "$checker" "${flags[@]}" -w "$tmp/$scope.new" "$target")
  "$checker" "${flags[@]}" "$tmp/$scope.old" "$tmp/$scope.new" > "$report/$scope-api.txt"
  "$checker" "${flags[@]}" -incompatible "$tmp/$scope.old" "$tmp/$scope.new" > "$report/$scope-incompatible.txt"
  if [[ -s "$report/$scope-incompatible.txt" ]]; then
    echo "Incompatible API changes: $scope" >&2
    cat "$report/$scope-incompatible.txt" >&2
    failed=1
  fi
done
if [[ "$failed" != 0 ]]; then
  echo "Preserve the previous contract or arrange an explicitly reviewed compatibility transition." >&2
  exit 1
fi
echo "Public API compatibility check passed."
