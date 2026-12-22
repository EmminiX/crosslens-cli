#!/usr/bin/env bash
# The last check before a public push. Run it inside the exact repository that will be pushed:
#   first release:      bash tools/release/prepublish.sh
#   follow-up release:  bash tools/release/prepublish.sh --after <full id of the published commit>
# It judges what a push would send, the commit and every ref, and not the files in this folder.
# Publish only from an export, never from the development repository. Needs CROSSLENS_DENYLIST.
# Push only the commit named on the PASS line. It pushes nothing itself.
# A first release is a fresh single-commit export, and every ref must be that commit itself.
# A follow-up is exactly one commit, by the public identity, on top of the commit that main of the
# public repository holds right now. Every ref must be the new commit or one of its ancestors.
# Create the release tag after publishing, or as a lightweight tag.
# CROSSLENS_PUBLIC_URL names another public repository, for the tests. A run with it set never prints
# a PASS line: its last line starts with OVERRIDE, and it clears nothing for a push.
set -euo pipefail
fail() { echo "PREPUBLISH REFUSED: $*" >&2; exit 1; }
state() { git -C "$1" rev-parse HEAD && git -C "$1" for-each-ref; }

# follow_up <published commit>: HEAD is one plain commit on top of what the public main holds. The
# same commit id means the same history below it, because an id covers all its ancestors.
follow_up() {
  local base="$1" author='crosslens <noreply@github.com>' url line people public
  url="${CROSSLENS_PUBLIC_URL:-https://github.com/EmminiX/crosslens-cli.git}"
  line="$(git rev-list --parents -n 1 HEAD)"
  [ "${line#* }" = "$base" ] || fail "HEAD is not exactly one commit on top of $base"
  people="$(git log -1 --format='%an <%ae>%n%cn <%ce>')"
  [ "$people" = "$author"$'\n'"$author" ] || fail "the author and the committer must both be $author"
  public="$(GIT_TERMINAL_PROMPT=0 git ls-remote "$url")"
  public="$(printf '%s\n' "$public" | sed -n $'s/^\\([0-9a-f]*\\)\trefs\\/heads\\/main$/\\1/p')"
  [ "$public" = "$base" ] || fail "main of $url is at ${public:-no commit}, not at $base"
  suffix=" after $base on $url"
}

# Each git answer has its own assignment: set -e stops there when git fails, while inside a test a
# failure would read as an empty, good answer.
check() {
  base="$1"
  suffix=""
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
  allowed="${commit%% *}"
  rule="the commit itself"
  if [ -n "$base" ]; then
    allowed="$(git rev-list HEAD)"
    rule="the commit or one of its ancestors"
  fi
  others="$(git for-each-ref --format='%(objectname)' | { grep -vFx "$allowed" || [ "$?" = 1 ]; } | wc -l)"
  [ "$others" -eq 0 ] || fail "$((others)) refs are not $rule: see git for-each-ref"
  if [ -n "$base" ]; then
    follow_up "$base"
  else
    count="$(git rev-list --all --count)"
    [ "$count" = 1 ] || fail "not a fresh single-commit export: $count commits are reachable"
  fi
  scanned="$(state .)"
  # Exit 0 is not enough: the gate prints its scopes only after each one loaded the list and scanned.
  scopes="tree lessons history"
  bash acceptance/release.sh "$scopes" | tee "$work/out" || fail "the release gate refused this repository"
  grep -Fqx "scopes run: $scopes" "$work/out" || fail "the release gate did not report its scans"
  now="$(state "$source")"
  [ "$now" = "$scanned" ] || fail "HEAD or the refs are not the ones that were scanned"
  word=PASS
  [ -z "${CROSSLENS_PUBLIC_URL:-}" ] || word=OVERRIDE
  echo "$word prepublish $commit$suffix"
}

base=""
if [ "$#" -ne 0 ]; then
  [ "$#" -eq 2 ] && [ "$1" = --after ] && [[ "$2" =~ ^[0-9a-f]{40}$ ]] ||
    fail "usage: prepublish.sh [--after <full 40-digit id of the published commit>]"
  base="$2"
fi
# The check always runs in a new shell that gets this list and nothing else of the caller's environment.
keep=(GOENV=off GOWORK=off GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_ATTR_NOSYSTEM=1 GIT_NO_REPLACE_OBJECTS=1)
for name in PATH HOME TMPDIR CROSSLENS_DENYLIST CROSSLENS_RELEASE_AUTHOR CROSSLENS_PUBLIC_URL GOPATH GOCACHE GOMODCACHE GOTOOLCHAIN; do
  value="${!name:-}"
  case "$name=$value" in TMPDIR=[!/]* | CROSSLENS_DENYLIST=[!/]*) value="$PWD/$value" ;; esac
  [ -z "$value" ] || keep+=("$name=$value")
done
exec /usr/bin/env -i "${keep[@]}" "$BASH" -c "set -euo pipefail; $(declare -f fail state follow_up check); check \"\$1\"" prepublish "$base"
