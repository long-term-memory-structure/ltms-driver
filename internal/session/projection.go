package session

import (
	"fmt"
	"strings"
	"time"
)

// THE PROJECTION AND ITS TWO THRESHOLDS.
//
// `Pressure = Used / Window` (Session.budget) is a MEASUREMENT of what already
// happened. It has no term for the output the next request will return, and on
// a 12000-token window with max_output 4000 that term is a third of the window,
// invisible to every threshold in the tree. The projection is that missing
// term, and the two thresholds are what read it.
//
// ⭐ THE STRUCTURAL FACT, STATED HERE BECAUSE EVERY READER WILL OTHERWISE
// RE-DERIVE IT AND SOME WILL GET IT WRONG:
//
//	Projected ≥ Window − margin      is algebraically       Hard ≤ Output + Injection + margin
//
// where Hard = Window − Used. THE WINDOW CANCELS. So *any* threshold of this
// shape is a statement about the OUTPUT CAP, not about window fullness — and
// tReserve and tWire are therefore ONE KIND OF PREDICATE AT TWO MARGINS
// (`Reserve` and `wireMargin`), not a soft and a hard ceiling on two different
// axes. That is the design, decided on 2026-09-02, and it is not a defect.
//
// ⛔ THE NAMES ARE PART OF THE RULING. "soft ceiling" and "hard ceiling" are
// retired: they name a VERDICT, and the verdict was wrong — the prose that went
// with them said tWire fires when "the reserve is being spent", and it fires
// with the whole reserve intact. These names name the GEOMETRY instead:
//
//	tReserve   would the next full turn eat the close budget?
//	tWire      would the next full turn not fit at all?

// wireMargin is room for the wire overhead our own estimate does not model.
//
// ⛔ IT IS ONE NUMBER WITH ONE HOME. It was a function-local const inside
// effectiveMaxOutput; the projection needs the same margin, and a second
// literal 256 beside it would be a margin measured twice — the exact defect
// this file's own threshold was found committing. effectiveMaxOutput now reads
// it from here.
const wireMargin = 256

// injectionParts composes EXACTLY what preIteration would emit, and applies
// NONE of preIteration's three side effects.
//
// ⛔⛔ THE WHOLE REASON THIS FUNCTION EXISTS. preIteration resets
// s.lastTemporal, DRAINS s.pendingInjections to nil and publishes
// EvInjection, all three in its own body (hooks.go). Calling it from a
// measurement would silently eat the operator's queued lines — they would be
// consumed by an instrument and never reach the model, and nothing would
// error: the line simply never appears. So the composition is factored out
// here and BOTH callers read it — preIteration for its effects, injection()
// for its size. One body, so the two cannot disagree about what an injection
// is; a copy would be a second content-bearing home for the same rule.
//
// `now` is a parameter rather than a call because the same reading has to serve
// the format and the store. The old code took time.Now() twice, one line apart.
func injectionParts(s *Session, now time.Time) (parts []string, temporal bool) {
	if s.Iter == 1 || now.Sub(s.lastTemporal) > temporalInterval {
		temporal = true
		parts = append(parts, "t="+now.Format("2006-01-02 15:04 MST"))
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

	parts = append(parts, s.pendingInjections...)
	return parts, temporal
}

// injectionLine renders the parts the way preIteration puts them on the wire.
func injectionLine(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	return "[driver] " + strings.Join(parts, " · ")
}

// injection is Injection(s): the SIDE-EFFECT-FREE SIZE of what preIteration
// would emit if it were called now. The harness's own signal is input too, so
// it is a term of the projection.
//
// ⚠ WHAT THIS SIZE DOES ABOUT ITS OWN CIRCULARITY, stated because the contract
// requires it and because silence here would be the interesting kind of lie:
//
//   - IT IS AN EXACT SIZE, not a bound and not a stand-in. It runs the same
//     composition preIteration runs, over the same Session, so the only error
//     is EstimateTokens' own — which over-counts by its own doc comment, i.e.
//     errs in the direction that fires a guard early.
//
//   - preIteration's OUTPUT BRANCHES ON THE THRESHOLDS (injectionParts, which
//     it calls, reads s.Thresholds.Warn and .Notice), so the thing being sized
//     depends on thresholds. THE DEPENDENCY IS ACYCLIC AND THEREFORE COSTS
//     NOTHING: Used → Pressure → {Notice,Warn} band → Injection → Projected →
//     {tReserve,tWire}. Nothing on the right of that chain appears on the left.
//     ⛔ AND THAT IS WHY THESE TWO THRESHOLDS SIGNAL ON THE EVENT BUS RATHER
//     THAN AS A FIFTH preIteration BAND. A band for tReserve would put
//     Injection downstream of tReserve, closing the chain into a fixpoint that
//     has no defined value — the injection would be sized against a threshold
//     computed from that injection's size. The thresholds design proposes
//     exactly that band; it is out of this unit's scope in any case, and this
//     is the arithmetic reason to seat it somewhere other than inside the sized
//     string.
//
//   - IT DEPENDS ON len(s.pendingInjections), which is state an operator can
//     change between the measurement and the send. The size is exact FOR THE
//     STATE AT THE INSTANT IT IS TAKEN, which is the same guarantee every other
//     term of the projection carries.
//
//   - ⚠ AT THE SEAT, IT OVER-COUNTS BY ONE INJECTION, KNOWINGLY. runIteration
//     calls preIteration at its top, so by the time the loop evaluates the
//     thresholds this turn's injection is already inside s.PendingEst and the
//     queue is already drained. What injection() sizes there is the NEXT turn's
//     line. It is counted anyway: over-counting fires the guard early, which is
//     the safe direction, and the magnitude is one short line — tens of tokens
//     against a max_output term of thousands.
func (s *Session) injection(now time.Time) int {
	parts, _ := injectionParts(s, now)
	return EstimateTokens(injectionLine(parts))
}

// reserve is the close design's Reserve = z_ritual + z_handoff — the tokens
// withheld at window open so the window can afford to close itself.
//
// ⚠ z_ritual IS ZERO HERE AND THAT IS A GAP, NOT A CHOICE. The close design
// sizes it as `CloseReserve × Window`, and CloseReserve is defined nowhere in
// this tree: the close design's line that proposes it is its only occurrence.
// It would live in internal/config, whose values are policy and are not this
// unit's to set. So Reserve is z_handoff alone — HandoffMaxTokens + 768, the
// number thresholdsFor's clamp already uses (the clamp openWindow and
// SwitchModel apply to the handoff threshold) — which is the only value
// re-derivable from this tree today.
//
// ⚠ AND THE RESERVE IS CURRENTLY EXPRESSED IN TWO COORDINATE SYSTEMS AT ONCE:
// as this subtraction, and as thresholdsFor's clamp on the Handoff FRACTION.
// The close design's budget migration deletes that clamp; it has not landed
// and deleting it would move a policy value, so both stand. They do not
// double-reserve — they are read by different instruments (this one by
// tReserve, that one by postIteration's ladder) — but the next unit to touch
// either must know the other exists.
func (e *Engine) reserve(s *Session) int {
	return e.cfg.HandoffMaxTokens + 768
}

// workable is the close design's Workable = Window − Reserve: the part of the
// window that ordinary work may actually spend.
func (e *Engine) workable(s *Session) int {
	return s.Window - e.reserve(s)
}

// projected is Projected(s) = Used + Injection + MaxOutput — what the window
// will hold once the request about to be sent has returned a full-length answer.
//
// ⭐ THE OUTPUT TERM IS s.MaxOutput — THE CONFIGURED CEILING — AND THE CHOICE IS
// READABILITY, NOT BEHAVIOUR. effectiveMaxOutput(s) is the literal integer that
// goes on the wire, and using it here gives the SAME VERDICT for both
// thresholds on every state this tree can reach: measured over 1,627,520 states
// (W ∈ {2000,12000,24000,200000} × MaxOutput ∈ {256,1500,4000,8000} × Reserve ∈
// {768,1968,4768} × Used × Injection), tReserve differs in 0 and tWire in 0.
// MaxOutput is used because a reader can see that `Used + Injection + MaxOutput`
// is a claim about the OUTPUT CAP, and cannot see it through a function whose
// whole job is to clamp that cap so the sum stays under the window.
//
// ⚠ TWO CAVEATS ON THAT EQUIVALENCE, because "identical everywhere" is stronger
// than what was measured:
//   - tWire's equivalence is unconditional.
//   - tReserve's REQUIRES Reserve ≥ wireMargin. Below it the two projections
//     disagree — 42,744 states out of 2,720,160 over Reserve ∈ {0,64,255,256,257},
//     with the smallest disagreeing Reserve at 0 and none at or above 256. It
//     holds on this tree because reserve() is HandoffMaxTokens + 768 ≥ 768, i.e.
//     by a config invariant and not by algebra. Anyone who makes Reserve small
//     must re-measure this line.
func (e *Engine) projected(s *Session, now time.Time) int {
	return s.budget().Used + s.injection(now) + s.MaxOutput
}

// tReserve — WOULD THE NEXT FULL TURN EAT THE CLOSE BUDGET?
//
// Fires when the projection reaches Workable, i.e. while the reserve is still
// whole and there is room for one more full turn AND the close. It is the
// earlier of the two on purpose: a reserve you only notice at its boundary is
// not a reserve. (This is a design decision, option (i). The rejected (ii) —
// dropping the output term, `Used + Injection ≥ Workable` — fires with Hard =
// Reserve exactly, and the very next turn spends up to MaxOutput straight
// through it; on the config a review of the close design measured it also fires
// AFTER tWire, making it dead code. TestTheOutputTermIsWhatMakesTReserveEarly
// is what pins that against the disk.)
func (e *Engine) tReserve(s *Session, now time.Time) bool {
	return e.projected(s, now) >= e.workable(s)
}

// tWire — WOULD THE NEXT FULL TURN NOT FIT AT ALL?
//
// Fires when the projection reaches Window − wireMargin. It is NOT about the
// reserve: on the config a review of the close design measured it fires at 65%
// of the window with all 1968 reserve tokens intact. It fires when the model's
// answer starts being truncated, which is a different claim and gets different
// words.
func (e *Engine) tWire(s *Session, now time.Time) bool {
	return e.projected(s, now) >= s.Window-wireMargin
}

// checkProjection evaluates both thresholds and SIGNALS. That is the whole act:
// no phase change, no queue, no narrowed tool surface — those belong to the
// unit that follows this one.
//
// ⛔ A THRESHOLD THAT FIRES INTO NOTHING IS A MANDATE WITH NO ACTUATOR, and
// this project has shipped that twice. EvThreshold is the actuator: it already
// exists (events.go) and four call sites already use it, so the operator's
// stream and the web UI carry these without a new kind.
//
// Each fires ONCE per window, the way noticeFired/warnFired already do
// (postIteration). The reason is not cosmetic: one Send can issue up to
// MaxToolSteps provider calls, and a per-step event would put eight identical
// lines on the bus for one crossing.
//
// ⛔ IT CALLS tReserve/tWire RATHER THAN RESTATING THEM. The first draft of this
// function inlined both comparisons — and an inlined copy is a second place the
// predicate lives, so a change to tReserve would have left the SHIPPED SIGNAL
// PATH on the old rule while every unit test went on reading the new one. The
// mutation matrix would then have scored a kill on a mutant that survived where
// it mattered.
func (e *Engine) checkProjection(s *Session, now time.Time) {
	p := e.projected(s, now)
	b := s.budget()

	// tReserve first: it is the earlier rung, and on a window that crosses both
	// inside one step the operator should read them in the order they mean.
	if !s.tReserveFired && e.tReserve(s, now) {
		s.tReserveFired = true
		e.publish(EvThreshold, fmt.Sprintf(
			"t_reserve: projected %d of %d workable — one more full turn would eat the close budget",
			p, e.workable(s)),
			e.projectionPayload(s, "t_reserve", p, e.workable(s), b))
	}
	if !s.tWireFired && e.tWire(s, now) {
		s.tWireFired = true
		e.publish(EvThreshold, fmt.Sprintf(
			"t_wire: projected %d of %d — the next full turn would not fit in the window",
			p, s.Window-wireMargin),
			e.projectionPayload(s, "t_wire", p, s.Window-wireMargin, b))
	}
}

// projectionPayload is what an operator needs to audit a firing without
// re-deriving it: every term of the projection, and the limit it was compared
// against. A threshold event that carries only its own name cannot be checked.
func (e *Engine) projectionPayload(s *Session, name string, projected, limit int, b Budget) map[string]any {
	return map[string]any{
		"threshold": name,
		"projected": projected,
		"limit":     limit,
		"used":      b.Used,
		"injection": projected - b.Used - s.MaxOutput,
		"maxoutput": s.MaxOutput,
		"window":    s.Window,
		"reserve":   e.reserve(s),
		"workable":  e.workable(s),
		"hard":      s.Window - b.Used,
		"iter":      s.Iter,
	}
}
