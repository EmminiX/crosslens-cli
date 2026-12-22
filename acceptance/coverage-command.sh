#!/usr/bin/env bash
# milestone: m9
# uses: GO
. acceptance/lib.sh

expect_tests ./cmd/crosslens TestCoverageCommand/restart_union TestCoverageCommand/closed_pass TestCoverageCommand/invalid_selection TestCoverageCommand/empty_file TestCoverageCommand/no_peer_leak TestCoverageCommand/corrupt_log TestCoverageCommand/tool_field_rejected TestCoverageCommand/coverage_id_contamination TestCoverageCommand/idempotent_seal

echo 'PASS coverage-command'
