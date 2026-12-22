#!/usr/bin/env bash
set -euo pipefail
[ "$#" = 2 ] || { echo "usage: $0 <packed dir> <bindir>" >&2; exit 2; }
[ -d "$1" ] && [ -d "$2" ] || { echo "packed dir and bindir must exist" >&2; exit 2; }
exec node "$(cd "$(dirname "$0")" && pwd)/test/packed/packed.test.js" "$1" "$2"
