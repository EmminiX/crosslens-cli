// Package schemas carries the published JSON Schema files inside the binary, so validate needs
// nothing on disk.
package schemas

import "embed"

//go:embed *.schema.json
var FS embed.FS
