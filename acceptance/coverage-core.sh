#!/usr/bin/env bash
# milestone: m9
# uses: GO
. acceptance/lib.sh

expect_tests ./internal/pass TestCoverageCore/gap TestCoverageCore/overlap TestCoverageCore/wrong_binding TestCoverageCore/bad_digest TestCoverageCore/empty
expect_tests ./internal/evidence TestDiscoveryWindow/chunk_and_eof TestDiscoveryWindow/empty TestDiscoveryWindow/bounds TestDiscoveryWindow/secret_and_escape TestDiscoveryWindow/learned_redaction

echo 'PASS coverage-core'
