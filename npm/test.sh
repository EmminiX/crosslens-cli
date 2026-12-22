#!/bin/sh
# Runs every launcher test, offline. Exits 0 only when all of them pass.
set -eu
cd "$(dirname "$0")"
exec node --test --test-reporter=spec test/*.test.js
