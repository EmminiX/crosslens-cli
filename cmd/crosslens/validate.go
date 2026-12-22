package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/EmminiX/crosslens-cli/internal/schema"
)

// validate checks one pass file against the schema with no run. stdout carries one JSON object
// whatever the verdict; stderr carries only a reason the file could not be read.
func validate(p parsed, stdout, stderr io.Writer) int {
	f, err := openFile(p.pos[0], "validate", stderr)
	if err != nil {
		return exitInput
	}
	defer f.Close()
	// One byte past the cap is enough for ValidatePass to see the file is too big.
	doc, err := io.ReadAll(io.LimitReader(f, schema.MaxEnvelopeBytes+1))
	if err != nil {
		fmt.Fprintf(stderr, "crosslens validate: cannot read the file %q: %v\n", p.pos[0], err)
		return exitInput
	}
	errs, err := schema.ValidatePass(doc)
	if err != nil {
		fmt.Fprintf(stderr, "crosslens validate: internal error: %v\n", err)
		return exitInternal
	}
	if errs == nil {
		errs = []schema.Error{}
	}
	out, _ := json.Marshal(struct {
		Valid  bool           `json:"valid"`
		Errors []schema.Error `json:"errors"`
	}{len(errs) == 0, errs})
	fmt.Fprintf(stdout, "%s\n", out)
	if len(errs) > 0 {
		return exitValidation
	}
	return exitOK
}
