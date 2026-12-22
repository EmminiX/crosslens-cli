package schema

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const assessmentID = "https://github.com/EmminiX/crosslens-cli/schemas/assessment.schema.json"

// MaxAssessments is the most assessments one critique file holds, one per finding of an envelope.
const MaxAssessments = 500

// ValidateCritique checks a critique file: one closed object holding the run, the declared reviewer
// and a list of crosslens.assessment/1 objects. A receipt is written only by the tool, so a receipt
// object in the file, or a receipt field beyond the list of ids, is tool-only-field (spec 8). An
// assessment that needs evidence and lists no receipt is assessment-missing-receipt. A non-nil
// error is a defect in crosslens, never a problem in the file.
func ValidateCritique(doc []byte, run string) ([]Error, error) {
	if len(doc) > MaxEnvelopeBytes {
		return []Error{{"size-limit", "", "maxBytes"}}, nil
	}
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
	if err != nil {
		return []Error{{"schema", "", "json"}}, nil
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return []Error{{"schema", "", "type"}}, nil
	}
	var out []Error
	add := func(code, path, rule string) { out = append(out, Error{code, path, rule}) }
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		switch k {
		case "schema", "run", "reviewer", "assessments":
		default:
			add(handKey(k, "schema"), "/"+keyToken(k), "additionalProperties")
		}
	}
	if obj["schema"] != "crosslens.critique/1" {
		add("schema", "/schema", "const")
	}
	if obj["run"] != run {
		add("schema", "/run", "mismatch")
	}
	if rv, ok := obj["reviewer"].(map[string]any); !ok || !reviewerOK(rv) {
		add("schema", "/reviewer", "reviewer")
	}
	list, ok := obj["assessments"].([]any)
	switch {
	case !ok:
		add("schema", "/assessments", "type")
	case len(list) > MaxAssessments:
		add("size-limit", "/assessments", "maxItems")
	default:
		c, err := compiler()
		if err != nil {
			return nil, err
		}
		s, err := c.Compile(assessmentID)
		if err != nil {
			return nil, err
		}
		for i, item := range list {
			at := fmt.Sprintf("/assessments/%d", i)
			m, isObj := item.(map[string]any)
			if !isObj {
				add("schema", at, "type")
				continue
			}
			if hand := handWritten(m); len(hand) > 0 {
				for _, p := range hand {
					add("tool-only-field", at+p, "tool-only")
				}
				continue
			}
			err := s.Validate(item)
			var ve *jsonschema.ValidationError
			switch {
			case err == nil:
			case !errors.As(err, &ve):
				return nil, err
			default:
				var leaves []Error
				collect(ve, nil, &leaves)
				for _, e := range leaves {
					if e.Rule == "minItems" && e.Path == "/receipts" {
						e.Code = "assessment-missing-receipt"
					}
					e.Path = at + e.Path
					out = append(out, e)
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b Error) int {
		return strings.Compare(a.Path+"\x00"+a.Code+"\x00"+a.Rule, b.Path+"\x00"+b.Code+"\x00"+b.Rule)
	})
	return slices.Compact(out), nil
}

// handKey is the error code for a key a reviewer may not send: anything about receipts, or the
// label the tool puts on a stored assessment. Any other unknown key is the given code.
func handKey(key, otherwise string) string {
	if strings.Contains(strings.ToLower(key), "receipt") || key == "served_spans" || key == "authority" {
		return "tool-only-field"
	}
	return otherwise
}

// handWritten lists the places in one assessment that carry something only the tool writes: a
// receipt object where an id belongs, or a field that holds receipt data or the tool's own label.
func handWritten(m map[string]any) []string {
	var out []string
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if k == "receipts" {
			if rs, ok := m[k].([]any); ok {
				for j, r := range rs {
					if _, isStr := r.(string); !isStr {
						out = append(out, fmt.Sprintf("/receipts/%d", j))
					}
				}
			}
			continue
		}
		if handKey(k, "") != "" || k == "reviewer" {
			out = append(out, "/"+keyToken(k))
		}
	}
	return out
}

func reviewerOK(rv map[string]any) bool {
	if len(rv) != 3 {
		return false
	}
	if k := rv["kind"]; k != "harness" && k != "provider" {
		return false
	}
	for _, f := range []string{"name", "model"} {
		s, ok := rv[f].(string)
		if !ok || len([]rune(s)) < 1 || len([]rune(s)) > 100 {
			return false
		}
	}
	return true
}
