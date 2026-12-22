#!/usr/bin/env bash
# uses: LEAKCHECK GO
# M0: the leak check, the allowlist, the pre-commit hook and the build contract (part A), then the
# schemas, the run tables and the two spike notes (part B).
. acceptance/lib.sh
[ -n "${CROSSLENS_DENYLIST:-}" ] || fail "set CROSSLENS_DENYLIST to the private deny list path"
export CROSSLENS_DENYLIST
[ -s "$CROSSLENS_DENYLIST" ] || fail "deny list is missing or empty"

# A missing deny list is exit 3, never a pass.
expect_rc 3 env -u CROSSLENS_DENYLIST "$LEAKCHECK" --tree

# The self-test catches every class and is silent on the clean samples.
"$LEAKCHECK" --selftest --json >"$WORK/selftest.json" || fail "self-test failed"
expect_json "$WORK/selftest.json" '.all_caught and (.classes | length) > 20 and .clean_samples > 0 and .clean_hits == 0 and .denylist_entries > 0'

# The tracked tree: zero hits with the list loaded, zero paths off the allowlist.
"$LEAKCHECK" --json --tree >"$WORK/tree.json" || fail "leak check found hits in the tree"
expect_json "$WORK/tree.json" '.scope == "tree" and .denylist_entries > 0 and .scanned > 0 and .hits == 0'
"$LEAKCHECK" --allowlist release/allowlist.txt --json --tree >"$WORK/allow.json" || fail "paths off the allowlist"
expect_json "$WORK/allow.json" '.scanned > 0 and .off_list == 0'

# The leak check's own tests really ran and passed.
expect_tests ./tools/leakcheck TestGenericClassesCaughtAndCleanSilent TestDenylistViews \
  TestDenylistMissingOrEmptyIsExit3 TestSelftestPassesAndFailsWhenAClassIsBroken \
  TestReview1_F1 TestReview1_F1_ShortTermLimit TestReview1_F2 TestReview1_F3 TestReview1_F4 \
  TestReview1_F5 TestReview1_F6 TestReview1_F7 TestReview1_F10 TestReview1_ProveGatesArgs \
  TestReview2_AttributionLocationsAreFixed TestReview2_ProvenanceRowMustBeATableRow TestReview2_CleanInputIsSilent \
  TestReview2_B1 TestReview2_B2 TestReview2_B3 TestReview2_N4_N13 TestReview2_N4_CheckFailsOnAStaleHook \
  TestReview2_N5_ProveGatesPrintsTheReason TestReview2_N5_NeverCalledPrintsTheReason TestReview2_N6 TestReview2_N7 \
  TestReview2_N7_EveryEntryMatchesItself TestReview2_N8 TestReview2_N10 TestReview2_N12_EverySamplePerPatternLine \
  TestReview2_N12_AttributionExemptsEmailOnly TestReview2_N12_ShortTermZeroWidth TestReview2_N15 \
  TestReview2_Fix3_HookMustBeExecutable TestReview2_Fix4_AliasIsOneToken \
  TestReview3_A TestReview3_B TestReview3_C TestReview3_D TestReview3_E TestReview3_F TestReview3_G \
  TestReview4_F1 TestReview4_F2 TestReview4_F3 TestReview4_F4

# Planted defects, on a made-up list so nothing private is written anywhere. A long term is caught
# when an escape and a line break, or a letter on each side of a break, hide it. A term of five to
# seven letters is caught whole and as two or three adjacent words, and is not matched when it is
# split and glued to other letters: the declared limit.
fake="$WORK/fake-deny.txt"
printf '%s\n%s\n' "plumber""trout" "car""pet" >"$fake"
plant() { # plant <path> <content>: a scratch repository holding one staged file
  rm -rf "$WORK/p" && mkdir -p "$WORK/p/$(dirname "$1")" && printf '%s' "$2" >"$WORK/p/$1"
  (cd "$WORK/p" && git init -q && git add -A)
}
scan() { (cd "$WORK/p" && CROSSLENS_DENYLIST="$fake" "$LEAKCHECK" "$@"); }
plant docs/a.md "$(printf '\\u0070lumber\ntrout')"
expect_rc 1 scan --tree
plant docs/a.md "$(printf 'xplumber\ntroutx')"
expect_rc 1 scan --tree
plant docs/a.md "see carpet here"
expect_rc 1 scan --tree
plant docs/a.md "my car pet is calm"
expect_rc 1 scan --tree
plant docs/a.md "the car
pet is calm"
expect_rc 1 scan --tree
plant docs/a.md "a car and a pet, and xcar
pety"
expect_rc 0 scan --tree
grep -q '1 deny-list entries are shorter than 8 letters or digits: 1 of 5 to 7 are also matched as two or three whole adjacent words' "$WORK/err" ||
  fail "the short-entry notice is missing"
# No output may carry a denied term, also when it is part of a path.
plant "docs/plumber-trout.md" "clean"
expect_rc 1 scan --tree
! grep -qi 'plumber\|trout' "$WORK/out" "$WORK/err" || fail "the output carries part of a denied path"

# A copy of the tree in a scratch git repository, so a defect can be planted without touching this one.
scratch() {
  mkdir -p "$WORK/$1"
  git ls-files -z --cached | xargs -0 tar -cf - | tar -xf - -C "$WORK/$1"
  (cd "$WORK/$1" && git init -q && git add -A &&
    git -c user.name=gate -c user.email=gate@example.com commit -q --no-verify -m seed)
}
in_scratch() { local d="$1"; shift; (cd "$WORK/$d" && "$@"); }

# The build contract, through check.sh: a compile error and a missing required tool both fail it.
scratch broken
printf 'package main\nfunc broken( {\n' >"$WORK/broken/tools/leakcheck/broken.go"
expect_rc 5 in_scratch broken bash acceptance/check.sh m0
grep -q 'go vet failed' "$WORK/err" || fail "compile failure not reported as such"
scratch missing
rm -r "$WORK/missing/tools/leakcheck"
expect_rc 6 in_scratch missing bash acceptance/check.sh m0
grep -q 'requires tool leakcheck' "$WORK/err" || fail "missing tool not reported as such"
expect_rc 2 bash acceptance/build.sh m99
expect_rc 6 in_scratch missing bash acceptance/build.sh m1
# A failing test fails the build: the test run is part of build.sh, not a courtesy.
scratch failtest
printf 'package main\nimport "testing"\nfunc TestPlantedFailure(t *testing.T) { t.Fatal("planted") }\n' >"$WORK/failtest/tools/leakcheck/zz_test.go"
expect_rc 5 in_scratch failtest bash acceptance/build.sh m0
grep -q 'test ./... failed' "$WORK/err" || fail "a failing test was not reported as a failed build"

# The pre-commit hook blocks a planted violation and lets a clean commit through.
scratch hook
in_scratch hook sh tools/hooks/install.sh >/dev/null
printf 'a %s b\n' "$(printf '\342\200\224')" >"$WORK/hook/bad.md"
in_scratch hook git add bad.md
expect_rc 1 in_scratch hook git -c user.name=gate -c user.email=gate@example.com commit -m planted
grep -q 'bad.md:1: em-dash' "$WORK/err" || fail "hook did not report the planted violation"
in_scratch hook git reset -q bad.md
printf 'clean\n' >"$WORK/hook/docs-note.txt"
in_scratch hook git add docs-note.txt
expect_rc 1 in_scratch hook git -c user.name=gate -c user.email=gate@example.com commit -m clean
grep -q 'docs-note.txt' "$WORK/err" || fail "an unlisted path should have been refused by the allowlist"
in_scratch hook git reset -q docs-note.txt
mkdir -p "$WORK/hook/docs" && printf 'clean\n' >"$WORK/hook/docs/note.md"
in_scratch hook git add docs/note.md
expect_rc 0 in_scratch hook git -c user.name=gate -c user.email=gate@example.com commit -m "docs: add a note"

# An unstaged edit to the allowlist must not let staged content commit: the policy is the staged one.
printf 'contact %s@%s\n' who corp.io >"$WORK/hook/docs/probe.md"
in_scratch hook git add docs/probe.md
printf 'docs/probe.md\n' >>"$WORK/hook/release/allowlist.txt"
expect_rc 1 in_scratch hook git -c user.name=gate -c user.email=gate@example.com commit -m "docs: probe"
grep -q 'docs/probe.md:1: email' "$WORK/err" || fail "the unstaged exemption was honoured or the probe did not run"
# A staged attribution rule outside the permitted locations is refused, not honoured.
printf '\n[attribution]\ndocs/\n' >>"$WORK/hook/release/allowlist.txt"
in_scratch hook git add release/allowlist.txt
expect_rc 1 in_scratch hook git -c user.name=gate -c user.email=gate@example.com commit -m "docs: probe"
grep -q 'not a permitted attribution location' "$WORK/err" || fail "a docs/ attribution rule was not refused"
# Control: a licence file under third_party/ with its provenance row may hold the same text.
in_scratch hook git reset -q docs/probe.md release/allowlist.txt
in_scratch hook git checkout -q -- release/allowlist.txt
rm -f "$WORK/hook/docs/probe.md"
mkdir -p "$WORK/hook/third_party/m"
printf 'contact %s@%s\n' who corp.io >"$WORK/hook/third_party/m/LICENSE"
printf '| third_party/m/LICENSE | licence text |\n' >>"$WORK/hook/THIRD_PARTY.md"
in_scratch hook git add third_party/m/LICENSE THIRD_PARTY.md
expect_rc 0 in_scratch hook git -c user.name=gate -c user.email=gate@example.com commit -m "docs: licence text"

# Good input is silent on both streams; the counts are for --json.
quiet="$WORK/quiet-deny.txt"
printf '%s\n' "plumber""trout" >"$quiet"
plant docs/a.md "a clean note"
(cd "$WORK/p" && CROSSLENS_DENYLIST="$quiet" "$LEAKCHECK" --tree) >"$WORK/out" 2>"$WORK/err" || fail "clean input failed"
[ ! -s "$WORK/out" ] && [ ! -s "$WORK/err" ] || fail "the checker printed something on clean input"

# The Go toolchain must be the pinned one: a different one fails the build, the hook and check.sh.
mkdir "$WORK/fakebin"
printf '#!%s\necho go1.0.0\n' "$(command -v sh)" >"$WORK/fakebin/go"
chmod +x "$WORK/fakebin/go"
scratch toolchain
expect_rc 7 in_scratch toolchain env PATH="$WORK/fakebin:$PATH" bash acceptance/check.sh m0
grep -q 'go.mod pins' "$WORK/err" || fail "a wrong toolchain was not reported as such"
printf 'clean\n' >"$WORK/hook/docs/two.md"
in_scratch hook git add docs/two.md
expect_rc 1 in_scratch hook env PATH="$WORK/fakebin:$PATH" git -c user.name=gate -c user.email=gate@example.com commit -m "docs: two"
grep -q 'go.mod pins' "$WORK/err" || fail "the hook accepted a wrong toolchain"
in_scratch hook git reset -q docs/two.md
rm -f "$WORK/hook/docs/two.md"

# A denied term in the commit message blocks the commit, on a list that is made up here and built so
# that no source line holds it in one piece.
msgdeny="$WORK/msg-deny.txt"
printf 'quill%smoth\n' vortex >"$msgdeny"
printf 'clean\n' >"$WORK/hook/docs/msg.md"
in_scratch hook git add docs/msg.md
expect_rc 1 in_scratch hook env CROSSLENS_DENYLIST="$msgdeny" git -c user.name=gate -c user.email=gate@example.com commit -m "docs: about $(printf 'quill%smoth' vortex)"
grep -q 'commit message:1: denylist entry 1' "$WORK/err" || fail "the commit-msg hook did not report the planted term"
! grep -q 'vortex' "$WORK/out" "$WORK/err" || fail "the hook output carries the denied term"
expect_rc 0 in_scratch hook env CROSSLENS_DENYLIST="$msgdeny" git -c user.name=gate -c user.email=gate@example.com commit -m "docs: a message with nothing in it"

# An unstaged edit to the checker changes nothing: the hook builds from the index.
printf 'a %s b\n' "$(printf '\342\200\224')" >"$WORK/hook/docs/dash.md"
in_scratch hook git add docs/dash.md
sed 's/os.Exit(run(os.Args\[1:\], os.Stdout, os.Stderr))/os.Exit(0)/' "$WORK/hook/tools/leakcheck/main.go" >"$WORK/main.go.edit"
cmp -s "$WORK/main.go.edit" "$WORK/hook/tools/leakcheck/main.go" && fail "the probe did not change the checker"
cp "$WORK/main.go.edit" "$WORK/hook/tools/leakcheck/main.go"
expect_rc 1 in_scratch hook git -c user.name=gate -c user.email=gate@example.com commit -m "docs: dash"
grep -q 'docs/dash.md:1: em-dash' "$WORK/err" || fail "an unstaged checker that exits 0 was built into the hook"
in_scratch hook git checkout -q -- tools/leakcheck/main.go
in_scratch hook git reset -q docs/dash.md
rm -f "$WORK/hook/docs/dash.md"

# The message hook also refuses a wrong toolchain, on its own.
printf 'docs: a message\n' >"$WORK/msg.txt"
expect_rc 1 in_scratch hook env PATH="$WORK/fakebin:$PATH" sh tools/hooks/commit-msg "$WORK/msg.txt"
grep -q 'go.mod pins' "$WORK/err" || fail "the commit-msg hook accepted a wrong toolchain"

# The installer writes only into this repository's own hooks directory.
mkdir "$WORK/elsewhere"
scratch hookspath
expect_rc 1 in_scratch hookspath env GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0="$WORK/elsewhere" sh tools/hooks/install.sh
grep -q 'core.hooksPath' "$WORK/err" || fail "the refusal did not say why"
[ -z "$(ls -A "$WORK/elsewhere")" ] || fail "hooks were written outside the repository"

# A clone with no hooks installed fails the check, and so does one that lost a single hook.
scratch nohooks
expect_rc 1 in_scratch nohooks sh tools/hooks/install.sh --check
grep -q 'not installed: pre-commit' "$WORK/err" || fail "a clone with no hooks was not reported"
in_scratch nohooks sh tools/hooks/install.sh >/dev/null
in_scratch nohooks sh tools/hooks/install.sh --check >/dev/null || fail "freshly installed hooks reported missing"
rm "$WORK/nohooks/.git/hooks/commit-msg"
expect_rc 1 in_scratch nohooks sh tools/hooks/install.sh --check
grep -q 'not installed: commit-msg' "$WORK/err" || fail "a missing hook was not reported"

# The hook is a convenience, so it is also installed for merges, and the installed copy is checked.
scratch merge
in_scratch merge sh tools/hooks/install.sh >/dev/null
in_scratch merge sh tools/hooks/install.sh --check >/dev/null || fail "freshly installed hooks reported stale"
cmp -s "$WORK/merge/tools/hooks/pre-commit" "$WORK/merge/.git/hooks/pre-merge-commit" || fail "pre-merge-commit is not the pre-commit script"
in_scratch merge git checkout -q -b side
mkdir -p "$WORK/merge/docs"
printf 'a %s b\n' "$(printf '\342\200\224')" >"$WORK/merge/docs/side.md"
in_scratch merge git add docs/side.md
in_scratch merge git -c user.name=gate -c user.email=gate@example.com commit -q --no-verify -m side
in_scratch merge git checkout -q -
expect_rc 1 in_scratch merge git -c user.name=gate -c user.email=gate@example.com merge --no-ff side -m merge
grep -q 'docs/side.md:1: em-dash' "$WORK/err" || fail "the merge hook did not report the planted violation"
echo "exit 0" >"$WORK/merge/.git/hooks/pre-commit"
expect_rc 1 in_scratch merge sh tools/hooks/install.sh --check
grep -q 'stale: pre-commit' "$WORK/err" || fail "a stale installed hook was not reported"

# ---- Part B: schemas, run tables and spike notes.

# Every schema file compiles, each is closed at every object of its valid example, and the examples
# are accepted and rejected as the index says.
expect_tests ./internal/schema/... TestClosed/finding TestClosed/receipt TestClosed/assessment \
  TestClosed/envelope TestClosed/report TestClosed/compat_harness TestClosed/compat_api \
  TestEveryObjectSchemaIsClosed TestSchemaFilesCompileAndABrokenOneDoesNot TestExamples TestPathRule
# The transition table and the exit codes are checked against the spec text and against their own rules.
expect_tests ./internal/run/... TestExitCodesMatchSpec TestPrecedenceIsLowestWins TestPrecedenceRejectsAChangedDomain \
  TestTransitionTable TestTransitionContractRejectsPlantedChanges TestTransitionCheckerCatchesPlantedViolations

# A schema that lets an unknown field through fails the build. Planted on a copy.
scratch openschema
jq --indent 2 'del(.additionalProperties)' schemas/receipt.schema.json >"$WORK/receipt.open.json"
cp "$WORK/receipt.open.json" "$WORK/openschema/schemas/receipt.schema.json"
expect_rc 5 in_scratch openschema bash acceptance/build.sh m0
grep -q 'test ./... failed' "$WORK/err" || fail "an open schema did not fail the build"
# A transition that lets a sealed pass be abandoned fails the build.
scratch badtable
jq --indent 2 '.transitions[9].effects[0].before += ["sealed"]' internal/run/testdata/transitions.json >"$WORK/transitions.bad.json"
cmp -s "$WORK/transitions.bad.json" internal/run/testdata/transitions.json && fail "the table probe changed nothing"
cp "$WORK/transitions.bad.json" "$WORK/badtable/internal/run/testdata/transitions.json"
expect_rc 5 in_scratch badtable bash acceptance/build.sh m0
# A wrong transition, a wrong transition exit code and a wrong precedence domain each keep every
# rule of the table and still fail the run tests, because they are held to spec 7.3 and 7.2 as written.
plant() { # plant <scratch name> <data file> <jq filter> <text the failing test must print>
  scratch "$1"
  jq --indent 2 "$3" "internal/run/testdata/$2" >"$WORK/$1.json"
  cmp -s "$WORK/$1.json" "internal/run/testdata/$2" && fail "the $1 probe changed nothing"
  cp "$WORK/$1.json" "$WORK/$1/internal/run/testdata/$2"
  expect_rc 1 in_scratch "$1" "$GO" test ./internal/run -count=1
  grep -q "$4" "$WORK/out" || fail "the $1 probe failed for another reason"
}
plant wrongtransition transitions.json '.transitions[2].effects[0].after = "open"' 'T03: effects are'
plant wrongexit transitions.json '.transitions[3].exit_codes = [0]' 'T04: exit codes are'
plant wrongdomain exit-codes.json '.precedence.contested_codes = [1, 2, 3]' 'contested codes are'
# A guard that differs from the spec by one word is rejected: each guard is held to its full text.
plant nearmissguard transitions.json '.transitions[8].guard = "reason is not contamination, and fewer than three attempts so far"' 'T09: guard is'

# A contributor is told to install the hooks, and plan.md says a missing hook fails the check.
grep -qx 'sh tools/hooks/install.sh' README.md || fail "README.md does not tell a contributor to install the hooks"
grep -q 'when an installed hook is missing' plan.md || fail "plan.md does not say a missing hook fails the check"
! grep -q 'only reports a hook' plan.md || fail "plan.md still says a missing hook is only reported"

# The spike notes name the chosen reader and record the H-05 positive control and its result, and
# the provider note records the three facts the budget and identity rules assume.
note_ok() { # note_ok <git note> <provider note> <spec>
  grep -q '^\*\*Hardened `git` subprocess, plumbing only' "$1" &&
    grep -q '^| Positive control, ' "$1" && grep -q '13 markers fired' "$1" &&
    grep -q '^| Hardened subprocess on the fixture | \*\*0 markers' "$1" &&
    grep -q 'Returned model id' "$2" && grep -q 'Usage input' "$2" && grep -q 'Limit of 16' "$2" &&
    grep -q 'Q5 \[DECIDED\]' "$3"
}
note_ok docs/archive/spike-git-reader.md docs/archive/spike-provider-api.md spec.md || fail "a spike note is missing a required record"
sed 's/^| Positive control, .*$//' docs/archive/spike-git-reader.md >"$WORK/note.bad"
! note_ok "$WORK/note.bad" docs/archive/spike-provider-api.md spec.md || fail "a note without the positive control was accepted"
sed 's/Q5 \[DECIDED\]/Q5 [PROTOTYPE]/' spec.md >"$WORK/spec.bad"
! note_ok docs/archive/spike-git-reader.md docs/archive/spike-provider-api.md "$WORK/spec.bad" || fail "an undecided Q5 was accepted"
