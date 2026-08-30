package llm

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// transcript is one iteration with a tool round trip, plus a provider-private
// block. Every renderer has to survive it.
func transcript() []Message {
	return []Message{
		{Role: RoleUser, Blocks: []Block{Text("list the workspace")}},
		{Role: RoleAssistant, Blocks: []Block{
			{Type: BlockOpaque, Provider: "anthropic", Name: "thinking", Raw: json.RawMessage(`{"type":"thinking","thinking":"…"}`)},
			Text("Listing now."),
			{Type: BlockToolCall, CallID: "call_1", Name: "list_dir", Input: json.RawMessage(`{"path":"."}`)},
		}},
		{Role: RoleUser, Blocks: []Block{
			{Type: BlockToolResult, CallID: "call_1", Name: "list_dir", Text: "notes.md"},
		}},
	}
}

func req() Request {
	return Request{
		Model: "m", System: "sys", MaxTokens: 100, Messages: transcript(),
		Tools: []ToolDef{{Name: "list_dir", Description: "d", Schema: map[string]any{
			"type": "object", "properties": map[string]any{}, "required": []string{},
			"additionalProperties": false,
		}}},
	}
}

func TestAnthropicRenderKeepsOwnOpaqueBlocks(t *testing.T) {
	a := NewAnthropic("k")
	out, err := a.render(req())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(out)
	s := string(b)
	for _, want := range []string{`"type":"tool_use"`, `"type":"tool_result"`, `"tool_use_id":"call_1"`, `"thinking"`} {
		if !strings.Contains(s, want) {
			t.Errorf("anthropic render is missing %s\n%s", want, s)
		}
	}
	if out.System != "sys" {
		t.Error("system prompt dropped")
	}
}

// A foreign provider's private block must be dropped, not translated: replaying
// one model's thinking into another is exactly what corrupts a model switch.
func TestOpenAICompatDropsForeignOpaqueAndSplitsToolResults(t *testing.T) {
	o := NewDeepSeek("k")
	out, err := o.render(req())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(out)
	s := string(b)
	if strings.Contains(s, "thinking") {
		t.Errorf("anthropic thinking block leaked into the openai dialect\n%s", s)
	}
	if !strings.Contains(s, `"tool_call_id":"call_1"`) {
		t.Errorf("tool result did not become its own role:tool message\n%s", s)
	}
	if out.Messages[0].Role != "system" {
		t.Error("system prompt must be the first message in this dialect")
	}
	var sawToolRole bool
	for _, m := range out.Messages {
		if m.Role == "tool" {
			sawToolRole = true
		}
	}
	if !sawToolRole {
		t.Error("no role:tool message emitted")
	}
}

func TestGeminiRenderMapsRolesAndStripsUnsupportedSchemaKeys(t *testing.T) {
	g := NewGemini("k")
	out, err := g.render(req())
	if err != nil {
		t.Fatal(err)
	}
	if out.SystemInstruction == nil {
		t.Fatal("systemInstruction missing")
	}
	if out.Contents[1].Role != "model" {
		t.Errorf("assistant role should render as 'model', got %q", out.Contents[1].Role)
	}
	b, _ := json.Marshal(out)
	s := string(b)
	if strings.Contains(s, "additionalProperties") {
		t.Errorf("unsupported schema keyword survived into the gemini request\n%s", s)
	}
	if !strings.Contains(s, "functionResponse") || !strings.Contains(s, "functionCall") {
		t.Errorf("tool round trip lost in the gemini render\n%s", s)
	}
}

func TestUsageSplitsCachedTokensOutOfTheInputCharge(t *testing.T) {
	u := Usage{InputTokens: 100, CacheReadTokens: 900, CacheWriteTokens: 0, OutputTokens: 50}
	if u.PromptTokens() != 1000 {
		t.Fatalf("prompt tokens = %d, want 1000", u.PromptTokens())
	}
	if u.Total() != 1050 {
		t.Fatalf("total = %d, want 1050", u.Total())
	}
	m := ModelInfo{Rates: Rates{In: 1.0, CacheRead: 0.1, Out: 5.0}}
	// 100@1.0 + 900@0.1 + 50@5.0 = 100 + 90 + 250 = 440 micro-dollars
	got, tier := m.CostUSD(u, time.Now())
	if want := 440.0 / 1e6; got < want*0.999 || got > want*1.001 {
		t.Fatalf("cost = %.9f, want %.9f — cache tokens are not being charged at the cache rate", got, want)
	}
	if tier != "base" {
		t.Fatalf("tier = %q, want base", tier)
	}
}

func TestOverflowClassification(t *testing.T) {
	err := classify("deepseek", 400, []byte(`{"error":{"message":"This model's maximum context length is 128000 tokens"}}`))
	if !strings.Contains(err.Error(), "context window overflow") {
		t.Fatalf("overflow not recognised: %v", err)
	}
	plain := classify("deepseek", 400, []byte(`{"error":{"message":"bad schema"}}`))
	if strings.Contains(plain.Error(), "overflow") {
		t.Fatalf("ordinary 400 misclassified as overflow: %v", plain)
	}
	auth := classify("xai", 401, []byte(`{"error":"nope"}`))
	if !strings.Contains(auth.Error(), "authentication rejected") {
		t.Fatalf("401 not recognised: %v", auth)
	}
}
