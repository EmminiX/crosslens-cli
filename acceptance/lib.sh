# Gates run under Bash only, also when started from a zsh session: bash acceptance/mN.sh
[ -n "${BASH_VERSION:-}" ] || { echo "GATE FAIL: run this gate with bash" >&2; exit 1; }
set -euo pipefail
# Git sets GIT_INDEX_FILE, GIT_DIR and others for a hook. A gate that inherited them would rewrite
# the index of the repository it was started from. The gate is also hermetic: no global or system
# git configuration, so no hooks path, signing setting or template can change what it does.
# shellcheck disable=SC2046
unset $(git rev-parse --local-env-vars)
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
fail() { echo "GATE FAIL: $*" >&2; exit 1; }

# A tool variable is honoured only when it is exactly one of the two committed stubs, as a regular
# file whose directory is physically acceptance/stubs. Anything else, an inherited value, a path
# that reaches bin/ through "..", a symlink or a binary in bin/, is ignored: the tools are the
# ones built below.
pick() {
  case "$1" in
    "$PWD/acceptance/stubs/ok-empty"|"$PWD/acceptance/stubs/exit5")
      if [ -f "$1" ] && [ ! -L "$1" ] && [ "$(cd "${1%/*}" && pwd -P)" = "$(pwd -P)/acceptance/stubs" ]; then
        printf '%s' "$1"; return
      fi ;;
  esac
  printf '%s' "$2"
}

# The last thing a gate does is compare the tree with the one build.sh hashed before it vetted: a
# named test or the gate body that changed a source after the build comparison fails the gate, 5.
# The comparison is made by a copy of build.sh taken before the build, outside the tree, and that
# copy also runs the build: rewriting or removing acceptance/build.sh while the gate runs changes
# the tree, and nothing reloads the verifier from it.
WORK=""; TOOLS=""
finish() {
  local st=$?
  if [ "$st" -eq 0 ] && [ -n "$TOOLS" ] && ! bash "$TOOLS/verifier.sh" --recheck "$TOOLS"; then st=5; fi
  rm -rf "$WORK" "$TOOLS"
  exit "$st"
}
trap finish EXIT
trap 'exit 130' INT; trap 'exit 143' TERM; trap 'exit 129' HUP
WORK="$(mktemp -d "${TMPDIR:-/tmp}/crosslens-gate.XXXXXX")"
TOOLS="$(mktemp -d "${TMPDIR:-/tmp}/crosslens-build.XXXXXX")"
case "$(cd "$TOOLS" && pwd -P)/" in "$(pwd -P)"/*) fail "the build directory must be outside the repository" ;; esac
export CROSSLENS_STATE_DIR="$WORK/state"

# No gate trusts a binary it did not just build: vet, test and build the working tree now, in this
# invocation, into a directory that did not exist a moment ago. bin/ is never read.
MILESTONE="${CROSSLENS_MILESTONE:-$(basename "$0" .sh)}"
cp acceptance/build.sh "$TOOLS/verifier.sh"
rc=0; bash "$TOOLS/verifier.sh" "$MILESTONE" "$TOOLS" || rc=$?
[ "$rc" -eq 0 ] || exit "$rc"

BIN="$(pick "${BIN:-}" "$TOOLS/crosslens")"
LEAKCHECK="$(pick "${LEAKCHECK:-}" "$TOOLS/leakcheck")"
SCORE="$(pick "${SCORE:-}" "$TOOLS/score")"
MKFIXTURE="$(pick "${MKFIXTURE:-}" "$TOOLS/mkfixture")"
GO="$(pick "${GO:-}" go)"

# expect_rc <want> <command...>: run, capture the status at once, compare.
expect_rc() {
  local want="$1"; shift
  local rc=0
  "$@" >"$WORK/out" 2>"$WORK/err" || rc=$?
  [ "$rc" -eq "$want" ] || fail "want exit $want, got $rc: $*"
}

expect_eq() { [ "$1" = "$2" ] || fail "$3: want '$2', got '$1'"; }

# expect_json <file> <jq filter>: the filter must produce a true value.
expect_json() { jq -e "$2" "$1" >/dev/null || fail "assertion false on $1: $2"; }

# expect_tests <package> <test name>...: at least one literal name, Parent/child for a subtest.
# Only the named top-level tests run, and every named test or subtest must report a pass event.
expect_tests() {
  local pkg="$1"; shift
  [ "$#" -gt 0 ] || fail "expect_tests names no test for $pkg"
  local top name rc=0
  top="$(printf '%s\n' "$@" | cut -d/ -f1 | sort -u | paste -sd'|' -)"
  "$GO" test "$pkg" -count=1 -run "^($top)\$" -json >"$WORK/tests.json" || rc=$?
  [ "$rc" -eq 0 ] || fail "go test failed for $pkg (exit $rc)"
  for name in "$@"; do
    # jq 1.6 can return 4 when select emits nothing for the final package event.
    jq -se --arg t "$name" 'any(.[]; .Action == "pass" and .Test == $t)' \
      "$WORK/tests.json" >/dev/null || fail "test did not run and pass: $name"
  done
}

# new_run <tier> [prepare flags...]: build the fixture once, prepare a run, set RUN.
new_run() {
  [ -d "$WORK/fix" ] || "$MKFIXTURE" "$WORK/fix" >/dev/null || fail "mkfixture failed"
  [ -d "$WORK/fix" ] || fail "mkfixture made no fixture"
  RUN="$("$BIN" prepare "$WORK/fix" --ref HEAD --tier "$@")" || fail "prepare failed"
  [ -n "$RUN" ] || fail "prepare printed no run id"
}
