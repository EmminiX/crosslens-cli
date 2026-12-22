# Report missed files even when every pass returns

Id: L-2

A review reached the requested tier while files remained unread. Counting
returned passes alone would have overstated how much was checked.

Keep the tier and the completion status separate. When a pass skips or
fails to read a selected file, mark the run partial and include the shortfall
in the reasons a reader sees.

Enforced by: test internal/converge/converge_test.go TestConverge
