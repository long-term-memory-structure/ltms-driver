package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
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
// ⛔ THE COMPOSITION LIVES IN projection.go, AND THIS FUNCTION IS NOW ONLY ITS
// SIDE EFFECTS. The projection has to know the SIZE of this line without
// producing it — sizing it by calling this function would drain the operator's
// queue into an instrument — so the body was factored into injectionParts,
// which is pure. Both callers read the one body: a copy would be a second place
// the definition of "an injection" lives, and the two could then disagree.
func (e *Engine) preIteration() string {
	s := e.cur

	// ONE clock reading for the whole composition. This code used to take two,
	// one line apart — one to format and one to store — so the timestamp it
	// printed and the staleness anchor it set were never quite the same instant.
	now := time.Now()

	parts, temporal := injectionParts(s, now)
	if temporal {
		s.lastTemporal = now
	}
	if len(s.pendingInjections) > 0 {
		s.pendingInjections = nil
	}
	if len(parts) == 0 {
		return ""
	}
	line := injectionLine(parts)
	e.publish(EvInjection, line, nil)
	return line
}

// ErrNothingToInject is Inject's refusal of a blank line, which no turn would
// carry.
var ErrNothingToInject = errors.New("the line is empty: an operator line needs text, and a blank one is never queued")

// Inject queues an operator line for the next iteration's injection and
// returns the line it queued (trimmed), or ErrNothingToInject for a blank one.
//
// ⚠ WITH NO WINDOW OPEN THE LINE IS DROPPED, as before. A running daemon opens
// its first window at boot and never clears e.cur, so only a test fixture that
// opened none reaches that branch.
func (e *Engine) Inject(text string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	line := strings.TrimSpace(text)
	if line == "" {
		return "", ErrNothingToInject
	}
	if e.cur != nil {
		e.cur.pendingInjections = append(e.cur.pendingInjections, line)
	}
	return line, nil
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
