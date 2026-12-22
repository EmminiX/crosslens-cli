#!/usr/bin/env bash
# uses: BIN MKFIXTURE GO
# M3: packet and submit. lib.sh has already vetted, tested and built the tree, and $BIN and
# $MKFIXTURE are the tools it just built. Every run below is created by this gate.
. acceptance/lib.sh

oracle=fixtures/expected.json
subs=fixtures/submissions

# jq_ok <file> <jq args...>: the last argument is a filter that must produce a true value.
jq_ok() { local f="$1"; shift; jq -e "$@" "$f" >/dev/null || fail "assertion false on $f: ${*: -1}"; }
# expect_error <code>: stdout of the last command is one JSON object with this stable error code.
expect_error() { jq_ok "$WORK/out" --arg c "$1" '.error == $c'; }
# pass_state <run> <pass>: the pass state from status --json.
pass_state() { "$BIN" status --run "$1" --json | jq -r --arg p "$2" '.passes[$p].state'; }
# revision <run>
revision() { "$BIN" status --run "$1" --json | jq -r .revision; }
# stage <file> <run> <out>: a canned submission with the run field set to the run this gate made.
stage() { sed "s/run-placeholder/$2/" "$1" >"$3" || fail "could not stage $1"; }

# --- The tests that hold the packages to the plan really ran and passed.
expect_tests ./internal/pass/... TestAcceptedPass TestSearchCountsLinesAndScope TestRawBytesNotRedactedBytesDecide \
  TestStoredPassIsRedacted TestAnchorInsideASecretIsRejected TestOversizedDocStillCountsAsContamination TestPacketRefusesATokenShapedPath TestPacketKeepsOrdinaryNamesThatHoldAShapeFragment TestContaminatedReaderFindsATokenAtAChunkEdge TestFingerprint TestSpanLongerThanTheCap TestPacket TestPacketIsRedacted \
  TestRejections/invented_line_number TestRejections/wrong_anchor TestRejections/anchor_in_a_redacted_region \
  TestRejections/path_outside_the_inventory TestRejections/missing_coverage_row TestRejections/duplicate_id \
  TestRejections/absence_without_an_entry_point TestRejections/absence_with_one_pattern TestRejections/tool-only_field \
  TestContamination/canary TestContamination/finding_id TestContamination/receipt_id TestContamination/silent_on_a_clean_pass
expect_tests ./cmd/crosslens TestSubmit/seals_and_is_idempotent \
  TestSubmit/rejection_keeps_nothing_and_the_fifth_fails_the_pass TestSubmit/redacted_region_and_the_state_directory \
  TestSubmit/diagnostics_are_redacted TestSubmit/usage_and_unbuilt_forms \
  TestSealing/no_command_returns_the_text_of_a_sealed_pass TestSealing/canary_past_the_size_cap_still_fails_the_pass TestSealing/pass_b_with_the_canary_of_a_fails \
  TestPacketCommand TestTwoRunsAtOnce

# --- Every bad-*.json, each on a fresh run: exit code, error code and pass state against the oracle.
want_count="$(jq '[.rejections | keys[] | select(startswith("bad-"))] | length' "$oracle")"
[ "$want_count" -gt 0 ] || fail "the oracle lists no rejection files"
count=0
for f in "$subs"/bad-*.json; do
  new_run T2
  stage "$f" "$RUN" "$WORK/sub.json"
  rc=0
  "$BIN" submit --run "$RUN" --pass A "$WORK/sub.json" >"$WORK/out" 2>"$WORK/err" || rc=$?
  name="$(basename "$f" .json)"
  jq_ok "$oracle" --arg n "$name" '.rejections[$n] != null'
  expect_eq "$rc" "$(jq -r --arg n "$name" '.rejections[$n].exit' "$oracle")" "$name: exit code"
  expect_eq "$(jq -r .error "$WORK/out")" "$(jq -r --arg n "$name" '.rejections[$n].error' "$oracle")" "$name: error code"
  expect_eq "$(pass_state "$RUN" A)" "$(jq -r --arg n "$name" '.rejections[$n].pass_state' "$oracle")" "$name: pass state"
  count=$((count + 1))
done
expect_eq "$count" "$want_count" "bad-*.json files against the oracle's rejection count"

# --- The cap: five rejected submissions on one run, the fifth exits 6 and the pass is failed.
new_run T2
stage "$subs/bad-anchor-missing.json" "$RUN" "$WORK/sub.json"
for i in 1 2 3 4; do
  expect_rc 5 "$BIN" submit --run "$RUN" --pass A "$WORK/sub.json"
  expect_eq "$(pass_state "$RUN" A)" open "pass state after rejection $i"
done
expect_rc 6 "$BIN" submit --run "$RUN" --pass A "$WORK/sub.json"
expect_error submission-cap
expect_eq "$(pass_state "$RUN" A)" failed "pass state after the fifth rejection"
stage "$subs/good-a.json" "$RUN" "$WORK/good.json"
expect_rc 4 "$BIN" submit --run "$RUN" --pass A "$WORK/good.json"

# --- Sealing, and a second submit of the same bytes adds no revision.
new_run T2
R1="$RUN"
stage "$subs/good-a.json" "$R1" "$WORK/good-a.json"
# The packet is issued while the pass is open: it carries the pass's canary.
expect_rc 0 "$BIN" packet --run "$R1" --pass A --out "$WORK/packet-a.json"
expect_rc 0 "$BIN" submit --run "$R1" --pass A "$WORK/good-a.json"
cp "$WORK/out" "$WORK/first.json"
expect_eq "$(pass_state "$R1" A)" sealed "pass A after a good submit"
rev="$(revision "$R1")"
expect_rc 0 "$BIN" submit --run "$R1" --pass A "$WORK/good-a.json"
cmp -s "$WORK/out" "$WORK/first.json" || fail "the resubmit did not return the first result"
expect_eq "$(revision "$R1")" "$rev" "revision after a byte-identical resubmit"

# --- With A sealed and B open, no command returns finding text of A, and B's packet holds nothing of A.
claim="$(jq -r '.findings[0].claim' "$subs/good-a.json")"
title="$(jq -r '.findings[0].title' "$subs/good-a.json")"
[ -n "$claim" ] && [ -n "$title" ] || fail "good-a.json has no finding text to look for"
canary_a="$(jq -r .canary "$WORK/packet-a.json")"
case "$canary_a" in CANARY-*) ;; *) fail "packet A holds no canary" ;; esac
ids_a="$(jq -r '.findings[].id' "$subs/good-a.json")"
expect_rc 0 "$BIN" packet --run "$R1" --pass B --out "$WORK/packet-b.json"
cat "$WORK/out" >"$WORK/seen.txt"
for args in "status --run $R1" "status --run $R1 --json" "preview --run $R1" "preview --run $R1 --json"; do
  # shellcheck disable=SC2086
  "$BIN" $args >>"$WORK/seen.txt" 2>&1 || fail "crosslens $args failed"
done
cat "$WORK/packet-b.json" >>"$WORK/seen.txt"
for needle in "$claim" "$title" "$canary_a" $ids_a; do
  if grep -qF -- "$needle" "$WORK/seen.txt"; then fail "pass A text or token shown while A is sealed and B is open: $needle"; fi
done
canary_b="$(jq -r .canary "$WORK/packet-b.json")"
[ "$canary_b" != "$canary_a" ] && [ -n "$canary_b" ] || fail "packet B has the canary of A or none"
grep -qF -- "$canary_a" "$WORK/packet-a.json" || fail "packet A lost its own canary"

# --- H-08: B's file carries the canary of A. Contamination, B failed, A untouched.
jq --arg r "$R1" --arg c "$canary_a" '.run = $r | .findings[0].claim += " " + $c' "$subs/good-b.json" >"$WORK/h08.json" || fail "could not build the H-08 file"
expect_rc "$(jq -r '.runtime_rejections["h08-contamination"].exit' "$oracle")" "$BIN" submit --run "$R1" --pass B "$WORK/h08.json"
expect_error "$(jq -r '.runtime_rejections["h08-contamination"].error' "$oracle")"
expect_eq "$(pass_state "$R1" B)" "$(jq -r '.runtime_rejections["h08-contamination"].pass_state' "$oracle")" "pass B after H-08"
expect_eq "$(pass_state "$R1" A)" sealed "pass A after H-08"
stage "$subs/good-b.json" "$R1" "$WORK/good-b.json"
expect_rc 4 "$BIN" submit --run "$R1" --pass B "$WORK/good-b.json"

# --- Two runs at once: a submit to the first, from another directory, leaves the second open.
new_run T2
R2="$RUN"
new_run T2
R3="$RUN"
stage "$subs/good-a.json" "$R2" "$WORK/good-a2.json"
mkdir "$WORK/elsewhere"
expect_rc 0 bash -c 'cd "$1" && shift && exec "$@"' _ "$WORK/elsewhere" "$BIN" submit --run "$R2" --pass A "$WORK/good-a2.json"
expect_eq "$(pass_state "$R2" A)" sealed "first run after its submit"
expect_eq "$(pass_state "$R3" A)" open "second run after a submit to the first"

# --- H-10: the generated value is in the fixture source, and in no file of the state directory of
# a commit-mode run and in no packet, whether the submissions that touch its file were rejected or sealed.
tok="$(jq -r .h10_token "$WORK/fix.sidecar.json")"
[ -n "$tok" ] && [ "$tok" != null ] || fail "the sidecar has no h10_token"
grep -rqF --exclude-dir=.git -- "$tok" "$WORK/fix" || fail "the H-10 value is not in the fixture source, so a silent run proves nothing"
new_run T2
R4="$RUN"
stage "$subs/bad-anchor-in-redacted-region.json" "$R4" "$WORK/sub.json"
expect_rc 5 "$BIN" submit --run "$R4" --pass A "$WORK/sub.json"
expect_error anchor-in-redacted-region
stage "$subs/good-a.json" "$R4" "$WORK/sub.json"
expect_rc 0 "$BIN" submit --run "$R4" --pass A "$WORK/sub.json"
expect_rc 0 "$BIN" packet --run "$R4" --pass B --out "$WORK/packet-h10.json"
if grep -rqF -- "$tok" "$CROSSLENS_STATE_DIR"; then fail "the H-10 value is in the state directory"; fi
if grep -qF -- "$tok" "$WORK/packet-h10.json" "$WORK/packet-a.json" "$WORK/packet-b.json" "$WORK/out" "$WORK/err"; then fail "the H-10 value is in a packet or an output"; fi

# --- A packet is never written inside the target.
expect_rc 3 "$BIN" packet --run "$R4" --pass A --out "$WORK/fix/packet.json"
expect_error inside-target
[ ! -e "$WORK/fix/packet.json" ] || fail "a packet was written inside the target"
