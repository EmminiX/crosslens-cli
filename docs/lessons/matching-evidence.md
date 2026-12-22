# Match the evidence before comparing labels

Id: L-1

Two passes cited the same underlying evidence and put it in different
categories. Counting each category separately would have made one
observation look like two.

Compare the control family, file and anchor when proposing a match. Keep
each pass's evidence digest so the reader can still inspect differences
in the lines cited. A category or severity change alone must leave the
match fingerprint unchanged.

Enforced by: test internal/pass/check_test.go TestFingerprint
