// Package compat carries the compatibility records inside the binary, so `doctor` can print the
// status derived from them. The build replays every record's evidence before a binary ships.
package compat

import "embed"

//go:embed all:records
var FS embed.FS
