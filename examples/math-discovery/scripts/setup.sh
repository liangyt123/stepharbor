#!/usr/bin/env sh
set -eu
scripts=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
command -v python3 >/dev/null || { echo 'Install Python 3 first.' >&2; exit 1; }
exec python3 "$scripts/bootstrap.py" setup "$@"
