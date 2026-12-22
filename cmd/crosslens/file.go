package main

import (
	"fmt"
	"io"
	"os"
)

// openFile opens a file at the given path and returns the file and any error.
// If the path is empty, it returns an error with a clear message about the missing file.
// If the file cannot be opened, it returns an error with the path in quotes.
func openFile(path string, cmd string, stderr io.Writer) (*os.File, error) {
	if path == "" {
		fmt.Fprintf(stderr, "crosslens %s: no file given\n", cmd)
		return nil, os.ErrInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		fmt.Fprintf(stderr, "crosslens %s: cannot read the file %q: %v\n", cmd, path, err)
		return nil, err
	}
	return f, nil
}
