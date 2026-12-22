#!/usr/bin/env bash
# milestone: m9
# uses: GO
. acceptance/lib.sh

expect_tests ./cmd/crosslens TestCoverageMode/default_and_legacy TestCoverageMode/explicit_full TestCoverageMode/sample TestCoverageMode/declared_pass_counts TestCoverageMode/bad_and_duplicate
expect_tests ./internal/pass TestCoveragePacket/full_rules TestCoveragePacket/source_total TestCoveragePacket/class_partition TestCoveragePacket/no_peer_content

echo 'PASS coverage-mode'
