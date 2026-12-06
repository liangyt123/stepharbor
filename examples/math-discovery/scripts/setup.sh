#!/usr/bin/env sh
set -eu
command -v go >/dev/null
command -v ollama >/dev/null
ollama pull phi4-mini-reasoning
printf '%s\n' 'From repository root: go run ./examples/math-discovery -id math-local-001'
