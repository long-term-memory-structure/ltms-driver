package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// OpenAICompat speaks the /chat/completions dialect. DeepSeek and xAI both
// implement it, so one renderer serves both; only base URL, auth header and
// the usage field names differ.
//
// Docs: https://api-docs.deepseek.com/api/create-chat-completion
//
//	https://docs.x.ai/docs/api-reference
type OpenAICompat struct {
	ProviderName string
	APIKey       string
	BaseURL      string // e.g. https://api.deepseek.com/v1
}

func NewDeepSeek(key string) *OpenAICompat {
	return &OpenAICompat{ProviderName: "deepseek", APIKey: key, BaseURL: "https://api.deepseek.com/v1"}
}

func NewXAI(key string) *OpenAICompat {
	return &OpenAICompat{ProviderName: "xai", APIKey: key, BaseURL: "https://api.x.ai/v1"}
}

func (o *OpenAICompat) Name() string { return o.ProviderName }

type oaiToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Index    int    `json:"index,omitempty"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"` // a JSON document, as a string
	} `json:"function"`
}

type oaiMessage struct {
	Role       string        `json:"role"`
	Content    string        `json:"content,omitempty"`
	ToolCalls  []oaiToolCall `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
}

type oaiRequest struct {
	Model     string       `json:"model"`
	Messages  []oaiMessage `json:"messages"`
	Tools     []oaiTool    `json:"tools,omitempty"`
	MaxTokens int          `json:"max_tokens,omitempty"`
	Stream    bool         `json:"stream"`
}

type oaiTool struct {
	Type     string `json:"type"` // always "function"
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

type oaiResponse struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content          string        `json:"content"`
			ReasoningContent string        `json:"reasoning_content"`
			ToolCalls        []oaiToolCall `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens         int `json:"prompt_tokens"`
		CompletionTokens     int `json:"completion_tokens"`
		TotalTokens          int `json:"total_tokens"`
		PromptCacheHitTokens int `json:"prompt_cache_hit_tokens"` // DeepSeek
		PromptTokensDetails  struct {
			CachedTokens int `json:"cached_tokens"` // xAI / OpenAI shape
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

func (o *OpenAICompat) render(req Request) (*oaiRequest, error) {
	out := &oaiRequest{Model: req.Model, MaxTokens: req.MaxTokens}
	if req.System != "" {
		out.Messages = append(out.Messages, oaiMessage{Role: "system", Content: req.System})
	}
	for _, t := range req.Tools {
		var ot oaiTool
		ot.Type = "function"
		ot.Function.Name = t.Name
		ot.Function.Description = t.Description
		ot.Function.Parameters = t.Schema
		out.Tools = append(out.Tools, ot)
	}

	for _, m := range req.Messages {
		// tool results become their own role:"tool" messages, so a single
		// neutral message can fan out into several wire messages.
		cur := oaiMessage{Role: string(m.Role)}
		var pending []oaiMessage
		for _, b := range m.Blocks {
			switch b.Type {
			case BlockText:
				if b.Text == "" {
					continue
				}
				if cur.Content != "" {
					cur.Content += "\n"
				}
				cur.Content += b.Text
			case BlockToolCall:
				args := string(b.Input)
				if args == "" {
					args = "{}"
				}
				tc := oaiToolCall{ID: b.CallID, Type: "function"}
				tc.Function.Name = b.Name
				tc.Function.Arguments = args
				cur.ToolCalls = append(cur.ToolCalls, tc)
			case BlockToolResult:
				pending = append(pending, oaiMessage{
					Role: "tool", ToolCallID: b.CallID, Content: b.Text,
				})
			case BlockOpaque:
				continue // never replayed on this dialect
			}
		}
		if cur.Content != "" || len(cur.ToolCalls) > 0 {
			out.Messages = append(out.Messages, cur)
		}
		out.Messages = append(out.Messages, pending...)
	}
	if len(out.Messages) == 0 {
		return nil, fmt.Errorf("%s: no renderable messages", o.Name())
	}
	return out, nil
}

func (o *OpenAICompat) Complete(ctx context.Context, req Request) (*Response, error) {
	body, err := o.render(req)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{"authorization": "Bearer " + o.APIKey}
	var or oaiResponse
	start := time.Now()
	raw, err := postJSON(ctx, o.Name(), o.BaseURL+"/chat/completions", headers, body, &or)
	if err != nil {
		return nil, err
	}
	if len(or.Choices) == 0 {
		return nil, fmt.Errorf("%s: response carried no choices", o.Name())
	}
	choice := or.Choices[0]

	cached := or.Usage.PromptCacheHitTokens
	if cached == 0 {
		cached = or.Usage.PromptTokensDetails.CachedTokens
	}

	// Output tokens, reconciled against the provider's own total.
	//
	// The dialect is not consistent about hidden reasoning tokens: DeepSeek
	// folds them into completion_tokens, xAI does NOT — a grok call answering
	// "OK" reported completion_tokens=1, reasoning_tokens=94 and
	// total_tokens=prompt+95. Trusting completion_tokens there would under-count
	// the window by the whole of the model's thinking and under-bill the run.
	// Taking the larger of the stated completion and (total − prompt) is right
	// under both conventions and needs no per-provider table.
	out := or.Usage.CompletionTokens
	if derived := or.Usage.TotalTokens - or.Usage.PromptTokens; derived > out {
		out = derived
	}

	// In this dialect prompt_tokens is inclusive of cached tokens; our Usage
	// keeps them apart so pricing can charge the cache rate.
	resp := &Response{
		Model:      or.Model,
		StopReason: normalizeOAIStop(choice.FinishReason),
		LatencyMS:  time.Since(start).Milliseconds(),
		Raw:        raw,
		Usage: Usage{
			InputTokens:     or.Usage.PromptTokens - cached,
			CacheReadTokens: cached,
			OutputTokens:    out,
		},
	}
	if choice.Message.ReasoningContent != "" {
		// Kept for the record, tagged so it can never be rendered back: the
		// reasoner models reject their own reasoning_content on the next turn.
		blob, _ := json.Marshal(choice.Message.ReasoningContent)
		resp.Blocks = append(resp.Blocks, Block{
			Type: BlockOpaque, Provider: o.Name() + ":reasoning", Name: "reasoning_content", Raw: blob,
		})
	}
	if choice.Message.Content != "" {
		resp.Blocks = append(resp.Blocks, Text(choice.Message.Content))
	}
	for _, tc := range choice.Message.ToolCalls {
		args := tc.Function.Arguments
		if args == "" || !json.Valid([]byte(args)) {
			args = "{}"
		}
		resp.Blocks = append(resp.Blocks, Block{
			Type: BlockToolCall, CallID: tc.ID, Name: tc.Function.Name, Input: json.RawMessage(args),
		})
	}
	return resp, nil
}

func normalizeOAIStop(s string) string {
	switch s {
	case "stop":
		return StopEnd
	case "tool_calls", "function_call":
		return StopToolUse
	case "length":
		return StopMaxToks
	case "content_filter":
		return StopRefusal
	default:
		return s
	}
}
