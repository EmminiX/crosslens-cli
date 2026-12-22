#!/usr/bin/env bash
# Local acceptance only. Never read a release key or persist a private key.
set -euo pipefail
[ "$#" = 3 ] || { echo "usage: $0 <new pub file> <bindir> <outdir>" >&2; exit 2; }
[ ! -e "$1" ] && [ ! -L "$1" ] || { echo "fixture public key exists" >&2; exit 2; }
unset CROSSLENS_SIGN_PASSWORD_FILE CROSSLENS_SIGN_KEY CROSSLENS_SIGN_PUB
fixture=$(minisign -G -W -f -p "$1" -s /dev/fd/3 3>&1 >/dev/null)
export CROSSLENS_SIGN_PUB="$1" CROSSLENS_SIGN_KEY=/dev/fd/9
CROSSLENS_SIGN_PUB_SHA256=$(shasum -a 256 <"$1" | cut -d' ' -f1)
export CROSSLENS_SIGN_PUB_SHA256

# Each signature reads once from an anonymous pipe. Verification invokes
# the same installed minisign program without access to the private input.
minisign() {
  if [ "$1" = -S ]; then
    printf '%s\n' "$fixture" | command minisign "$@" 9<&0 </dev/null
  else
    command minisign "$@"
  fi
}
shift
. tools/release/dist.sh
