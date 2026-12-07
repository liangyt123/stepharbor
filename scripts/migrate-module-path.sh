#!/usr/bin/env bash
# One-time migration. Run from a clean checkout; review before committing.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
if [[ -n "$(git status --porcelain)" ]]; then
    echo "Working tree must be clean." >&2
    exit 1
fi
for cmd in go gofmt python3; do
    command -v "$cmd" >/dev/null || { echo "Missing: $cmd" >&2; exit 1; }
done
export GOWORK=off
python3 - <<'PY'
import re
import subprocess
from pathlib import Path

new = "github.com/liangyt123/stepharbor"
paths = [Path(p.decode()) for p in subprocess.check_output(
    ["git", "ls-files", "-z"]).split(b"\0") if p]
for path in paths:
    if not path.is_file() or path.is_symlink() or path.name == "go.sum":
        continue
    try:
        old = path.read_bytes().decode("utf-8")
    except UnicodeDecodeError:
        continue
    if "\0" in old:
        continue
    s = old
    if path.suffix == ".go":
        # Import declarations only; leave application IDs and labels alone.
        pattern = r'(?m)(^\s*import\s+(?:(?:[\w.]+)\s+)?|^\s*(?:(?:[\w.]+)\s+)?)(["])stepharbor(?=/|")'
        s = re.sub(pattern, lambda m: m[1] + m[2] + new, s)
        # Import-path strings in architecture checks and package introspection.
        s = re.sub(r'(?<![\w./-])stepharbor/(?=(?:src|plugins|examples|cmd|internal)/)', new + "/", s)
    elif path.name == "go.mod":
        s = re.sub(r'(?m)^module\s+stepharbor-mcp\s*$', "module " + new + "/plugins/mcp\n", s)
        s = re.sub(r'(?<![\w./-])stepharbor(?=\s|$)', new, s)
    elif path.suffix in (".py", ".sh", ".yaml", ".yml", ".md", ".toml"):
        # Only package references; not checkout paths, URLs or Skill directories.
        s = re.sub(r'(?<![\w./-])stepharbor/(?=(?:src|plugins|examples|cmd|internal)/)', new + "/", s)
        if path.as_posix() == "scripts/check-maintenance.py":
            s = s.replace("r'stepharbor(", "r'" + re.escape(new) + "(")
    if s != old:
        path.write_bytes(s.encode("utf-8"))
        print("Updated:", path)

# Do not rewrite the historical description of the old module in migration
# notes automatically. Review and update the downstream guides after this run.
PY

while IFS= read -r -d '' file; do
    gofmt -w "$file"
done < <(git diff --name-only -z -- '*.go')

while IFS= read -r -d '' mod; do
    dir="$(dirname "$mod")"
    echo "Tidying and testing: $dir"
    (cd "$dir" && go mod tidy && go test -short ./...)
done < <(git ls-files -z -- 'go.mod' '*/go.mod')

while IFS= read -r -d '' file; do
    result="$(gofmt -l "$file")"
    if [[ -n "$result" ]]; then
        echo "Unformatted: $result" >&2
        exit 1
    fi
done < <(git diff --name-only -z -- '*.go')

git diff --check
echo "Review remaining old references (some are legitimate filesystem paths):"
git grep -nE '"stepharbor(/[^"]*)?"|^module stepharbor|replace stepharbor|require stepharbor' -- '*.go' '*go.mod' || true
git diff --stat
echo "Review all diffs, especially architecture checks, docs and non-Go paths."
echo "No automatic staging, commit or push. Remove this one-time script after use."
