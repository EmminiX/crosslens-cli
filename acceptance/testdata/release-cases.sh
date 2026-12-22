#!/usr/bin/env bash
# release-cases.sh [case...]: runs acceptance/release.sh in a scratch repository, one case at a time.
# Run it from the repository root: bash acceptance/testdata/release-cases.sh hit
# Cases: all two lessons lessons_hit lessons_untracked unknown nolist empty zsh hit blind whitespace   (no argument runs every case)
# The scratch repository is a copy of this working tree, one clean commit and a stub dist/
# archive. The base tree intentionally has no lessons directory; the lessons cases add a valid
# tracked lesson and fixture when they need that scope. The deny list is made up here and built so
# no source line holds the term whole. Nothing private is read or written.
[ -n "${BASH_VERSION:-}" ] || { echo "CASE FAIL: run this with bash" >&2; exit 1; }
set -euo pipefail
# shellcheck disable=SC2046
unset $(git rev-parse --local-env-vars)
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 COPYFILE_DISABLE=1
fail() { echo "CASE FAIL: $*" >&2; exit 1; }
[ -f acceptance/release.sh ] || fail "acceptance/release.sh does not exist"
ROOT="$PWD"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/crosslens-release-cases.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT
trap 'exit 130' INT; trap 'exit 143' TERM; trap 'exit 129' HUP
TERM_SECRET="$(printf 'amber%sgrove' lantern)"
printf '%s\n' "$TERM_SECRET" >"$TMP/deny.txt"
: >"$TMP/empty.txt"

scratch() { # scratch <name>: a copy of the working tree with one clean commit and a stub archive
  local d="$TMP/$1"
  mkdir -p "$d"
  git ls-files -z --cached --others --exclude-standard | tar -cf - --null -T - | tar -xf - -C "$d"
  (cd "$d" && git init -q && git add -A &&
    git -c user.name=gate -c user.email=gate@example.com commit -q --no-verify -m seed)
  mkdir -p "$d/dist/stage" # built archives are never tracked
  printf 'stub\n' >"$d/dist/stage/crosslens"
  tar -czf "$d/dist/crosslens_stub.tar.gz" -C "$d/dist/stage" crosslens
  rm -r "$d/dist/stage"
}
# run_in <dir> <command...>: output in out and err, status in RC, taken in the same statement.
run_in() { local d="$1"; shift; RC=0; (cd "$d" && "$@") >"$TMP/out" 2>"$TMP/err" || RC=$?; }
want_rc() { [ "$RC" -eq "$1" ] || { tail -n 5 "$TMP/err" >&2; fail "$2: want exit $1, got $RC"; }; }
want_err() { grep -q "$1" "$TMP/err" || { tail -n 5 "$TMP/err" >&2; fail "stderr lacks: $1"; }; }
want_out() { grep -q "$1" "$TMP/out" || { tail -n 8 "$TMP/out" >&2; fail "stdout lacks: $1"; }; }
quiet() { ! grep -q "$TERM_SECRET" "$TMP/out" "$TMP/err" || fail "output carries the denied term"; }
release() { local list="$1"; shift; CROSSLENS_DENYLIST="$list" bash acceptance/release.sh "$@"; }

lesson() { # lesson <scratch dir>: a valid tracked lesson and its matching fixture
  local d="$1"
  mkdir -p "$d/docs/lessons" "$d/fixtures"
  printf 'Id: L-777\nEnforced by: fixture fixtures/review-lesson.txt\n' >"$d/docs/lessons/clean.md"
  printf 'fixture for L-777\n' >"$d/fixtures/review-lesson.txt"
  (cd "$d" && git add docs/lessons/clean.md fixtures/review-lesson.txt)
}

case_all() {
  scratch all
  run_in "$TMP/all" release "$TMP/deny.txt"
  want_rc 0 "all four scopes"
  want_out 'scope lessons: absent'
  want_out 'scopes run: tree history archives'
}
case_two() {
  scratch two
  run_in "$TMP/two" release "$TMP/deny.txt" "tree lessons"
  want_rc 0 "two named scopes"
}
case_lessons() {
  scratch lessons
  lesson "$TMP/lessons"
  run_in "$TMP/lessons" release "$TMP/deny.txt" lessons
  want_rc 0 "a valid populated lessons scope"
  want_out 'scopes run: lessons'
}
case_lessons_hit() {
  scratch lessons-hit
  lesson "$TMP/lessons-hit"
  printf 'a lesson about %s\n' "$TERM_SECRET" >>"$TMP/lessons-hit/docs/lessons/clean.md"
  (cd "$TMP/lessons-hit" && git add docs/lessons/clean.md)
  run_in "$TMP/lessons-hit" release "$TMP/deny.txt" lessons
  want_rc 1 "a planted lessons leak"
  want_err 'leak check failed for scope lessons (exit 1)'
  quiet
}
case_unknown() {
  scratch unknown
  run_in "$TMP/unknown" release "$TMP/deny.txt" "tree bogus"
  want_rc 1 "an unknown scope"
  want_err "unknown scope: bogus"
}
case_nolist() {
  scratch nolist
  run_in "$TMP/nolist" env -u CROSSLENS_DENYLIST bash acceptance/release.sh tree
  want_rc 1 "no deny list variable"
  want_err "set CROSSLENS_DENYLIST"
  ! grep -qF '${CROSSLENS_DENYLIST:?' acceptance/release.sh || fail "release.sh uses the :? form"
}
case_empty() {
  scratch empty
  run_in "$TMP/empty" release "$TMP/empty.txt" tree
  want_rc 1 "an empty deny list"
  want_err "deny list is missing or empty"
  run_in "$TMP/empty" release "$TMP/does-not-exist.txt" tree
  want_rc 1 "a missing deny list"
  want_err "deny list is missing or empty"
}
case_zsh() {
  scratch zsh
  run_in "$TMP/zsh" env CROSSLENS_DENYLIST="$TMP/deny.txt" zsh acceptance/release.sh tree
  want_rc 1 "a start under zsh"
  want_err "run this gate with bash"
}
case_hit() {
  scratch hit
  printf 'a note about %s here\n' "$TERM_SECRET" >"$TMP/hit/docs/planted.md"
  (cd "$TMP/hit" && git add docs/planted.md)
  run_in "$TMP/hit" release "$TMP/deny.txt" tree
  want_rc 1 "a planted hit"
  want_err "leak check failed for scope tree (exit 1)"
  quiet
}
case_blind() { # a copy whose scan ignores the checker's exit and output must not survive prove-gates
  scratch blind
  local d="$TMP/blind"
  grep -v -e '\[ "\$rc" -eq 0 \] || fail "leak check failed' "$d/acceptance/release.sh" |
    awk '/^  jq -e --arg s/ {skip=1} skip { if ($0 ~ /scan and return zero hits"$/) skip=0; next } {print}' >"$d/acceptance/release-blind.sh"
  cmp -s "$d/acceptance/release.sh" "$d/acceptance/release-blind.sh" && fail "the blind copy equals the original"
  grep -q 'jq -e --arg s' "$d/acceptance/release-blind.sh" && fail "the blind copy still checks the output"
  run_in "$d" env CROSSLENS_DENYLIST="$TMP/deny.txt" bash acceptance/prove-gates.sh release-blind
  want_rc 1 "prove-gates on a blind scan"
  want_err 'passed with \$LEAKCHECK replaced by the ok-empty stub'
}

case_lessons_untracked() {
  scratch lessons-untracked
  (cd "$TMP/lessons-untracked" && git rm -qr -- docs/lessons &&
    git -c user.name=gate -c user.email=gate@example.com commit -q --no-verify -m "drop lessons")
  run_in "$TMP/lessons-untracked" release "$TMP/deny.txt" lessons
  want_rc 1 "an untracked lessons scope"
  want_err "scope lessons: absent"
}

case_whitespace() {
  scratch whitespace
  run_in "$TMP/whitespace" release "$TMP/deny.txt" " "
  want_rc 2 "whitespace-only scope list"
  want_err "empty or whitespace-only scope list"
  run_in "$TMP/whitespace" release "$TMP/deny.txt" ""
  want_rc 2 "empty scope list"
  want_err "empty or whitespace-only scope list"
}

CASES="${*:-all two lessons lessons_hit lessons_untracked unknown nolist empty zsh hit blind whitespace}"
for c in $CASES; do
  declare -F "case_$c" >/dev/null || fail "unknown case: $c"
  "case_$c"
  echo "case $c: ok"
done
