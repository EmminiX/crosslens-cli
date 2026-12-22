#!/usr/bin/env bash
# check.sh <gate name> [milestone]: build, check the installed hooks, run the gate, then prove the gate. A milestone is done when this exits 0.
# The milestone defaults to the gate name, so `check.sh m0` builds what m0 requires.
# Nothing is kept between steps: build.sh, the gate and prove-gates.sh each build the working tree
# again, into a temporary directory of their own, and no step reads bin/.
set -euo pipefail
[ "$#" -ge 1 ] || { echo "usage: check.sh <gate name> [milestone]" >&2; exit 2; }
CROSSLENS_MILESTONE="${2:-$1}"
export CROSSLENS_MILESTONE
bash acceptance/build.sh "$CROSSLENS_MILESTONE"
sh tools/hooks/install.sh --check
bash "acceptance/$1.sh"
bash acceptance/prove-gates.sh --gate-passed "$1"
