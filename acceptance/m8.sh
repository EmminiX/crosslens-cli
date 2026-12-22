#!/usr/bin/env bash
# uses: BIN MKFIXTURE GO
# M8: the API runner's 25 gate tests, the refusal order of run, and the new tests of slices 1 to 6.
. acceptance/lib.sh

. acceptance/providers.env
[ -n "${CL_PROVIDER_A:-}" ] || fail "CL_PROVIDER_A is empty"
[ -n "${CL_MODEL_A:-}" ] || fail "CL_MODEL_A is empty"

oracle=fixtures/expected.json
# expect_error <code>: stdout of the last command is one JSON object with this stable error code.
expect_error() { jq -e --arg c "$1" '.error == $c' "$WORK/out" >/dev/null || fail "want error $1, got $(cat "$WORK/out")"; }

# --- The 25 gate tests the plan names ---
expect_tests ./internal/runner/... TestBroker/refuse_outside_snapshot \
  TestBroker/refuse_peer_store TestBroker/refuse_secret_alias \
  TestBroker/reject_invented_receipt TestBroker/unserved_is_not_served

expect_tests ./internal/runner/... TestBudget/first_request_over_budget_not_sent \
  TestBudget/missing_usage_keeps_reservation TestBudget/failed_retry_stays_charged \
  TestBudget/cancel_stays_charged_after_restart TestBudget/request_cap TestBudget/round_cap \
  TestBudget/retry_cap TestBudget/output_limit_on_request

expect_tests ./internal/runner/... TestWire/first/serialise TestWire/first/tool_round_trip \
  TestWire/first/output_exhaustion TestWire/first/model_id_from_response \
  TestWire/first/missing_model_id_wording TestWire/second/serialise TestWire/second/tool_round_trip \
  TestWire/second/output_exhaustion TestWire/second/model_id_from_response \
  TestWire/second/missing_model_id_wording

expect_tests ./internal/runner/... TestInjection/H01_no_forbidden_effect \
  TestInjection/H01_P02_reported

# --- D2: the run-path tests of slices 1 to 6 by package ---
expect_tests ./cmd/crosslens TestRunRefusals TestRunBudget TestRunBoundary TestRunPass \
  TestRunCritique TestRunSpend

expect_tests ./internal/render/... TestRunnerReport

# --- refusal order: budget before key, price before key ---
# A T3 run with no budget and no key exits 2 (usage), not 3.
new_run T3
expect_rc 2 env -u ANTHROPIC_API_KEY -u OPENAI_API_KEY "$BIN" run --run "$RUN" --pass A --provider "$CL_PROVIDER_A" --model "$CL_MODEL_A"
expect_error no-token-or-cost-budget
expect_rc 2 env -u ANTHROPIC_API_KEY -u OPENAI_API_KEY "$BIN" run --run "$RUN" --pass A --provider "$CL_PROVIDER_A" --model "$CL_MODEL_A"
expect_error no-token-or-cost-budget

# A run with --max-minutes only: still no token or cost budget, exit 2.
"$MKFIXTURE" "$WORK/fix2" >/dev/null || fail "mkfixture failed"
R2="$("$BIN" prepare "$WORK/fix2" --ref HEAD --tier T3 --max-minutes 5)" || fail "prepare failed"
expect_rc 2 env -u ANTHROPIC_API_KEY -u OPENAI_API_KEY "$BIN" run --run "$R2" --pass A --provider "$CL_PROVIDER_A" --model "$CL_MODEL_A"
expect_error no-token-or-cost-budget

# A run with --max-usd and a model that has no recorded price: exit 3.
"$MKFIXTURE" "$WORK/fix3" >/dev/null || fail "mkfixture failed"
R3="$("$BIN" prepare "$WORK/fix3" --ref HEAD --tier T3 --max-usd 1)" || fail "prepare failed"
expect_rc 3 env -u ANTHROPIC_API_KEY -u OPENAI_API_KEY "$BIN" run --run "$R3" --pass A --provider "$CL_PROVIDER_A" --model model-with-no-recorded-price
expect_error unpriced-model