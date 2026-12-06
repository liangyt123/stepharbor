#!/usr/bin/env sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/../../.." && pwd)
cd "$root"
mode=${1:-online}
case "$mode" in
  online|offline|lean|copilot|jev) ;;
  *) printf '%s\n' 'Usage: setup.sh [online|offline|lean|copilot|jev]' >&2; exit 2 ;;
esac
command -v go >/dev/null
command -v python3 >/dev/null
if [ "$mode" != offline ]; then
  command -v ollama >/dev/null
  command -v docker >/dev/null
  ollama list >/dev/null
  docker compose version >/dev/null
  ollama pull phi4-mini-reasoning
  ollama pull qwen2.5:0.5b
  ollama pull nomic-embed-text
  docker compose -f examples/math-discovery/compose.yaml up -d
  python3 -c 'import time, urllib.request; url="http://127.0.0.1:6333/readyz"
for i in range(30):
    try:
        with urllib.request.urlopen(url, timeout=2) as r:
            if r.status == 200:
                break
    except OSError:
        pass
    time.sleep(1)
else:
    raise SystemExit("Qdrant is not ready")'
fi
case "$mode" in
  lean|copilot)
    command -v lake >/dev/null
    project=lean
    [ "$mode" != copilot ] || project=lean-copilot
    (
      cd "examples/math-discovery/$project"
      if [ ! -f lake-manifest.json ]; then lake update; fi
      lake exe cache get
      if [ "$mode" = copilot ]; then
        lake exe LeanCopilot/download
        lake build LeanCopilot
      fi
    )
    ;;
  jev)
    python3 -c 'import urllib.request; urllib.request.urlopen("http://127.0.0.1:8008/openapi.json", timeout=5).close()' ||
      { printf '%s\n' 'Start the optional JevAny service as documented in README.md first.' >&2; exit 1; }
    ;;
esac
go test -count=1 ./examples/math-discovery
printf '%s\n' "Setup complete. Run: sh examples/math-discovery/scripts/run.sh $mode research-001"
