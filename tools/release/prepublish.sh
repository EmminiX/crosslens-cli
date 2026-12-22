#!/usr/bin/env bash
# The last check before a public push. Run it inside the exact repository that will be pushed:
#   bash tools/release/prepublish.sh
# It judges what a push would send, the commit and every ref, and not the files in this folder.
# Publish only from a fresh single-commit export, never from the development repository. Needs
# CROSSLENS_DENYLIST. Push only the commit named on the PASS line. It pushes nothing itself.
# Every ref must be that commit itself. Create the release tag after publishing, or as a lightweight tag.
set -euo pipefail
fail() { echo "PREPUBLISH REFUSED: $*" >&2; exit 1; }
state() { git -C "$1" rev-parse HEAD && git -C "$1" for-each-ref; }

# Each git answer has its own assignment: set -e stops there when git fails, while inside a test a
# failure would read as an empty, good answer.
check() {
  for name in shallow info/grafts; do
    file="$(git rev-parse --git-path "$name")"
    [ ! -e "$file" ] || fail "the file $name can hide history"
  done
  source="$(git rev-parse --show-toplevel)"
  work="$(mktemp -d "${TMPDIR:-/tmp}/crosslens-prepublish.XXXXXX")"
  trap 'rm -rf "$work"' EXIT
  export XDG_CONFIG_HOME="$work/config" # or git reads the attributes file in the home directory
  git init -q --template= "$work/repo"
  cd "$work/repo"
  git fetch -q --update-head-ok "$source" HEAD '+refs/*:refs/*'
  git checkout -qf --detach FETCH_HEAD
  commit="$(git log -1 --format='%H tree %T')"
  others="$(git for-each-ref --format='%(objectname)' | sed "/^${commit%% *}\$/d" | wc -l)"
  [ "$others" -eq 0 ] || fail "$((others)) refs are not the commit itself: see git for-each-ref"
  count="$(git rev-list --all --count)"
  [ "$count" = 1 ] || fail "not a fresh single-commit export: $count commits are reachable"
  scanned="$(state .)"
  # Exit 0 is not enough: the gate prints its scopes only after each one loaded the list and scanned.
  scopes="tree lessons history"
  bash acceptance/release.sh "$scopes" | tee "$work/out" || fail "the release gate refused this repository"
  grep -Fqx "scopes run: $scopes" "$work/out" || fail "the release gate did not report its scans"
  now="$(state "$source")"
  [ "$now" = "$scanned" ] || fail "HEAD or the refs are not the ones that were scanned"
  echo "PASS prepublish $commit"
}

# The check always runs in a new shell that gets this list and nothing else of the caller's environment.
[ "$#" -eq 0 ] || fail "this script takes no arguments"
keep=(GOENV=off GOWORK=off GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_ATTR_NOSYSTEM=1 GIT_NO_REPLACE_OBJECTS=1)
for name in PATH HOME TMPDIR CROSSLENS_DENYLIST CROSSLENS_RELEASE_AUTHOR GOPATH GOCACHE GOMODCACHE GOTOOLCHAIN; do
  value="${!name:-}"
  case "$name=$value" in TMPDIR=[!/]* | CROSSLENS_DENYLIST=[!/]*) value="$PWD/$value" ;; esac
  [ -z "$value" ] || keep+=("$name=$value")
done
exec /usr/bin/env -i "${keep[@]}" "$BASH" -c "set -euo pipefail; $(declare -f fail state check); check"
