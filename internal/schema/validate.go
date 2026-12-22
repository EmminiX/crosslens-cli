package schema

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/EmminiX/crosslens-cli/schemas"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// MaxEnvelopeBytes is the size cap of a submitted pass file, spec section 8.1.
const MaxEnvelopeBytes = 5 << 20

const envelopeID = "https://github.com/EmminiX/crosslens-cli/schemas/envelope.schema.json"

// Error is one problem in a submitted file. Code is a stable error code of spec 8.7, Path a JSON
// pointer, Rule the schema keyword that failed. It never carries a value from the file.
type Error struct {
	Code string `json:"code"`
	Path string `json:"path"`
	Rule string `json:"rule"`
}

// ValidatePass checks a submitted pass file against the published schema alone. A non-nil error is
// a defect in crosslens (the embedded schemas do not compile), never a problem in the file.
func ValidatePass(doc []byte) ([]Error, error) {
	if len(doc) > MaxEnvelopeBytes {
		return []Error{{"size-limit", "", "maxBytes"}}, nil
	}
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
	if err != nil {
		return []Error{{"schema", "", "json"}}, nil
	}
	// The envelope is a oneOf by pass. Validating the branch the file names keeps the other
	// branch's mismatches out of the report.
	obj, ok := v.(map[string]any)
	if !ok {
		return []Error{{"schema", "", "type"}}, nil
	}
	var target string
	switch pass, _ := obj["pass"].(string); pass {
	case "A":
		target = envelopeID + "#/oneOf/0"
	case "B":
		target = envelopeID + "#/oneOf/1"
	default:
		return []Error{{"schema", "/pass", "enum"}}, nil
	}
	c, err := compiler()
	if err != nil {
		return nil, err
	}
	toolOnly, err := toolOnlyFields()
	if err != nil {
		return nil, err
	}
	s, err := c.Compile(target)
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
	collect(ve, toolOnly, &out)
	slices.SortFunc(out, func(a, b Error) int {
		return strings.Compare(a.Path+"\x00"+a.Code+"\x00"+a.Rule, b.Path+"\x00"+b.Code+"\x00"+b.Rule)
	})
	return slices.Compact(out), nil
}

// compiler holds every published schema file, by its $id.
func compiler() (*jsonschema.Compiler, error) {
	c := jsonschema.NewCompiler()
	files, _ := fs.Glob(schemas.FS, "*.schema.json")
	for _, name := range files {
		f, err := schemas.FS.Open(name)
		if err != nil {
			return nil, err
		}
		d, err := jsonschema.UnmarshalJSON(f)
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		doc, _ := d.(map[string]any)
		id, _ := doc["$id"].(string)
		if id == "" {
			return nil, fmt.Errorf("%s: no $id", name)
		}
		if err := c.AddResource(id, d); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// toolOnlyFields are the fields the tool adds to a stored finding and a reviewer may not send:
// the stored finding's properties less the submitted finding's, so there is no second list.
func toolOnlyFields() ([]string, error) {
	b, err := fs.ReadFile(schemas.FS, "finding.schema.json")
	if err != nil {
		return nil, err
	}
	var doc struct {
		Defs map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	var out []string
	for name := range doc.Defs["stored_finding"].Properties {
		if _, ok := doc.Defs["finding_a"].Properties[name]; !ok {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("finding.schema.json lists no tool-only field")
	}
	return out, nil
}

// pointer escapes one JSON pointer token.
var pointer = strings.NewReplacer("~", "~0", "/", "~1")

// keyToken is a JSON pointer token for an unknown property name. The name is a value from the
// file, so the path carries a SHA-256 prefix and never the name.
// ponytail: 8 bytes, full hash if a collision shows up.
func keyToken(name string) string {
	sum := sha256.Sum256([]byte(name))
	return hex.EncodeToString(sum[:8])
}

// collect turns the leaves of a validation error tree into stable errors.
func collect(e *jsonschema.ValidationError, toolOnly []string, out *[]Error) {
	if len(e.Causes) > 0 {
		for _, c := range e.Causes {
			collect(c, toolOnly, out)
		}
		return
	}
	loc := e.InstanceLocation
	path := ""
	for _, t := range loc {
		path += "/" + pointer.Replace(t)
	}
	inFinding := len(loc) == 2 && loc[0] == "findings"
	switch k := e.ErrorKind.(type) {
	case *kind.AdditionalProperties:
		for _, p := range k.Properties {
			code := "schema"
			if (inFinding && slices.Contains(toolOnly, p)) || ((inFinding || len(loc) == 0) && handKey(p, "") != "") {
				code = "tool-only-field"
			}
			*out = append(*out, Error{code, path + "/" + keyToken(p), "additionalProperties"})
		}
	case *kind.MaxItems:
		code := "schema"
		if len(loc) == 1 && loc[0] == "findings" {
			code = "size-limit"
		}
		*out = append(*out, Error{code, path, "maxItems"})
	default:
		kp := e.ErrorKind.KeywordPath()
		rule := "schema"
		if len(kp) > 0 {
			rule = kp[len(kp)-1]
		}
		*out = append(*out, Error{"schema", path, rule})
	}
}
