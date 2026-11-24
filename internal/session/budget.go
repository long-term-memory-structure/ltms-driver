package session

import (
	"unicode"

	"github.com/long-term-memory-structure/ltms-driver/internal/llm"
)

// EstimateTokens is a cheap, deliberately conservative token estimate used ONLY
// for the text appended since the last provider response.
//
// It never has to carry the whole window: after every call we learn the exact
// prompt size the provider counted, and the estimate only has to cover the few
// hundred tokens added since. Anchoring on a measurement and estimating the
// delta keeps the error bounded to one turn instead of compounding.
//
// Latin text runs about 4 characters per token; Hebrew, Arabic and CJK run far
// denser. Splitting on ASCII-vs-not is crude, and it is crude in the safe
// direction — it over-counts rather than under-counts, so pressure reads
// slightly high and the handoff fires slightly early.
func EstimateTokens(s string) int {
	ascii, other := 0, 0
	for _, r := range s {
		if r < unicode.MaxASCII {
			ascii++
		} else {
			other++
		}
	}
	est := ascii/4 + other*2/3
	if est == 0 && len(s) > 0 {
		est = 1
	}
	return est
}

func estimateMessage(m llm.Message) int {
	n := 4 // per-message wire overhead: role, delimiters
	for _, b := range m.Blocks {
		switch b.Type {
		case llm.BlockText, llm.BlockToolResult:
			n += EstimateTokens(b.Text) + 4
		case llm.BlockToolCall:
			n += EstimateTokens(string(b.Input)) + EstimateTokens(b.Name) + 8
		case llm.BlockOpaque:
			n += EstimateTokens(string(b.Raw))
		}
	}
	return n
}

// Budget is the window accounting for one session.
type Budget struct {
	Window     int     `json:"window"`
	LastPrompt int     `json:"last_prompt_tokens"` // exact, provider-counted
	LastOutput int     `json:"last_output_tokens"` // exact, provider-counted
	PendingEst int     `json:"pending_estimate"`   // appended since that measurement
	Used       int     `json:"used"`               // the three above, summed
	Remaining  int     `json:"remaining"`
	Pressure   float64 `json:"pressure"` // used / window
	Peak       float64 `json:"peak_pressure"`
	Measured   bool    `json:"measured"` // false until the first response lands
	NoticeAt   float64 `json:"notice_at"`
	WarnAt     float64 `json:"warn_at"`
	HandoffAt  float64 `json:"handoff_at"`
}

func (s *Session) budget() Budget {
	used := s.LastPrompt + s.LastOutput + s.PendingEst
	b := Budget{
		Window:     s.Window,
		LastPrompt: s.LastPrompt,
		LastOutput: s.LastOutput,
		PendingEst: s.PendingEst,
		Used:       used,
		Remaining:  s.Window - used,
		Measured:   s.LastPrompt > 0,
		NoticeAt:   s.Thresholds.Notice,
		WarnAt:     s.Thresholds.Warn,
		HandoffAt:  s.Thresholds.Handoff,
	}
	if s.Window > 0 {
		b.Pressure = float64(used) / float64(s.Window)
	}
	if b.Pressure > s.Peak {
		s.Peak = b.Pressure
	}
	b.Peak = s.Peak
	return b
}

// UnansweredToolCalls returns the ids of tool calls that no tool_result answers.
//
// The invariant it checks is not ours, it is the wire format's: an assistant
// turn carrying tool calls must be followed by a result for each one, or the
// provider rejects the whole conversation — every later request in the window,
// the handoff included. It is exported so the check can be tested directly,
// without standing up a fake provider to produce the malformed turn.
func UnansweredToolCalls(msgs []llm.Message) []string {
	answered := map[string]bool{}
	var calls []string
	for _, m := range msgs {
		for _, b := range m.Blocks {
			switch b.Type {
			case llm.BlockToolCall:
				calls = append(calls, b.CallID)
			case llm.BlockToolResult:
				answered[b.CallID] = true
			}
		}
	}
	var orphans []string
	for _, id := range calls {
		if !answered[id] {
			orphans = append(orphans, id)
		}
	}
	return orphans
}
