#!/usr/bin/env sh
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/../../.." && pwd)
cd "$root"
mode=${1:-online}
id=${2:-}
resume=${3:-}
case "$id" in ''|*[!a-zA-Z0-9_-]*) echo 'Specify a run ID using letters, numbers, underscore or hyphen' >&2; exit 2;; esac
case "$resume" in ''|--resume) ;; *) echo 'Optional third argument: --resume' >&2; exit 2;; esac
out="examples/math-discovery/results"
mkdir -p "$out"
db="$out/research.db"
report="$out/$id.json"
tmp=$(mktemp "$out/.report.XXXXXX")
trap 'rm -f "$tmp"' EXIT HUP INT TERM
set -- -adaptive -research-goals -rounds 10 -max-candidates 32 -timeout 90m -id "$id" -db "$db"
case "$mode" in
  offline) set -- "$@" -offline ;;
  online|lean|copilot|jev)
    set -- "$@" -shared-memory -decision-model qwen2.5:0.5b
    case "$mode" in
      lean) set -- "$@" -lean-project examples/math-discovery/lean ;;
      copilot) set -- "$@" -lean-project examples/math-discovery/lean-copilot -lean-search ;;
      jev) set -- "$@" -jev ;;
    esac
    ;;
  *) echo 'Usage: run.sh [online|offline|lean|copilot|jev] RUN_ID [--resume]' >&2; exit 2 ;;
esac
if [ "$resume" = --resume ]; then set -- "$@" -resume; fi
go run ./examples/math-discovery "$@" > "$tmp"
python3 examples/math-discovery/tools/check_report.py "$tmp"
mv -f "$tmp" "$report"
printf '%s\n' "Report: $report"
