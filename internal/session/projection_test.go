package session

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/config"
	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
	"github.com/long-term-memory-structure/ltms-driver/internal/llm"
	"github.com/long-term-memory-structure/ltms-driver/internal/memory"
	"github.com/long-term-memory-structure/ltms-driver/internal/metrics"
	"github.com/long-term-memory-structure/ltms-driver/internal/tools"
)

// ---------------------------------------------------------------------------
// FIXTURE. authority_test.go's engine cannot run an iteration — its rec and reg
// are nil and account()/Defs() dereference both — and NOTHING IN THIS TREE HAS
// EVER DRIVEN runIteration FROM A TEST:
//
//	$ /usr/bin/grep -rn 'runIteration\|\.Send(' --include='*_test.go' internal/ | wc -l → 0
//
// The seating property is about control flow inside that loop, so the fixture
// has to exist before the property can be asserted at all.
// ---------------------------------------------------------------------------

func projectionEngine(t *testing.T) *Engine {
	t.Helper()
	root := t.TempDir()
	mutable := filepath.Join(root, "var")
	store, err := dag.Open(filepath.Join(mutable, "store"))
	if err != nil {
		t.Fatal(err)
	}
	rec, err := metrics.New(filepath.Join(mutable, "metrics"))
	if err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(mutable, "workspace")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Root: root, StoreDir: filepath.Join(mutable, "store"), Workspace: ws,
		Model: testModel, HandoffMaxTokens: 1200, MaxToolSteps: 8,
		Thresholds: config.Thresholds{Notice: 0.55, Warn: 0.75, Handoff: 0.88},
	}
	return &Engine{
		cfg: cfg, id: &fakeIdentity{}, store: store, rec: rec, reg: &tools.Registry{},
		Bus: NewBus(), base: "TEST FRAME", lineage: "lin-projection-test",
		providers:       map[string]llm.Provider{},
		spendByProvider: map[string]float64{},
		now:             func() time.Time { return t0 },
	}
}

// quietSession is a session whose Injection(s) is EXACTLY ZERO, so that a
// firing point is a closed-form number a mutant can be measured against.
//
// It is quiet by construction and not by luck: the temporal part is suppressed
// by anchoring lastTemporal at the same instant the predicate is evaluated, the
// operator's queue by leaving it empty, and the Notice/Warn bands by fractions
// GREATER THAN ONE — which no pressure can reach, whatever the window.
//
// ⚠ THE FRACTIONS WERE 0.99/0.995/0.999 AND THAT WAS A BUG THE CONTROL CAUGHT.
// On a 2000-token window, Used=1995 is Pressure 0.9975, so the Warn band fired,
// injection stopped being zero, and the closed-form expectations silently moved
// — TestTheGapBetweenTheRungs read a gap of 1679 where the geometry says 1712.
// A "high enough" threshold is a fraction of a window that the fixture varies;
// only a fraction above 1.0 is quiet for every window. This is the fixture
// failing the way the close-design review's own findings describe, and the
// control is why it was visible rather than absorbed into an adjusted
// expectation.
func quietSession(window, maxOut int, now time.Time) *Session {
	return &Session{
		Window: window, MaxOutput: maxOut, Iter: 2, lastTemporal: now,
		Thresholds: config.Thresholds{Notice: 2, Warn: 2, Handoff: 2},
	}
}

// firstFiring binary-searches the smallest Used at which pred is true, and
// returns -1 if it is NEVER true across the window.
//
// ⛔ THE -1 IS THE POINT. A scan that finds no firing must be reported, not
// silently skipped: a threshold test whose population is empty reads green over
// a threshold that never fires at all.
func firstFiring(s *Session, now time.Time, pred func(*Session, time.Time) bool) int {
	set := func(u int) { s.LastPrompt = u; s.LastOutput = 0; s.PendingEst = 0 }
	defer set(0)
	set(s.Window)
	if !pred(s, now) {
		return -1
	}
	lo, hi := 0, s.Window // hi always fires, lo may or may not
	set(lo)
	if pred(s, now) {
		return 0
	}
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		set(mid)
		if pred(s, now) {
			hi = mid
		} else {
			lo = mid
		}
	}
	return hi
}

// ---------------------------------------------------------------------------
// THE SIDE-EFFECT ARM.
// ---------------------------------------------------------------------------

// Injection(s) MUST NOT CALL preIteration. preIteration resets s.lastTemporal,
// DRAINS s.pendingInjections to nil and publishes EvInjection — so a projection
// that sized itself by calling it would eat the operator's queued lines into an
// instrument. Nothing would error; the line would simply never reach the model.
//
// ⛔ An arm that only checked the returned number could not fail on this, so the
// three effects are asserted directly — and the fourth one nobody named
// (s.Peak, which s.budget() advances) is asserted too.
func TestProjectingDoesNotConsumeTheOperatorsQueue(t *testing.T) {
	e := projectionEngine(t)
	now := time.Now()
	anchor := now.Add(-time.Hour) // stale: the temporal part WILL be composed

	s := &Session{
		Window: 12000, MaxOutput: 4000, Iter: 7, lastTemporal: anchor,
		Thresholds: config.Thresholds{Notice: 0.55, Warn: 0.75, Handoff: 0.88},
		LastPrompt: 9000,
	}
	s.pendingInjections = []string{"operator: stop rewriting the fence", "operator: read C11 first"}
	e.cur = s

	ch, cancel := e.Bus.Subscribe(false)
	defer cancel()

	_ = s.budget() // an ordinary read, so Peak is where any reader would leave it
	peakBefore := s.Peak

	withQueue := e.projected(s, now)

	// (1) the queue is intact
	if len(s.pendingInjections) != 2 ||
		s.pendingInjections[0] != "operator: stop rewriting the fence" ||
		s.pendingInjections[1] != "operator: read C11 first" {
		t.Fatalf("the projection ate the operator's queue: %v", s.pendingInjections)
	}
	// (2) the staleness anchor did not move
	if !s.lastTemporal.Equal(anchor) {
		t.Fatalf("the projection reset lastTemporal: %v → %v", anchor, s.lastTemporal)
	}
	// (3) nothing was published
	select {
	case ev := <-ch:
		t.Fatalf("the projection published %q (%q) — a measurement must be silent", ev.Type, ev.Text)
	default:
	}
	// (4) the effect nobody named: budget() advances s.Peak. The projection must
	// not move it beyond where an ordinary read of the same state leaves it.
	if s.Peak != peakBefore {
		t.Fatalf("the projection advanced Peak %v → %v beyond an ordinary budget() read", peakBefore, s.Peak)
	}

	// ⭐ POSITIVE CONTROL. Every assertion above is also true of a projection
	// that IGNORES the queue entirely. Only a number that MOVES when the queue
	// is drained shows the term is really being read.
	s.pendingInjections = nil
	withoutQueue := e.projected(s, now)
	if withQueue <= withoutQueue {
		t.Fatalf("projected %d with two queued lines and %d with none — the injection term is inert, "+
			"so the three assertions above are green over a projection that never reads it",
			withQueue, withoutQueue)
	}
}

// The size must be EXACT, not a bound: it is the same composition preIteration
// runs, over the same session. Two independent methods, and the order matters —
// the size is taken first because preIteration destroys the state it sizes.
func TestInjectionSizeIsExactlyWhatPreIterationEmits(t *testing.T) {
	for _, c := range []struct {
		name    string
		iter    int
		stale   time.Duration
		used    int
		pending []string
	}{
		{"first iteration, nothing queued", 1, 0, 0, nil},
		{"stale clock only", 5, time.Hour, 0, nil},
		{"notice band", 5, 0, 7000, nil},
		{"warn band", 5, 0, 9500, nil},
		{"warn band plus two operator lines", 5, 0, 9500, []string{"line one", "a second line"}},
		{"everything at once", 1, time.Hour, 11000, []string{"drain me"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := projectionEngine(t)
			now := time.Now()
			s := &Session{
				Window: 12000, MaxOutput: 4000, Iter: c.iter, lastTemporal: now.Add(-c.stale),
				Thresholds: config.Thresholds{Notice: 0.55, Warn: 0.75, Handoff: 0.88},
				LastPrompt: c.used,
			}
			s.pendingInjections = append([]string(nil), c.pending...)
			e.cur = s

			want := s.injection(now)
			line := e.preIteration() // the real thing, side effects and all
			got := EstimateTokens(line)
			if want != got {
				t.Fatalf("injection() sized %d, preIteration emitted %d tokens (%q)", want, got, line)
			}
			if len(s.pendingInjections) != 0 {
				t.Fatalf("preIteration did not drain the queue: %v", s.pendingInjections)
			}
		})
	}
}

// The positive control on quietSession. Every expected number in this file is
// computed as if Injection = 0; if the helper stopped being quiet, all of them
// would move together and nothing would say so.
func TestQuietSessionReallyHasZeroInjection(t *testing.T) {
	now := time.Now()
	for _, w := range []int{2000, 12000, 24000, 200000} {
		s := quietSession(w, 1500, now)
		for used := 0; used <= w; used += w/97 + 1 {
			s.LastPrompt = used
			if n := s.injection(now); n != 0 {
				t.Fatalf("window %d, used %d: injection = %d, not 0 — every expected number in this file is wrong",
					w, used, n)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// THE ARM THAT DECIDES THE RULING, AND IT DECIDES AGAINST A MUTANT.
//
// ⚠ An earlier version of this contract asked for "a branch-B state where the
// predicate is FALSE". No such state exists, before the change or after, so
// the arm could not decide anything. The obvious replacement — "at the instant
// tReserve first fires, one more full turn leaves exactly Reserve" — is true
// BY CONSTRUCTION of the predicate and cannot fail either.
//
// What CAN fail is a mutation. These two tables pin the exact firing point of
// each threshold, so:
//
//	MUTANT (ii)  tReserve := Used + Injection >= Workable   (drop the output term)
//	             → fires at Workable, not Workable − MaxOutput. Every row moves.
//	MUTANT swap  tReserve gets the wire margin and tWire the reserve
//	             → the two points exchange places and the ladder inverts.
//
// ---------------------------------------------------------------------------

// The ruling is option (i): BOTH thresholds keep the output term. The output
// term is the whole of the difference between (i) and (ii), and it is worth
// MaxOutput tokens of warning — on the config a review of the close design
// measured, tReserve fires at 6032 under (i) and at 10032 under (ii), by which
// point tWire (7744) has already fired and (ii) is dead code.
//
// ⭐ And on purpose rather than on order: under (i) tReserve fires with
// Hard = MaxOutput + Reserve — room for one more full turn AND the close.
// Under (ii) it fires with Hard = Reserve exactly, and the next turn spends
// straight through it. A reserve you only notice at its boundary is not one.
func TestBothThresholdsCarryTheOutputTerm(t *testing.T) {
	now := time.Now()
	rows := []struct {
		window, maxOut, handoffMax int
		wantReserveAt, wantWireAt  int
	}{
		// the config a review of the close design measured, and the two numbers
		// the record reproduces
		{12000, 4000, 1200, 6032, 7744},
		// the SHIPPED defaults' window and output cap
		{24000, 1500, 1200, 20532, 22244},
		// a small output cap on a small window: the gap narrows, order holds
		{12000, 1500, 1200, 8532, 10244},
		// a large window, to show the numbers are not fitted to one row
		{200000, 8000, 1200, 190032, 191744},
	}
	for _, r := range rows {
		t.Run(fmt.Sprintf("w%d_m%d", r.window, r.maxOut), func(t *testing.T) {
			e := projectionEngine(t)
			e.cfg.HandoffMaxTokens = r.handoffMax
			s := quietSession(r.window, r.maxOut, now)

			reserveAt := firstFiring(s, now, e.tReserve)
			wireAt := firstFiring(s, now, e.tWire)
			if reserveAt < 0 || wireAt < 0 {
				t.Fatalf("a threshold never fires anywhere in the window "+
					"(t_reserve %d, t_wire %d) — an ordering assertion over an empty population is not evidence",
					reserveAt, wireAt)
			}

			// The closed form, stated so the expectation is checkable by eye:
			//   t_reserve at Workable − MaxOutput = Window − Reserve − MaxOutput
			//   t_wire     at Window − wireMargin − MaxOutput
			if reserveAt != r.wantReserveAt {
				t.Errorf("t_reserve fires at Used=%d, want %d "+
					"(Workable %d − MaxOutput %d). Dropping the output term moves it to %d.",
					reserveAt, r.wantReserveAt, e.workable(s), r.maxOut, e.workable(s))
			}
			if wireAt != r.wantWireAt {
				t.Errorf("t_wire fires at Used=%d, want %d (Window %d − %d − MaxOutput %d)",
					wireAt, r.wantWireAt, r.window, wireMargin, r.maxOut)
			}

			// The firing point is a THRESHOLD, not a point: false one token
			// below, true at it and above.
			s.LastPrompt = reserveAt - 1
			if e.tReserve(s, now) {
				t.Errorf("t_reserve already true one token below its firing point %d", reserveAt)
			}
			s.LastPrompt = reserveAt
			if !e.tReserve(s, now) {
				t.Errorf("t_reserve false at its own firing point %d", reserveAt)
			}
		})
	}
}

// The ladder's ORDER is pinned as a geometric identity rather than as an
// inequality, because an inequality survives a mutation that shrinks the gap
// and this does not: the distance between the two rungs is exactly the part of
// the reserve that is not the wire margin.
//
//	t_wire − t_reserve = (Window − wireMargin − MaxOutput) − (Window − Reserve − MaxOutput)
//	                   = Reserve − wireMargin
//
// The MaxOutput term cancels — which is another way of seeing that these are
// one kind of predicate at two margins, and that the margins are the whole of
// the difference between them. Swap the two margins and this goes negative.
func TestTheGapBetweenTheRungsIsTheReserveMinusTheWireMargin(t *testing.T) {
	now := time.Now()
	for _, w := range []int{12000, 24000, 200000} {
		for _, m := range []int{256, 1500, 4000} {
			e := projectionEngine(t)
			s := quietSession(w, m, now)
			reserveAt := firstFiring(s, now, e.tReserve)
			wireAt := firstFiring(s, now, e.tWire)
			if reserveAt < 0 || wireAt < 0 {
				t.Fatalf("w=%d m=%d: a rung never fires (t_reserve %d, t_wire %d)", w, m, reserveAt, wireAt)
			}
			if reserveAt >= wireAt {
				t.Fatalf("w=%d m=%d: t_reserve fires at %d, t_wire at %d — the earlier rung is not earlier, "+
					"so the one that leaves room for a decision is dead code", w, m, reserveAt, wireAt)
			}
			if got, want := wireAt-reserveAt, e.reserve(s)-wireMargin; got != want {
				t.Fatalf("w=%d m=%d: gap %d, want Reserve−wireMargin = %d", w, m, got, want)
			}
		}
	}
}

// Both predicates must be MONOTONE in Used, or "the firing point" is not a
// thing and the binary search above is measuring an artefact.
func TestBothPredicatesAreMonotoneInUsed(t *testing.T) {
	now := time.Now()
	e := projectionEngine(t)
	for _, w := range []int{2000, 12000, 24000} {
		for _, m := range []int{256, 1500, 4000} {
			s := quietSession(w, m, now)
			var lastR, lastW bool
			for used := 0; used <= w; used++ {
				s.LastPrompt = used
				r, wi := e.tReserve(s, now), e.tWire(s, now)
				if lastR && !r {
					t.Fatalf("w=%d m=%d: t_reserve un-fired going from used=%d to %d", w, m, used-1, used)
				}
				if lastW && !wi {
					t.Fatalf("w=%d m=%d: t_wire un-fired going from used=%d to %d", w, m, used-1, used)
				}
				lastR, lastW = r, wi
			}
		}
	}
}

// ---------------------------------------------------------------------------
// THE SEATING ARM.
// ---------------------------------------------------------------------------

type seatCall struct {
	step        int
	usedAtEntry int
	maxTokens   int
	saw         map[string]bool // projection thresholds already on the bus
}

// seatProbe records, AT THE MOMENT EACH REQUEST IS ABOUT TO BE SENT, what the
// event bus already carries. That is the only way to observe an ordering
// between a publish and a send from outside the loop.
type seatProbe struct {
	e     *Engine
	plan  []*llm.Response
	calls []seatCall
}

func (p *seatProbe) Name() string { return "anthropic" }

func (p *seatProbe) Complete(_ context.Context, req llm.Request) (*llm.Response, error) {
	saw := map[string]bool{}
	for _, ev := range p.e.Bus.Recent() {
		if ev.Type != EvThreshold {
			continue
		}
		if d, ok := ev.Data.(map[string]any); ok {
			if name, ok := d["threshold"].(string); ok {
				saw[name] = true
			}
		}
	}
	n := len(p.calls)
	p.calls = append(p.calls, seatCall{
		step: n + 1, usedAtEntry: p.e.cur.budget().Used, maxTokens: req.MaxTokens, saw: saw,
	})
	if n >= len(p.plan) {
		return nil, fmt.Errorf("seatProbe: unplanned call %d", n+1)
	}
	return p.plan[n], nil
}

// A TOOL STEP THAT WOULD TAKE THE WINDOW PAST THE WIRE CEILING IS SIGNALLED
// BEFORE THE SEND, NOT AFTER.
//
// ⚠ AND HERE IS THE GAP, NAMED. The contract's arm says "caught". Nothing is
// caught: the contract rules this unit SIGNALS ONLY — no queue, no closeTools,
// no phase change — so the send goes out regardless. What is assertable, and
// what this test asserts, is the ORDERING that any future interception would
// have to be built on: the signal is on the bus at the instant the offending
// request is handed to the provider, and postIteration has not run. An
// interception arm belongs to the unit that gets an actuator.
//
// The negative control is the first call: the same probe, the same bus, a
// window that has not grown yet, and NO threshold on the bus. Without it this
// test is green over a harness that publishes both thresholds at window open.
func TestTheProjectionFiresBeforeTheSendAndNotAtPostIteration(t *testing.T) {
	e := projectionEngine(t)
	e.cfg.WindowOverride = 12000

	s := &Session{
		ID: "s-seat", Lineage: e.lineage, Ordinal: 1, ModelKey: testModel,
		Window: 12000, MaxOutput: 4000, Iter: 0, StartedAt: t0,
		Thresholds: config.Thresholds{Notice: 0.55, Warn: 0.75, Handoff: 0.88},
		LastPrompt: 1000, // below both rungs (6032 / 7744) — the negative control
		System:     "TEST FRAME",
	}
	s.lastTemporal = time.Now()
	e.cur = s

	call := llm.Block{Type: llm.BlockToolCall, CallID: "c1", Name: "no_such_tool", Input: json.RawMessage(`{}`)}
	probe := &seatProbe{e: e, plan: []*llm.Response{
		// step 1: a tool call, and a prompt count that puts the NEXT request
		// past the wire ceiling. This is the shape the whole seating argument
		// is about — one Send crossing every threshold before postIteration.
		{Blocks: []llm.Block{llm.Text("working"), call}, StopReason: llm.StopToolUse,
			Usage: llm.Usage{InputTokens: 11000, OutputTokens: 200}},
		// step 2: the offending send.
		{Blocks: []llm.Block{llm.Text("done")}, StopReason: llm.StopEnd,
			Usage: llm.Usage{InputTokens: 11400, OutputTokens: 50}},
	}}
	e.providers["anthropic"] = probe

	if _, err := e.runIteration(context.Background(), "go"); err != nil {
		t.Fatalf("runIteration: %v", err)
	}

	if len(probe.calls) != 2 {
		t.Fatalf("the tool-step loop made %d provider calls, want 2 — the seating this test is about "+
			"only exists when one Send issues more than one", len(probe.calls))
	}
	c1, c2 := probe.calls[0], probe.calls[1]

	// NEGATIVE CONTROL: nothing on the bus before the window grew.
	if c1.saw["t_wire"] || c1.saw["t_reserve"] {
		t.Fatalf("step 1 (used=%d, both rungs at 6032/7744) already saw %v — "+
			"the thresholds fire unconditionally and the positive arm below proves nothing",
			c1.usedAtEntry, c1.saw)
	}
	// THE PROPERTY: by the time the request that overruns is handed over, the
	// signal is already published.
	if c2.usedAtEntry < s.Window-wireMargin-s.MaxOutput {
		t.Fatalf("step 2 entered at used=%d, which is below t_wire's firing point %d — "+
			"the test never reached the state it is about",
			c2.usedAtEntry, s.Window-wireMargin-s.MaxOutput)
	}
	if !c2.saw["t_wire"] {
		t.Fatalf("step 2 was sent at used=%d with max_tokens=%d and NO t_wire on the bus — "+
			"the threshold is seated past the send it guards", c2.usedAtEntry, c2.maxTokens)
	}
	if !c2.saw["t_reserve"] {
		t.Fatalf("step 2 was sent at used=%d with no t_reserve on the bus — the earlier rung was skipped",
			c2.usedAtEntry)
	}

	// ⭐ AND THE PROOF THAT THIS IS NOT postIteration'S DOING. postIteration is
	// what sets noticeFired/warnFired, and it is called by Send, not by
	// runIteration. Both still false at used≈11.6k (Pressure 0.96, past all
	// three of its rungs) is a direct measurement that it never ran.
	if s.noticeFired || s.warnFired {
		t.Fatalf("postIteration ran inside runIteration (notice=%v warn=%v) — "+
			"the seating claim this test makes is about the difference between them",
			s.noticeFired, s.warnFired)
	}
	if !s.tReserveFired || !s.tWireFired {
		t.Fatalf("the loop ended with t_reserve=%v t_wire=%v", s.tReserveFired, s.tWireFired)
	}
}

// Each rung signals ONCE per window, the way noticeFired/warnFired already do.
// Eight tool steps in one Send must not put eight identical lines on the bus.
func TestEachRungSignalsOncePerWindow(t *testing.T) {
	e := projectionEngine(t)
	now := time.Now()
	s := quietSession(12000, 4000, now)
	s.LastPrompt = 11000 // past both rungs
	e.cur = s

	ch, cancel := e.Bus.Subscribe(false)
	defer cancel()
	for i := 0; i < 8; i++ {
		e.checkProjection(s, now)
	}

	counts := map[string]int{}
drain:
	for {
		select {
		case ev := <-ch:
			if ev.Type == EvThreshold {
				if d, ok := ev.Data.(map[string]any); ok {
					counts[d["threshold"].(string)]++
				}
			}
		default:
			break drain
		}
	}
	if counts["t_reserve"] != 1 || counts["t_wire"] != 1 {
		t.Fatalf("eight evaluations published %v, want one of each", counts)
	}
}

// ---------------------------------------------------------------------------
// THE ORDER, MEASURED LIVE FROM THE SHIPPED CONFIG.
// ---------------------------------------------------------------------------

// All five rungs, measured through the code's own predicates on a window opened
// from config.Default — no arithmetic re-implemented in the test, and no number
// carried over from a record.
//
// ⚠ It runs with -v to be read. Its ASSERTION is deliberately weak — that all
// five rungs exist and that the two this unit owns are ordered — because the
// ladder's ORDER IS NOT A PROPERTY OF THE DESIGN: it is a function of
// MaxOutput/Window, and that ratio is policy. Pinning today's order would pin a
// config, and the band-order invariant is exactly the invariant that did.
func TestTheFiveRungsMeasuredOnTheShippedConfig(t *testing.T) {
	root := t.TempDir()
	mutable := filepath.Join(root, "var")
	uid, err := ident.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	mr, err := memory.NewRoot(mutable, uid)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default(root)
	cfg.StoreDir = filepath.Join(mutable, "store")
	cfg.Workspace = filepath.Join(mutable, "workspace")
	if err := os.MkdirAll(cfg.Workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := dag.Open(cfg.StoreDir)
	if err != nil {
		t.Fatal(err)
	}
	id := &fakeIdentity{}
	id.setInForce(validLease(t0))
	e := &Engine{
		cfg: cfg, id: id, mem: mr, store: store, Bus: NewBus(),
		base: "TEST FRAME", lineage: "lin-ladder",
		providers:       map[string]llm.Provider{"deepseek": stubProvider{}},
		spendByProvider: map[string]float64{},
		now:             func() time.Time { return t0 },
	}
	s, err := e.openWindow(context.Background(), cfg.Model, "", "", "genesis")
	if err != nil {
		t.Fatalf("openWindow: %v", err)
	}
	now := time.Now()
	s.Iter, s.lastTemporal = 2, now

	pressureRung := func(frac float64) func(*Session, time.Time) bool {
		return func(s *Session, _ time.Time) bool {
			b := s.budget()
			return b.Measured && b.Pressure >= frac
		}
	}
	type rung struct {
		name string
		at   int
	}
	rungs := []rung{
		{"Notice", firstFiring(s, now, pressureRung(s.Thresholds.Notice))},
		{"Warn", firstFiring(s, now, pressureRung(s.Thresholds.Warn))},
		{"Handoff", firstFiring(s, now, pressureRung(s.Thresholds.Handoff))},
		{"t_reserve", firstFiring(s, now, e.tReserve)},
		{"t_wire", firstFiring(s, now, e.tWire)},
	}
	t.Logf("model=%s window=%d max_output=%d handoff_max=%d reserve=%d workable=%d",
		s.ModelKey, s.Window, s.MaxOutput, cfg.HandoffMaxTokens, e.reserve(s), e.workable(s))
	t.Logf("configured fractions: notice=%.3f warn=%.3f handoff=%.3f (openWindow ceiling = %.4f)",
		s.Thresholds.Notice, s.Thresholds.Warn, s.Thresholds.Handoff,
		1.0-float64(cfg.HandoffMaxTokens+768)/float64(s.Window))
	for _, r := range rungs {
		if r.at < 0 {
			t.Fatalf("%s never fires anywhere in a %d-token window — a rung with an empty population",
				r.name, s.Window)
		}
		t.Logf("  %-10s fires at Used = %6d  (%.1f%% of window)", r.name, r.at, 100*float64(r.at)/float64(s.Window))
	}

	// The ONLY ordering this unit owns and can honour whatever the config says.
	var res, wire int
	for _, r := range rungs {
		switch r.name {
		case "t_reserve":
			res = r.at
		case "t_wire":
			wire = r.at
		}
	}
	if res >= wire {
		t.Fatalf("t_reserve %d is not before t_wire %d", res, wire)
	}
}
