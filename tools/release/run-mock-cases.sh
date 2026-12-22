#!/usr/bin/env bash
# run-mock-cases.sh: shell control-flow regressions where Docker observation fails post-start.
set -euo pipefail

fail() { echo "RUN MOCK CASE FAIL: $1" >&2; exit 1; }

root=$(cd "$(dirname "$0")/../.." && pwd -P)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/crosslens-run-mock-cases.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"
printf '#!/bin/sh\nexit 125\n' >"$tmp/program"
chmod +x "$tmp/program"

cat >"$tmp/bin/docker" <<'EOS'
#!/usr/bin/env bash
case "$1" in
  info) exit 0 ;;
  image) exit 0 ;;
  create) printf 'mock-container\n' ;;
  start) exit 125 ;;
  inspect) exit 1 ;;
  rm) exit 0 ;;
  *) exit 99 ;;
esac
EOS
chmod +x "$tmp/bin/docker"

rc=0
(cd "$root" && PATH="$tmp/bin:$PATH" bash tools/release/run.sh linux-x64 "$tmp/program") >/dev/null 2>"$tmp/stderr" || rc=$?
[ "$rc" -eq 125 ] || fail "post-start inspect failure: want exit 125, got $rc"

echo "run mock cases: ok"
