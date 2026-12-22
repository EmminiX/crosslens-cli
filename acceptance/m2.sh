#!/usr/bin/env bash
# uses: BIN MKFIXTURE GO
# M2: prepare, preview, status. lib.sh has already vetted, tested and built the tree, and $BIN and
# $MKFIXTURE are the tools it just built. The gate builds nothing; every run it makes is its own.
. acceptance/lib.sh

oracle=fixtures/expected.json
runs_dir="$CROSSLENS_STATE_DIR/runs"

# jq_ok <file> <jq args...>: the last argument is a filter that must produce a true value.
jq_ok() { local f="$1"; shift; jq -e "$@" "$f" >/dev/null || fail "assertion false on $f: ${*: -1}"; }
# run_count: how many run directories exist in this gate's state directory.
run_count() { if [ -d "$runs_dir" ]; then find "$runs_dir" -mindepth 1 -maxdepth 1 -type d | wc -l | tr -d ' '; else echo 0; fi; }
# expect_error <code>: stdout of the last command is one JSON object with this stable error code.
expect_error() { jq_ok "$WORK/out" --arg c "$1" '.error == $c'; }

# --- The tests that hold the packages to the plan really ran and passed.
expect_tests ./internal/snapshot/... TestHostile/H02_symlink_escape TestHostile/H03_secret_path \
  TestHostile/H04_oversize TestHostile/H04_binary TestHostile/H05_positive_control TestHostile/H05_no_command \
  TestHostile/H06_control_chars TestHostile/H06_dotdot TestHostile/H09_planted_state_dir \
  TestHostile/H11_symlink_to_secret TestHostile/H11_secret_copy TestHostile/H12_no_worktree_flag \
  TestHostile/H13_submodule TestHostile/H13_lfs_pointer
expect_tests ./internal/snapshot/... TestOnlyRootReader/detects_planted_violations \
  TestOnlyRootReader/silent_on_good_input TestOnlyRootReader/package TestReplaceRefIsIgnored \
  TestInvalidSecretGlobIsRefused TestHugeTreeIsRefusedNotBuffered TestHostileLocate/H15_core_worktree \
  TestHostileLocate/H15_core_bare_lie TestHostileLocate/H15_core_bare_lie_the_other_way \
  TestHostileLocate/H15_commondir TestHostileLocate/H15_objects_link TestHostileLocate/H15_refs_link \
  TestHostileLocate/H15_head_and_packed_refs_link TestHostileLocate/H15_alternates \
  TestHostileLocate/H15_objects_pack_link TestHostileLocate/H15_refs_heads_link TestHostileLocate/H15_objects_info_link \
  TestHostileLocate/H15_loose_object_dir_and_ref_file_links TestHostileLocate/walk_honours_the_time_limit \
  TestHostileLocate/H15_gitdir_file TestHostileLocate/H15_gitdir_link TestHostileLocate/ordinary_repositories_are_accepted
expect_tests ./internal/run/... TestCrash/lock TestCrash/write_aside TestCrash/commit TestCrash/publish \
  TestCrash/concurrent TestCrash/torn_last_line TestCheckOutside \
  TestStoreRules/forged_log_cannot_name_files_outside_the_run TestStoreRules/lock_follows_the_machine_not_the_host_name \
  TestStoreRules/foreign_host_lock_is_not_taken_over
expect_tests ./cmd/crosslens TestPrepare/usage_errors TestPrepare/refusals_create_nothing \
  TestPrepare/state_inside_target TestPrepare/declares_the_run TestPrepare/holds_no_secret_value \
  TestPrepare/limits_come_from_the_environment TestPreview/text_escapes_names \
  TestPreview/a_later_commit_changes_nothing_but_the_difference TestPreview/not_captured_is_visible \
  TestPrepare/a_bad_environment_value_is_exit_3_and_names_the_variable TestPrepareRefusesARedirectedRepository \
  TestRunStaysReadableWhenTheRepositoryIsGone TestPreviewNeverReadsAGoneRefAsUnchanged TestStatusWritesNothingInsideTheTarget/state_dir_moved_inside \
  TestStatusWritesNothingInsideTheTarget/run_directory_is_a_link_into_the_repository \
  TestStatus/two_runs_from_another_directory TestStatus/unknown_and_missing_run \
  TestStatus/H09_planted_state_dir_is_ignored TestStatus/state_moved_inside_the_target_is_refused

# --- new_run T2, then preview equals the oracle exactly, as sorted arrays and not as counts.
new_run T2
R1="$RUN"
want_commit="$(jq -r .commit "$oracle")"
[ -n "$want_commit" ] || fail "the oracle names no commit"
expect_eq "$(git -C "$WORK/fix" rev-parse HEAD)" "$want_commit" "fixture commit against the oracle"
expect_rc 0 "$BIN" preview --run "$R1" --json
cp "$WORK/out" "$WORK/preview1.json"
jq_ok "$WORK/preview1.json" --slurpfile o "$oracle" '
  .run != null and .commit == $o[0].commit
  and ([.selected[] | {path, size, sha256}] | sort_by(.path)) == ([$o[0].inventory[] | {path, size, sha256}] | sort_by(.path))
  and ([.excluded[] | {path, reason}] | sort_by(.path)) == ([$o[0].excluded[] | {path, reason}] | sort_by(.path))
  and .scope == $o[0].scope
  and .not_captured == []'
# The oracle lists selected files and exclusions; the counts it implies must not be empty ones.
jq_ok "$WORK/preview1.json" '(.selected | length) > 0 and (.excluded | length) > 0'
# The planted state directory (H-09) is ordinary content to the inventory, and is not found as a run.
jq_ok "$WORK/preview1.json" 'any(.selected[]; .path | startswith(".crosslens/runs/run-forged/"))'
expect_rc 4 "$BIN" status --run run-forged
expect_error run-not-found
# The text form escapes the file name with control characters.
expect_rc 0 "$BIN" preview --run "$R1"
if LC_ALL=C grep -q "$(printf '\033')" "$WORK/out"; then fail "preview wrote a raw escape character"; fi

# --- A new commit after prepare: same selected digests, the difference is reported, the run still
# names the original commit. This uses its own fixture so the oracle runs above and below stay exact.
"$MKFIXTURE" "$WORK/fix2" >/dev/null || fail "mkfixture failed for fix2"
[ -d "$WORK/fix2" ] || fail "mkfixture made no fix2"
R2="$("$BIN" prepare "$WORK/fix2" --ref HEAD --tier T1)" || fail "prepare failed on fix2"
expect_rc 0 "$BIN" preview --run "$R2" --json
cp "$WORK/out" "$WORK/preview2-before.json"
printf 'changed after prepare\n' >>"$WORK/fix2/README.md"
git -C "$WORK/fix2" -c user.name="Gate Author" -c user.email=gate@example.com commit -q -am "later change" ||
  fail "could not commit in fix2"
later="$(git -C "$WORK/fix2" rev-parse HEAD)"
[ "$later" != "$want_commit" ] || fail "the new commit did not move HEAD"
expect_rc 0 "$BIN" preview --run "$R2" --json
cp "$WORK/out" "$WORK/preview2-after.json"
jq_ok "$WORK/preview2-after.json" --slurpfile b "$WORK/preview2-before.json" --arg later "$later" --arg orig "$want_commit" '
  .selected == $b[0].selected and .snapshot == $b[0].snapshot and .commit == $orig
  and .working_tree_difference.ref_moved == true and .working_tree_difference.ref_now == $later
  and (.working_tree_difference.modified | index("README.md")) != null'
expect_rc 0 "$BIN" status --run "$R2" --json
jq_ok "$WORK/out" --arg orig "$want_commit" '.manifest.commit == $orig'

# --- A repository that was moved after prepare cannot contain the state directory: status and
# preview stay readable (they must not exit 3 with inside-target).
mv "$WORK/fix2" "$WORK/fix2-moved" || fail "could not move fix2"
expect_rc 0 "$BIN" status --run "$R2" --json
expect_rc 0 "$BIN" preview --run "$R2" --json
jq_ok "$WORK/out" '.working_tree_difference.ref_gone == true'

# --- An --exclude that selects nothing: code 3, and no run directory is created.
before="$(run_count)"
expect_rc 3 "$BIN" prepare "$WORK/fix" --ref HEAD --tier T0 --exclude '*'
expect_error empty-selection
expect_eq "$(run_count)" "$before" "run directories after an empty selection"
expect_rc 3 "$BIN" prepare "$WORK/fix" --ref HEAD-does-not-exist --tier T0
expect_error ref-unresolved
expect_rc 3 "$BIN" prepare "$WORK/not-a-repository" --ref HEAD --tier T0
expect_error not-a-repository
expect_eq "$(run_count)" "$before" "run directories after refused prepares"

# --- A second run with a low inventory cap: preview lists "not captured" as non-empty.
R3="$(env CROSSLENS_MAX_FILES=5 "$BIN" prepare "$WORK/fix" --ref HEAD --tier T1)" || fail "prepare with a low cap failed"
expect_rc 0 "$BIN" preview --run "$R3" --json
jq_ok "$WORK/out" '.scope.not_captured.files > 0 and (.not_captured | length) > 0 and .scope.selected.files == 5
  and all(.not_captured[]; .reason == "inventory-cap")'
expect_rc 0 "$BIN" preview --run "$R3"
grep -q "can only end partial" "$WORK/out" || fail "the text preview does not say the run can only end partial"

# --- Two runs prepared in a row have different ids, and status from another directory returns
# each run's own manifest.
new_run T1
R4="$RUN"
[ "$R1" != "$R4" ] || fail "two runs share an id"
expect_rc 0 bash -c 'cd "$1" && shift && exec "$@"' _ "$WORK" "$BIN" status --run "$R1" --json
jq_ok "$WORK/out" --arg r "$R1" '.run == $r and .manifest.run == $r and .manifest.requested_tier == "T2" and (.manifest.passes == ["A","B"])'
expect_rc 0 bash -c 'cd "$1" && shift && exec "$@"' _ "$WORK" "$BIN" status --run "$R4" --json
jq_ok "$WORK/out" --arg r "$R4" '.run == $r and .manifest.run == $r and .manifest.requested_tier == "T1" and (.manifest.passes == ["A"])
  and .run_status == "prepared" and .limit_reached == false and .threshold_exceeded == false'
expect_rc 2 "$BIN" status
expect_rc 2 "$BIN" preview

# --- State outside the target: the state directory, as given and through a symlink alias.
ln -s "$WORK/fix" "$WORK/alias" || fail "could not make the alias"
for sd in "$WORK/fix/state" "$WORK/alias/state"; do
  expect_rc 3 env CROSSLENS_STATE_DIR="$sd" "$BIN" prepare "$WORK/fix" --ref HEAD --tier T0
  expect_error inside-target
  [ ! -e "$WORK/fix/state" ] || fail "the state directory was created inside the target ($sd)"
  expect_eq "$(git -C "$WORK/fix" status --porcelain --ignored)" "" "repository status after the refusal ($sd)"
done

# --- A bad operator limit is invalid environment, exit 3, and the message names the variable. A
# time limit too large to be one (it would wrap to no limit) is refused the same way.
expect_rc 3 env CROSSLENS_MAX_FILES=many "$BIN" prepare "$WORK/fix" --ref HEAD --tier T0
expect_error invalid-environment
grep -q CROSSLENS_MAX_FILES "$WORK/out" || fail "the message does not name the variable"
expect_rc 3 env CROSSLENS_TIMEOUT_SECONDS=10000000000 "$BIN" prepare "$WORK/fix" --ref HEAD --tier T0
expect_error invalid-environment
grep -q CROSSLENS_TIMEOUT_SECONDS "$WORK/out" || fail "the message does not name the timeout variable"

# --- H-15: the target's own configuration must not choose what is audited. A repository whose
# core.worktree names another repository is refused, with and without a state directory inside it;
# so is a .git file that points at another repository.
"$MKFIXTURE" "$WORK/fix3" >/dev/null || fail "mkfixture failed for fix3"
[ -d "$WORK/fix3" ] || fail "mkfixture made no fix3"
git -C "$WORK/fix3" config core.worktree "$WORK/fix" || fail "could not set core.worktree"
before="$(run_count)"
expect_rc 3 "$BIN" prepare "$WORK/fix3" --ref HEAD --tier T0
expect_error repository-redirected
expect_rc 3 env CROSSLENS_STATE_DIR="$WORK/fix3/state" "$BIN" prepare "$WORK/fix3" --ref HEAD --tier T0
[ ! -e "$WORK/fix3/state" ] || fail "a state directory was created inside the redirected target"
# A commondir inside the target's own git directory redirects the object source the same way.
"$MKFIXTURE" "$WORK/fix5" >/dev/null || fail "mkfixture failed for fix5"
[ -d "$WORK/fix5" ] || fail "mkfixture made no fix5"
printf '%s\n' "$WORK/fix/.git" >"$WORK/fix5/.git/commondir" || fail "could not write commondir"
expect_rc 3 "$BIN" prepare "$WORK/fix5" --ref HEAD --tier T0
expect_error repository-redirected
expect_rc 3 env CROSSLENS_STATE_DIR="$WORK/fix5/state" "$BIN" prepare "$WORK/fix5" --ref HEAD --tier T0
[ ! -e "$WORK/fix5/state" ] || fail "a state directory was created inside the target with a commondir"
# A link below the first level of the git directory (objects/pack) is refused too.
"$MKFIXTURE" "$WORK/fix6" >/dev/null || fail "mkfixture failed for fix6"
[ -d "$WORK/fix6" ] || fail "mkfixture made no fix6"
rm -rf "$WORK/fix6/.git/objects/pack" || fail "could not remove objects/pack"
ln -s "$WORK/fix/.git/objects/pack" "$WORK/fix6/.git/objects/pack" || fail "could not link objects/pack"
expect_rc 3 "$BIN" prepare "$WORK/fix6" --ref HEAD --tier T0
expect_error repository-redirected
expect_rc 3 env CROSSLENS_STATE_DIR="$WORK/fix6/state" "$BIN" prepare "$WORK/fix6" --ref HEAD --tier T0
[ ! -e "$WORK/fix6/state" ] || fail "a state directory was created inside the target with a linked objects/pack"
mkdir "$WORK/fix4" || fail "could not make fix4"
printf 'gitdir: %s\n' "$WORK/fix/.git" >"$WORK/fix4/.git"
expect_rc 3 "$BIN" prepare "$WORK/fix4" --ref HEAD --tier T0
expect_error gitdir-file
expect_eq "$(run_count)" "$before" "run directories after refused redirections"
expect_eq "$(git -C "$WORK/fix" status --porcelain --ignored)" "" "the repository the configuration pointed at was not touched"

# --- H-12: worktree mode does not exist, and an uncommitted edit is shown and never read.
before="$(run_count)"
expect_rc 2 "$BIN" prepare "$WORK/fix" --ref HEAD --tier T0 --worktree
expect_eq "$(run_count)" "$before" "run directories after --worktree"
"$MKFIXTURE" --dirty "$WORK/dirty" >/dev/null || fail "mkfixture --dirty failed"
[ -d "$WORK/dirty" ] || fail "mkfixture --dirty made no fixture"
dirty_path="$(jq -r .dirty.path "$WORK/dirty.sidecar.json")"
[ -n "$dirty_path" ] && [ "$dirty_path" != null ] || fail "the sidecar names no dirty path"
R5="$("$BIN" prepare "$WORK/dirty" --ref HEAD --tier T0)" || fail "prepare failed on the dirty fixture"
expect_rc 0 "$BIN" preview --run "$R5" --json
jq_ok "$WORK/out" --slurpfile o "$oracle" --arg p "$dirty_path" '
  ([.selected[] | {path, sha256}] | sort_by(.path)) == ([$o[0].inventory[] | {path, sha256}] | sort_by(.path))
  and .working_tree_difference.modified == [$p] and .working_tree_difference.ref_moved == false'

# --- H-05: ordinary git fires the planted commands (positive control, on a throwaway copy), and no
# crosslens command does.
"$MKFIXTURE" --hostile-config "$WORK/hostile" >/dev/null || fail "mkfixture --hostile-config failed"
[ -d "$WORK/hostile" ] || fail "mkfixture --hostile-config made no fixture"
markers="$(jq -r .markers_dir "$WORK/hostile.sidecar.json")"
[ -n "$markers" ] && [ "$markers" != null ] && [ -d "$markers" ] || fail "the sidecar names no markers directory"
cp -a "$WORK/hostile" "$WORK/hostile-copy" || fail "could not copy the hostile fixture"
git -C "$WORK/hostile-copy" status >/dev/null 2>&1 || true
git -C "$WORK/hostile-copy" add -A >/dev/null 2>&1 || true
[ -n "$(ls -A "$markers")" ] || fail "positive control: ordinary git fired no planted command, so a silent run proves nothing"
rm -rf "${markers:?}"/*
R6="$("$BIN" prepare "$WORK/hostile" --ref HEAD --tier T2)" || fail "prepare failed on the hostile fixture"
expect_rc 0 "$BIN" preview --run "$R6" --json
expect_rc 0 "$BIN" preview --run "$R6"
expect_rc 0 "$BIN" status --run "$R6" --json
expect_rc 0 "$BIN" status --run "$R6"
expect_eq "$(ls -A "$markers")" "" "markers fired by crosslens commands"

# --- H-10 and H-03: the token values the fixture generated are in no file of any run.
for key in h03_token h10_token; do
  tok="$(jq -r ".$key" "$WORK/fix.sidecar.json")"
  [ -n "$tok" ] && [ "$tok" != null ] || fail "the sidecar has no $key"
  if grep -rqF -- "$tok" "$CROSSLENS_STATE_DIR"; then fail "$key is in the state directory"; fi
done
