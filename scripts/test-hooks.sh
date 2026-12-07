#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
mkdir -p "$tmp/.githooks" "$tmp/scripts" "$tmp/docs" "$tmp/plugins"
cp "$root/.githooks/pre-commit" "$tmp/.githooks/"
cp "$root/scripts/install-hooks.sh" "$tmp/scripts/"
cp "$root/scripts/check-maintenance.py" "$root/scripts/plugin_catalog.py" "$tmp/scripts/"
printf '{"version":1,"plugins":[]}\n' > "$tmp/plugins/catalog.json"
cp "$root/docs/maintenance-retirements.json" "$tmp/docs/"
cd "$tmp"
git init -q
git config user.name 'Hook test'
git config user.email 'hook-test@example.invalid'
git config core.hooksPath other
if bash scripts/install-hooks.sh; then
  echo 'Unexpected replacement of existing hooksPath' >&2
  exit 1
fi
git config --unset core.hooksPath
bash scripts/install-hooks.sh
bash scripts/install-hooks.sh
python3 scripts/plugin_catalog.py --write
git add .githooks scripts docs plugins
git commit -qm setup
base=$(git rev-parse HEAD)
mkdir -p examples/fixture
printf 'package fixture\n' > 'examples/fixture/a b.go'
printf 'package fixture\n' > examples/fixture/a_test.go
printf 'print(1)\n' > examples/fixture/run.py
printf 'pass\n' > examples/fixture/test_run.py
printf 'module fixture\n' > examples/fixture/go.mod
git add examples/fixture
printf 'package fixture\n\n// unstaged\n' > 'examples/fixture/a b.go'
report=$(python3 scripts/check-maintenance.py)
grep -F 'application Go: +1 -0 net +1' <<<"$report"
grep -F 'application Python: +1 -0 net +1' <<<"$report"
grep -F "dependency/capability review: 'examples/fixture/go.mod'" <<<"$report"
git commit -qm 'report production change'
report=$(python3 scripts/check-maintenance.py --base "$base")
grep -F 'repository Go: +1 -0 net +1' <<<"$report"
grep -F 'application Python: +1 -0 net +1' <<<"$report"
git restore --worktree -- 'examples/fixture/a b.go'
printf 'package x\nfunc f( ){ }\n' > 'a b.go'
git add 'a b.go'
gofmt -w 'a b.go'
if git commit -qm bad; then
  echo 'Unformatted staged contents were accepted' >&2
  exit 1
fi
git add 'a b.go'
git commit -qm formatted
printf 'package x\nfunc f( ){ }\n' > 'a b.go'
printf 'note\n' > note.txt
git add note.txt
git commit -qm 'ignore unstaged Go changes'
printf 'package x\nfunc {\n' > 'a b.go'
git add 'a b.go'
if git commit -qm invalid; then
  echo 'Invalid Go syntax was accepted' >&2
  exit 1
fi
git restore --staged --worktree -- 'a b.go'
cat > docs/maintenance-retirements.json <<'JSON'
[{"id":"fixture","status":"temporary","scope":["**/*.go"],"symbols":["oldParser"],"reason":"temporary parser","exit_condition":"replacement validated","review_trigger":"next related change","evidence":""}]
JSON
printf 'package x\n\nfunc oldParser() {}\n' > old.go
gofmt -w old.go
git add docs/maintenance-retirements.json old.go
git commit -qm 'tracked temporary code'
python3 - <<'PY'
import json
from pathlib import Path
p = Path("docs/maintenance-retirements.json")
v = json.loads(p.read_text())
v[0].update(status="retired", evidence="fixture accepted")
p.write_text(json.dumps(v))
PY
git add docs/maintenance-retirements.json
if git commit -qm 'retire while old parser is staged'; then
  echo 'Retirement accepted with old code present' >&2
  exit 1
fi
git rm --cached old.go
git commit -qm 'retire old parser; ignore unstaged file'
git add old.go
if git commit -qm 'reintroduce retired parser'; then
  echo 'Retired code reintroduced' >&2
  exit 1
fi
git rm --cached old.go
printf 'invalid json\n' > docs/maintenance-retirements.json
git add docs/maintenance-retirements.json
if git commit -qm 'invalid ledger'; then
  echo 'Malformed retirement ledger accepted' >&2
  exit 1
fi
echo 'Pre-commit hook regression tests passed.'
