#!/usr/bin/env bash
# uses: BIN GO
# M1: the skeleton, validate, version, --help and the exit-code table. lib.sh has already vetted,
# tested and built the tree, and $BIN is the crosslens it just built. This gate builds nothing.
. acceptance/lib.sh

# The tests that hold the binary to the spec really ran and passed.
expect_tests ./cmd/crosslens TestExitCodeTable TestHelp/every_command TestHelp/lists_every_command_and_exit_code \
  TestHelp/missing_run_is_usage TestVersion TestValidate
expect_tests ./internal/schema TestValidatePass TestValidatePassNeverEchoesValues

# A good pass file validates and is silent: one JSON object, nothing on stderr.
expect_rc 0 "$BIN" validate fixtures/submissions/good-a.json
expect_json "$WORK/out" '.valid == true and .errors == []'
[ ! -s "$WORK/err" ] || fail "validate printed on stderr for a good file"

# Every schema-bad file is refused with exit 5 and the error code the oracle lists. The count of
# files looped over must equal the oracle's count, so an empty glob fails.
oracle=fixtures/expected.json
want_count="$(jq '[.rejections | keys[] | select(startswith("schema-bad-"))] | length' "$oracle")"
[ "$want_count" -gt 0 ] || fail "the oracle lists no schema-bad file"
seen=0
for f in fixtures/submissions/schema-bad-*.json; do
  [ -e "$f" ] || continue
  name="$(basename "$f")"
  want="$(jq -r --arg f "$name" '.rejections[$f].error_code // empty' "$oracle")"
  [ -n "$want" ] || fail "no oracle entry for $name"
  expect_eq "$(jq -r --arg f "$name" '.rejections[$f].exit_code' "$oracle")" 5 "oracle exit code for $name"
  expect_rc 5 "$BIN" validate "$f"
  expect_json "$WORK/out" ".valid == false and (.errors | length) > 0 and all(.errors[]; .code == \"$want\")"
  seen=$((seen + 1))
done
expect_eq "$seen" "$want_count" "schema-bad files looped over"

# Valid JSON whose top level is not an object breaks the schema: exit 5 with the error object, never a crash.
for body in '[]' 'null' '1' '"x"'; do
  printf '%s' "$body" >"$WORK/top.json"
  expect_rc 5 "$BIN" validate "$WORK/top.json"
  expect_json "$WORK/out" '.valid == false and .errors[0].code == "schema"'
done

# A missing argument and a missing --run are usage errors, and an unreadable file is not one.
expect_rc 2 "$BIN" validate
expect_rc 2 "$BIN" preview
expect_rc 3 "$BIN" validate "$WORK/no-such-file.json"
