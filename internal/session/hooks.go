package session

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"driver/internal/dag"
)

// The lifecycle hooks. There are exactly four points, and they are the whole
// contract between the driver and the agent it drives:
//
//	session start   the window's frame is composed (system + handoff document)
//	pre-iteration   a minimal injection is prepended to the user's turn
//	post-iteration  the measured budget is compared against the thresholds
//	session end     the handoff is authored, the window is closed and sealed
//
// Everything else is bookkeeping.

// temporalInterval is how stale the agent's sense of time is allowed to get.
// Re-grounding costs about fifteen tokens; being wrong about the date costs a
// whole turn of confusion, and the model cannot detect the error from inside.
const temporalInterval = 10 * time.Minute

// preIteration builds the injection prefix for the next user turn.
//
// Two rules hold it small. It is appended at the TAIL of the message list, never
// edited into the system prompt, so a volatile timestamp cannot invalidate the
// provider's cached prefix. And it fires only at thresholds — a line every turn
// is a line the model stops reading.
func (e *Engine) preIteration() string {
	s := e.cur
	var parts []string

	if s.Iter == 1 || time.Since(s.lastTemporal) > temporalInterval {
		parts = append(parts, "t="+time.Now().Format("2006-01-02 15:04 MST"))
		s.lastTemporal = time.Now()
	}

	b := s.budget()
	switch {
	case b.Measured && b.Pressure >= s.Thresholds.Warn:
		parts = append(parts, fmt.Sprintf(
			"context %d%% used (%d of %d left) — CONVERGE: close what is open and put anything durable on disk now; the handoff is near",
			int(b.Pressure*100), b.Remaining, b.Window))
	case b.Measured && b.Pressure >= s.Thresholds.Notice:
		parts = append(parts, fmt.Sprintf("context %d%% used, %d tokens left in this window",
			int(b.Pressure*100), b.Remaining))
	}

	if len(s.pendingInjections) > 0 {
		parts = append(parts, s.pendingInjections...)
		s.pendingInjections = nil
	}
	if len(parts) == 0 {
		return ""
	}
	line := "[driver] " + strings.Join(parts, " · ")
	e.publish(EvInjection, line, nil)
	return line
}

// Inject queues an operator line for the next iteration's injection.
func (e *Engine) Inject(text string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cur != nil && strings.TrimSpace(text) != "" {
		e.cur.pendingInjections = append(e.cur.pendingInjections, strings.TrimSpace(text))
	}
}

// postIteration applies the budget rules after a measured turn. Called with the
// engine lock held.
func (e *Engine) postIteration(ctx context.Context) *HandoffInfo {
	s := e.cur
	b := s.budget()
	if !b.Measured {
		return nil
	}

	switch {
	case b.Pressure >= s.Thresholds.Handoff:
		e.fireHook("handoff_threshold", b)
		info, err := e.handoffLocked(ctx, "threshold")
		if err != nil {
			e.publish(EvError, "handoff failed: "+err.Error(), nil)
			return nil
		}
		return info

	case b.Pressure >= s.Thresholds.Warn && !s.warnFired:
		s.warnFired = true
		e.fireHook("warn", b)

	case b.Pressure >= s.Thresholds.Notice && !s.noticeFired:
		s.noticeFired = true
		e.fireHook("notice", b)
	}
	return nil
}

// fireHook records that a lifecycle threshold was crossed — in the event stream
// for the operator, and in the DAG so the record of the run contains its own
// lifecycle, not just its content.
func (e *Engine) fireHook(name string, b Budget) {
	payload, _ := json.Marshal(map[string]any{"hook": name, "budget": b, "iter": e.cur.Iter})
	_ = e.appendNode(dag.TypeHookFired, payload)
	e.publish(EvThreshold, fmt.Sprintf("hook %s fired at %d%% of window", name, int(b.Pressure*100)),
		map[string]any{"hook": name, "budget": b})
}
