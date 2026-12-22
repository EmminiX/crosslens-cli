package schema

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

var recordID = map[string]string{
	"crosslens.compat.harness/1": "https://github.com/EmminiX/crosslens-cli/schemas/compat-harness.schema.json",
	"crosslens.compat.api/1":     "https://github.com/EmminiX/crosslens-cli/schemas/compat-api.schema.json",
}

// ValidateRecord checks a compatibility record against the closed schema its "schema" field names
// (spec 6.2). A non-nil error is a defect in crosslens, never a problem in the file.
func ValidateRecord(doc []byte) ([]Error, error) {
	var head struct {
		Schema string `json:"schema"`
	}
	if json.Unmarshal(doc, &head) != nil {
		return []Error{{"schema", "", "json"}}, nil
	}
	id, ok := recordID[head.Schema]
	if !ok {
		return []Error{{"schema", "/schema", "const"}}, nil
	}
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
	if err != nil {
		return []Error{{"schema", "", "json"}}, nil
	}
	c, err := compiler()
	if err != nil {
		return nil, err
	}
	s, err := c.Compile(id)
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
