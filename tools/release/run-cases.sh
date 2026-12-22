#!/usr/bin/env bash
# run-cases.sh: real Linux Docker regressions for the release runner's startup/exit contract.
set -euo pipefail

fail() { echo "RUN CASE FAIL: $1" >&2; exit 1; }

# Docker Desktop on macOS cannot reliably bind a just-created test fixture at the host's physical
# path. These cases exercise the Linux runtime contract and are deliberately run on a Linux host.
[ "$(uname -s)" = Linux ] || { echo "run cases: skipped (requires a Linux host)"; exit 0; }
command -v docker >/dev/null 2>&1 || fail "docker is not on PATH"
docker info >/dev/null 2>&1 || fail "docker daemon is not available"

root=$(cd "$(dirname "$0")/../.." && pwd -P)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/crosslens-run-cases.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

printf '#!/definitely/missing-interpreter\n' >"$tmp/missing-interpreter"
chmod +x "$tmp/missing-interpreter"
for code in 125 126 127 255; do
  printf '#!/bin/sh\nexit %s\n' "$code" >"$tmp/exit-$code"
  chmod +x "$tmp/exit-$code"
done
printf '#!/bin/sh\nprintf "standard output\\n"\nprintf "standard error\\n" >&2\n' >"$tmp/streams"
printf '#!/bin/sh\ncat\n' >"$tmp/stdin"
chmod +x "$tmp/streams" "$tmp/stdin"

expect_rc() { # expect_rc <status> <fixture>
  local want=$1 fixture=$2 rc=0
  (cd "$root" && bash tools/release/run.sh linux-x64 "$fixture") >/dev/null 2>"$tmp/stderr" || rc=$?
  [ "$rc" -eq "$want" ] || fail "$(basename "$fixture"): want exit $want, got $rc"
}

# A missing shebang interpreter prevents OCI from launching the process, so it is contractual 70.
expect_rc 70 "$tmp/missing-interpreter"

# These are successful shell launches. None may be reclassified from the Docker exit number alone.
for code in 125 126 127 255; do
  expect_rc "$code" "$tmp/exit-$code"
done

# An attached docker start preserves the program's two output streams and standard input.
(cd "$root" && bash tools/release/run.sh linux-x64 "$tmp/streams") >"$tmp/stdout" 2>"$tmp/stderr"
grep -qx 'standard output' "$tmp/stdout" || fail "stdout was not forwarded"
grep -qx 'standard error' "$tmp/stderr" || fail "stderr was not forwarded"
printf 'standard input\n' | (cd "$root" && bash tools/release/run.sh linux-x64 "$tmp/stdin") >"$tmp/input-out"
grep -qx 'standard input' "$tmp/input-out" || fail "stdin was not forwarded"

echo "run cases: ok"
