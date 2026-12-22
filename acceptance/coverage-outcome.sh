#!/usr/bin/env bash
# milestone: m9
# uses: GO
. acceptance/lib.sh

expect_tests ./cmd/crosslens TestCoverageOutcome/false_full_claim TestCoverageOutcome/skipped_after_full_serve TestCoverageOutcome/full_complete TestCoverageOutcome/sample_partial TestCoverageOutcome/legacy_unknown TestCoverageOutcome/peer_not_pooled TestCoverageOutcome/critique_not_pooled TestCoverageOutcome/report_formats_agree

echo 'PASS coverage-outcome'
