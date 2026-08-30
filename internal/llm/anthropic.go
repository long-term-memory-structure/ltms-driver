package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// Anthropic Messages API, raw REST.
// Docs: https://docs.anthropic.com/en/api/messages
//
//	POST https://api.anthropic.com/v1/messages
//	headers: x-api-key, anthropic-version: 2023-06-01, content-type: application/json
type Anthropic struct {
	APIKey  string
	BaseURL string // default https://api.anthropic.com
	Version string // default 2023-06-01
}

func NewAnthropic(key string) *Anthropic {
	return &Anthropic{APIKey: key, BaseURL: "https://api.anthropic.com", Version: "2023-06-01"}
}

func (a *Anthropic) Name() string { return "anthropic" }

type antBlock struct {
	Type string `json:"type"`
	// text
	Text string `json:"text,omitempty"`
	// tool_use
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
	// tool_result
	ToolUseID string `json:"tool_use_id,omitempty"`
	Content   any    `json:"content,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`
}

type antMessage struct {
	Role    string            `json:"role"`
	Content []json.RawMessage `json:"content"`
}

type antRequest struct {
	Model     string       `json:"model"`
	MaxTokens int          `json:"max_tokens"`
	System    string       `json:"system,omitempty"`
	Messages  []antMessage `json:"messages"`
	Tools     []antTool    `json:"tools,omitempty"`

	// CacheControl at the TOP LEVEL turns on automatic prompt caching: the API
	// places and moves the breakpoints itself as the conversation grows.
	//
	// This is not an optimisation, it is a correctness issue for this program.
	// A driver re-sends the entire window on every turn, so an uncached run pays
	// full input price for the same history over and over — a soak measured 100
	// calls, 261k input tokens and ZERO cache reads, 87% of the run's spend.
	// DeepSeek and xAI cache on their own; Anthropic requires this field.
	CacheControl *antCacheControl `json:"cache_control,omitempty"`
}

type antCacheControl struct {
	Type string `json:"type"` // "ephemeral"
}

type antTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

type antResponse struct {
	ID         string     `json:"id"`
	Model      string     `json:"model"`
	StopReason string     `json:"stop_reason"`
	Content    []antBlock `json:"content"`
	Usage      struct {
		InputTokens              int `json:"input_tokens"`
		OutputTokens             int `json:"output_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	} `json:"usage"`
	// rawContent keeps the untouched blocks so unmodelled kinds (thinking,
	// redacted_thinking, server tool blocks) can be echoed back verbatim.
	rawContent []json.RawMessage
}

func (r *antResponse) UnmarshalJSON(b []byte) error {
	type alias antResponse
	var probe struct {
		alias
		Content []json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(b, &probe); err != nil {
		return err
	}
	*r = antResponse(probe.alias)
	r.rawContent = probe.Content
	r.Content = nil
	for _, raw := range probe.Content {
		var blk antBlock
		if err := json.Unmarshal(raw, &blk); err != nil {
			return err
		}
		r.Content = append(r.Content, blk)
	}
	return nil
}

func (a *Anthropic) render(req Request) (*antRequest, error) {
	out := &antRequest{
		Model: req.Model, MaxTokens: req.MaxTokens, System: req.System,
		CacheControl: &antCacheControl{Type: "ephemeral"},
	}
	for _, t := range req.Tools {
		out.Tools = append(out.Tools, antTool{Name: t.Name, Description: t.Description, InputSchema: t.Schema})
	}
	for _, m := range req.Messages {
		am := antMessage{Role: string(m.Role)}
		for _, b := range m.Blocks {
			var (
				raw json.RawMessage
				err error
			)
			switch b.Type {
			case BlockText:
				if b.Text == "" {
					continue // the API rejects empty text blocks
				}
				raw, err = json.Marshal(antBlock{Type: "text", Text: b.Text})
			case BlockToolCall:
				input := b.Input
				if len(input) == 0 {
					input = json.RawMessage("{}")
				}
				raw, err = json.Marshal(antBlock{Type: "tool_use", ID: b.CallID, Name: b.Name, Input: input})
			case BlockToolResult:
				raw, err = json.Marshal(antBlock{
					Type: "tool_result", ToolUseID: b.CallID, Content: b.Text, IsError: b.IsError,
				})
			case BlockOpaque:
				if b.Provider != a.Name() {
					continue // a foreign provider's block: drop, do not translate
				}
				raw = b.Raw
			default:
				continue
			}
			if err != nil {
				return nil, err
			}
			am.Content = append(am.Content, raw)
		}
		if len(am.Content) == 0 {
			continue // never send an empty message; the API rejects it
		}
		out.Messages = append(out.Messages, am)
	}
	if len(out.Messages) == 0 {
		return nil, fmt.Errorf("anthropic: no renderable messages")
	}
	return out, nil
}

func (a *Anthropic) Complete(ctx context.Context, req Request) (*Response, error) {
	body, err := a.render(req)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{
		"x-api-key":         a.APIKey,
		"anthropic-version": a.Version,
	}
	var ar antResponse
	start := time.Now()
	raw, err := postJSON(ctx, a.Name(), a.BaseURL+"/v1/messages", headers, body, &ar)
	if err != nil {
		return nil, err
	}
	resp := &Response{
		Model:      ar.Model,
		StopReason: normalizeAnthropicStop(ar.StopReason),
		LatencyMS:  time.Since(start).Milliseconds(),
		Raw:        raw,
		Usage: Usage{
			InputTokens:      ar.Usage.InputTokens,
			OutputTokens:     ar.Usage.OutputTokens,
			CacheReadTokens:  ar.Usage.CacheReadInputTokens,
			CacheWriteTokens: ar.Usage.CacheCreationInputTokens,
		},
	}
	for i, b := range ar.Content {
		switch b.Type {
		case "text":
			resp.Blocks = append(resp.Blocks, Text(b.Text))
		case "tool_use":
			resp.Blocks = append(resp.Blocks, Block{
				Type: BlockToolCall, CallID: b.ID, Name: b.Name, Input: b.Input,
			})
		default:
			// thinking / redacted_thinking / anything new: keep the exact bytes
			// so the next turn on this model can replay them unchanged.
			resp.Blocks = append(resp.Blocks, Block{
				Type: BlockOpaque, Provider: a.Name(), Raw: ar.rawContent[i], Name: b.Type,
			})
		}
	}
	return resp, nil
}

func normalizeAnthropicStop(s string) string {
	switch s {
	case "end_turn", "stop_sequence":
		return StopEnd
	case "tool_use":
		return StopToolUse
	case "max_tokens":
		return StopMaxToks
	case "refusal":
		return StopRefusal
	default:
		return s
	}
}
