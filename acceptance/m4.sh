#!/usr/bin/env bash
# uses: BIN MKFIXTURE SCORE GO
# Written for bash 3.2, the macOS shell: no case inside a command substitution, no associative
# arrays, no mapfile, no case-changing expansions.
# M4: re-read, searches, critique, converge, Markdown and JSON reports. lib.sh has already vetted,
# tested and built the tree, and $BIN, $MKFIXTURE and $SCORE are the tools it just built. Every
# case below runs on a run this gate creates for it, from the oracle and the critique plan.
. acceptance/lib.sh

oracle=fixtures/expected.json
plan=fixtures/critique-plan.json
subs=fixtures/submissions
mkdir "$WORK/reports"
nreports=0

# jq_ok <file> <jq args...>: the last argument is a filter that must produce a true value.
jq_ok() { local f="$1"; shift; jq -e "$@" "$f" >/dev/null || fail "assertion false on $f: ${*: -1}"; }
# expect_error <code>: stdout of the last command is one JSON object with this stable error code.
expect_error() { jq_ok "$WORK/out" --arg c "$1" '.error == $c'; }
pass_state() { "$BIN" status --run "$1" --json | jq -r --arg p "$2" '.passes[$p].state'; }
stage() { sed "s/run-placeholder/$2/" "$1" >"$3" || fail "could not stage $1"; }
# no_clean <file>: no report uses the word that says a run found nothing wrong (spec 7.6).
no_clean() { if grep -iqw clean "$1"; then fail "a report uses the word clean: $1"; fi; }

# seal <file> <run> <pass>
seal() { stage "$subs/$1" "$2" "$WORK/seal-$3.json"; expect_rc 0 "$BIN" submit --run "$2" --pass "$3" "$WORK/seal-$3.json"; }
# setup_case <case>: a fresh run at the case's tier, with the case's passes sealed. Sets RUN.
setup_case() {
  local f
  new_run "$(jq -r --arg c "$1" '.cases[$c].tier' "$plan")"
  for f in $(jq -r --arg c "$1" '.cases[$c].passes[]' "$plan"); do seal "$f" "$RUN" "$(jq -r .pass "$subs/$f")"; done
}
# critique_rc <want> <case> <run> [variant]: the canned critique through acceptance/critique.sh.
critique_rc() {
  local want="$1"; shift
  expect_rc "$want" env BIN="$BIN" PLAN="$plan" FOREIGN_RUN="${FOREIGN_RUN:-}" bash acceptance/critique.sh "$1" "$2" "$WORK/critique-$2.json" "${3:-}"
}
# report_rc <want> <run> <format> [flags]: the report goes to a file, whatever the exit code. Sets REPORT.
report_rc() {
  local want="$1" run="$2" fmt="$3"; shift 3
  nreports=$((nreports + 1))
  REPORT="$WORK/reports/$nreports.$fmt"
  expect_rc "$want" "$BIN" report --run "$run" --format "$fmt" --out "$REPORT" "$@"
  [ -s "$REPORT" ] || fail "no report was written for exit $want"
  no_clean "$REPORT"
}
# score <report>: the scorer object, in $WORK/score.json.
score() { expect_rc 0 "$SCORE" --report "$1" --expected "$oracle" --json; cp "$WORK/out" "$WORK/score.json"; }
# scope_label <key>: the label a report prints for a scope class. The case lives in a function body,
# because bash 3.2 cannot parse a case inside a command substitution.
scope_label() {
  case "$1" in
    selected) echo "Selected" ;;
    excluded_by_operator) echo "Excluded by the operator" ;;
    excluded_by_policy) echo "Excluded by policy" ;;
    *) echo "Not captured" ;;
  esac
}
# ids_of_case <case>: the finding ids the case's pass files submit, sorted, as a JSON array.
ids_of_case() { local f; for f in $(jq -r --arg c "$1" '.cases[$c].passes[]' "$plan"); do cat "$subs/$f"; done | jq -sc '[.[].findings[].id] | sort'; }

# --- The tests that hold the packages to the plan really ran and passed.
expect_tests ./internal/render/... TestEscape/H07_markdown TestEscape/H07_json TestCode TestEscapeAutolinks TestTierLine TestThreshold TestAbsenceLabelAndNoFindingsLine
expect_tests ./internal/evidence/... TestH14/symlink_request_refused TestH14/impossible_search_capped_at_unresolved TestWindow TestSearch TestSearchDoesNotConfirmAGuessAtASecret TestBind
expect_tests ./internal/converge/... TestProposedMatchesAndTriggers TestCheck TestStatus TestConverge
expect_tests ./cmd/crosslens TestCritiqueStages TestCritiqueFlow TestConvergeNeedsTheCritique TestTrueT0 TestPrecedence TestAbandon TestStateKeepsNoRawSecret TestConvergedRunIsUnchanged TestStatusThreshold
expect_tests ./tools/score TestScore/a_good_report TestScore/a_missing_P1 TestScore/a_confirmed_decoy TestScore/a_duplicated_finding_id

# --- Full T2. Both good passes, the re-read list of the oracle, the canned critique, converge, report, score.
setup_case full-t2
R_FULL="$RUN"
expect_rc 0 "$BIN" reread --run "$R_FULL" --json
jq -S '[.reread[] | {finding, triggers}]' "$WORK/out" >"$WORK/rr-got.json"
jq -S '.runs["full-t2"].reread' "$oracle" >"$WORK/rr-want.json"
cmp -s "$WORK/rr-got.json" "$WORK/rr-want.json" || fail "reread --json differs from the oracle's list"
jq -S '.proposed_matches' "$WORK/out" >"$WORK/pm-got.json"
jq -S '.runs["full-t2"].proposed_matches' "$oracle" >"$WORK/pm-want.json"
cmp -s "$WORK/pm-got.json" "$WORK/pm-want.json" || fail "the proposed matches differ from the oracle's"
critique_rc 0 full-t2 "$R_FULL"
expect_rc 0 "$BIN" converge --run "$R_FULL"
expect_rc 0 "$BIN" report --run "$R_FULL" --format json --out "$WORK/r.json"
nreports=$((nreports + 1)); cp "$WORK/r.json" "$WORK/reports/$nreports.json"; no_clean "$WORK/r.json"
score "$WORK/r.json"
jq_ok "$WORK/score.json" '.planted == 7 and .planted_p1 == 3 and .decoys_confirmed == 0 and .decoy_advisories <= 1 and .tier == "T2" and .run_status == "complete"'
cp "$WORK/r.json" "$WORK/full.json"
# Every status, group and the conflict count of the run agree with the oracle.
check_outcome() { # check_outcome <case> <report json>
  local s want got
  for s in confirmed merged dropped unresolved; do
    got="$(jq -c --arg s "$s" '[.findings[] | select(.status == $s) | .id] | sort' "$2")"
    want="$(jq -c --arg c "$1" --arg s "$s" '.runs[$c].expect[$s] | sort' "$oracle")"
    expect_eq "$got" "$want" "$1: findings $s"
  done
  got="$(jq -c '[.groups[] | {target, members: (.members | sort)}] | sort_by(.target)' "$2")"
  want="$(jq -c --arg c "$1" '[.runs[$c].expect.groups[] | {target, members: (.members | sort)}] | sort_by(.target)' "$oracle")"
  expect_eq "$got" "$want" "$1: groups"
  expect_eq "$(jq '.conflicts | length' "$2")" "$(jq --arg c "$1" '.runs[$c].expect.conflict_entries' "$oracle")" "$1: conflict entries"
  expect_eq "$(ids_of_case "$1")" "$(jq -c '[.findings[].id] | sort' "$2")" "$1: every submitted finding id exactly once"
  while IFS=$'\t' read -r id sev; do
    expect_eq "$(jq -r --arg i "$id" '.findings[] | select(.id == $i) | .policy_severity' "$2")" "$sev" "$1: policy_severity of $id"
  done < <(jq -r --arg c "$1" '(.runs[$c].policy_severity // {}) | to_entries[] | [.key, .value] | @tsv' "$oracle")
}
check_outcome full-t2 "$WORK/r.json"
# The schema of the published report holds for the file just written.
jq -e '.schema == "crosslens.report/1" and (.findings | length) == 15 and (.receipts | length) > 15 and (.assessments | length) == 15' "$WORK/r.json" >/dev/null || fail "the report lacks its rows"

# --- Receipts are bound. Each negative variant exits 5 with its own error code and changes nothing.
want_variants="$(jq '[.variants[] | select(.exit == 5)] | length' "$plan")"
[ "$want_variants" -gt 0 ] || fail "the plan lists no negative variant"
count=0
for name in $(jq -r '.variants[] | select(.exit == 5) | .name' "$plan"); do
  c="$(jq -r --arg n "$name" '.variants[] | select(.name == $n) | .case' "$plan")"
  FOREIGN_RUN=""
  if [ "$(jq -r --arg n "$name" '.variants[] | select(.name == $n) | .op' "$plan")" = foreign_run_receipts ]; then
    setup_case "$c"; FOREIGN_RUN="$RUN"
  fi
  setup_case "$c"
  critique_rc "$(jq -r --arg n "$name" '.variants[] | select(.name == $n) | .exit' "$plan")" "$c" "$RUN" "$name"
  expect_error "$(jq -r --arg n "$name" '.variants[] | select(.name == $n) | .error' "$plan")"
  "$BIN" status --run "$RUN" --json >"$WORK/st.json"
  jq_ok "$WORK/st.json" --argjson n "$(ids_of_case "$c" | jq length)" '(.findings | length) == $n and all(.findings[]; .status == "candidate")'
  count=$((count + 1))
done
FOREIGN_RUN=""
expect_eq "$count" "$want_variants" "negative critique variants run against the plan's count"

# --- Order does not matter: the reversed assessment file converges to the same findings.
setup_case full-t2
critique_rc 0 full-t2 "$RUN"
expect_rc 0 "$BIN" converge --run "$RUN"
"$BIN" status --run "$RUN" --json | jq -S '.findings' >"$WORK/fwd.json"
setup_case full-t2
critique_rc "$(jq -r '.variants[] | select(.name == "reverse-order") | .exit' "$plan")" full-t2 "$RUN" reverse-order
jq -e '.assessments[0].finding == "B-0005"' "$WORK/critique-$RUN.json" >/dev/null || fail "the reversed file is not reversed"
expect_rc 0 "$BIN" converge --run "$RUN"
"$BIN" status --run "$RUN" --json | jq -S '.findings' >"$WORK/rev.json"
[ "$(jq length "$WORK/fwd.json")" -eq 15 ] || fail "the forward run has no findings"
cmp -s "$WORK/fwd.json" "$WORK/rev.json" || fail "the reversed assessment file gives other findings"

# --- A merge cannot hide a defect: the P1 finding merged into a P3 target still reaches policy.
setup_case group-1-hide
critique_rc 0 group-1-hide "$RUN"
expect_rc 0 "$BIN" converge --run "$RUN"
report_rc 8 "$RUN" json --fail-on P1
jq_ok "$REPORT" '(.findings[] | select(.id == "B-0001")) | .status == "confirmed" and .policy_severity == "P1" and .severity == "P3"'
jq_ok "$REPORT" '.threshold_exceeded == true and .run_status == "complete"'
check_outcome group-1-hide "$REPORT"

# --- Tool-only fields: a receipt object written by hand is code 5 in an assessment and in an envelope.
setup_case h07
jq -n --arg r "$RUN" '{schema: "crosslens.critique/1", run: $r, reviewer: {kind: "harness", name: "h", model: "m"},
  assessments: [{schema: "crosslens.assessment/1", finding: "A-0001", decision: "keep", reason: "x",
  receipts: [{id: "R-0001", kind: "window", finding: "A-0001"}], new_bucket: null, new_severity: null, merge_into: null, search_adequacy: null}]}' >"$WORK/hand.json"
expect_rc 5 "$BIN" submit --run "$RUN" --critique "$WORK/hand.json"
expect_error tool-only-field
"$BIN" status --run "$RUN" --json >"$WORK/st.json"
jq_ok "$WORK/st.json" 'all(.findings[]; .status == "candidate")'
new_run T1
jq --arg r "$RUN" '.run = $r | .receipts = [{id: "R-0001", kind: "span", finding: "A-0001"}]' "$subs/good-a.json" >"$WORK/hand-env.json"
expect_rc 5 "$BIN" submit --run "$RUN" --pass A "$WORK/hand-env.json"
expect_error tool-only-field
expect_eq "$(pass_state "$RUN" A)" open "pass A after an envelope with a receipt object"

# --- Absence: the D-06 claim with the irrelevant search ends unresolved and the report says what it is.
setup_case absence-irrelevant
critique_rc 0 absence-irrelevant "$RUN"
expect_rc 0 "$BIN" converge --run "$RUN"
report_rc 0 "$RUN" json
check_outcome absence-irrelevant "$REPORT"
jq_ok "$REPORT" 'all(.findings[]; .status != "confirmed")'
report_rc 0 "$RUN" md
for needle in "Absence claim: search-backed absence claim, not proof that the control is missing" "zzq_no_such_string_zzq" "qqv_no_such_string_qqv" "Matches: 0" "Scope: \`inventory\`"; do
  grep -qF -- "$needle" "$REPORT" || fail "the Markdown report lacks: $needle"
done

# --- Grouping: every case of plan section 4.3 on its own run.
for g in group-1 group-2 group-3 group-4; do
  setup_case "$g"
  expect_rc 0 "$BIN" reread --run "$RUN" --json
  jq -S '[.reread[] | {finding, triggers}]' "$WORK/out" >"$WORK/rr-got.json"
  jq -S --arg c "$g" '.runs[$c].reread' "$oracle" >"$WORK/rr-want.json"
  cmp -s "$WORK/rr-got.json" "$WORK/rr-want.json" || fail "$g: reread --json differs from the oracle's list"
  expect_eq "$(jq -c '.proposed_matches' "$WORK/out")" "$(jq -c --arg c "$g" '.runs[$c].proposed_matches' "$oracle")" "$g: proposed matches before the critique"
  "$BIN" status --run "$RUN" --json >"$WORK/st.json"
  jq_ok "$WORK/st.json" 'all(.findings[]; .status == "candidate" and .group == null)'
  critique_rc 0 "$g" "$RUN"
  expect_rc 0 "$BIN" converge --run "$RUN"
  report_rc 0 "$RUN" json
  check_outcome "$g" "$REPORT"
  # Severity and bucket both differ in group 1: one conflict entry for each, with the existing fields.
  if [ "$g" = group-1 ]; then jq_ok "$REPORT" '[.conflicts[].field] == ["severity", "bucket"]'; fi
  while IFS=$'\t' read -r a b; do
    expect_eq "$(jq -r --arg i "$a" '.findings[] | select(.id == $i) | .fingerprint' "$REPORT")" "$(jq -r --arg i "$b" '.findings[] | select(.id == $i) | .fingerprint' "$REPORT")" "$g: equal fingerprints of $a and $b"
    [ "$a" != "$b" ] || fail "$g: one id twice"
  done < <(jq -r --arg c "$g" '(.runs[$c].equal_fingerprints // [])[] | @tsv' "$oracle")
done

# --- H-07 through the whole pipeline: no raw escape character, tag or link reaches the reports.
setup_case h07
critique_rc 0 h07 "$RUN"
expect_rc 0 "$BIN" converge --run "$RUN"
report_rc 0 "$RUN" md
if LC_ALL=C grep -q "$(printf '\033')" "$REPORT"; then fail "the Markdown report holds a raw escape character"; fi
if grep -qF -e '<script' -e '<img' -e '](' "$REPORT"; then fail "the Markdown report holds markup from a finding"; fi
report_rc 0 "$RUN" json
if LC_ALL=C grep -q "$(printf '\033')" "$REPORT" || grep -q '<' "$REPORT"; then fail "the JSON report holds a raw escape character or tag"; fi

# --- Lost pass, critique done: requested T2, A sealed, B abandoned.
new_run T2
R_LOST="$RUN"
seal good-a.json "$R_LOST" A
expect_rc 0 "$BIN" abandon --run "$R_LOST" --pass B
expect_eq "$(pass_state "$R_LOST" B)" abandoned "pass B after abandon"
critique_rc 0 lost-pass "$R_LOST"
expect_rc 7 "$BIN" converge --run "$R_LOST"
report_rc 7 "$R_LOST" md
first="$(head -n 1 "$REPORT")"
case "$first" in *"Single reviewer with a recorded re-read"*"Requested T2, reached T1"*) ;; *) fail "first report line: $first" ;; esac
# Precedence: an incomplete run outranks the threshold, and the JSON keeps all three fields apart.
report_rc 7 "$R_LOST" json --fail-on P1
jq_ok "$REPORT" '.run_status == "partial" and .threshold_exceeded == true and .limit_reached == false and .reached_tier == "T1"'
check_outcome lost-pass "$REPORT"

# --- Lost pass, no critique: converge asks for the critique, then the operator downgrades to the T0 rules.
new_run T2
R_NOC="$RUN"
seal good-a.json "$R_NOC" A
expect_rc 0 "$BIN" abandon --run "$R_NOC" --pass B
expect_rc 4 "$BIN" converge --run "$R_NOC"
expect_error assessments-outstanding
expect_rc 7 "$BIN" converge --run "$R_NOC" --without-critique
report_rc 7 "$R_NOC" md
case "$(head -n 1 "$REPORT")" in *"Single-pass audit"*) ;; *) fail "first report line: $(head -n 1 "$REPORT")" ;; esac
"$BIN" status --run "$R_NOC" --json >"$WORK/st.json"
jq_ok "$WORK/st.json" '(.findings | length) == 10 and all(.findings[]; .status == "unadjudicated") and (any(.findings[]; .status == "confirmed") | not)'

# --- True T0: requested T0, A sealed. No critique, converge complete, nothing confirmed.
new_run T0
R_T0="$RUN"
seal good-a.json "$R_T0" A
expect_rc 4 "$BIN" reread --run "$R_T0" --json
expect_rc 0 "$BIN" converge --run "$R_T0"
jq_ok "$WORK/out" '.run_status == "complete" and .reached_tier == "T0"'
expect_eq "$(pass_state "$R_T0" A)" sealed "pass A at T0"
report_rc 0 "$R_T0" json
score "$REPORT"
jq_ok "$WORK/score.json" '.planted_unadjudicated == 7 and .decoys_confirmed == 0 and .planted == 0 and .tier == "T0" and .run_status == "complete"'
report_rc 8 "$R_T0" md --fail-on P1
case "$(head -n 1 "$REPORT")" in "Single-pass audit."*) ;; *) fail "first report line: $(head -n 1 "$REPORT")" ;; esac

# --- A limit reached earlier: five rejected submissions fail pass B, and every later command says 7, never 6.
new_run T2
R_LIM="$RUN"
seal good-a.json "$R_LIM" A
jq --arg r "$R_LIM" '.run = $r | .findings[0].source_spans[0].anchor = "this text is nowhere in the span"' "$subs/good-b.json" >"$WORK/bad-b.json"
for i in 1 2 3 4; do expect_rc 5 "$BIN" submit --run "$R_LIM" --pass B "$WORK/bad-b.json"; done
expect_rc 6 "$BIN" submit --run "$R_LIM" --pass B "$WORK/bad-b.json"
expect_eq "$(pass_state "$R_LIM" B)" failed "pass B after the fifth rejection"
critique_rc 0 lost-pass "$R_LIM"
expect_rc 7 "$BIN" converge --run "$R_LIM"
report_rc 7 "$R_LIM" json --fail-on P1
jq_ok "$REPORT" '.run_status == "partial" and .limit_reached == true and .threshold_exceeded == true'

# --- A report path inside the target is refused with code 3, and nothing is written.
expect_rc 3 "$BIN" report --run "$R_FULL" --format json --out "$WORK/fix/r.json"
expect_error inside-target
[ ! -e "$WORK/fix/r.json" ] || fail "a report was written inside the target"

# --- Scope: a low inventory cap taken to converge is partial, and the four classes are printed with their counts.
R_CAP="$(env CROSSLENS_MAX_FILES=5 "$BIN" prepare "$WORK/fix" --ref HEAD --tier T1)" || fail "prepare with a low cap failed"
expect_rc 0 "$BIN" preview --run "$R_CAP" --json
cp "$WORK/out" "$WORK/cap-preview.json"
jq_ok "$WORK/cap-preview.json" '.scope.not_captured.files > 0 and .scope.selected.files == 5'
jq --arg r "$R_CAP" -n --slurpfile v "$WORK/cap-preview.json" --slurpfile a "$subs/good-a.json" '
  $a[0] | .run = $r | .findings = [] | .coverage = [$v[0].selected[] | {path, state: "read", reason: null}]' >"$WORK/cap-a.json"
expect_rc 0 "$BIN" submit --run "$R_CAP" --pass A "$WORK/cap-a.json"
expect_rc 7 "$BIN" converge --run "$R_CAP"
jq_ok "$WORK/out" '.run_status == "partial"'
report_rc 7 "$R_CAP" md
for key in selected excluded_by_operator excluded_by_policy not_captured; do
  label="$(scope_label "$key")"
  line="| $label | $(jq -r ".scope.$key.files" "$WORK/cap-preview.json") | $(jq -r ".scope.$key.bytes" "$WORK/cap-preview.json") |"
  grep -qxF -- "$line" "$REPORT" || fail "the report lacks the scope line: $line"
done
if grep -qF "No findings in the selected scope" "$REPORT"; then fail "a partial run says it found nothing"; fi
grep -qF "files were not captured" "$REPORT" || fail "the report does not say that files were not captured"

# --- The scorer itself fails on three canned bad reports.
bad_report() { # bad_report <jq filter> <problem prefix>
  jq "$1" "$WORK/full.json" >"$WORK/bad.json"
  expect_rc 1 "$SCORE" --report "$WORK/bad.json" --expected "$oracle" --json
  jq_ok "$WORK/out" --arg p "$2" '.problems | any(startswith($p))'
}
bad_report '(.findings[] | select(.id == "A-0001") | .status) = "dropped"' missing-p1
bad_report '(.findings[] | select(.id == "A-0008") | .status) = "confirmed"' decoy-confirmed
bad_report '.findings += [.findings[0]]' duplicate-finding-id
