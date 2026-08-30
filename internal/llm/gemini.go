package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// Gemini generateContent, raw REST.
// Docs: https://ai.google.dev/api/generate-content
//
//	POST {base}/v1beta/models/{model}:generateContent
//	header: x-goog-api-key: <key>
//
// The wire shape differs from the other two in three ways that matter here:
// roles are user/model (not assistant), the system prompt is systemInstruction,
// and function calls carry no id — a response is matched to a call by NAME.
// We synthesize stable call ids on the way in and drop them on the way out.
type Gemini struct {
	APIKey  string
	BaseURL string
}

func NewGemini(key string) *Gemini {
	return &Gemini{APIKey: key, BaseURL: "https://generativelanguage.googleapis.com"}
}

func (g *Gemini) Name() string { return "gemini" }

type gemPart struct {
	Text         string `json:"text,omitempty"`
	FunctionCall *struct {
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"functionCall,omitempty"`
	FunctionResponse *struct {
		Name     string          `json:"name"`
		Response json.RawMessage `json:"response"`
	} `json:"functionResponse,omitempty"`
}

type gemContent struct {
	Role  string    `json:"role,omitempty"`
	Parts []gemPart `json:"parts"`
}

type gemRequest struct {
	SystemInstruction *gemContent  `json:"systemInstruction,omitempty"`
	Contents          []gemContent `json:"contents"`
	Tools             []gemTools   `json:"tools,omitempty"`
	GenerationConfig  struct {
		MaxOutputTokens int `json:"maxOutputTokens,omitempty"`
	} `json:"generationConfig"`
}

type gemTools struct {
	FunctionDeclarations []gemFunc `json:"functionDeclarations"`
}

type gemFunc struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type gemResponse struct {
	Candidates []struct {
		Content      gemContent `json:"content"`
		FinishReason string     `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount        int `json:"promptTokenCount"`
		CandidatesTokenCount    int `json:"candidatesTokenCount"`
		CachedContentTokenCount int `json:"cachedContentTokenCount"`
		ThoughtsTokenCount      int `json:"thoughtsTokenCount"`
		TotalTokenCount         int `json:"totalTokenCount"`
	} `json:"usageMetadata"`
}

func (g *Gemini) render(req Request) (*gemRequest, error) {
	out := &gemRequest{}
	out.GenerationConfig.MaxOutputTokens = req.MaxTokens
	if req.System != "" {
		out.SystemInstruction = &gemContent{Parts: []gemPart{{Text: req.System}}}
	}
	if len(req.Tools) > 0 {
		var decls []gemFunc
		for _, t := range req.Tools {
			decls = append(decls, gemFunc{Name: t.Name, Description: t.Description, Parameters: stripSchemaKeywords(t.Schema)})
		}
		out.Tools = []gemTools{{FunctionDeclarations: decls}}
	}
	for _, m := range req.Messages {
		role := "user"
		if m.Role == RoleAssistant {
			role = "model"
		}
		c := gemContent{Role: role}
		for _, b := range m.Blocks {
			switch b.Type {
			case BlockText:
				if b.Text == "" {
					continue
				}
				c.Parts = append(c.Parts, gemPart{Text: b.Text})
			case BlockToolCall:
				input := b.Input
				if len(input) == 0 {
					input = json.RawMessage("{}")
				}
				p := gemPart{}
				p.FunctionCall = &struct {
					Name string          `json:"name"`
					Args json.RawMessage `json:"args"`
				}{Name: b.Name, Args: input}
				c.Parts = append(c.Parts, p)
			case BlockToolResult:
				payload, _ := json.Marshal(map[string]string{"result": b.Text})
				p := gemPart{}
				p.FunctionResponse = &struct {
					Name     string          `json:"name"`
					Response json.RawMessage `json:"response"`
				}{Name: b.Name, Response: payload}
				c.Parts = append(c.Parts, p)
			case BlockOpaque:
				continue
			}
		}
		if len(c.Parts) == 0 {
			continue
		}
		out.Contents = append(out.Contents, c)
	}
	if len(out.Contents) == 0 {
		return nil, fmt.Errorf("gemini: no renderable contents")
	}
	return out, nil
}

// stripSchemaKeywords removes JSON-Schema keywords the Gemini function schema
// dialect rejects. It is a shallow, additive-safe filter.
func stripSchemaKeywords(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		switch k {
		case "$schema", "additionalProperties":
			continue
		}
		if sub, ok := v.(map[string]any); ok {
			out[k] = stripSchemaKeywords(sub)
			continue
		}
		out[k] = v
	}
	return out
}

func (g *Gemini) Complete(ctx context.Context, req Request) (*Response, error) {
	body, err := g.render(req)
	if err != nil {
		return nil, err
	}
	url := fmt.Sprintf("%s/v1beta/models/%s:generateContent", g.BaseURL, req.Model)
	headers := map[string]string{"x-goog-api-key": g.APIKey}
	var gr gemResponse
	start := time.Now()
	raw, err := postJSON(ctx, g.Name(), url, headers, body, &gr)
	if err != nil {
		return nil, err
	}
	if len(gr.Candidates) == 0 {
		return nil, fmt.Errorf("gemini: response carried no candidates")
	}
	cand := gr.Candidates[0]

	// candidatesTokenCount counts only the visible answer; thinking is reported
	// separately (thoughtsTokenCount) and is billed as output. A one-word reply
	// measured here as 1 candidate token against a 30-token total was 26 tokens
	// of thinking — so reconcile against the total, the same rule the
	// OpenAI-compatible path uses.
	u := gr.UsageMetadata
	out := u.CandidatesTokenCount + u.ThoughtsTokenCount
	if derived := u.TotalTokenCount - u.PromptTokenCount; derived > out {
		out = derived
	}

	resp := &Response{
		Model:      req.Model,
		StopReason: normalizeGeminiStop(cand.FinishReason),
		LatencyMS:  time.Since(start).Milliseconds(),
		Raw:        raw,
		Usage: Usage{
			InputTokens:     u.PromptTokenCount - u.CachedContentTokenCount,
			CacheReadTokens: u.CachedContentTokenCount,
			OutputTokens:    out,
		},
	}
	for i, p := range cand.Content.Parts {
		switch {
		case p.FunctionCall != nil:
			resp.Blocks = append(resp.Blocks, Block{
				Type:   BlockToolCall,
				CallID: fmt.Sprintf("gem_%d_%s", i, p.FunctionCall.Name),
				Name:   p.FunctionCall.Name,
				Input:  p.FunctionCall.Args,
			})
			resp.StopReason = StopToolUse
		case p.Text != "":
			resp.Blocks = append(resp.Blocks, Text(p.Text))
		}
	}
	return resp, nil
}

func normalizeGeminiStop(s string) string {
	switch s {
	case "STOP":
		return StopEnd
	case "MAX_TOKENS":
		return StopMaxToks
	case "SAFETY", "PROHIBITED_CONTENT", "BLOCKLIST":
		return StopRefusal
	default:
		return s
	}
}
