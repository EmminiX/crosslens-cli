package schema

import (
	"bytes"
	"errors"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const reportID = "https://github.com/EmminiX/crosslens-cli/schemas/report.schema.json"

// ValidateReport checks a rendered report against the published crosslens.report/1 schema. A
// non-nil error is a defect in crosslens, never a problem in the file.
func ValidateReport(doc []byte) ([]Error, error) {
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
	if err != nil {
		return []Error{{"schema", "", "json"}}, nil
	}
	c, err := compiler()
	if err != nil {
		return nil, err
	}
	s, err := c.Compile(reportID)
	if err != nil {
		return nil, err
	}
	err = s.Validate(v)
	var ve *jsonschema.ValidationError
	switch {
	case err == nil:
		return nil, nil
	case !errors.As(err, &ve):
		return nil, err
	}
	var out []Error
	collect(ve, nil, &out)
	slices.SortFunc(out, func(a, b Error) int {
		return strings.Compare(a.Path+"\x00"+a.Rule, b.Path+"\x00"+b.Rule)
	})
	return slices.Compact(out), nil
}
