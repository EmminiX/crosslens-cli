#!/usr/bin/env bash
# uses: GO
# Written for bash 3.2, the macOS shell: no case inside a command substitution, no associative
# arrays, no mapfile, no case-changing expansions.
# M6, the deterministic half: skill bundle, install, doctor, compatibility records and the README
# table. lib.sh has already vetted, tested and built the tree. The live half is acceptance/m6-live.sh.
. acceptance/lib.sh

expect_tests ./internal/bundle/... TestInstallLayout/claude_code TestInstallLayout/codex_cli \
  TestInstallLayout/refuse_unknown_version TestInstallLayout/refuse_foreign_directory
expect_tests ./internal/bundle/... TestRecords/wrong_evidence_digest TestRecords/score_mismatch \
  TestRecords/no_evidence_reviewer
expect_tests ./internal/bundle/... TestReadmeCannotOverstate/hand_edited_status

# The live gate is proven here, without a harness: its assertions pass on a fixture evidence directory
# made from one real full T2 run and fail on each of eight damaged copies.
expect_rc 0 bash acceptance/m6-live.sh --self-test
