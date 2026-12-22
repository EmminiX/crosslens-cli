#!/usr/bin/env bash
# milestone: m9
# uses: GO
. acceptance/lib.sh

expect_tests ./cmd/crosslens \
  TestDesignContract/skill_matches_commands TestDesignContract/critique_outer_shape \
  TestDesignContract/spec_and_help TestDesignContract/full_t2_flow \
  TestDesignContract/priced_and_unpriced_preview TestRunnerPacketIncludesManifestCoverageMode

echo 'PASS design-contract'
