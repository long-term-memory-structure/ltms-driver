package session

// A MODEL SWITCH GIVES THE WINDOW THE HANDOFF THRESHOLD OF ITS NEW SIZE.
//
// openWindow pulls the handoff threshold down when the configured one would not leave room for the handoff
// request in the window (the request carries the whole history plus handoff_max_tokens, plus a margin).
// SwitchModel recomputed the window for the new model and kept the threshold computed for the old one. From a
// large window to a small one that is a handoff asked for when it no longer fits; from small to large, a handoff
// asked for early.

import (
	"context"
	"math"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/llm"
)

func TestASwitchedModelGetsItsOwnWindowsHandoffCeiling(t *testing.T) {
	const large, small = "deepseek:deepseek-chat", "anthropic:claude-haiku-4-5"
	for _, key := range []string{large, small} {
		if info, ok := llm.Lookup(key); !ok || info.ContextWindow == 0 {
			t.Fatalf("%s is not in the catalog with a window: the case is not the one meant", key)
		}
	}
	// A handoff budget large enough that a 200k window must lower the threshold and a 1M window need not.
	const budget, configured = 30000, 0.88
	ceiling := func(window int) float64 {
		return math.Min(configured, 1.0-float64(budget+768)/float64(window))
	}
	for _, order := range [][]string{{large, small, large}, {small, large, small}} {
		t.Run(order[0]+" first", func(t *testing.T) {
			f := newCloseFixture(t)
			f.e.cfg.HandoffMaxTokens = budget
			f.e.cfg.Thresholds.Handoff = configured
			f.e.providers["deepseek"] = stubProvider{}
			ctx := context.Background()
			s, err := f.e.Start(ctx, order[0])
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			if want := ceiling(s.Window); math.Abs(s.Thresholds.Handoff-want) > 1e-12 {
				t.Fatalf("the %d-token window opened with handoff %.5f, want %.5f: the case is not the one meant",
					s.Window, s.Thresholds.Handoff, want)
			}
			if ceiling(1000000) == ceiling(200000) {
				t.Fatal("the two windows have one ceiling: the case cannot tell a recomputed threshold from a kept one")
			}
			for _, to := range order[1:] {
				if err := f.e.SwitchModel(ctx, to); err != nil {
					t.Fatalf("SwitchModel(%s): %v", to, err)
				}
				got, want := f.e.cur.Thresholds.Handoff, ceiling(f.e.cur.Window)
				if math.Abs(got-want) > 1e-12 {
					t.Errorf("after the switch to %s the %d-token window keeps handoff %.5f, want %.5f, the threshold "+
						"openWindow gives a window of that size", to, f.e.cur.Window, got, want)
				}
			}
		})
	}
}
