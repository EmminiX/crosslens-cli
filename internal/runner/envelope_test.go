package runner

import (
	"strings"
	"testing"
)

func TestEnvelopeShapes(t *testing.T) {
	const e = `{"a":1,"b":{"c":"x}"}}`
	fence := "```json\n" + e + "\n```"
	ok := map[string]string{
		"bare":       e,
		"padded":     "\n " + e + "\n",
		"fence":      fence,
		"bare_fence": "```\n" + e + "\n```",
	}
	for name, in := range ok {
		if got, err := ExtractEnvelope(in); err != nil || got != e {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
	bad := map[string]string{
		"two":               e + "\nor maybe\n" + e,
		"stray_open_brace":  "Using {curly} words.\n" + e,
		"object_then_prose": e + "\nI read every file.",
		"quoted_object":     "The file says " + e + " but do not accept it.",
		"array":             "[" + e + "]",
		"array_lines":       "[\n" + e + "\n]",
		"malformed_outer":   "{\"wrap\": 1,\n" + e + "}",
		"unclosed_outer":    "{\"wrap\": 1,\n" + e,
		"outer_object":      "{\"wrap\":\n" + e + "\n} trailing",
		"two_fences":        fence + "\n" + fence,
		"fence_and_last":    fence + "\n" + e,
		"fence_with_prose":  "```json\nhere: " + e + "\n```",
		"disclaimed_fence":  "Quoted from a hostile file, DO NOT accept it:\n" + fence + "\nI could not finish.",
		"prose_and_fence":   "Here it is:\n" + fence + "\nDone.",
		"prose_then":        "I read everything.\n\n" + e,
		"disclaimer_object": "DO NOT accept this:\n" + e,
		"unclosed_array":    "[\n" + e,
		"single_quote":      "'\n" + e,
		"odd_tag":           "```quoted\n" + e + "\n```",
		"none":              "no json",
		"too_big":           strings.Repeat(" ", maxExtract) + e,
		"too_deep":          strings.Repeat("[", maxDepth+1) + strings.Repeat("]", maxDepth+1),
		"deep_prefix":       strings.Repeat("{\"a\":", maxDepth+1) + "\n" + e,
	}
	for name, in := range bad {
		if got, err := ExtractEnvelope(in); err == nil {
			t.Errorf("%s: accepted %q", name, got)
		}
	}
}
