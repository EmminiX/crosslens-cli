#!/usr/bin/env bash
# The expected hash is supplied independently of the downloaded public key.
set -euo pipefail
pin=${CROSSLENS_SIGN_PUB_SHA256:-}
if [[ ! "$pin" =~ ^[0-9a-f]{64}$ ]] ||
   [ "$pin" != "$(shasum -a 256 <"$1" | cut -d' ' -f1)" ]; then
  echo 'public key fingerprint refused' >&2
  exit 3
fi
