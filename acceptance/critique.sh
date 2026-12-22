#!/usr/bin/env bash
# critique.sh <case> <run> <out> [variant]
# The canned critique of fixtures/critique-plan.json, through the public commands only. It issues
# the windows and searches the plan lists for <case> with `window` and `search`, reads each
# receipt id from the command's JSON output, builds the critique file at <out> and submits it.
# A receipt id cannot be written into a fixture, because the tool issues it at run time.
# With a variant name the file is changed as that variant says before it is submitted.
# The exit code and stdout are those of `submit --critique`.
# Environment: BIN (the crosslens binary, required), PLAN (default fixtures/critique-plan.json),
# CAPTURE (a file that every served window and search result is appended to, default none),
# FOREIGN_RUN (a second run in the same state, needed by the foreign_run_receipts variant).
set -euo pipefail
case_="${1:?usage: critique.sh <case> <run> <out> [variant]}"
run="${2:?usage: critique.sh <case> <run> <out> [variant]}"
out="${3:?usage: critique.sh <case> <run> <out> [variant]}"
variant="${4:-}"
: "${BIN:?critique.sh needs BIN}"
plan="${PLAN:-fixtures/critique-plan.json}"
capture="${CAPTURE:-/dev/null}"
die() { echo "critique.sh: $*" >&2; exit 70; }
jq -e --arg c "$case_" '.cases[$c]' "$plan" >/dev/null || die "the plan has no case $case_"

# replay <run>: issue every window and search of the case in <run>; one "finding<TAB>receipt" line each.
replay() {
  local r="$1" i j n m f path lines scope id
  n="$(jq --arg c "$case_" '.cases[$c].entries | length' "$plan")"
  for ((i = 0; i < n; i++)); do
    f="$(jq -r --arg c "$case_" --argjson i "$i" '.cases[$c].entries[$i].finding' "$plan")"
    m="$(jq --arg c "$case_" --argjson i "$i" '.cases[$c].entries[$i].windows | length' "$plan")"
    for ((j = 0; j < m; j++)); do
      path="$(jq -r --arg c "$case_" --argjson i "$i" --argjson j "$j" '.cases[$c].entries[$i].windows[$j].path' "$plan")"
      lines="$(jq -r --arg c "$case_" --argjson i "$i" --argjson j "$j" '.cases[$c].entries[$i].windows[$j].lines' "$plan")"
      id="$("$BIN" window --run "$r" --finding "$f" --path "$path" --lines "$lines" | tee -a "$capture" | jq -r .receipt)"
      [ -n "$id" ] && [ "$id" != null ] || die "window gave no receipt for $f"
      printf '%s\t%s\n' "$f" "$id"
    done
    m="$(jq --arg c "$case_" --argjson i "$i" '.cases[$c].entries[$i].searches | length' "$plan")"
    for ((j = 0; j < m; j++)); do
      scope="$(jq -r --arg c "$case_" --argjson i "$i" --argjson j "$j" '.cases[$c].entries[$i].searches[$j].scope' "$plan")"
      args=()
      while IFS= read -r pat; do args+=(--pattern "$pat"); done < <(jq -r --arg c "$case_" --argjson i "$i" --argjson j "$j" '.cases[$c].entries[$i].searches[$j].patterns[]' "$plan")
      id="$("$BIN" search --run "$r" --finding "$f" "${args[@]}" --scope "$scope" | tee -a "$capture" | jq -r .receipt)"
      [ -n "$id" ] && [ "$id" != null ] || die "search gave no receipt for $f"
      printf '%s\t%s\n' "$f" "$id"
    done
  done
}

recs="$(replay "$run" | jq -Rn 'reduce (inputs | split("\t")) as $l ({}; .[$l[0]] += [$l[1]])')"
jq -n --slurpfile plan "$plan" --arg c "$case_" --argjson rec "$recs" --arg run "$run" '
  {schema: "crosslens.critique/1", run: $run,
   reviewer: {kind: "harness", name: "fixture-harness", model: "fixture-critique"},
   assessments: [$plan[0].cases[$c].entries[] | . as $e
     | $e.assessment + {schema: "crosslens.assessment/1", finding: $e.finding, receipts: ($rec[$e.finding] // [])}]}' >"$out"

if [ -n "$variant" ]; then
  IFS=$'\t' read -r op f arg < <(jq -r --arg v "$variant" '.variants[] | select(.name == $v) | [.op, (.finding // ""), (.arg // "")] | @tsv' "$plan")
  [ -n "${op:-}" ] || die "the plan has no variant $variant"
  case "$op" in
    empty_receipts) filter='(.assessments[] | select(.finding == $f)).receipts = []' ;;
    receipts_of) filter='(.assessments[] | select(.finding == $f)).receipts = ([.assessments[] | select(.finding == $a)][0].receipts)' ;;
    clear_search_adequacy) filter='(.assessments[] | select(.finding == $f)).search_adequacy = null' ;;
    set_merge_into) filter='(.assessments[] | select(.finding == $f)).merge_into = $a' ;;
    reverse_order) filter='.assessments |= reverse' ;;
    foreign_run_receipts)
      : "${FOREIGN_RUN:?the foreign_run_receipts variant needs FOREIGN_RUN}"
      # The other run replays the whole plan, so its ids equal ours, and then issues one window more.
      # That last id exists nowhere in this run.
      replay "$FOREIGN_RUN" >/dev/null
      path="$(jq -r --arg c "$case_" --arg f "$f" '.cases[$c].entries[] | select(.finding == $f) | .windows[0].path' "$plan")"
      lines="$(jq -r --arg c "$case_" --arg f "$f" '.cases[$c].entries[] | select(.finding == $f) | .windows[0].lines' "$plan")"
      arg="$("$BIN" window --run "$FOREIGN_RUN" --finding "$f" --path "$path" --lines "$lines" | jq -r .receipt)"
      filter='(.assessments[] | select(.finding == $f)).receipts = [$a]' ;;
    *) die "unknown variant op $op" ;;
  esac
  jq --arg f "$f" --arg a "$arg" "$filter" "$out" >"$out.tmp" && mv "$out.tmp" "$out"
fi

"$BIN" submit --run "$run" --critique "$out"
