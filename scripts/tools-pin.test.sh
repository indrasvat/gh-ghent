#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export TOOL_PIN_LOG="$tmp/tools.log"
: >"$TOOL_PIN_LOG"
mkdir -p "$tmp/path" "$tmp/project"
cp "${1:-.}/Makefile" "${1:-.}/go.mod" "$tmp/project/"
export EXPECTED_GO
EXPECTED_GO="go$(awk '/^go /{print $2}' "$tmp/project/go.mod")"

for entry in golangci-lint:GOLANGCI gotestsum:GOTESTSUM lefthook:LEFTHOOK; do
  tool=${entry%:*}
  variable=${entry#*:}_VERSION
  version=$(awk -v key="$variable" '$1 == key && $2 == ":=" {print $3}' "$tmp/project/Makefile")
  bin="$tmp/project/.local/bin/$EXPECTED_GO/$version"
  mkdir -p "$bin"
  # shellcheck disable=SC2016 # variables expand when the stub runs
  printf '#!/bin/sh\nprintf "PATH: %%s\\n" "${0##*/}" >>"$TOOL_PIN_LOG"\nexit 97\n' >"$tmp/path/$tool"
  # shellcheck disable=SC2016 # variables expand when the stub runs
  printf '#!/bin/sh\ntest "$GOTOOLCHAIN" = "$EXPECTED_GO" || exit 98\nprintf "pinned: %%s %%s\\n" "${0##*/}" "$*" >>"$TOOL_PIN_LOG"\n' >"$bin/$tool"
  chmod +x "$bin/$tool" "$tmp/path/$tool"
done
# shellcheck disable=SC2016 # variables expand when the stub runs
printf '#!/bin/sh\ntest "$GOTOOLCHAIN" = "$EXPECTED_GO"\n' >"$tmp/path/go"
chmod +x "$tmp/path/go"

status=0
env -u MAKEFLAGS -u MFLAGS PATH="$tmp/path:$PATH" GOTOOLCHAIN=local make -C "$tmp/project" lint lint-fix fmt test hooks || status=$?
if grep '^PATH:' "$TOOL_PIN_LOG"; then
  printf 'A check tool ran from PATH.\n' >&2
  exit 1
fi
test "$status" -eq 0
for call in 'golangci-lint run ./...' 'golangci-lint run --fix ./...' 'golangci-lint fmt ./...' 'gotestsum --format' 'lefthook install'; do
  if ! grep -F "pinned: $call" "$TOOL_PIN_LOG" >/dev/null; then
    printf 'Missing pinned invocation: %s\n' "$call" >&2
    exit 1
  fi
done
printf 'Tool provenance OK (%s)\n' "$EXPECTED_GO"
