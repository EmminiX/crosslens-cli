#!/usr/bin/env bash
# The planted failures of the release gate (plan 6.4): bash acceptance/release-controls.sh <dist dir>
# Not a gate: it never builds a tool itself, each run of release.sh in a candidate does that.
# Control 1 runs the scopes in CROSSLENS_CONTROL_SCOPES, default all four (the release requirement).
# A value that drops one of those four is refused: the variable narrows a run, it does not waive a scope.
# Needs CROSSLENS_DENYLIST and CROSSLENS_RELEASE_AUTHOR ("Name <address>"). Writes only under mktemp.
set -euo pipefail
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 COPYFILE_DISABLE=1
fail() { echo "GATE FAIL: $*" >&2; exit 1; }
[ "$#" -eq 1 ] && [ -d "$1" ] || { echo "usage: release-controls.sh <dist dir>" >&2; exit 2; }
[ -n "${CROSSLENS_DENYLIST:-}" ] || fail "set CROSSLENS_DENYLIST to the private deny list path"
[ -n "${CROSSLENS_RELEASE_AUTHOR:-}" ] || fail "set CROSSLENS_RELEASE_AUTHOR to the public author, Name <address>"
export CROSSLENS_DENYLIST
DIST="$(cd "$1" && pwd)"
W="$(mktemp -d "${TMPDIR:-/tmp}/crosslens-controls.XXXXXX")"
trap 'rm -rf "$W"' EXIT
a="${CROSSLENS_RELEASE_AUTHOR%% <*}"; e="${CROSSLENS_RELEASE_AUTHOR#*<}"; e="${e%>}"
export GIT_AUTHOR_NAME="$a" GIT_COMMITTER_NAME="$a" GIT_AUTHOR_EMAIL="$e" GIT_COMMITTER_EMAIL="$e"

# release <repo> <dist> <scopes...>: run the gate there. Sets OUT and RC, never aborts.
release() {
  local repo="$1" dist="$2"; shift 2
  RC=0; OUT="$(cd "$repo" && CROSSLENS_DIST="$dist" bash acceptance/release.sh "$*" 2>&1)" || RC=$?
}
# expect_fail <text>: the last run failed and said so.
expect_fail() {
  [ "$RC" -ne 0 ] || fail "the planted failure passed: $1"
  case "$OUT" in *"$1"*) ;; *) fail "the run failed without saying '$1': $(printf '%s\n' "$OUT" | tail -n 3)" ;; esac
}
# repack <dist copy> <command...>: validate and unpack the first tar.gz of the copy, run the
# command in the unpacked directory, pack it again under the same name. Sets ARCH. Link and
# traversal entries are refused before extraction, so no archive member can write outside x.
repack() {
  local d="$1"; shift
  ARCH="$(ls "$d"/*.tar.gz | head -n 1)"
  local member kind up='..'
  while IFS= read -r member; do
    case "$member" in
      /*|"$up"|"$up"/*|*/"$up"/*|*/"$up") fail "archive member leaves extraction directory" ;;
    esac
  done < <(tar -tzf "$ARCH")
  while IFS= read -r kind; do
    case "$kind" in
      -|d) ;;
      l|h) fail "archive contains a link entry" ;;
      *) fail "archive contains a non-regular entry" ;;
    esac
  done < <(LC_ALL=C tar -tvzf "$ARCH" | cut -c1)
  mkdir "$d/x" && tar --no-same-owner --no-same-permissions -xzf "$ARCH" -C "$d/x" &&
    (cd "$d/x" && "$@" && find . -mindepth 1 ! -type d -print0 | LC_ALL=C tar --numeric-owner --uid 0 --gid 0 --null --files-from=- -czf "$ARCH")
  rm -rf "$d/x"
}

CAND="$W/candidate"; mkdir "$CAND"
git archive HEAD | tar -x -C "$CAND"
git -C "$CAND" init -q && git -C "$CAND" add -A && git -C "$CAND" commit -q -m "release candidate"

SCOPES="${CROSSLENS_CONTROL_SCOPES:-tree lessons history archives}"
for need in tree lessons history archives; do
  case " $SCOPES " in
    *" $need "*) ;;
    *) fail "scope list drops $need" ;;
  esac
done
release "$CAND" "$DIST" "$SCOPES"
[ "$RC" -eq 0 ] || fail "the candidate does not pass the scopes ($SCOPES): $(printf '%s\n' "$OUT" | tail -n 3)"
ran="$(printf '%s\n' "$OUT" | sed -n 's/^scopes run://p' | tail -n 1)"
absent="$(printf '%s\n' "$OUT" | sed -n 's/^scopes absent://p' | tail -n 1)"
echo "PASS 1 a synthetic single-commit candidate passes the scopes run:${ran:- none}; absent:${absent:- none}. This is not this branch's history: run bash tools/release/prepublish.sh in the repository to be pushed"

cp -R "$DIST" "$W/d2"
repack "$W/d2" sh -c 'echo notes >notes.txt'
release "$CAND" "$W/d2" archives
expect_fail "path off the allowlist"
echo "PASS 2 an extra file in an archive is off the allowlist"

git clone -q "$CAND" "$W/clone"
mkdir "$W/clone/notes" && echo notes >"$W/clone/notes/private.txt"
git -C "$W/clone" add -A && git -C "$W/clone" commit -q -m "planted path"
release "$W/clone" "$DIST" tree
expect_fail "path off the allowlist"
git -C "$W/clone" rm -q notes/private.txt && git -C "$W/clone" commit -q -m "remove planted path"
release "$W/clone" "$DIST" history
expect_fail "path off the allowlist"
echo "PASS 3 a committed path off the allowlist fails tree and independently fails history"

cp -R "$DIST" "$W/d4"
repack "$W/d4" sh -c 'test -f crosslens && printf "\n/Us%s\n" ers/someone/build >>crosslens'
release "$CAND" "$W/d4" archives
expect_fail "leak check failed for scope archives"
echo "PASS 4 a home path inside a binary fails the archives scan"

cp -R "$DIST" "$W/d5"
printf 'untouched\n' >"$W/d5/marker"
repack "$W/d5" sh -c 'up=..; rm crosslens; ln -s "./$up/marker" crosslens'
before="$(cat "$W/d5/marker")"
if (repack "$W/d5" sh -c 'printf planted >crosslens'); then
  fail "a hostile archive link was extracted"
fi
[ "$(cat "$W/d5/marker")" = "$before" ] || fail "a hostile archive link changed an outside marker"
echo "PASS 5 a hostile archive link is refused before extraction"
