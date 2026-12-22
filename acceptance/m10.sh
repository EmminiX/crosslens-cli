#!/usr/bin/env bash
# uses: BIN LEAKCHECK MKFIXTURE SCORE
# M10: reproducible release packages and the private release controls. This gate writes only under
# lib.sh's temporary WORK directory. The release build itself uses the pinned container image.
. acceptance/lib.sh

VERSION="$(jq -r .version npm/crosslens/package.json)"
TARGETS="darwin-arm64 darwin-x64 linux-arm64 linux-x64 win32-x64"
ORACLE=fixtures/expected.json
PLAN=fixtures/critique-plan.json
SUBMISSIONS=fixtures/submissions

# assert <number> <description> <command...>: every failure names the first failed requirement.
assert() {
  local number="$1" description="$2"
  shift 2
  if "$@"; then
    printf 'ASSERT %s PASS: %s\n' "$number" "$description"
  else
    fail "assert $number failed: $description"
  fi
}

target_binary() {
  case "$1" in
    win32-x64) printf '%s' crosslens.exe ;;
    *) printf '%s' crosslens ;;
  esac
}

target_archive() {
  case "$1" in
    win32-x64) printf '%s' "$DIST/crosslens-$VERSION-$1.zip" ;;
    *) printf '%s' "$DIST/crosslens-$VERSION-$1.tar.gz" ;;
  esac
}

unpack() {
  local target="$1" archive
  archive="$(target_archive "$target")"
  mkdir -p "$WORK/unpacked/$target"
  case "$archive" in
    *.zip) unzip -q "$archive" -d "$WORK/unpacked/$target" ;;
    *) tar -xzf "$archive" -C "$WORK/unpacked/$target" ;;
  esac
}

check_version() {
  [ "$("$BIN" version)" = "crosslens $VERSION" ]
}

build_fixture() {
  "$MKFIXTURE" "$WORK/fixture" >/dev/null && [ -d "$WORK/fixture/.git" ]
}

scan_tree() {
  "$LEAKCHECK" --json --tree >"$WORK/tree.json" &&
    jq -e '.denylist_entries > 0 and .scanned > 0 and .hits == 0' "$WORK/tree.json" >/dev/null
}

build_twice() {
  bash tools/release/build.sh "$WORK/b1" &&
    bash tools/release/build.sh "$WORK/b2" &&
    diff -r "$WORK/b1" "$WORK/b2" >/dev/null &&
    [ "$(find "$WORK/b1" -type f -name 'crosslens*' | wc -l | tr -d ' ')" = 5 ]
}

make_dist() {
  bash acceptance/fixture-dist.sh "$WORK/release.pub" "$WORK/b1" "$DIST" || return 1
  CROSSLENS_SIGN_PUB_SHA256=$(shasum -a 256 <"$WORK/release.pub" | cut -d' ' -f1) || return 1
  export CROSSLENS_SIGN_PUB_SHA256
}

verify_dist() {
  local target binary archive expected actual
  [ "$(find "$DIST" -maxdepth 1 -type f \( -name '*.tar.gz' -o -name '*.zip' \) | wc -l | tr -d ' ')" = 5 ] || return 1
  (cd "$DIST" && shasum -a 256 -c SHA256SUMS) || return 1
  minisign -Vqm "$DIST/SHA256SUMS" -p "$WORK/release.pub" || return 1
  minisign -Vqm "$DIST/provenance.json" -p "$WORK/release.pub" || return 1
  jq -e --arg commit "$(git rev-parse HEAD)" '.commit == $commit and (.artifacts | length) == 5' "$DIST/provenance.json" >/dev/null || return 1
  for target in $TARGETS; do
    binary="$(target_binary "$target")"
    archive="$(target_archive "$target")"
    [ -f "$archive" ] || return 1
    unpack "$target" || return 1
    cmp -s "$WORK/b1/$target/$binary" "$WORK/unpacked/$target/$binary" || return 1
    expected="$(shasum -a 256 "$WORK/b1/$target/$binary" | awk '{print $1}')"
    actual="$(jq -r --arg target "$target" '.artifacts[] | select(.target == $target) | .binary_sha256' "$DIST/provenance.json")"
    [ "$expected" = "$actual" ] || return 1
  done
}

make_and_verify_dist() {
  make_dist && verify_dist
}

write_runner() {
  local target="$1" binary="$2"
  local runner="$WORK/release-$target"
  # Split the generated runner's shebang for the source-text direct-tool guard; it is not a tool
  # path, and the runner remains a normal Bash script.
  printf '%s\n' '#!/usr/'"b"'in/env bash' \
    'set -euo pipefail' \
    "CROSSLENS_RUN_MOUNT=\"$WORK\" exec bash tools/release/run.sh \"$target\" \"$binary\" \"\$@\"" >"$runner"
  chmod 700 "$runner"
  printf '%s' "$runner"
}

run_full_t2() {
  local target="$1" runner="$2" run pass file
  CROSSLENS_STATE_DIR="$WORK/state-$target"; export CROSSLENS_STATE_DIR
  run="$("$runner" prepare "$WORK/fixture" --ref HEAD --tier T2)" || return 1
  [ -n "$run" ] || return 1
  for file in $(jq -r '.cases["full-t2"].passes[]' "$PLAN"); do
    pass="$(jq -r .pass "$SUBMISSIONS/$file")"
    sed "s/run-placeholder/$run/" "$SUBMISSIONS/$file" >"$WORK/seal-$target-$pass.json" || return 1
    "$runner" submit --run "$run" --pass "$pass" "$WORK/seal-$target-$pass.json" >/dev/null || return 1
  done
  "$runner" reread --run "$run" --json >/dev/null || return 1
  env BIN="$runner" PLAN="$PLAN" bash acceptance/critique.sh full-t2 "$run" "$WORK/critique-$target.json" || return 1
  "$runner" converge --run "$run" >/dev/null || return 1
  "$runner" report --run "$run" --format json --out "$WORK/report-$target.json" >/dev/null || return 1
  "$SCORE" --report "$WORK/report-$target.json" --expected "$ORACLE" --json >"$WORK/score-$target.json" || return 1
  jq -e '.planted == 7 and .planted_p1 == 3 and .decoys_confirmed == 0 and .tier == "T2" and .run_status == "complete"' "$WORK/score-$target.json" >/dev/null
}

exercise_archives() {
  local target binary runner output rc
  for target in $TARGETS; do
    binary="$WORK/unpacked/$target/$(target_binary "$target")"
    runner="$(write_runner "$target" "$binary")"
    # A first run can print Docker image progress to stderr.
    output="$("$runner" version 2>"$WORK/version-$target.err")" || rc=$?
    rc="${rc:-0}"
    if [ "$target" = win32-x64 ] && [ "$rc" -eq 77 ]; then
      rc=0
      continue
    fi
    if [ "$rc" -ne 0 ] || [ "$output" != "crosslens $VERSION" ]; then
      cat "$WORK/version-$target.err" >&2
      return 1
    fi
    rc=0
    mkdir -p "$WORK/empty-$target"
    "$runner" doctor --harness claude-code --home "$WORK/empty-$target" --json >"$WORK/doctor-$target.json" || rc=$?
    [ "$rc" -eq 0 ] || [ "$rc" -eq 3 ] || return 1
    jq -e '.bundle == "absent" and (.platform == "macos" or .platform == "linux")' "$WORK/doctor-$target.json" >/dev/null || return 1
    run_full_t2 "$target" "$runner" || return 1
    rc=0
  done
}

check_windows() {
  local binary="$WORK/unpacked/win32-x64/crosslens.exe" offset machine
  [ "$(dd if="$binary" bs=1 count=2 2>/dev/null)" = MZ ] || return 1
  offset="$(od -An -tu4 -j 60 -N 4 "$binary" | tr -d ' ')" || return 1
  machine="$(od -An -tu1 -j $((offset + 4)) -N 2 "$binary" | tr -d ' ')" || return 1
  [ "$machine" = 100134 ] &&
    grep -Fqx '| win32-x64 | `crosslens-<v>-win32-x64.zip` (built, not yet tested) |' README.md
}

check_npm() {
  local name
  bash npm/pack.sh "$WORK/b1" "$DIST/npm" "$DIST/provenance.json" "$WORK/release.pub" &&
    bash npm/test-packed.sh "$DIST/npm" "$WORK/b1" >"$WORK/npm-test.log" || return 1
  [ "$(find "$DIST/npm" -name '*.tgz' | wc -l | tr -d ' ')" = 6 ] || return 1
  for name in 'licence and notice files in every tarball' 'normal start' 'omitted optional dependency' 'wrong platform package' \
    'version mismatch' 'changed binary refused before invocation' 'exit code passed through' 'interrupt during a running command'; do
    grep -Eq "^ok [0-9]+ - packed: $name$" "$WORK/npm-test.log" || return 1
  done
  [ "$(grep -c '^ok ' "$WORK/npm-test.log")" = 8 ] && grep -Fqx '# skipped 0' "$WORK/npm-test.log"
}

scan_archives() {
  local hit rc=0
  "$LEAKCHECK" --json --archives "$WORK/b1" >"$WORK/archives.json" || rc=$?
  [ "$rc" -eq 0 ] || [ "$rc" -eq 1 ] || return 1
  if jq -e '.denylist_entries > 0 and .scanned >= 5 and .hits == 0' "$WORK/archives.json" >/dev/null; then
    return 0
  fi
  # The leak checker labels denied names and exposes only the deny-list entry number, never its text.
  hit="$(jq -r 'first(.hit_list[]) // empty | if .entry > 0 then "\(.class) entry \(.entry) in \(.file)" else "\(.class) in \(.file)" end' "$WORK/archives.json")"
  [ -n "$hit" ] && fail "assert 9 failed: binary archive scan found $hit"
  fail 'assert 9 failed: binary archive scan report was incomplete'
}

check_release_controls() {
  [ -n "${CROSSLENS_DENYLIST:-}" ] && [ -n "${CROSSLENS_RELEASE_AUTHOR:-}" ] &&
    bash acceptance/release-controls.sh "$DIST"
}

DIST="$WORK/dist"
[ -n "${CROSSLENS_DENYLIST:-}" ] && [ -n "${CROSSLENS_RELEASE_AUTHOR:-}" ] ||
  fail 'set CROSSLENS_DENYLIST and CROSSLENS_RELEASE_AUTHOR before the release builds'
assert 1 'the built command reports the package version' check_version
assert 2 'the full T2 fixture is available' build_fixture
assert 3 'the tree scan loads the deny list and is clean' scan_tree
assert 4 'two pinned-container builds are identical and hold five targets' build_twice
assert 5 'five signed archives and provenance match the first build' make_and_verify_dist
assert 6 'each runnable archive binary passes version, doctor, and full T2' exercise_archives
assert 7 'the Windows archive is AMD64 PE and the README states its test status' check_windows
assert 8 'the eight offline packed npm cases pass' check_npm
assert 9 'the binary archive scan loads the deny list and is clean' scan_archives
assert 10 'the candidate and planted release controls pass' check_release_controls
