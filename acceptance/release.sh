#!/usr/bin/env bash
# uses: LEAKCHECK
# milestone: m0
# prove-args: tree
# The release gate: bash acceptance/release.sh ["scope scope ..."]. No argument runs all four scopes.
# The archives scope reads CROSSLENS_DIST (default dist).
# Plan 6.4. Only the leak check is used, so the build is the one the first milestone names:
# build.sh knows milestones m0 to m10 and no "release" (plan 4.5 derives the name from the script).
# prove-args names the scopes the proof script runs on the real tools: the lessons directory,
# the history (which still holds development-only paths) and dist/ exist only later.
CROSSLENS_MILESTONE=m0; export CROSSLENS_MILESTONE
. acceptance/lib.sh
[ -n "${CROSSLENS_DENYLIST:-}" ] || fail "set CROSSLENS_DENYLIST to the private deny list path"
export CROSSLENS_DENYLIST
[ -s "$CROSSLENS_DENYLIST" ] || fail "deny list is missing or empty"

WANT="${1-tree lessons history archives}"
WANT="${WANT#"${WANT%%[![:space:]]*}"}"
WANT="${WANT%"${WANT##*[![:space:]]}"}"
[ -n "$WANT" ] || { echo "release: empty or whitespace-only scope list" >&2; exit 2; }
CHECKED=""
RUN=""
ABSENT=""

scan() {  # scan <scope name> <leakcheck arguments...>
  local scope="$1"; shift
  local rc=0
  "$LEAKCHECK" --json "$@" >"$WORK/leak-$scope.json" || rc=$?
  [ "$rc" -eq 0 ] || fail "leak check failed for scope $scope (exit $rc)"
  jq -e --arg s "$scope" \
    '.scope == $s and .denylist_entries > 0 and .scanned > 0 and .hits == 0' \
    "$WORK/leak-$scope.json" >/dev/null || fail "scope $scope did not load the list, scan and return zero hits"
  CHECKED="$CHECKED $scope"
}

allow() {  # allow <allowlist mode...>: every path in that mode is on the release allowlist
  "$LEAKCHECK" --allowlist release/allowlist.txt "$@" || fail "path off the allowlist: $*"
}

# shellcheck disable=SC2086
for scope in $WANT; do
  case "$scope" in
    tree)     RUN="$RUN $scope"; scan tree --tree;               allow --tree ;;
    lessons)
      # A tracked lessons scope keeps the strict scan. Nothing tracked is a failed release:
      # recording the scope absent and comparing empty lists used to exit 0.
      if git ls-files -- docs/lessons | grep -q .; then
        RUN="$RUN $scope"
        scan lessons --strict docs/lessons
      else
        fail "scope $scope: absent"
      fi
      ;;
    history)  RUN="$RUN $scope"; scan history --history;         allow --history ;;
    archives) RUN="$RUN $scope"; scan archives --archives "${CROSSLENS_DIST:-dist}/"; allow --archives "${CROSSLENS_DIST:-dist}/" ;;
    *)        fail "unknown scope: $scope" ;;
  esac
done
expect_eq "$CHECKED" "$RUN" "scopes run"
echo "scopes run:$RUN"
[ -z "$ABSENT" ] || echo "scopes absent:$ABSENT"
