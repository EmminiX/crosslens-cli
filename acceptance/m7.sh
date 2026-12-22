#!/usr/bin/env bash
# uses: BIN GO
# Written for bash 3.2, the macOS shell: no case inside a command substitution, no associative
# arrays, no mapfile, no case-changing expansions.
# M7, the deterministic half: install and doctor for Hermes Agent, Pi and Kimi Code, the Kimi Code
# status, the README table row, and the README checks against a prose claim. lib.sh has already
# vetted, tested and built the tree. The live half is acceptance/m6-live.sh, run for Hermes Agent
# and for Pi; its new assertions are proven by --self-test, which acceptance/m6.sh also runs.
. acceptance/lib.sh

expect_tests ./internal/bundle/... TestInstallLayout/hermes TestInstallLayout/pi TestInstallLayout/kimi
expect_tests ./internal/bundle/... TestInstallHonoursConfigDirectory
expect_tests ./internal/bundle/... TestReadmeCannotOverstate/works_after_name \
  TestReadmeCannotOverstate/words_reversed TestReadmeCannotOverstate/split_over_lines

# Kimi Code has one committed record, for macOS, from a real install (compat/evidence/kimi-macos).
# Doctor, against a stand-in kimi that prints a bare Kimi Code version, derives install-verified on
# macOS and unverified elsewhere, and says no live session was run. The derivation is also proven
# on a test-only record under internal/bundle/testdata.
expect_tests ./internal/bundle/... TestKimiInstallVerifiedFixture TestKimiRefusesKimiCLI TestParseVersionRealOutput
mkdir -p "$WORK/standin" "$WORK/home"
printf '#!%s\necho 2.1.1\n' "$(command -v sh)" >"$WORK/standin/kimi"
chmod +x "$WORK/standin/kimi"
expect_rc 0 env PATH="$WORK/standin:$PATH" KIMI_CODE_HOME= "$BIN" install --harness kimi --home "$WORK/home"
rc=0
env PATH="$WORK/standin:$PATH" KIMI_CODE_HOME= "$BIN" doctor --harness kimi --home "$WORK/home" --json >"$WORK/doctor.json" || rc=$?
[ "$rc" -eq 0 ] || fail "doctor --harness kimi exited $rc"
platform="$(jq -r .platform "$WORK/doctor.json")" || fail "doctor printed no platform"
if [ "$platform" = macos ]; then wantstatus=install-verified; else wantstatus=unverified; fi
expect_json "$WORK/doctor.json" ".status == \"$wantstatus\" and .live_session == false and .bundle == \"present\" and .matches_binary == true and .harness_version == \"2.1.1\""

# kimi-cli answers to the same command name; its form is refused, exit 3, and nothing is written.
printf '#!%s\necho "kimi, version 1.49.0"\n' "$(command -v sh)" >"$WORK/standin/kimi"
mkdir -p "$WORK/home2"
expect_rc 3 env PATH="$WORK/standin:$PATH" KIMI_CODE_HOME= "$BIN" install --harness kimi --home "$WORK/home2"
expect_eq "$(ls -A "$WORK/home2" | wc -l | tr -d ' ')" 0 "a refused kimi-cli install wrote files"
expect_rc 3 env PATH="$WORK/standin:$PATH" KIMI_CODE_HOME= "$BIN" doctor --harness kimi --home "$WORK/home2" --json

# The Kimi row of the generated table, for this platform, equals the expected row byte for byte.
cp README.md "$WORK/readme.md"
"$GO" run ./tools/readmetable --readme "$WORK/readme.md" || fail "readmetable failed"
if [ "$platform" = macos ]; then
  want="| Kimi Code | macos | install verified, not yet run in a live session | 2.1.1 | 2026-10-11 |"
else
  want="| Kimi Code | $platform | unverified | - | - |"
fi
got="$(grep -F "| Kimi Code | $platform |" "$WORK/readme.md")" || fail "no Kimi Code row for $platform in the generated table"
expect_eq "$got" "$want" "Kimi Code row"
cmp -s README.md "$WORK/readme.md" || fail "the committed README table is not the generated one"

# The live gate for Hermes Agent and Pi is proven here, without a harness, on their fixtures.
expect_rc 0 bash acceptance/m6-live.sh --self-test
