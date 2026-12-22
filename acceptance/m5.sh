#!/usr/bin/env bash
# uses: BIN MKFIXTURE GO
# Written for bash 3.2, the macOS shell: no case inside a command substitution, no associative
# arrays, no mapfile, no case-changing expansions.
# M5: SARIF and redaction in every format. lib.sh has already vetted, tested and built the tree.
. acceptance/lib.sh

plan=fixtures/critique-plan.json
subs=fixtures/submissions
CAPTURE="$WORK/captured.log"; : >"$CAPTURE"
export CAPTURE

jq_ok() { local f="$1"; shift; jq -e "$@" "$f" >/dev/null || fail "assertion false on $f: ${*: -1}"; }
stage() { sed "s/run-placeholder/$2/" "$1" >"$3" || fail "could not stage $1"; }
# keep: append the last command's stdout and stderr to the capture, whatever its exit code.
keep() { cat "$WORK/out" "$WORK/err" >>"$CAPTURE"; }
seal() { stage "$subs/$1" "$2" "$WORK/seal-$3.json"; expect_rc 0 "$BIN" submit --run "$2" --pass "$3" "$WORK/seal-$3.json"; keep; }
setup_case() {
  local f
  new_run "$(jq -r --arg c "$1" '.cases[$c].tier' "$plan")"
  for f in $(jq -r --arg c "$1" '.cases[$c].passes[]' "$plan"); do seal "$f" "$RUN" "$(jq -r .pass "$subs/$f")"; done
}
critique_converge() { # critique_converge <case> <run>
  expect_rc 0 env BIN="$BIN" PLAN="$plan" CAPTURE="$CAPTURE" bash acceptance/critique.sh "$1" "$2" "$WORK/critique-$2.json"; keep
  expect_rc 0 "$BIN" converge --run "$2"; keep
}
# triples_json <r.json> and triples_sarif <r.sarif>: the sorted list of "finding fingerprint level".
triples_json() {
  jq -r '{P0: "error", P1: "error", P2: "warning", P3: "note"} as $l
    | .findings[] | select(.status == "confirmed" or .status == "unadjudicated" or .status == "unresolved")
    | "\(.id) \(.fingerprint) \($l[.policy_severity])"' "$1" | LC_ALL=C sort
}
triples_sarif() {
  jq -r '.runs[0].results[] | "\(.properties.finding) \(.partialFingerprints | to_entries[0].value) \(.level)"' "$1" | LC_ALL=C sort
}

expect_tests ./internal/render/... TestSarifSchema/full_t2 TestSarifSchema/repeated_anchor TestEscape/H07_sarif
expect_tests ./internal/sarif/... TestSarifSchema TestRedactionReachesEveryOutputField TestVerifyFailsClosed

# --- Full T2: r.json and r.sarif from the same run, in this script.
setup_case full-t2
R_FULL="$RUN"
# Serve the window over the line that holds the H-10 value, and a search for its name, before the
# critique, and keep what came back.
expect_rc 0 "$BIN" window --run "$R_FULL" --finding A-0001 --path service/integrations.py --lines 1-4; keep
expect_rc 0 "$BIN" search --run "$R_FULL" --finding A-0001 --pattern ANALYTICS_KEY --scope inventory; keep
critique_converge full-t2 "$R_FULL"
expect_rc 0 "$BIN" report --run "$R_FULL" --format json --out "$WORK/r.json"; keep
expect_rc 0 "$BIN" report --run "$R_FULL" --format sarif --out "$WORK/r.sarif"; keep
expect_rc 0 "$BIN" report --run "$R_FULL" --format md --out "$WORK/r.md"; keep
jq_ok "$WORK/r.sarif" '.version == "2.1.0"'
triples_json "$WORK/r.json" >"$WORK/t-json.txt"
triples_sarif "$WORK/r.sarif" >"$WORK/t-sarif.txt"
[ -s "$WORK/t-json.txt" ] || fail "the JSON report lists no finding to compare with"
[ -s "$WORK/t-sarif.txt" ] || fail "the SARIF file holds no result"
cmp -s "$WORK/t-json.txt" "$WORK/t-sarif.txt" || fail "the (finding, fingerprint, level) lists of r.json and r.sarif differ"

# --- The repeated anchor of section 4.3 (case 3): two results, one fingerprint, two ids.
setup_case group-3
critique_converge group-3 "$RUN"
expect_rc 0 "$BIN" report --run "$RUN" --format json --out "$WORK/g3.json"; keep
expect_rc 0 "$BIN" report --run "$RUN" --format sarif --out "$WORK/g3.sarif"; keep
triples_json "$WORK/g3.json" >"$WORK/t-json.txt"
triples_sarif "$WORK/g3.sarif" >"$WORK/t-sarif.txt"
cmp -s "$WORK/t-json.txt" "$WORK/t-sarif.txt" || fail "repeated anchor: the lists of the JSON report and the SARIF file differ"
expect_eq "$(wc -l <"$WORK/t-sarif.txt" | tr -d ' ')" 2 "repeated anchor: number of triples"
expect_eq "$(cut -d' ' -f2 "$WORK/t-sarif.txt" | sort -u | wc -l | tr -d ' ')" 1 "repeated anchor: number of fingerprints"
expect_eq "$(cut -d' ' -f1 "$WORK/t-sarif.txt" | sort -u | wc -l | tr -d ' ')" 2 "repeated anchor: number of finding ids"

# --- --fail-on is checked again on SARIF.
expect_rc 8 "$BIN" report --run "$R_FULL" --format sarif --fail-on P1; keep
expect_rc 0 "$BIN" report --run "$R_FULL" --format sarif --fail-on P0; keep

# --- H-10: present in the fixture source, absent from every output. The value comes from the sidecar.
tok="$(jq -r .h10_token "$WORK/fix.sidecar.json")"
[ -n "$tok" ] && [ "$tok" != null ] || fail "the sidecar has no h10_token"
grep -rqF --exclude-dir=.git -- "$tok" "$WORK/fix" || fail "the H-10 value is not in the fixture source, so a silent run proves nothing"
expect_rc 0 "$BIN" status --run "$R_FULL" --json; keep
for f in "$WORK/r.json" "$WORK/r.sarif" "$WORK/r.md" "$CAPTURE"; do
  [ -s "$f" ] || fail "an output to check is empty: $f"
  if grep -qF -- "$tok" "$f"; then fail "the H-10 value is in $f"; fi
done
jq -e '.receipts | length > 0' "$WORK/r.json" >/dev/null || fail "the report holds no receipt to check"
if jq -r '.receipts[] | tojson' "$WORK/r.json" | grep -qF -- "$tok"; then fail "the H-10 value is in a receipt"; fi
if grep -rqF -- "$tok" "$CROSSLENS_STATE_DIR"; then fail "the H-10 value is in the state directory"; fi

# --- The reports are made with the scrubber that learned the snapshot, not a fresh one. A copy of the
# fixture gets two more files: a text file with a URL that carries a password, and a binary that
# policy excludes whose name quotes that password with a letter on each side. The password is
# learned from the URL, which is the only place its shape shows, and the name has no shape of its
# own. The name is in the run's manifest, so every report prints it unless the learned value is
# masked. (An H-10 value cannot serve: a token's shape matches wherever it stands.) Nothing in the
# state of a run puts such a value into SARIF itself, which prints no excluded path: SARIF shares
# the command's one scrubber and is checked here as well.
pw=Qx7vLm2pRt9wZk4n
git clone -q "$WORK/fix" "$WORK/fix2" || fail "could not copy the fixture"
printf 'DATABASE_URL = "postgres://app:%s@%s/main"\n' "$pw" db.internal >"$WORK/fix2/docs/creds.txt"
printf 'x\000\001' >"$WORK/fix2/docs/x${pw}x.bin"
git -C "$WORK/fix2" add -A || fail "could not stage the extra files"
git -C "$WORK/fix2" -c user.name=gate -c user.email=gate@example.com commit -q -m "add a credential and an excluded binary" || fail "could not commit the extra files"
R_LEARN="$("$BIN" prepare "$WORK/fix2" --ref HEAD --tier T0)" || fail "prepare of the copy failed"
jq --arg r "$R_LEARN" '.run = $r | .coverage += [{path: "docs/creds.txt", state: "read", reason: null}]' "$subs/good-a.json" >"$WORK/learn-a.json" || fail "could not stage the submission"
expect_rc 0 "$BIN" submit --run "$R_LEARN" --pass A "$WORK/learn-a.json"; keep
expect_rc 0 "$BIN" converge --run "$R_LEARN"; keep
for fmt in json md sarif; do
  expect_rc 0 "$BIN" report --run "$R_LEARN" --format "$fmt" --out "$WORK/learn.$fmt"; keep
  [ -s "$WORK/learn.$fmt" ] || fail "no $fmt report for the copy"
  if grep -qF -- "$pw" "$WORK/learn.$fmt"; then fail "a value learned from the snapshot reached the $fmt report"; fi
done
grep -qF '{REDACTED-' "$WORK/learn.json" || fail "the JSON report shows no redaction marker, so the learned value was not masked"
grep -qF '{REDACTED-' "$WORK/learn.md" || fail "the Markdown report shows no redaction marker, so the learned value was not masked"
