#!/usr/bin/env sh
# Use existing prepared local services; never download a second model.
set -eu
scripts=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
root=$(CDPATH= cd -- "$scripts/../../.." && pwd)
cd "$root"
exec go run ./examples/math-discovery-temp "$@"
