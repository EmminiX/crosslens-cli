#!/usr/bin/env bash
# gate-hazard-cases.sh [case...]: the gate-script hazards, without building the tree.
# Run from the repository root. Each case drives the real script. Stubs stand in for
# lib.sh, leakcheck and release.sh so the probe reaches the branch and stops.
# Cases: inherited_gate_passed control_scopes live_public_only lessons_absent
#   (no argument runs every case)
[ -n "${BASH_VERSION:-}" ] || { echo "CASE FAIL: run this with bash" >&2; exit 1; }
set -euo pipefail
fail() { echo "CASE FAIL: $*" >&2; exit 1; }
[ -f acceptance/prove-gates.sh ] || fail "run this from the repository root"
ROOT="$PWD"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/crosslens-gate-hazards.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT
trap 'exit 130' INT; trap 'exit 143' TERM; trap 'exit 129' HUP

# inherited_gate_passed: a parent CROSSLENS_GATE_PASSED must not skip the positive control.
# Only the --gate-passed argument, which check.sh passes, may skip it.
case_inherited_gate_passed() {
  local d="$TMP/gp"
  mkdir -p "$d/acceptance/stubs" "$d/work"
  cat >"$d/acceptance/lib.sh" <<EOF
WORK="$d/work"
fail() { echo "GATE FAIL: \$*" >&2; exit 1; }
EOF
  cat >"$d/acceptance/zz.sh" <<'EOF'
#!/usr/bin/env bash
# uses: LEAKCHECK
. acceptance/lib.sh
echo positive-ran
EOF
  printf '#!/bin/sh\necho "$0" >>"${STUB_LOG:-/dev/null}"\nexit 0\n' >"$d/acceptance/stubs/ok-empty"
  printf '#!/bin/sh\necho "$0" >>"${STUB_LOG:-/dev/null}"\nexit 5\n' >"$d/acceptance/stubs/exit5"
  chmod +x "$d/acceptance/stubs/ok-empty" "$d/acceptance/stubs/exit5"
  (
    cd "$d" && CROSSLENS_GATE_PASSED=1 bash "$ROOT/acceptance/prove-gates.sh" zz
  ) >"$TMP/gp.out" 2>"$TMP/gp.err" || true
  if grep -q "passed a moment ago" "$TMP/gp.out"; then
    fail "inherited CROSSLENS_GATE_PASSED skipped the positive control: $(cat "$TMP/gp.out")"
  fi
  grep -q "on the real tools" "$TMP/gp.out" || {
    cat "$TMP/gp.out" "$TMP/gp.err" >&2
    fail "positive control did not run"
  }
  (
    cd "$d" && bash "$ROOT/acceptance/prove-gates.sh" --gate-passed zz
  ) >"$TMP/gp2.out" 2>"$TMP/gp2.err" || true
  grep -q "passed a moment ago" "$TMP/gp2.out" || {
    cat "$TMP/gp2.out" "$TMP/gp2.err" >&2
    fail "--gate-passed did not skip the positive control"
  }
}

# control_scopes: CROSSLENS_CONTROL_SCOPES must still name tree, lessons, history and archives.
case_control_scopes() {
  local d="$TMP/cs"
  mkdir -p "$d/bin" "$TMP/dist"
  printf 'x\n' >"$TMP/deny.txt"
  # release-controls.sh calls bash for release.sh. This stands in for that call only.
  cat >"$d/bin/bash" <<'EOF'
#!/bin/sh
for a in "$@"; do
  case "$a" in
    *release.sh*) printf '%s\n' "scopes run: $*"; exit 0 ;;
  esac
done
exec /bin/bash "$@"
EOF
  chmod +x "$d/bin/bash"
  PATH="$d/bin:$PATH" \
    CROSSLENS_DENYLIST="$TMP/deny.txt" \
    CROSSLENS_RELEASE_AUTHOR="Gate <gate@example.com>" \
    CROSSLENS_CONTROL_SCOPES=tree \
    /bin/bash "$ROOT/acceptance/release-controls.sh" "$TMP/dist" \
    >"$TMP/cs.out" 2>"$TMP/cs.err" || true
  if grep -q "PASS 1" "$TMP/cs.out"; then
    fail "a scope list that drops lessons still passed control 1: $(cat "$TMP/cs.out")"
  fi
  grep -q "drops lessons" "$TMP/cs.err" || {
    cat "$TMP/cs.out" "$TMP/cs.err" >&2
    fail "dropped scope was not refused"
  }
  # Control 1 scans a commit it made itself. Its PASS line must not read as a result for this branch.
  PATH="$d/bin:$PATH" \
    CROSSLENS_DENYLIST="$TMP/deny.txt" \
    CROSSLENS_RELEASE_AUTHOR="Gate <gate@example.com>" \
    /bin/bash "$ROOT/acceptance/release-controls.sh" "$TMP/dist" \
    >"$TMP/cs.out" 2>"$TMP/cs.err" || true
  grep -q "^PASS 1 a synthetic single-commit candidate .*not this branch's history: run bash tools/release/prepublish.sh " "$TMP/cs.out" || {
    cat "$TMP/cs.out" "$TMP/cs.err" >&2
    fail "control 1 does not say that its history is synthetic"
  }
}

# live_public_only: M6_LIVE_PUBLIC_ONLY must not add --public-only on the live evidence path.
case_live_public_only() {
  local d="$TMP/m6" ev="$ROOT/acceptance/testdata/m6-live/claude-code-linux"
  mkdir -p "$d/acceptance" "$d/work"
  [ -d "$ev" ] || fail "missing fixture $ev"
  cat >"$d/acceptance/lib.sh" <<EOF
WORK="$d/work"
fail() { echo "GATE FAIL: \$*" >&2; exit 1; }
SCORE="$d/score"
LEAKCHECK="$d/leak"
EOF
  cat >"$d/score" <<'EOF'
#!/bin/sh
printf '%s\n' '{"planted_p1":3,"decoys_confirmed":0}'
EOF
  cat >"$d/leak" <<EOF
#!/bin/sh
printf '%s\n' "\$*" >"$d/args"
exit 0
EOF
  chmod +x "$d/score" "$d/leak"
  (
    cd "$d" && M6_LIVE_PUBLIC_ONLY=1 bash "$ROOT/acceptance/m6-live.sh" "$ev"
  ) >"$TMP/m6.out" 2>"$TMP/m6.err" || true
  [ -s "$d/args" ] || { cat "$TMP/m6.err" >&2; fail "live path never reached the leak check"; }
  if grep -q -- '--public-only' "$d/args"; then
    fail "live path passed --public-only: $(cat "$d/args")"
  fi
}

# lessons_absent: a requested lessons scope with nothing tracked must fail the release gate.
case_lessons_absent() {
  local d="$TMP/rel"
  mkdir -p "$d/acceptance" "$d/work"
  git -C "$d" init -q
  printf 'x\n' >"$d/deny.txt"
  cat >"$d/acceptance/lib.sh" <<EOF
WORK="$d/work"
fail() { echo "GATE FAIL: \$*" >&2; exit 1; }
expect_eq() { [ "\$1" = "\$2" ] || fail "\$3: want '\$2', got '\$1'"; }
LEAKCHECK="/bin/echo"
EOF
  (
    cd "$d" && CROSSLENS_DENYLIST="$d/deny.txt" bash "$ROOT/acceptance/release.sh" lessons
  ) >"$TMP/rel.out" 2>"$TMP/rel.err" || true
  if grep -q "scope lessons: absent" "$TMP/rel.out"; then
    fail "untracked lessons scope passed: $(cat "$TMP/rel.out")"
  fi
  grep -q "scope lessons: absent" "$TMP/rel.err" || {
    cat "$TMP/rel.out" "$TMP/rel.err" >&2
    fail "untracked lessons scope was not refused"
  }
}

CASES="${*:-inherited_gate_passed control_scopes live_public_only lessons_absent}"
for c in $CASES; do
  declare -F "case_$c" >/dev/null || fail "unknown case: $c"
  "case_$c"
  echo "case $c: ok"
done
