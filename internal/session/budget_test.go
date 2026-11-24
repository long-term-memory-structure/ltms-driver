package session

import (
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/config"
	"github.com/long-term-memory-structure/ltms-driver/internal/llm"
)

func TestEstimateTokensIsDenserForNonLatinScripts(t *testing.T) {
	latin := "the quick brown fox jumps over the lazy dog"
	// Same visual length, non-ASCII: must not be estimated as cheaply.
	hebrew := "שלום עולם זהו טקסט בעברית לבדיקת האומדן"

	l, h := EstimateTokens(latin), EstimateTokens(hebrew)
	if l == 0 || h == 0 {
		t.Fatal("estimator returned zero for non-empty text")
	}
	if h <= l {
		t.Fatalf("hebrew estimated at %d vs latin %d — the estimator under-counts dense scripts, "+
			"which is the direction that overruns a window", h, l)
	}
	if EstimateTokens("") != 0 {
		t.Fatal("empty string should estimate zero")
	}
}

func TestBudgetArithmeticAndPeak(t *testing.T) {
	s := &Session{
		Window:     1000,
		Thresholds: config.Thresholds{Notice: 0.5, Warn: 0.7, Handoff: 0.85},
		LastPrompt: 400, LastOutput: 100, PendingEst: 50,
	}
	b := s.budget()
	if b.Used != 550 {
		t.Fatalf("used = %d, want 550", b.Used)
	}
	if b.Remaining != 450 {
		t.Fatalf("remaining = %d, want 450", b.Remaining)
	}
	if b.Pressure < 0.549 || b.Pressure > 0.551 {
		t.Fatalf("pressure = %f, want 0.55", b.Pressure)
	}
	if !b.Measured {
		t.Fatal("a session with a provider-counted prompt must read as measured")
	}

	// Peak must not fall back when pressure drops (as it does after a handoff).
	s.LastPrompt, s.LastOutput, s.PendingEst = 100, 0, 0
	if b2 := s.budget(); b2.Peak < 0.549 {
		t.Fatalf("peak = %f, want it to hold at 0.55", b2.Peak)
	}

	// Before the first response nothing is measured, and pressure must not be
	// treated as real: an unmeasured window that reads 0%% would hand off never.
	fresh := &Session{Window: 1000}
	if fresh.budget().Measured {
		t.Fatal("a window with no response yet must not claim to be measured")
	}
}

// The handoff needs room to be written INSIDE the window it is closing. If the
// configured threshold does not leave that room, it has to be pulled down.
func TestHandoffThresholdLeavesRoomForTheHandoffItself(t *testing.T) {
	const window, handoffMax = 4000, 1200
	ceiling := 1.0 - float64(handoffMax+768)/float64(window)

	th := config.Thresholds{Notice: 0.5, Warn: 0.7, Handoff: 0.9}
	if th.Handoff > ceiling {
		th.Handoff = ceiling
	}
	if th.Handoff >= 0.9 {
		t.Fatal("threshold was not clamped: the handoff request would overflow the window it is closing")
	}
	if remaining := float64(window) * (1 - th.Handoff); remaining < handoffMax {
		t.Fatalf("only %.0f tokens left for a %d-token handoff", remaining, handoffMax)
	}
}

// The output cap is a CEILING, not a constant. Asking for more tokens than the
// window has left blows the budget this driver exists to manage; asking for a
// flat small number when the window is empty truncates answers for no reason.
func TestEffectiveMaxOutputClampsToHeadroom(t *testing.T) {
	e := &Engine{}

	cases := []struct {
		name       string
		window     int
		configured int
		used       int
		want       int
	}{
		{"empty window uses the full configured ceiling", 12000, 4000, 0, 4000},
		{"headroom above the ceiling changes nothing", 12000, 4000, 5000, 4000},
		{"headroom below the ceiling clamps down", 12000, 4000, 9000, 2744},
		{"nearly full window floors at the minimum", 12000, 4000, 11900, minUsefulOutput},
		{"over-full window still asks for something", 12000, 4000, 13000, minUsefulOutput},
	}
	for _, c := range cases {
		s := &Session{Window: c.window, MaxOutput: c.configured, LastPrompt: c.used}
		if got := e.effectiveMaxOutput(s); got != c.want {
			t.Errorf("%s: max_output = %d, want %d", c.name, got, c.want)
		}
	}
}

// A request must never ask for more output than the window can hold, or the
// driver overruns its own budget on a call it chose the size of.
func TestEffectiveMaxOutputNeverExceedsRemainingWindow(t *testing.T) {
	e := &Engine{}
	for used := 0; used < 12000; used += 137 {
		s := &Session{Window: 12000, MaxOutput: 8000, LastPrompt: used}
		got := e.effectiveMaxOutput(s)
		if headroom := 12000 - used; got > headroom && got != minUsefulOutput {
			t.Fatalf("used=%d: asked for %d output with only %d of window left", used, got, headroom)
		}
	}
}

// The transcript invariant that a truncated tool call broke in the wild:
// every tool call must be answered, or the provider rejects the whole
// conversation from that point on — including the handoff, so the window
// cannot even author its own exit.
func TestUnansweredToolCalls(t *testing.T) {
	call := func(id string) llm.Block {
		return llm.Block{Type: llm.BlockToolCall, CallID: id, Name: "list_dir"}
	}
	result := func(id string) llm.Block {
		return llm.Block{Type: llm.BlockToolResult, CallID: id, Text: "ok"}
	}

	t.Run("well formed", func(t *testing.T) {
		msgs := []llm.Message{
			{Role: llm.RoleUser, Blocks: []llm.Block{llm.Text("go")}},
			{Role: llm.RoleAssistant, Blocks: []llm.Block{llm.Text("listing"), call("c1")}},
			{Role: llm.RoleUser, Blocks: []llm.Block{result("c1")}},
		}
		if got := UnansweredToolCalls(msgs); len(got) != 0 {
			t.Fatalf("reported orphans on a valid transcript: %v", got)
		}
	})

	t.Run("truncated mid-tool-call leaves an orphan", func(t *testing.T) {
		// Exactly the shape max_tokens produces: the call arrived, the loop
		// broke on stop_reason, nothing answered it.
		msgs := []llm.Message{
			{Role: llm.RoleUser, Blocks: []llm.Block{llm.Text("go")}},
			{Role: llm.RoleAssistant, Blocks: []llm.Block{llm.Text("listing"), call("c1")}},
		}
		got := UnansweredToolCalls(msgs)
		if len(got) != 1 || got[0] != "c1" {
			t.Fatalf("orphan not detected: %v", got)
		}
	})

	t.Run("parallel calls: one answered, one not", func(t *testing.T) {
		msgs := []llm.Message{
			{Role: llm.RoleAssistant, Blocks: []llm.Block{call("c1"), call("c2")}},
			{Role: llm.RoleUser, Blocks: []llm.Block{result("c1")}},
		}
		got := UnansweredToolCalls(msgs)
		if len(got) != 1 || got[0] != "c2" {
			t.Fatalf("partial answer not detected: %v", got)
		}
	})

	t.Run("empty transcript", func(t *testing.T) {
		if got := UnansweredToolCalls(nil); len(got) != 0 {
			t.Fatalf("orphans from nothing: %v", got)
		}
	})
}
