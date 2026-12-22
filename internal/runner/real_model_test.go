package runner

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestExtractEnvelope(t *testing.T) {
	const env = `{"pass":"A","findings":[{"a":{"b":1}}]}`
	for name, tc := range map[string]struct {
		in   string
		want bool
	}{
		"bare":            {env, true},
		"code_fence":      {"```json\n" + env + "\n```", true},
		"sentence_before": {"Here is the envelope:\n" + env, false},
		"sentence_after":  {env + "\nLet me know if you want changes.", false},
		"fence_and_prose": {"Done.\n```json\n" + env + "\n```\nThat is all.", false},
		"stray_braces":    {"Using {curly} words. " + env, false},
		"two_envelopes":   {env + "\nand again\n" + env, false},
		"none":            {"I could not finish the audit.", false},
		"cut_off":         {`{"pass":"A","findings":[`, false},
		"array_only":      {`[1,2]`, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ExtractEnvelope(tc.in)
			if (err == nil) != tc.want {
				t.Fatalf("err=%v, want ok=%v", err, tc.want)
			}
			if tc.want && got != env {
				t.Fatalf("got %q", got)
			}
		})
	}
}

func TestEffortRequestField(t *testing.T) {
	turn := Turn{Model: "claude-sonnet-5-5", MaxOutput: 100, Messages: []Message{{Role: "user", Text: "x"}}}
	body, err := anthropic{}.Encode(turn)
	if err != nil || strings.Contains(string(body), "output_config") {
		t.Fatalf("no effort must send no output_config: %s %v", body, err)
	}
	turn.Effort = "medium"
	body, _ = anthropic{}.Encode(turn)
	var got struct {
		OutputConfig struct {
			Effort string `json:"effort"`
		} `json:"output_config"`
	}
	if json.Unmarshal(body, &got) != nil || got.OutputConfig.Effort != "medium" {
		t.Fatalf("effort not in output_config.effort: %s", body)
	}
	if !SupportsEffort(anthropic{}) || SupportsEffort(openai{}) {
		t.Fatal("only the anthropic adapter has an effort field")
	}
}

func TestShippedPricesCoverTheRealModels(t *testing.T) {
	p, err := DefaultPrices()
	if err != nil {
		t.Fatal(err)
	}
	for model, want := range map[string][2]int64{"claude-sonnet-5-5": {2_000_000, 10_000_000}, "claude-opus-5-5": {4_000_000, 20_000_000}} {
		m, err := p.Lookup("anthropic", model)
		if err != nil || m.InputMicroUSDPerMTok != want[0] || m.OutputMicroUSDPerMTok != want[1] || m.RecordedOn != "2026-10-13" {
			t.Errorf("%s: %+v %v", model, m, err)
		}
	}
}
