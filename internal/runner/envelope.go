package runner

import (
	"encoding/json"
	"errors"
	"strings"
)

// Bounds on the extraction work: the reply size and the nesting of what comes before the envelope.
const (
	maxExtract = 1 << 20
	maxDepth   = 64
)

var errEnvelope = errors.New("the final reply must be the envelope alone, or exactly one fenced block that is the whole reply")

// ExtractEnvelope returns the one JSON object a final reply holds (spec 10.3). Only two shapes are
// accepted: the whole reply is the object, or the whole reply is one fenced block (tag json or
// none) whose whole content is the object. Prose, quotes or a second object around it are refused,
// never searched for an inner object, so a quoted, disclaimed or half-open object cannot be
// promoted into the answer.
func ExtractEnvelope(text string) (string, error) {
	if len(text) > maxExtract {
		return "", errEnvelope
	}
	t := strings.TrimSpace(text)
	if inner, ok := strings.CutPrefix(t, "```"); ok && strings.HasSuffix(inner, "```") {
		inner = strings.TrimSuffix(inner, "```")
		tag, body, _ := strings.Cut(inner, "\n")
		if tag = strings.TrimSpace(tag); (tag == "" || tag == "json") && wholeObject(strings.TrimSpace(body)) {
			return strings.TrimSpace(body), nil
		}
		return "", errEnvelope
	}
	if wholeObject(t) {
		return t, nil
	}
	return "", errEnvelope
}

// wholeObject is true when s is exactly one JSON object.
func wholeObject(s string) bool {
	if !strings.HasPrefix(s, "{") {
		return false
	}
	dec := json.NewDecoder(strings.NewReader(s))
	var obj map[string]json.RawMessage
	return dec.Decode(&obj) == nil && obj != nil && int(dec.InputOffset()) == len(s) && depthOK(s)
}

// depthOK is true when s never nests deeper than maxDepth.
func depthOK(s string) bool { return bracketDepth(s) <= maxDepth }

// bracketDepth scans s once and returns the deepest nesting seen.
func bracketDepth(s string) (peak int) {
	depth, inStr, esc := 0, false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inStr:
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
		case c == '"':
			inStr = true
		case c == '{' || c == '[':
			depth++
			peak = max(peak, depth)
		case (c == '}' || c == ']') && depth > 0:
			depth--
		}
	}
	return peak
}

// SupportsEffort says whether the adapter has a request field for the reasoning effort.
func SupportsEffort(a Adapter) bool {
	_, ok := a.(interface{ effort() })
	return ok
}
