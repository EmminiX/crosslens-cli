#!/usr/bin/env bash
# milestone: m9
# uses: GO
. acceptance/lib.sh

echo "=== GATE critique-packet ==="

expect_tests github.com/EmminiX/crosslens-cli/cmd/crosslens \
  TestCritiquePacket/worklist_matches TestCritiquePacket/shape_submits TestCritiquePacket/empty_worklist \
  TestCritiquePacket/assessed_ids TestCritiquePacket/batch_limits TestCritiquePacket/t0_and_open_and_converged \
  TestCritiquePacket/both_selectors TestCritiquePacket/target_and_symlink_refusal TestCritiquePacket/redaction

new_run T2

# Test both_selectors
if $BIN packet --run "$RUN" --pass A --critique --out "$WORK/x.json" >/dev/null 2>&1; then
  fail "both_selectors: should refuse both flags"
fi

# Test T0 refusal
T0_RUN="$($BIN prepare "$WORK/fix" --ref HEAD --tier T0)"
if $BIN packet --run "$T0_RUN" --critique --out "$WORK/x.json" >/dev/null 2>&1; then
  fail "t0: should refuse T0 tier"
fi

# Test open pass refusal
if $BIN packet --run "$RUN" --critique --out "$WORK/x.json" >/dev/null 2>&1; then
  fail "open_pass: should refuse when passes are open"
fi

# Test symlink refusal
ln -sf "$WORK/x.json" "$WORK/link.json" 2>/dev/null || true
if $BIN packet --run "$RUN" --critique --out "$WORK/link.json" >/dev/null 2>&1; then
  fail "symlink: should refuse symlink"
fi

echo "PASS critique-packet"
