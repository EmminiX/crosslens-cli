// Package skill carries the skill bundle inside the binary, so a packet needs nothing on disk and
// `install` places exactly the text this binary was built with.
package skill

import "embed"

//go:embed SKILL.md core-contract.md lens-*.md harness/*.md
var FS embed.FS
