#!/usr/bin/env bash
# dashboard-demo.sh: the one-command try-it for the audit dashboard (docs/dashboard.md).
#
# It builds the committed fixture audit offline, with no model, no account and no network, and
# writes the dashboard as one self-contained HTML file, then opens it on macOS. The data is the
# committed fixture (fixtures/planted through the full-t2 case of fixtures/critique-plan.json),
# never a real audit.
#
# usage, from any checkout of this repository:   bash acceptance/dashboard-demo.sh
# Environment: CROSSLENS_DEMO_OUT names the HTML file to write (default: ./crosslens-dashboard-demo.html
# in the current directory). Set CROSSLENS_DEMO_NO_OPEN=1 to skip opening a browser.
# Needs go, jq and git. Written for bash 3.2, the macOS shell.
set -euo pipefail
[ -n "${BASH_VERSION:-}" ] || { echo "demo: run me with bash" >&2; exit 2; }

for tool in go jq git; do
  command -v "$tool" >/dev/null 2>&1 || { echo "demo: $tool is not installed" >&2; exit 2; }
done
[ -f fixtures/critique-plan.json ] || { echo "demo: run me from the repository root" >&2; exit 2; }

WORK="$(mktemp -d "${TMPDIR:-/tmp}/crosslens-demo.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT
export CROSSLENS_STATE_DIR="$WORK/state"
mkdir -p "$WORK/state"

OUT="${CROSSLENS_DEMO_OUT:-$PWD/crosslens-dashboard-demo.html}"
echo "demo: building the tool (go build, offline)"
go build -o "$WORK/crosslens" ./cmd/crosslens
go build -o "$WORK/mkfixture" ./tools/mkfixture

echo "demo: building the fixture repository (deterministic, no model calls)"
"$WORK/mkfixture" "$WORK/fix" >/dev/null

echo "demo: preparing the run"
RUN="$("$WORK/crosslens" prepare "$WORK/fix" --ref HEAD --tier T2)"

# seal <submission file> <pass letter>
seal() {
  sed "s/run-placeholder/$RUN/" "fixtures/submissions/$1.json" >| "$WORK/seal.json"
  "$WORK/crosslens" submit --run "$RUN" --pass "$2" "$WORK/seal.json" >/dev/null
}
echo "demo: sealing both passes of the full-t2 fixture case"
seal good-a A
seal good-b B

echo "demo: replaying the canned critique and converging"
env BIN="$WORK/crosslens" PLAN=fixtures/critique-plan.json bash acceptance/critique.sh full-t2 "$RUN" "$WORK/critique.json" >/dev/null
"$WORK/crosslens" converge --run "$RUN" >/dev/null

"$WORK/crosslens" report --run "$RUN" --format html --out "$OUT" >/dev/null
echo "demo: the dashboard is at $OUT"
echo "demo: it is one offline HTML file; keep it, mail it or open it on any machine"

if [ -z "${CROSSLENS_DEMO_NO_OPEN:-}" ] && [ "$(uname)" = "Darwin" ]; then
  open "$OUT"
fi
