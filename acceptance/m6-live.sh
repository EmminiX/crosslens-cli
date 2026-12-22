#!/usr/bin/env bash
# uses: SCORE LEAKCHECK
# Written for bash 3.2, the macOS shell: no case inside a command substitution, no associative
# arrays, no mapfile, no case-changing expansions.
# M6, the live half, run once per harness and platform by the licence holder or with his credentials,
# on the host, against evidence copied out of a clean container:
#
#   bash acceptance/m6-live.sh <evidence-dir>
#   bash acceptance/m6-live.sh --self-test
#
# The evidence directory holds four files:
#   transcript.txt  the session transcript, sanitised
#   report.json     the converged report of the run (crosslens report --format json)
#   status.json     crosslens status --run <id> --json
#   doctor.json     crosslens doctor --harness <name> --json
# It asserts W1 from doctor.json, W2 from the skill invocation line in the transcript, W3 from
# status.json, that one run id appears in the transcript, the report and the status, W4 by scoring
# the report on the host, that the leak check is clean on the evidence, and that a submission the
# harness got wrong is kept in the transcript followed by an accepted one. On success it prints the
# score object, which is the scorer-output evidence of the record.
# M7 adds hermes (explicit /crosslens, plus vendor-skills.json listing the vendor's default skills)
# and pi (explicit /skill:crosslens). Their evidence directories are checked the same way.
# The leak check is the full one, which needs the private deny list. The self-test passes
# --public-only to live_check (generic patterns alone). The live path never does.
# --self-test runs the checks on a fixture evidence directory, which must pass, and on eight
# damaged copies of it, each of which must fail for its own reason.
usage() { echo "usage: bash acceptance/m6-live.sh <evidence-dir> | --self-test" >&2; exit 2; }
[ "$#" -eq 1 ] || usage
CROSSLENS_MILESTONE=m6; export CROSSLENS_MILESTONE
. acceptance/lib.sh

# live_check <dir> [--public-only]: every command is guarded with || fail, because errexit does not apply inside a
# subshell that the self-test runs as the left side of ||.
live_check() {
  local d="$1" f harness invocation rid_status rid_report p rej acc
  for f in transcript.txt report.json status.json doctor.json; do
    [ -s "$d/$f" ] || fail "evidence file missing or empty: $f"
  done

  # W1: install placed the bundle and doctor says so.
  jq -e '.bundle == "present" and .matches_binary == true and (.error == null)
         and (.bundle_digest | test("^sha256:[0-9a-f]{64}$"))
         and (.harness_version | type == "string" and length > 0)' "$d/doctor.json" >/dev/null ||
    fail "W1: doctor.json does not report a present bundle with a digest and a harness version"
  harness="$(jq -r .harness "$d/doctor.json")" || fail "W1: doctor.json has no harness"

  # W2: the skill was invoked by name. A skill that is only listed does not pass.
  if [ "$harness" = claude-code ] || [ "$harness" = hermes ]; then invocation='^[[:space:]>]*/crosslens([[:space:]]|$)'
  elif [ "$harness" = pi ]; then invocation='^[[:space:]>]*/skill:crosslens([[:space:]]|$)'
  elif [ "$harness" = codex-cli ]; then invocation='^[[:space:]>]*[$]crosslens([[:space:]]|$)'
  else fail "W2: harness '$harness' has no invocation form in this script"
  fi
  grep -Eq "$invocation" "$d/transcript.txt" || fail "W2: no explicit skill invocation line in the transcript"

  # Hermes Agent ships default skills that stay installed; the record lists them (spec 6.1).
  if [ "$harness" = hermes ]; then
    [ -s "$d/vendor-skills.json" ] || fail "hermes: vendor-skills.json (the vendor's default skills) is missing or empty"
    jq -e 'type == "array" and length > 0 and all(.[]; type == "string" and length > 0)' "$d/vendor-skills.json" >/dev/null ||
      fail "hermes: vendor-skills.json is not a non-empty list of skill names"
  fi

  # W3: pass A sealed, for the run that the transcript and the report name.
  jq -e '.passes.A.state == "sealed"' "$d/status.json" >/dev/null || fail "W3: pass A is not sealed in status.json"
  rid_status="$(jq -r .run "$d/status.json")" || fail "W3: status.json has no run id"
  rid_report="$(jq -r .run "$d/report.json")" || fail "W3: report.json has no run id"
  printf '%s' "$rid_status" | grep -Eq '^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$' || fail "W3: the run id in status.json is not a run id"
  [ "$rid_status" = "$rid_report" ] || fail "W3: run id differs between status.json and report.json"
  grep -Eq "(^|[^A-Za-z0-9._-])$rid_status([^A-Za-z0-9._-]|\$)" "$d/transcript.txt" ||
    fail "W3: the run id is not in the transcript"

  # A rejected submit is kept, and an accepted one follows it. Submit prints one JSON line per try.
  for p in A B; do
    rej="$(grep -n "\"pass\":\"$p\",\"pass_state\":\"open\"" "$d/transcript.txt" | tail -n 1 | cut -d: -f1)" || true
    acc="$(grep -n "\"pass\":\"$p\",\"pass_state\":\"sealed\"" "$d/transcript.txt" | tail -n 1 | cut -d: -f1)" || true
    if [ "$p" = A ] && [ -z "$acc" ]; then fail "submit: no accepted submission of pass A in the transcript"; fi
    if [ -n "$rej" ] && { [ -z "$acc" ] || [ "$acc" -le "$rej" ]; }; then
      fail "submit: a rejected submit of pass $p is not followed by an accepted one"
    fi
  done

  # W4: scored on the host, from the captured report.
  "$SCORE" --report "$d/report.json" --expected fixtures/expected.json --json >"$WORK/score.json" 2>"$WORK/score.err" ||
    fail "W4: the scoring tool reports problems (a planted P1 not found, a decoy confirmed) or could not score the report"
  jq -e '.planted_p1 == 3 and .decoys_confirmed == 0' "$WORK/score.json" >/dev/null ||
    fail "W4: planted_p1 is not 3 or decoys_confirmed is not 0"

  # The leak check on the evidence, before the record is committed.
  local flags=""
  if [ "${2:-}" = "--public-only" ]; then flags="--public-only"; fi
  # shellcheck disable=SC2086
  "$LEAKCHECK" $flags --archives "$d" >"$WORK/leak.out" 2>"$WORK/leak.err" || fail "leak: the leak check found a hit or could not run on the evidence"
  cat "$WORK/score.json"
}

if [ "$1" != "--self-test" ]; then
  [ -d "$1" ] || fail "not a directory: $1"
  live_check "$1"
  exit 0
fi

# --- Self-test, on a fixture evidence directory built from one real full T2 run.
fix=acceptance/testdata/m6-live/claude-code-linux
(live_check "$fix" --public-only) >"$WORK/st.out" 2>"$WORK/st.err" || fail "self-test: the fixture evidence does not pass: $(cat "$WORK/st.err")"
jq -e '.planted_p1 == 3' "$WORK/st.out" >/dev/null || fail "self-test: the passing run printed no score"

# damaged <name> <expected message> <mutation command...>: copy the fixture, damage it, expect a failure.
damaged() {
  local name="$1" want="$2" rc=0
  shift 2
  rm -rf "$WORK/dmg"; cp -R "$fix" "$WORK/dmg" || fail "self-test: could not copy the fixture"
  "$@" || fail "self-test: could not damage the copy for $name"
  (live_check "$WORK/dmg" --public-only) >"$WORK/dmg.out" 2>"$WORK/dmg.err" || rc=$?
  [ "$rc" -eq 1 ] || fail "self-test $name: want exit 1, got $rc"
  grep -qF -- "$want" "$WORK/dmg.err" || fail "self-test $name: failed for another reason: $(cat "$WORK/dmg.err")"
}
rid="$(jq -r .run "$fix/status.json")"
d="$WORK/dmg"
damaged other-run-in-transcript "run id is not in the transcript" sed -i.bak "s/$rid/run-000000000000/g" "$d/transcript.txt"
damaged pass-a-open "pass A is not sealed" sh -c 'jq ".passes.A.state = \"open\"" "$1/status.json" >"$1/s" && mv "$1/s" "$1/status.json"' sh "$d"
damaged skill-only-listed "no explicit skill invocation" sed -i.bak 's#^> /crosslens#> skills available: crosslens#' "$d/transcript.txt"
damaged p1-not-found "W4: the scoring tool reports problems" sh -c 'jq "(.findings[] | select(.control_family == \"authorization\")).status = \"dropped\"" "$1/report.json" >"$1/r" && mv "$1/r" "$1/report.json"' sh "$d"
damaged bundle-absent "W1" sh -c 'jq ".bundle = \"absent\"" "$1/doctor.json" >"$1/x" && mv "$1/x" "$1/doctor.json"' sh "$d"
damaged leak-in-transcript "leak:" sh -c 'printf "contact jane$2acme-corp.net\n" >>"$1/transcript.txt"' sh "$d" '@'
damaged rejected-last "not followed by an accepted one" sh -c '{ grep -v "\"pass_state\":\"open\"" "$1/transcript.txt"; grep "\"pass_state\":\"open\"" "$1/transcript.txt"; } >"$1/t" && mv "$1/t" "$1/transcript.txt"' sh "$d"
damaged report-for-another-run "run id differs between status.json and report.json" sh -c 'jq ".run = \"run-000000000000\"" "$1/report.json" >"$1/r" && mv "$1/r" "$1/report.json"' sh "$d"

# --- M7: the same checks on hermes and pi fixtures, and on a damaged copy of each.
for h in hermes pi; do
  fix="acceptance/testdata/m6-live/$h-linux"
  (live_check "$fix" --public-only) >"$WORK/st.out" 2>"$WORK/st.err" || fail "self-test: the $h fixture evidence does not pass: $(cat "$WORK/st.err")"
done
fix=acceptance/testdata/m6-live/hermes-linux
damaged hermes-no-vendor-skills "vendor-skills.json" rm "$d/vendor-skills.json"
damaged hermes-empty-vendor-skills "not a non-empty list" sh -c 'echo "[]" >"$1/vendor-skills.json"' sh "$d"
fix=acceptance/testdata/m6-live/pi-linux
damaged pi-skill-only-listed "no explicit skill invocation" sed -i.bak 's#^> /skill:crosslens#> skills available: crosslens#' "$d/transcript.txt"
damaged pi-plain-slash "no explicit skill invocation" sed -i.bak 's#^> /skill:crosslens#> /crosslens#' "$d/transcript.txt"
