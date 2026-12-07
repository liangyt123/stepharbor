#!/usr/bin/env bash
# Build from the checked-out source. Never download and execute a remote script.
set -euo pipefail
umask 077
if (( $# > 1 )); then
  echo "usage: bash scripts/install-ai.sh [new-install-directory]" >&2
  exit 2
fi
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
target="${1:-$HOME/.local/share/stepharbor-ai}"
for cmd in go openssl python3; do
  command -v "$cmd" >/dev/null || { echo "Required command missing: $cmd" >&2; exit 1; }
done
mkdir -p "$(dirname "$target")"
parent="$(cd "$(dirname "$target")" && pwd)"
target="$parent/$(basename "$target")"
if [[ -e "$target" || -L "$target" ]]; then
  echo "Install directory already exists; choose a new directory: $target" >&2
  exit 1
fi
stage="$(mktemp -d "$parent/.stepharbor-ai.XXXXXX")"
trap 'rm -rf -- "$stage"' EXIT
mkdir "$stage/bin" "$stage/skills"
(cd "$root" && CGO_ENABLED=1 go build -o "$stage/bin/stepharbor" ./cmd/stepharbor)
(cd "$root/plugins/mcp" && go build -o "$stage/bin/stepharbor-mcp" .)
cp -R "$root/.agents/skills/stepharbor" "$stage/skills/"
openssl rand -hex 32 > "$stage/token"
chmod 600 "$stage/token"
cat > "$stage/stepharbor" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
base="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
if [[ -z "${STEPHARBOR_TOKEN:-}" ]]; then
  IFS= read -r STEPHARBOR_TOKEN < "$base/token"
fi
export STEPHARBOR_TOKEN
if [[ "${1:-}" == serve ]]; then
  shift
  exec "$base/bin/stepharbor" serve -db "$base/agent.db" "$@"
fi
exec "$base/bin/stepharbor" "$@"
SH
cat > "$stage/stepharbor-mcp" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
base="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
if [[ -z "${STEPHARBOR_TOKEN:-}" ]]; then
  IFS= read -r STEPHARBOR_TOKEN < "$base/token"
fi
export STEPHARBOR_TOKEN
exec "$base/bin/stepharbor-mcp" "$@"
SH
chmod 700 "$stage/stepharbor" "$stage/stepharbor-mcp"
python3 - "$target" "$stage" <<'PY'
import json
import pathlib
import sys
target, stage = map(pathlib.Path, sys.argv[1:])
command = str(target / "stepharbor-mcp")
(stage / "mcp-config.example.json").write_text(
    json.dumps({"mcpServers": {"stepharbor": {"command": command, "args": []}}}, indent=2) + "\n",
    encoding="utf-8",
)
(stage / "codex-config.example.toml").write_text(
    "[mcp_servers.stepharbor]\ncommand = " + json.dumps(command) + "\n",
    encoding="utf-8",
)
PY
# Reserve the destination without overwriting anything. A failed copy is
# reported; never delete a user-supplied directory on failure.
mkdir -m 700 "$target"
cp -R "$stage/." "$target/"
printf 'Installed: %s\nStart the service explicitly: %q serve\n' "$target" "$target/stepharbor"
printf 'Skill: %s/skills/stepharbor\nMCP configuration examples: %s\n' "$target" "$target"
