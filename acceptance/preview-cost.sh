#!/usr/bin/env bash
# milestone: m9
# uses: GO
. acceptance/lib.sh

expect_tests ./cmd/crosslens TestPreviewCost/exact_line TestPreviewCost/json_parity TestPreviewCost/no_model TestPreviewCost/unpriced TestPreviewCost/bad_flags TestPreviewCost/overflow TestPreviewCost/no_network_or_write TestPreviewCost/classes_sum TestPreviewCost/token_only_not_usd

echo 'PASS preview-cost'
