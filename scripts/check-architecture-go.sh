
#!/usr/bin/env bash
set -Eeuo pipefail

ROOT="$(git rev-parse --show-toplevel)"
cd "$ROOT"

MODE="${1:---pinned}"

echo "Current compiler:"
go version

case "$MODE" in
  --pinned)
    echo "Using project baseline Go 1.25.0"
    GOTOOLCHAIN=go1.25.0 go version

    echo "=== Consumer Skill ==="
    GOTOOLCHAIN=go1.25.0 go test ./cmd/stepharbor \
      -run '^TestConsumerSkillFastPath$' -count=1

    echo "=== Architecture Audit ==="
    GOTOOLCHAIN=go1.25.0 go test ./tools/architecture-audit \
      -count=1

    echo "=== Dependency versions ==="
    GOTOOLCHAIN=go1.25.0 go list -m golang.org/x/tools
    ;;

  --upgrade-tools)
    echo "Upgrading x/tools for Go 1.27+ compatibility"

    if ! git diff --quiet HEAD -- go.mod go.sum; then
      echo "go.mod/go.sum has local changes; refusing to overwrite."
      exit 1
    fi

    BACKUP="$(mktemp -d)"
    cp go.mod "$BACKUP/go.mod"
    cp go.sum "$BACKUP/go.sum"

    echo "Backup: $BACKUP"

    # x/tools v0.52 requires Go 1.26.
    GOTOOLCHAIN=auto go mod edit -go=1.26.0
    GOTOOLCHAIN=auto go get golang.org/x/tools@v0.52.0
    GOTOOLCHAIN=auto go mod tidy

    echo "=== Verify dependency ==="
    GOTOOLCHAIN=auto go list -m golang.org/x/tools

    echo "=== Architecture Audit ==="
    GOTOOLCHAIN=auto go test ./tools/architecture-audit \
      -count=1

    echo "=== Consumer Skill ==="
    GOTOOLCHAIN=auto go test ./cmd/stepharbor \
      -run '^TestConsumerSkillFastPath$' -count=1
    ;;

  *)
    echo "Usage: bash scripts/check-architecture-go.sh [--pinned|--upgrade-tools]"
    exit 1
    ;;
esac

echo "=== Diff check ==="
git diff --check

echo "=== Git status ==="
git status --short

echo "All selected checks passed."
