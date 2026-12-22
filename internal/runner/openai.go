package runner

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// openai is the second certified adapter: the Chat Completions API.
type openai struct{}

func (openai) Name() string   { return "openai" }
func (openai) URL() string    { return "https://api.openai.com/v1/chat/completions" }
func (openai) Host() string   { return "api.openai.com" }
func (openai) KeyEnv() string { return "OPENAI_API_KEY" }

func (openai) Header(key string) http.Header {
	return http.Header{
		"Content-Type":  {"application/json"},
		"Authorization": {"Bearer " + key},
	}
}

type oFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // a JSON string, not an object, on this wire
}

type oCall struct {
	ID       string    `json:"id"`
	Type     string    `json:"type"`
	Function oFunction `json:"function"`
}

type oMessage struct {
	Role       string  `json:"role"`
	Content    string  `json:"content,omitempty"`
	ToolCalls  []oCall `json:"tool_calls,omitempty"`
	ToolCallID string  `json:"tool_call_id,omitempty"`
}

type oTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

func (openai) Encode(t Turn) ([]byte, error) {
	req := struct {
		Model     string     `json:"model"`
		MaxTokens int        `json:"max_completion_tokens"`
		Messages  []oMessage `json:"messages"`
		Tools     []oTool    `json:"tools,omitempty"`
	}{Model: t.Model, MaxTokens: t.MaxOutput}
	if t.System != "" {
		req.Messages = append(req.Messages, oMessage{Role: "system", Content: t.System})
	}
	for _, m := range t.Messages {
		for _, r := range m.Results {
			req.Messages = append(req.Messages, oMessage{Role: "tool", ToolCallID: r.CallID, Content: r.Content})
		}
		if m.Text != "" || len(m.Calls) > 0 {
			om := oMessage{Role: m.Role, Content: m.Text}
			for _, c := range m.Calls {
				om.ToolCalls = append(om.ToolCalls, oCall{c.ID, "function", oFunction{c.Name, string(c.Args)}})
			}
			req.Messages = append(req.Messages, om)
		}
	}
	for _, d := range t.Tools {
		ot := oTool{Type: "function"}
		ot.Function.Name, ot.Function.Description, ot.Function.Parameters = d.Name, d.Description, d.Schema
		req.Tools = append(req.Tools, ot)
	}
	return json.Marshal(req)
}

func (openai) Decode(body []byte) (Reply, error) {
	var r struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content   *string `json:"content"`
				ToolCalls []oCall `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage *struct {
			In  *int64 `json:"prompt_tokens"`
			Out *int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &r); err != nil || len(r.Choices) == 0 {
		return Reply{}, fmt.Errorf("malformed reply")
	}
	c := r.Choices[0]
	out := Reply{ModelID: r.Model}
	switch c.FinishReason {
	case "stop":
		out.Stop = StopEnd
	case "tool_calls":
		out.Stop = StopTools
	case "length":
		out.Stop = StopLength
	default:
		return Reply{}, fmt.Errorf("unexpected finish reason")
	}
	if c.Message.Content != nil {
		out.Text = *c.Message.Content
	}
	for _, tc := range c.Message.ToolCalls {
		args, err := objectArgs(json.RawMessage(tc.Function.Arguments))
		if err != nil {
			return Reply{}, err
		}
		out.Calls = append(out.Calls, ToolCall{tc.ID, tc.Function.Name, args})
	}
	if u := r.Usage; u != nil && u.In != nil && u.Out != nil {
		out.Usage = &Usage{*u.In, *u.Out}
	}
	return out, nil
}
