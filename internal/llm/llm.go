// Package llm is a provider-neutral chat-completion layer spoken over raw REST.
//
// Design note: the internal transcript is provider-neutral on purpose. Each
// provider gets a renderer that projects []Message onto its own wire format.
// That is what makes mid-lineage model switching possible at all — the history
// is not stored in any vendor's shape, so it can be re-rendered into another.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Block kinds. A neutral content block; providers map these to their own.
const (
	BlockText       = "text"
	BlockToolCall   = "tool_call"
	BlockToolResult = "tool_result"

	// BlockOpaque carries a provider block we do not model (Anthropic thinking
	// blocks, for instance) verbatim, tagged with the provider that produced it.
	// It is re-emitted only to the same provider and dropped for any other —
	// which is exactly what those providers do with a foreign model's blocks.
	// Without this, switching models mid-lineage would corrupt the history and
	// echoing a thinking-block turn back would 400.
	BlockOpaque = "opaque"
)

type Block struct {
	Type string `json:"type"`

	Text string `json:"text,omitempty"` // BlockText, and BlockToolResult payload

	// BlockToolCall / BlockToolResult
	CallID  string          `json:"call_id,omitempty"`
	Name    string          `json:"name,omitempty"`
	Input   json.RawMessage `json:"input,omitempty"`
	IsError bool            `json:"is_error,omitempty"`

	// BlockOpaque
	Provider string          `json:"provider,omitempty"`
	Raw      json.RawMessage `json:"raw,omitempty"`
}

func Text(s string) Block { return Block{Type: BlockText, Text: s} }

type Message struct {
	Role   Role    `json:"role"`
	Blocks []Block `json:"blocks"`
}

// TextOf concatenates the text blocks of a message.
func (m Message) TextOf() string {
	var b strings.Builder
	for _, bl := range m.Blocks {
		if bl.Type == BlockText {
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(bl.Text)
		}
	}
	return b.String()
}

type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Schema      map[string]any `json:"schema"`
}

type Request struct {
	Model     string // wire model id, without the provider prefix
	System    string
	Messages  []Message
	Tools     []ToolDef
	MaxTokens int
}

type Usage struct {
	InputTokens      int `json:"input_tokens"`
	OutputTokens     int `json:"output_tokens"`
	CacheReadTokens  int `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int `json:"cache_write_tokens,omitempty"`
}

// PromptTokens is the exact size of the rendered prompt as the provider counted
// it. This is the authoritative window measurement — everything else we compute
// about context pressure is an estimate anchored to this number.
func (u Usage) PromptTokens() int {
	return u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
}

// Total is what the window actually held for this call: the whole rendered
// prompt (cached or not) plus what the model produced.
func (u Usage) Total() int { return u.PromptTokens() + u.OutputTokens }

// Stop reasons, normalized across providers.
const (
	StopEnd     = "end_turn"
	StopToolUse = "tool_use"
	StopMaxToks = "max_tokens"
	StopRefusal = "refusal"
)

type Response struct {
	Model      string          `json:"model"`
	Blocks     []Block         `json:"blocks"`
	StopReason string          `json:"stop_reason"`
	Usage      Usage           `json:"usage"`
	LatencyMS  int64           `json:"latency_ms"`
	Raw        json.RawMessage `json:"-"`
}

func (r *Response) Text() string {
	return Message{Role: RoleAssistant, Blocks: r.Blocks}.TextOf()
}

func (r *Response) ToolCalls() []Block {
	var out []Block
	for _, b := range r.Blocks {
		if b.Type == BlockToolCall {
			out = append(out, b)
		}
	}
	return out
}

type Provider interface {
	// Name is the registry key: "anthropic", "deepseek", "xai", "gemini".
	Name() string
	Complete(ctx context.Context, req Request) (*Response, error)
}

// ErrContextOverflow means the request did not fit the model's window. The
// session engine treats this as a hard handoff trigger rather than an error.
//
// Detection is a string sniff over the provider's 400 body (see isOverflow).
// That is a proxy for the real predicate, chosen deliberately in the direction
// that self-corrects: a false positive forces an early handoff (visible, cheap,
// recorded); a false negative surfaces as a plain API error the operator reads.
var ErrContextOverflow = errors.New("llm: context window overflow")

// ErrAuth is a 401/403 from the provider — a key problem, not a usage problem.
var ErrAuth = errors.New("llm: authentication rejected")

type APIError struct {
	Provider string
	Status   int
	Body     string
}

func (e *APIError) Error() string {
	body := e.Body
	if len(body) > 600 {
		body = body[:600] + "…"
	}
	return fmt.Sprintf("%s: http %d: %s", e.Provider, e.Status, body)
}

var overflowMarkers = []string{
	"context length", "context_length", "context window", "maximum context",
	"too many tokens", "prompt is too long", "reduce the length",
	"exceeds the maximum", "input length and `max_tokens` exceed",
}

func isOverflow(body string) bool {
	l := strings.ToLower(body)
	for _, m := range overflowMarkers {
		if strings.Contains(l, m) {
			return true
		}
	}
	return false
}

// classify turns a non-2xx response into the right sentinel-wrapped error.
func classify(provider string, status int, body []byte) error {
	e := &APIError{Provider: provider, Status: status, Body: string(body)}
	switch {
	case status == 401 || status == 403:
		return fmt.Errorf("%w: %s", ErrAuth, e.Error())
	case status == 400 && isOverflow(e.Body):
		return fmt.Errorf("%w: %s", ErrContextOverflow, e.Error())
	}
	return e
}
