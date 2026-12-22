#!/usr/bin/env bash
# uses: LEAKCHECK GO
# Written for bash 3.2, the macOS shell: no case inside a command substitution, no associative
# arrays, no mapfile, no case-changing expansions.
# M9: lessons and documentation. lib.sh has already vetted, tested and built the tree.
#
# Two kinds of assertion. The first group is hard: the gate stops at the first one that is false.
# The second group is about what only the licence holder can supply (the lessons, the release gate
# and the private papers) and is collected, so one run names everything that is still missing.
#
# The private papers are named by environment variables, never by a path in this file:
#   CROSSLENS_TRACE_SHEET   a file outside the repository, one row per lesson file:
#                           <lesson file name><TAB><1 or 2>, the audit the lesson came from
#   CROSSLENS_APPROVAL_NOTE a file outside the repository, with these lines:
#                           sheet <sha256 of the trace sheet>
#                           reader <sha256 of a lesson file> <lesson file name>
#                           holder <sha256 of a lesson file> <lesson file name>
. acceptance/lib.sh

PROBLEMS=""
problem() { PROBLEMS="$PROBLEMS
  - $*"; }
TAB="$(printf '\t')"
sha() { (sha256sum "$1" 2>/dev/null || shasum -a 256 "$1") | cut -d' ' -f1; }

# --- A missing deny list is exit 3, not a pass (the strict scan of the lessons).
expect_rc 3 env -u CROSSLENS_DENYLIST "$LEAKCHECK" --strict docs/lessons

# --- The strict patterns catch each structured identifier class. The samples are built here, from
# pieces, in a scratch repository with its own deny list: the strict scan reads tracked files under
# the directory it is given and judges them by the staged allowlist. Nothing private is involved.
printf 'qzxvwkpl\n' >"$WORK/deny.txt"
LEAK="$WORK/leak"
mkdir -p "$LEAK/release" "$LEAK/docs/lessons"
cp release/allowlist.txt "$LEAK/release/allowlist.txt"
sample() { # sample <dir> <text>: one lesson file in its own directory
  mkdir -p "$LEAK/docs/lessons/$1"
  printf '%s\n' "$2" >"$LEAK/docs/lessons/$1/lesson.md"
}
sample model-vendor "the reviewer was a clau$(printf de) model"
sample issue-number-key "tracked as ABC-$(printf 1234)"
sample issue-number-hash "tracked as #$(printf 4821)"
sample branch-name "merged from feat$(printf ure)/some-thing"
sample hex-id "at commit a1b2c3$(printf d4e5f6)"
sample wave-label "found in wa$(printf ve) 3"
sample percentage "an improvement of 40$(printf %%)"
sample year-month "in Marc$(printf h) 2025"
sample clean "two passes read the same snapshot and never saw each other"
git -C "$LEAK" init -q || fail "could not make the scratch repository"
git -C "$LEAK" add -A || fail "could not stage the strict samples"
strict_scan() { # strict_scan <dir>: JSON to $WORK/strict.json, exit code in $STRICT_RC
  STRICT_RC=0
  (cd "$LEAK" && CROSSLENS_DENYLIST="$WORK/deny.txt" "$LEAKCHECK" --json --strict "docs/lessons/$1") \
    >"$WORK/strict.json" 2>"$WORK/strict.err" || STRICT_RC=$?
}
for pair in model-vendor:model-vendor issue-number-key:issue-number issue-number-hash:issue-number \
  branch-name:branch-name hex-id:hex-id wave-label:wave-label percentage:percentage year-month:year-month; do
  strict_scan "${pair%%:*}"
  expect_eq "$STRICT_RC" 1 "strict scan exit for the ${pair%%:*} sample"
  jq -e --arg c "${pair##*:}" '.scanned > 0 and .hits > 0 and any(.hit_list[]; .class == $c)' "$WORK/strict.json" >/dev/null \
    || fail "the strict scan did not report class ${pair##*:} for the ${pair%%:*} sample"
done
strict_scan clean
expect_eq "$STRICT_RC" 0 "strict scan exit for the clean sample"
expect_json "$WORK/strict.json" '.scanned > 0 and .hits == 0'

# --- The named tests ran and passed.
expect_tests ./docs/lessons TestLessonsMapToChecks TestLessonsMapToChecks/good_lesson_passes TestLessonsMapToChecks/bad_lessons_fail
expect_tests ./cmd/crosslens TestQuickStart

# --- What is still to come: the release gate, the lessons and the private papers.
if [ -f acceptance/release.sh ]; then
  rc=0
  bash acceptance/release.sh "tree lessons" >"$WORK/release.out" 2>&1 || rc=$?
  [ "$rc" -eq 0 ] || problem "bash acceptance/release.sh \"tree lessons\" exited $rc"
else
  problem "acceptance/release.sh does not exist"
fi

NLESSONS=0
for f in docs/lessons/*.md; do
  [ -e "$f" ] || [ -L "$f" ] || continue
  NLESSONS=$((NLESSONS + 1))
  [ -f "$f" ] && [ ! -L "$f" ] || problem "$(basename "$f") is not a regular file"
done
[ "$NLESSONS" -gt 0 ] || problem "docs/lessons holds no lesson"

if [ "$NLESSONS" -gt 0 ]; then
  if [ -z "${CROSSLENS_TRACE_SHEET:-}" ] || [ ! -s "$CROSSLENS_TRACE_SHEET" ]; then
    problem "CROSSLENS_TRACE_SHEET does not name a non-empty file"
  else
    # Exactly one row per lesson: every row names a lesson that exists, none twice, none missing.
    expect_eq "$(wc -l <"$CROSSLENS_TRACE_SHEET" | tr -d ' ')" "$NLESSONS" "rows in the trace sheet"
    for f in docs/lessons/*.md; do
      n="$(basename "$f")"
      [ "$(grep -Fxc -e "$n${TAB}1" -e "$n${TAB}2" "$CROSSLENS_TRACE_SHEET")" -eq 1 ] || problem "the trace sheet does not have exactly one row for $n"
    done
    grep -q "${TAB}1\$" "$CROSSLENS_TRACE_SHEET" || problem "the trace sheet has no row from audit 1"
    grep -q "${TAB}2\$" "$CROSSLENS_TRACE_SHEET" || problem "the trace sheet has no row from audit 2"
  fi
  if [ -z "${CROSSLENS_APPROVAL_NOTE:-}" ] || [ ! -s "$CROSSLENS_APPROVAL_NOTE" ]; then
    problem "CROSSLENS_APPROVAL_NOTE does not name a non-empty file"
  else
    if [ -s "${CROSSLENS_TRACE_SHEET:-}" ]; then
      grep -Fxq "sheet $(sha "$CROSSLENS_TRACE_SHEET")" "$CROSSLENS_APPROVAL_NOTE" || problem "the approval note does not record the digest of the trace sheet"
    fi
    for f in docs/lessons/*.md; do
      n="$(basename "$f")"; d="$(sha "$f")"
      grep -Fxq "reader $d $n" "$CROSSLENS_APPROVAL_NOTE" || problem "no independent reader approval for $n at its current digest"
      grep -Fxq "holder $d $n" "$CROSSLENS_APPROVAL_NOTE" || problem "no licence holder approval for $n at its current digest"
    done
  fi
fi

[ -z "$PROBLEMS" ] || fail "the M9 gate is not satisfied:$PROBLEMS"
