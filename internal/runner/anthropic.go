package runner

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// anthropic is the first certified adapter: the Messages API, protocol version 2023-06-01.
type anthropic struct{}

func (anthropic) effort() {}

func (anthropic) Name() string   { return "anthropic" }
func (anthropic) URL() string    { return "https://api.anthropic.com/v1/messages" }
func (anthropic) Host() string   { return "api.anthropic.com" }
func (anthropic) KeyEnv() string { return "ANTHROPIC_API_KEY" }

func (anthropic) Header(key string) http.Header {
	return http.Header{
		"Content-Type":      {"application/json"},
		"X-Api-Key":         {key},
		"Anthropic-Version": {"2023-06-01"},
	}
}

type aText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type aToolUse struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

type aToolResult struct {
	Type      string `json:"type"`
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
	IsError   bool   `json:"is_error"`
}

type aMessage struct {
	Role    string `json:"role"`
	Content []any  `json:"content"`
}

type aTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

func (anthropic) Encode(t Turn) ([]byte, error) {
	req := struct {
		Model     string     `json:"model"`
		MaxTokens int        `json:"max_tokens"`
		System    string     `json:"system,omitempty"`
		Messages  []aMessage `json:"messages"`
		Tools     []aTool    `json:"tools,omitempty"`
		// output_config.effort is the documented field (platform.claude.com/docs/en/build-with-claude/effort).
		OutputConfig *struct {
			Effort string `json:"effort"`
		} `json:"output_config,omitempty"`
	}{Model: t.Model, MaxTokens: t.MaxOutput, System: t.System}
	if t.Effort != "" {
		req.OutputConfig = &struct {
			Effort string `json:"effort"`
		}{t.Effort}
	}
	for _, m := range t.Messages {
		am := aMessage{Role: m.Role}
		for _, r := range m.Results {
			am.Content = append(am.Content, aToolResult{"tool_result", r.CallID, r.Content, r.IsError})
		}
		if m.Text != "" {
			am.Content = append(am.Content, aText{"text", m.Text})
		}
		for _, c := range m.Calls {
			am.Content = append(am.Content, aToolUse{"tool_use", c.ID, c.Name, c.Args})
		}
		req.Messages = append(req.Messages, am)
	}
	for _, d := range t.Tools {
		req.Tools = append(req.Tools, aTool{d.Name, d.Description, d.Schema})
	}
	return json.Marshal(req)
}

func (anthropic) Decode(body []byte) (Reply, error) {
	var r struct {
		Model   string `json:"model"`
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
		Usage      *struct {
			In  *int64 `json:"input_tokens"`
			Out *int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return Reply{}, fmt.Errorf("malformed reply")
	}
	out := Reply{ModelID: r.Model}
	switch r.StopReason {
	case "end_turn", "stop_sequence":
		out.Stop = StopEnd
	case "tool_use":
		out.Stop = StopTools
	case "max_tokens":
		out.Stop = StopLength
	case "refusal":
		return Reply{}, ErrModelRefusal
	case "pause_turn":
		return Reply{}, ErrPauseTurn
	default:
		return Reply{}, fmt.Errorf("unexpected stop reason")
	}
	for _, b := range r.Content {
		switch b.Type {
		case "text":
			out.Text += b.Text
		case "tool_use":
			args, err := objectArgs(b.Input)
			if err != nil {
				return Reply{}, err
			}
			out.Calls = append(out.Calls, ToolCall{b.ID, b.Name, args})
		}
	}
	if u := r.Usage; u != nil && u.In != nil && u.Out != nil {
		out.Usage = &Usage{*u.In, *u.Out}
	}
	return out, nil
}
