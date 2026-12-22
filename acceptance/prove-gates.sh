#!/usr/bin/env bash
# prove-gates.sh <gate name>: the gate passes on the real tools, and fails whenever any one tool
# it declares is replaced by a stub that exits 0 with no output, or by one that exits 5.
# Arguments, and that the gate sources acceptance/lib.sh, are checked before lib.sh installs its
# EXIT trap: under Bash 3.2 an expansion error raised after the trap exits with the trap's status, 0.
# A gate that never sources lib.sh would run on whatever tool variable it inherits, built by nobody.
# lib.sh then builds the working tree into a fresh temporary directory; each run of the gate below
# builds again for itself, so the stub is the only thing that differs between runs.
# An inherited CROSSLENS_GATE_PASSED is ignored. check.sh passes --gate-passed after the gate
# has just run; that is the only way to skip the positive control.
skip_positive=0
if [ "${1:-}" = "--gate-passed" ]; then
  skip_positive=1
  shift
fi
unset CROSSLENS_GATE_PASSED
[ "$#" -eq 1 ] && [ -n "$1" ] || { echo "usage: prove-gates.sh [--gate-passed] <gate name>" >&2; exit 2; }
[ -f "acceptance/$1.sh" ] || { echo "prove-gates.sh: no gate file: acceptance/$1.sh" >&2; exit 2; }
grep -qx '\. acceptance/lib\.sh' "acceptance/$1.sh" ||
  { echo "prove-gates.sh: acceptance/$1.sh never sources acceptance/lib.sh, so its tools are not the ones just built" >&2; exit 2; }
# A gate whose name is not a milestone names the milestone to build on a '# milestone:' line.
ms="$(sed -n 's/^# milestone: //p' "acceptance/$1.sh")"
CROSSLENS_MILESTONE="${CROSSLENS_MILESTONE:-${ms:-$1}}"; export CROSSLENS_MILESTONE
. acceptance/lib.sh
gate="acceptance/$1.sh"
uses="$(sed -n 's/^# uses: //p' "$gate")"
[ -n "$uses" ] || fail "$gate has no '# uses:' line naming the tools it calls"
# A gate that takes arguments may name, on a '# prove-args:' line, those it runs with here.
args="$(sed -n 's/^# prove-args: //p' "$gate")"
if tail -n +2 "$gate" | grep -nE '(^|[^$A-Za-z_])bin/[a-z]|(^|[^A-Za-z_$"])go (test|build|run)|prove-gates'; then
  fail "$gate calls a tool by path, calls go directly or calls prove-gates"
fi
# check.sh has just run this gate, with no arguments, on the tools built a moment ago; running it
# again is the same control. A gate such as m10 takes about 15 minutes, so it is not repeated.
if [ "$skip_positive" -eq 1 ] && [ -z "$args" ]; then
  echo "prove-gates: positive control: $gate passed a moment ago in check.sh"
else
  echo "prove-gates: positive control: $gate on the real tools"
  rc=0; bash "$gate" $args >"$WORK/positive.log" 2>&1 || rc=$?
  if [ "$rc" -ne 0 ]; then
    tail -n 5 "$WORK/positive.log" >&2
    fail "positive control: $gate fails on the real tools (exit $rc)"
  fi
fi
for var in $uses; do
  for stub in ok-empty exit5; do
    echo "prove-gates: $var replaced by the $stub stub"
    : >"$WORK/stub.log"
    rc=0
    env "$var=$PWD/acceptance/stubs/$stub" STUB_LOG="$WORK/stub.log" \
      bash "$gate" $args >"$WORK/negative.log" 2>&1 || rc=$?
    if [ ! -s "$WORK/stub.log" ]; then
      tail -n 5 "$WORK/negative.log" >&2
      fail "$gate never called \$$var, so the $stub case proves nothing"
    fi
    [ "$rc" -ne 0 ] || fail "$gate passed with \$$var replaced by the $stub stub"
  done
done
