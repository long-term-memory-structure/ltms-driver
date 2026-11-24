package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/config"
	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
	"github.com/long-term-memory-structure/ltms-driver/internal/llm"
)

// ---------------------------------------------------------------------------
// THE SEAM UNDER TEST
//
//	No window opens unless the authority's lease is live at the instant it
//	opens; and the only thing that can make a lapsed lease live again is the
//	authority saying so on a fresh call.
//
// ⛔ AND THE ONE ARM THAT SEPARATES THE TWO POSSIBLE DESIGNS IS POSITIVE, not a
// refusal: TestALiveLeaseCrossesTheBoundaryWithoutAskingTheAuthority. Every
// other test in this file is a refusal, and a suite made entirely of refusals
// is green over an implementation that refuses everything AND over the eager
// design (Verify on every boundary) alike. That one test denies both readings,
// and it is the first one below for that reason.
// ---------------------------------------------------------------------------

// PRODUCTION MAGNITUDE, DRIVEN AND NOT WAITED FOR. One hour is the TTL that
// ships. Nothing in this file sleeps: the fake clock is Lease.Live's `now`
// parameter, exactly as ident/reverify_test.go established, because the expiry
// is a value on the lease and every position relative to it is a computed
// time.Time. The elapsed-time arm at the bottom of this file holds that to
// account.
const (
	testTTL   = time.Hour
	testModel = "anthropic:claude-haiku-4-5"
)

// t0 is the instant the first lease was minted. Every clock position in this
// file is expressed relative to it.
var t0 = time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)

// ---------------------------------------------------------------------------
// The instrument, and a positive control on the instrument.
// ---------------------------------------------------------------------------

// fakeIdentity is a DRIVABLE, COUNTING ident.Identity.
//
// The form is internal/server/origin_test.go's fakeIdentity, which cannot be
// imported (Go test files are not importable) and whose Reverify is a permanent
// stub, because the CORS policy it serves never asks the authority. This seam
// does nothing else, so this one differs in the two ways that matter:
//
//   - it is DRIVABLE — the lease in force and the answer the next Reverify
//     returns are both settable, so one engine can be walked through a sequence
//     of authority states without being rebuilt;
//   - it COUNTS — verifyCalls is what makes the lazy refresh measurable at all.
//     Reverify is the only path by which an ident.Identity asks its authority
//     (Issuer() is an accessor over a cached cell and makes no call), so
//     counting Reverify IS counting Verify, and the count is the whole evidence
//     that the refresh is lazy.
//
// ⚠ WHETHER IT CAN ACTUALLY DELIVER TWO DIFFERENT STATES IS NOT ASSUMED. It is
// asserted, in TestTheDoubleItselfDeliversTwoStatesAndCounts, because an
// instrument that collapses its states cannot make two measurements and every
// arm below it would be one arm run twice.
type fakeIdentity struct {
	mu sync.Mutex

	// info is the verdict IN FORCE — what Issuer() hands back for free.
	info ident.IssuerInfo

	// next and nextErr are what the NEXT Reverify installs and returns. They
	// model ident's own contract: Reverify replaces the lease in force with
	// whatever came back, and a REVOCATION comes back with a NIL ERROR.
	next    ident.IssuerInfo
	nextErr error

	verifyCalls int
}

func (f *fakeIdentity) InstallID() ident.UUID      { return ident.UUID{} }
func (f *fakeIdentity) Principal() ident.Principal { return ident.Principal{} }
func (f *fakeIdentity) PID() int                   { return os.Getpid() }
func (f *fakeIdentity) Record() ident.InstallRecord {
	return ident.InstallRecord{Schema: ident.RecordSchema, IssuedBy: "authority_test"}
}

// Issuer is FREE and makes no call, which is the whole reason the lazy design
// can afford to read it at every boundary. It does not touch verifyCalls, and
// that is the property the lazy refresh is measured against: if the engine's
// boundary check only ever reached this method, the count could never move.
func (f *fakeIdentity) Issuer() ident.IssuerInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.info
}

// Reverify is the COUNTED call. It replaces the verdict in force with the
// programmed answer and returns it, the way installIdentity does.
func (f *fakeIdentity) Reverify() (ident.IssuerInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verifyCalls++
	f.info = f.next
	return f.info, f.nextErr
}

func (f *fakeIdentity) setInForce(l ident.Lease) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.info = ident.IssuerInfo{Authority: ident.AuthorityLocal, Ref: "local:test", Selector: "local", Lease: l}
}

// answers programs what the NEXT Reverify will install and return.
func (f *fakeIdentity) answers(l ident.Lease, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next = ident.IssuerInfo{Authority: ident.AuthorityLocal, Ref: "local:test", Selector: "local", Lease: l}
	f.nextErr = err
}

// answersNothing programs the shape a non-installIdentity uses for a path it
// cannot serve: the type's INVALID zero value TOGETHER with an error, so a
// caller that drops the error still cannot proceed.
func (f *fakeIdentity) answersNothing(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next, f.nextErr = ident.IssuerInfo{}, err
}

func (f *fakeIdentity) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.verifyCalls
}

// validLease is the shape ident.Open mints and the shape a StatusValid refresh
// replaces it with: checked now, expiring one TTL later.
func validLease(at time.Time) ident.Lease {
	return ident.Lease{Status: ident.StatusValid, CheckedAt: at, ExpiresAt: at.Add(testTTL), IssuerRef: "local:test"}
}

// revokedLease carries the expiry ident.Reverify gives a revocation: `now`,
// already lapsed at the instant it is written.
func revokedLease(at time.Time) ident.Lease {
	return ident.Lease{Status: ident.StatusRevoked, CheckedAt: at, ExpiresAt: at, IssuerRef: "local:test"}
}

// unreachableLease is what ident produces when the authority could not be
// asked: the status changes and THE EXPIRY DOES NOT MOVE. Only StatusValid
// moves an expiry, which is why an outage buys no time.
func unreachableLease(at, expiry time.Time) ident.Lease {
	return ident.Lease{Status: ident.StatusUnreachable, CheckedAt: at, ExpiresAt: expiry, IssuerRef: "local:test"}
}

// ⛔ A POSITIVE CONTROL ON THE INSTRUMENT, NOT ON THE SUBJECT.
//
// Every arm below is two measurements only if this double can actually deliver
// two different lease states and its counter actually counts. If Issuer()
// returned one frozen value, or if Reverify did not increment, the refusal arms
// and the live arm would all be exercising one state and all of them would
// pass — and the pair would read as evidence of something it never touched.
func TestTheDoubleItselfDeliversTwoStatesAndCounts(t *testing.T) {
	id := &fakeIdentity{}

	// State one: nothing was ever minted. This is ident.Lease{} — the zero
	// value — and it must NOT be live.
	if got := id.Issuer().Lease; got.Status != ident.StatusUnset {
		t.Errorf("a fresh double is not at StatusUnset: %+v", got)
	}
	if id.Issuer().Lease.Live(t0) {
		t.Error("the zero lease reads LIVE out of this double, so the never-minted arm below is not the case it names")
	}

	// State two: a live lease. If this and state one were the same value, the
	// live arm and the refusal arms would be one arm run twice.
	id.setInForce(validLease(t0))
	if !id.Issuer().Lease.Live(t0.Add(time.Minute)) {
		t.Error("a StatusValid lease inside its TTL does not read LIVE out of this double")
	}
	if id.Issuer().Lease.Live(t0.Add(2 * testTTL)) {
		t.Error("a StatusValid lease PAST its expiry still reads live out of this double, so the fake clock moves nothing")
	}

	// State three: a third, distinguishable state, so refusal()'s three
	// outcomes can be told apart at all.
	id.setInForce(revokedLease(t0))
	if id.Issuer().Lease.Status != ident.StatusRevoked {
		t.Error("the double cannot deliver a revocation")
	}

	// The counter. Issuer() is free; Reverify counts.
	before := id.calls()
	for i := 0; i < 3; i++ {
		_ = id.Issuer()
	}
	if id.calls() != before {
		t.Errorf("Issuer() moved the call count from %d to %d — the free read is not free in this double, "+
			"so a count of 0 could never distinguish lazy from eager", before, id.calls())
	}
	id.answers(validLease(t0.Add(testTTL)), nil)
	if _, err := id.Reverify(); err != nil {
		t.Fatalf("Reverify: %v", err)
	}
	if id.calls() != before+1 {
		t.Errorf("Reverify left the call count at %d, want %d — this counter counts nothing", id.calls(), before+1)
	}
	if id.Issuer().Lease.CheckedAt != t0.Add(testTTL) {
		t.Error("Reverify did not replace the verdict in force, so check D below cannot observe an advance")
	}
}

// ---------------------------------------------------------------------------
// The engine fixture.
// ---------------------------------------------------------------------------

// stubProvider exists so a window can actually OPEN. openWindow discards the
// provider and keeps only the catalog's ModelInfo, but e.provider() must not
// fail and must not go to the network for a key. Seeding e.providers directly
// is the whole of it.
type stubProvider struct{}

func (stubProvider) Name() string { return "anthropic" }
func (stubProvider) Complete(context.Context, llm.Request) (*llm.Response, error) {
	return nil, errors.New("stubProvider: no window in this file ever completes a turn")
}

// authorityEngine builds an Engine BY STRUCT LITERAL, the way frame_test.go
// already does, with a real dag.Store on a temp dir and the fake identity.
func authorityEngine(t *testing.T) (*Engine, *fakeIdentity, *dag.Store) {
	t.Helper()
	root := t.TempDir()
	store, err := dag.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	id := &fakeIdentity{}
	cfg := &config.Config{
		Root: root, StoreDir: root, Model: testModel,
		HandoffMaxTokens: 1200,
		Thresholds:       config.Thresholds{Notice: 0.6, Warn: 0.8, Handoff: 0.9},
	}
	e := &Engine{
		cfg: cfg, id: id, store: store, Bus: NewBus(),
		base:            "TEST FRAME",
		lineage:         "lin-authority-test",
		providers:       map[string]llm.Provider{"anthropic": stubProvider{}},
		spendByProvider: map[string]float64{},
		now:             func() time.Time { return t0 },
	}
	return e, id, store
}

// at moves the engine's DECISION clock. It is the only clock this seam has.
func (e *Engine) at(when time.Time) { e.now = func() time.Time { return when } }

// countByType is the store probe. It counts NODES BY TYPE rather than in total,
// which is what the two properties actually are and what a raw total cannot
// express: a refused boundary must append NO session_start, and it must append
// EXACTLY ONE authority_refusal. A single before/after total would have to be
// both unchanged and +1 at once.
func countByType(t *testing.T, s *dag.Store) map[string]int {
	t.Helper()
	nodes, err := s.Walk("")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, n := range nodes {
		out[n.Type]++
	}
	return out
}

// ---------------------------------------------------------------------------
// ⛔⛔ THE ONE TEST THAT SEPARATES THE LAZY DESIGN FROM THE EAGER ONE.
// ---------------------------------------------------------------------------

// A LIVE LEASE CROSSES THE BOUNDARY WITHOUT ASKING THE AUTHORITY.
//
// This is the only POSITIVE assertion in the file and it is the reason the file
// is not evidence-free. A suite of refusals is green over an engine that
// refuses everything; it is ALSO green over the eager design, which re-asks the
// authority at every boundary and would still refuse all the same cases. Only a
// count that DOES NOT MOVE denies both.
//
// The rule is conditional both times it is stated: where Live(now) is FALSE the
// engine calls Verify, and the new lease is written back through the same Issuer
// WHEN Live(now) IS FALSE. The free read happens at
// every boundary; the network call happens only when the lease is not live. The
// TTL is therefore the re-ask interval, and that is what a TTL is for.
//
// ⚠ THE SECOND HALF OF THIS TEST IS NOT DECORATION. "The count did not move" is
// also true of an engine that refused before it got anywhere near the
// authority, so this asserts the window ACTUALLY OPENED — a session came back,
// e.cur is it, and a session_start reached the DAG. Count-unchanged AND
// window-opened together are what only the lazy design satisfies.
func TestALiveLeaseCrossesTheBoundaryWithoutAskingTheAuthority(t *testing.T) {
	e, id, store := authorityEngine(t)
	id.setInForce(validLease(t0))

	// Fifty-nine minutes into a one-hour lease: deep inside the TTL, and one
	// minute from its edge, so this is not passing because the clock never moved.
	e.at(t0.Add(59 * time.Minute))

	// ⛔⛔ THE AUTHORITY IS ARMED WITH A GOOD ANSWER ON PURPOSE, AND THIS LINE IS
	// THE WHOLE SHARPNESS OF THIS TEST. If the fake had nothing programmed, an
	// eager implementation would call Reverify, install the zero lease, and the
	// test would fail on "the boundary refused" — a SECOND PATH to the same red,
	// and one that says nothing about laziness. Armed this way, an eager engine
	// re-verifies, gets a perfectly good lease and OPENS THE WINDOW: every other
	// assertion below passes for it, and the ONLY thing left that can fail is
	// the call count. That is what makes the count the measurement rather than
	// a bystander at somebody else's failure.
	id.answers(validLease(t0.Add(59*time.Minute)), nil)

	before := id.calls()
	s, err := e.openWindow(context.Background(), testModel, "", "", "genesis")
	if err != nil {
		t.Fatalf("a live lease refused the boundary: %v", err)
	}

	if got := id.calls(); got != before {
		t.Errorf("crossing a window boundary on a LIVE lease moved the authority call count from %d to %d.\n"+
			"This is the eager design, and it is not this tree's rule: the engine calls "+
			"Verify only WHERE Live(now) IS FALSE. Under the eager rule the TTL prices "+
			"nothing — a reachable authority is re-asked once per WINDOW instead of once per TTL — and "+
			"every window boundary carries a network call.", before, got)
	}

	// ...and the window really opened, so the count above is not the count of an
	// engine that refuses everything.
	if s == nil {
		t.Fatal("openWindow returned no session and no error")
	}
	if e.cur != s {
		t.Error("the engine's current window is not the session openWindow returned")
	}
	if s.Ordinal != 1 {
		t.Errorf("Ordinal = %d, want 1", s.Ordinal)
	}
	if n := countByType(t, store)[dag.TypeSessionStart]; n != 1 {
		t.Errorf("session_start nodes = %d, want 1 — the window did not really open, so "+
			"'the authority was not asked' is the report of an engine that did nothing", n)
	}
}

// ---------------------------------------------------------------------------
// A check verbatim from the identity design — THE REFRESH SITE.
// ---------------------------------------------------------------------------

// "drive the fake clock past ExpiresAt and assert Verify is called again at the
// next window boundary (the fake counts its calls) and that the stored lease's
// CheckedAt advanced."
//
// This is the other half of the lazy refresh: lazy does not mean never. When
// the lease HAS lapsed, the boundary asks exactly once, and an authority that
// says yes opens the window.
func TestALapsedLeaseIsRefreshedAtTheBoundaryAndTheAuthorityCanRenewIt(t *testing.T) {
	e, id, store := authorityEngine(t)
	id.setInForce(validLease(t0))
	firstCheckedAt := id.Issuer().Lease.CheckedAt

	// Ninety minutes: past the one-hour expiry. Driven, not waited for.
	t1 := t0.Add(90 * time.Minute)
	e.at(t1)
	id.answers(validLease(t1), nil) // the authority still vouches for the principal

	before := id.calls()
	s, err := e.openWindow(context.Background(), testModel, "", "", "genesis")
	if err != nil {
		t.Fatalf("the authority renewed the lease and the boundary still refused: %v", err)
	}
	if s == nil || e.cur != s {
		t.Fatal("the window did not open")
	}
	if got := id.calls(); got != before+1 {
		t.Errorf("authority call count = %d, want %d — a LAPSED lease must be re-asked exactly once "+
			"at the boundary", got, before+1)
	}
	if got := id.Issuer().Lease.CheckedAt; !got.After(firstCheckedAt) {
		t.Errorf("the stored lease's CheckedAt is %v and was %v — it did not advance, so the lease in "+
			"force is the boot verdict wearing the current one's name", got, firstCheckedAt)
	}
	if n := countByType(t, store)[dag.TypeSessionStart]; n != 1 {
		t.Errorf("session_start nodes = %d, want 1", n)
	}
	if n := countByType(t, store)[dag.TypeAuthorityRefusal]; n != 0 {
		t.Errorf("authority_refusal nodes = %d, want 0 — the boundary opened", n)
	}
}

// ---------------------------------------------------------------------------
// THE REFUSAL ARMS. Every one of them asserts the PATH, not the outcome.
// ---------------------------------------------------------------------------

// ⛔ openWindow RETURNING AN ERROR IS NOT THE PROPERTY. It already returns
// errors for a model key that is not in the catalog and for a failed store
// append, so `err != nil` passes when this check never ran and something else
// failed instead. Two mechanisms, one observable outcome, and an assertion that
// cannot tell which fired.
//
// So every refusal arm asserts FOUR things, and refusalArms is the shape they
// share:
//
//	① errors.Is against the RIGHT one of refusal()'s three outcomes — and NOT against
//	   the other two, because "an error came back" is not "this error came back";
//	② no session_start was appended, and exactly one authority_refusal was —
//	   a refused boundary consumes nothing and records itself;
//	③ e.cur is unchanged: SAME POINTER, same Ordinal;
//	④ the authority call count moved by exactly one.
type refusalArm struct {
	name string
	// inForce is the verdict held when the boundary is reached.
	inForce ident.Lease
	// answer and answerErr are what Reverify hands back.
	answer    ident.Lease
	answerErr error
	// zeroAnswer programs the "invalid zero value together with an error" shape
	// instead of a lease, for the identity that has no authority to ask.
	zeroAnswer bool
	want       error
	// notWant are the sentinels this arm must NOT be, named explicitly so the
	// three remediations stay distinguishable at the point of observation.
	notWant []error
	// mustSay is a fragment the operator-facing message is required to carry.
	mustSay string
}

func TestARefusedBoundaryConsumesNothingAndNamesTheRightRemediation(t *testing.T) {
	lapsed := t0.Add(2 * testTTL) // well past the first lease's expiry

	arms := []refusalArm{
		{
			// THE AUTHORITY SAID NO. Remediation: the directory.
			name:    "the authority answered REVOKED",
			inForce: validLease(t0),
			answer:  revokedLease(lapsed),
			want:    ErrAuthorityRevoked,
			notWant: []error{ErrLeaseLapsed, ErrNoLease},
			mustSay: "revoked",
		},
		{
			// ⚠ THE ARM THAT PROVES THE CODE READS Live AND NOT ExpiresAt.
			// StatusRevoked is not live at ANY time — the authority said no,
			// and an expiry still in the future does not outrank that. An
			// implementation that compared now against ExpiresAt would OPEN
			// this window, and every other refusal arm in this file would
			// still pass.
			name:    "REVOKED with an expiry still hours in the future",
			inForce: ident.Lease{Status: ident.StatusRevoked, CheckedAt: t0, ExpiresAt: t0.Add(100 * testTTL), IssuerRef: "local:test"},
			answer:  ident.Lease{Status: ident.StatusRevoked, CheckedAt: t0, ExpiresAt: t0.Add(100 * testTTL), IssuerRef: "local:test"},
			want:    ErrAuthorityRevoked,
			notWant: []error{ErrLeaseLapsed, ErrNoLease},
			mustSay: "revoked",
		},
		{
			// THE AUTHORITY COULD NOT BE ASKED and the last good verdict has
			// run out. ident folds ErrAuthorityUnavailable into
			// StatusUnreachable and DOES NOT MOVE THE EXPIRY, which is why the
			// carried-forward expiry below is still t0+TTL. Remediation: the link.
			name:      "UNREACHABLE, and the last good verdict has lapsed",
			inForce:   validLease(t0),
			answer:    unreachableLease(lapsed, t0.Add(testTTL)),
			answerErr: fmt.Errorf("re-asking the \"local\" authority: %w", errors.New("connection refused")),
			want:      ErrLeaseLapsed,
			notWant:   []error{ErrAuthorityRevoked, ErrNoLease},
			mustSay:   "lapsed",
		},
		{
			// The same status with NO error beside it: the authority answered,
			// and its answer was "unreachable". err == nil is not permission.
			name:    "UNREACHABLE answered with a NIL ERROR — the call succeeded and the answer was not a pass",
			inForce: validLease(t0),
			answer:  unreachableLease(lapsed, t0.Add(testTTL)),
			want:    ErrLeaseLapsed,
			notWant: []error{ErrAuthorityRevoked, ErrNoLease},
			mustSay: "lapsed",
		},
		{
			// ⛔⛔ NOBODY EVER ANSWERED. This is the identity design's revocation
			// check, and it is why there is a third outcome rather than two: an
			// engine that refuses on ident.Lease{} and an engine that refuses
			// on a real revocation are INDISTINGUISHABLE FROM THE OUTCOME —
			// both stop. Reporting this as a refusal by an authority would make
			// "revocation stops the substrate" read GREEN over a substrate that
			// stopped for a reason with nothing to do with revocation.
			name:       "NEVER MINTED — the producer never ran",
			inForce:    ident.Lease{},
			zeroAnswer: true,
			answerErr:  errors.New("fakeIdentity: this identity holds no authority to ask"),
			want:       ErrNoLease,
			notWant:    []error{ErrAuthorityRevoked, ErrLeaseLapsed},
			mustSay:    "producer never ran",
		},
	}

	for _, arm := range arms {
		t.Run(arm.name, func(t *testing.T) {
			e, id, store := authorityEngine(t)

			// A RUNNING substrate: window one is already open on a good lease.
			// This is the case the seam exists for — a revocation biting a
			// process that is already up — and it is what gives assertion ③ a
			// pointer to compare against.
			id.setInForce(validLease(t0))
			e.at(t0.Add(time.Minute))
			first, err := e.openWindow(context.Background(), testModel, "", "", "genesis")
			if err != nil {
				t.Fatalf("setting up a running window: %v", err)
			}

			// Now the authority state this arm is about.
			id.setInForce(arm.inForce)
			if arm.zeroAnswer {
				id.answersNothing(arm.answerErr)
			} else {
				id.answers(arm.answer, arm.answerErr)
			}
			e.at(lapsed)

			beforeNodes := countByType(t, store)
			beforeCalls := id.calls()

			s, err := e.openWindow(context.Background(), testModel, "", "", "auto-open")

			// ① the RIGHT sentinel, and not the other two.
			if !errors.Is(err, arm.want) {
				t.Fatalf("err = %v\nwant errors.Is(err, %v).\n⚠ `err != nil` is NOT the property here: "+
					"openWindow already returns errors for a bad model key and a failed append, so an "+
					"assertion on err alone passes when this check never ran at all.", err, arm.want)
			}
			for _, other := range arm.notWant {
				if errors.Is(err, other) {
					t.Errorf("err also matches %v. refusal()'s three outcomes exist because the three "+
						"remediations differ — the directory, the link, and the producer — and an "+
						"error that matches two of them tells the operator to do two different things.", other)
				}
			}
			if arm.mustSay != "" && !strings.Contains(err.Error(), arm.mustSay) {
				t.Errorf("the operator-facing message does not contain %q:\n%v", arm.mustSay, err)
			}
			if s != nil {
				t.Error("a refused boundary returned a Session")
			}

			// ② nothing was consumed, and the refusal WAS recorded.
			afterNodes := countByType(t, store)
			if afterNodes[dag.TypeSessionStart] != beforeNodes[dag.TypeSessionStart] {
				t.Errorf("session_start nodes went %d -> %d. A refused boundary must leave NO partial "+
					"state: a boundary that half-opened is worse than one that refused.",
					beforeNodes[dag.TypeSessionStart], afterNodes[dag.TypeSessionStart])
			}
			if got := afterNodes[dag.TypeAuthorityRefusal] - beforeNodes[dag.TypeAuthorityRefusal]; got != 1 {
				t.Errorf("authority_refusal nodes moved by %d, want 1. A returned error can be dropped "+
					"by a caller; the trace cannot.", got)
			}

			// ③ e.cur is untouched — same pointer, same ordinal.
			if e.cur != first {
				t.Error("e.cur moved. A refused boundary consumes no ordinal and does not replace the current window")
			}
			if e.cur.Ordinal != first.Ordinal {
				t.Errorf("Ordinal = %d, want %d", e.cur.Ordinal, first.Ordinal)
			}
			if e.cur.Closed {
				t.Error("the refusal SEALED the open window. Refusal is reversible and sealing is not: an " +
					"unreachable authority is usually transient, and a single later Verify would have made " +
					"this context legal again")
			}

			// ④ the authority was asked exactly once.
			if got := id.calls(); got != beforeCalls+1 {
				t.Errorf("authority call count = %d, want %d — a lapsed lease is re-asked exactly once "+
					"per boundary", got, beforeCalls+1)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// THE REFUSAL IS RECORDED, not merely returned.
// ---------------------------------------------------------------------------

// A returned error can be dropped by a caller; the trace cannot. Both channels
// are asserted here, and so is the CONTENT the record has to carry, because a
// node of the right type with an empty payload is a record an operator cannot
// act on.
func TestTheRefusalIsPublishedAndAppendedWithWhatTheOperatorNeeds(t *testing.T) {
	e, id, store := authorityEngine(t)
	id.setInForce(validLease(t0))
	id.answers(revokedLease(t0.Add(2*testTTL)), nil)
	e.at(t0.Add(2 * testTTL))

	if _, err := e.openWindow(context.Background(), testModel, "", "", "handoff:n-abc123"); !errors.Is(err, ErrAuthorityRevoked) {
		t.Fatalf("err = %v, want ErrAuthorityRevoked", err)
	}

	// The DAG node — the offline half.
	nodes, err := store.Walk("")
	if err != nil {
		t.Fatal(err)
	}
	var found *dag.Node
	for i := range nodes {
		if nodes[i].Type == dag.TypeAuthorityRefusal {
			found = &nodes[i]
		}
	}
	if found == nil {
		t.Fatal("no authority_refusal node in the store. dag.TypeNote was considered and rejected " +
			"precisely so that finding this offline is not a substring search through notes")
	}
	// ⛔ THE OLD COMMENT HERE IS DEAD AND THE ARM IT EXPLAINED HAS CHANGED ITS
	// REASON. It read: "Session is deliberately EMPTY: dag.Store.Append moves
	// refs/<session> to the appended node whenever Session is set, and this node
	// is not the session's head. The session id travels in the payload instead."
	// That workaround is gone — Append declares no headship now, Node.Session is
	// an address component only, and recordRefusal sets it.
	//
	// ⚠⚠ AND THE ASSERTION IS STILL "EMPTY", FOR A DIFFERENT REASON ENTIRELY,
	// WHICH IS WHY THE PREMISE IS CHECKED BEFORE IT AND NOT ASSUMED.
	// THIS BOUNDARY IS A GENESIS BOUNDARY: openWindow is called with no window
	// already open, so e.cur is nil, so there is no session for the refusal to
	// belong to and recordRefusal has nothing to put in the field. The record is
	// still complete — lineage, status, sentinel, reason all below — it simply
	// belongs to no session, and that is the truth about it rather than a
	// workaround for a store that would have moved a pointer.
	//
	// ⟹ THIS ARM CANNOT OBSERVE THE CHANGE, and a test whose premise is empty
	// reads green whatever the code does. So the premise is asserted first: if
	// someone later gives this test a live window, e.cur stops being nil, the
	// arm below stops being the right assertion, and THIS line says so instead
	// of the suite quietly passing for a reason that no longer holds. The arm
	// that DOES observe the change — a refusal inside a live window carrying
	// that window's id — is TestTheRefusalBelongsToItsSessionWithoutBecomingIts
	// Head, which drives a window first precisely because this one cannot.
	if e.cur != nil {
		t.Fatalf("this arm's premise has moved: e.cur = %q, so this is no longer a genesis "+
			"boundary and Session is no longer empty for the reason stated above", e.cur.ID)
	}
	if found.Session != "" {
		t.Errorf("the refusal node carries Session=%q at a boundary where no session exists. "+
			"recordRefusal invented an address for a node that belongs to nothing", found.Session)
	}
	if found.Lineage == "" {
		t.Error("the refusal node carries no lineage, so it cannot be placed in the record")
	}
	body := string(found.Payload)
	for _, want := range []string{
		`"status":"StatusRevoked"`,         // WHICH state refused
		`"sentinel":"ErrAuthorityRevoked"`, // which remediation
		`"reason":"handoff:n-abc123"`,      // WHICH boundary, of the three call sites
		`"reverified":true`,                // whether the authority was actually re-asked
		`"checked_at":`,
		`"expires_at":`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the refusal payload does not carry %s:\n%s", want, body)
		}
	}

	// The bus — the live half. EvError is reused rather than given a new kind:
	// a refusal IS an error to every existing consumer of that stream.
	var ev *Event
	for _, e := range e.Bus.Recent() {
		if e.Type == EvError {
			cp := e
			ev = &cp
		}
	}
	if ev == nil {
		t.Fatal("no EvError published for the refusal")
	}
	if !strings.Contains(ev.Text, "revoked") {
		t.Errorf("the published text does not name the refusal: %q", ev.Text)
	}
	data, ok := ev.Data.(map[string]any)
	if !ok {
		t.Fatalf("the published event carries %T, not a map", ev.Data)
	}
	if data["sentinel"] != "ErrAuthorityRevoked" || data["authority_refusal"] != true {
		t.Errorf("the published event does not identify itself as an authority refusal: %+v", data)
	}
}

// ---------------------------------------------------------------------------
// ⛔⛔ THE SEAM: internal/dag × internal/session, joined at head-tracking.
//
//	Node.Session is an ADDRESS COMPONENT ONLY. It answers "which session does
//	this node belong to" and nothing else — no headship, no advance, no
//	pointer semantics.
//
// This is the test the project's rule for seams asks for (a seam test that
// passes against a deliberately broken seam is rejected), and it is written so
// that it
// goes RED against a deliberately broken seam. THE BREAK IT IS AIMED AT LOOKS
// LIKE A REPAIR: putting dag.Store.Append's refs/<session> write back, because
// Store.Head now answers "" for everything. Restore those five lines and arm ③
// fails on the exact hash the write would have stored.
//
// ⚠ AND ARMS ① ② ④ ⑤ WOULD ALL STAY GREEN UNDER THAT BREAK, which is the point
// of naming which arm is the discriminator. With the refs write back in place
// the node still carries its Session, Walk still finds it, the engine's
// in-memory head still does not move, and the payload still has one home for
// the id. Only ③ can tell the two states apart. The others are here because ③
// alone is satisfied by deleting the Session field entirely.
// ---------------------------------------------------------------------------
func TestTheRefusalBelongsToItsSessionWithoutBecomingItsHead(t *testing.T) {
	e, id, store := authorityEngine(t)

	// A RUNNING substrate — window one open on a good lease. The refusal in
	// TestTheRefusalIsPublishedAndAppendedWithWhatTheOperatorNeeds happens at a
	// GENESIS boundary, where e.cur is nil and there is no session for the node
	// to belong to; that arm therefore cannot see this property at all. This
	// test exists because that one cannot.
	id.setInForce(validLease(t0))
	e.at(t0.Add(time.Minute))
	first, err := e.openWindow(context.Background(), testModel, "", "", "genesis")
	if err != nil {
		t.Fatalf("setting up a running window: %v", err)
	}
	headBefore, seqBefore := first.Head, first.Seq
	if headBefore == "" {
		t.Fatal("the window opened with no head; this test has nothing to compare against")
	}

	// The authority revokes, and the next boundary refuses.
	id.setInForce(validLease(t0))
	id.answers(revokedLease(t0.Add(2*testTTL)), nil)
	e.at(t0.Add(2 * testTTL))
	if _, err := e.openWindow(context.Background(), testModel, "", "", "auto-open"); !errors.Is(err, ErrAuthorityRevoked) {
		t.Fatalf("err = %v, want ErrAuthorityRevoked", err)
	}

	var found *dag.Node
	all, err := store.Walk("")
	if err != nil {
		t.Fatal(err)
	}
	for i := range all {
		if all[i].Type == dag.TypeAuthorityRefusal {
			found = &all[i]
		}
	}
	if found == nil {
		t.Fatal("no authority_refusal node in the store")
	}

	// ① THE ADDRESS. The node says which session it belongs to, in the field
	// the store indexes. The workaround that used to force this empty is gone.
	if found.Session != first.ID {
		t.Errorf("the refusal node carries Session=%q, want %q. Node.Session is an address "+
			"component and this node has an address: it belongs to the window whose boundary "+
			"refused to open", found.Session, first.ID)
	}

	// ② WHAT THE ADDRESS BUYS — an observable of the memory design's membership
	// rule. Before this change the refusal was reachable only from Walk(""), so
	// an operator asking "what happened in session S" got a transcript with S's
	// refusals missing. That is the path internal/server takes for ?session=.
	byName, err := store.Walk(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	var reachable bool
	for _, n := range byName {
		if n.Hash == found.Hash {
			reachable = true
		}
	}
	if !reachable {
		t.Errorf("Walk(%q) returned %d nodes and the refusal is not among them. The record exists, "+
			"is ordered in log.jsonl and is reachable from Walk(\"\") — and is unreachable on the "+
			"NAME axis, which is the defect this ruling repairs", first.ID, len(byName))
	}

	// ③ ⛔ THE DISCRIMINATOR — THE ARM THAT GOES RED ON A BROKEN SEAM.
	// Saying "I belong to S" must not move S's pointer. Append is handed bytes
	// and cannot know whether the work continued through this node; it did not.
	storeHead, err := store.Head(first.ID)
	if err != nil {
		t.Fatalf("Store.Head errored over a store that simply holds no head: %v", err)
	}
	if storeHead == found.Hash {
		t.Errorf("refs/%s was moved onto the refusal node (%s). Setting Node.Session declared "+
			"headship as a side effect — the address component moved a pointer, and it moved it "+
			"to a node the engine's own Head does not know about", first.ID, found.Hash[:12])
	}
	if storeHead != "" {
		t.Errorf("Store.Head(%q) = %q, want \"\". Nothing writes refs/ any more, so this store "+
			"knows no session's head; a non-empty answer means some writer declared one",
			first.ID, storeHead)
	}
	// ⚠ AND THE SAME FACT OFF THE DISK, BECAUSE THE TWO ARMS ABOVE BOTH READ
	// THROUGH Store.Head AND ARE THEREFORE ONE WITNESS, NOT TWO. Stub Head to
	// return ("", nil) and both would pass with the refs write fully restored.
	// This arm asks the filesystem instead, so the discriminator does not
	// depend on the implementation of the method it is probing with.
	if _, err := os.Stat(filepath.Join(store.Dir(), "refs", first.ID)); !os.IsNotExist(err) {
		t.Errorf("refs/%s exists on disk (stat err = %v). Some writer declared headship for a "+
			"session whose only new node was a REFUSAL", first.ID, err)
	}

	// ④ AND THE ENGINE DID NOT ADVANCE EITHER. The in-memory head is the real
	// declaration and the only one production reads. A refused boundary opened
	// nothing, so it consumed no position: neither the head nor the sequence.
	if e.cur.Head != headBefore {
		t.Errorf("e.cur.Head moved from %q to %q across a REFUSED boundary", headBefore, e.cur.Head)
	}
	if e.cur.Seq != seqBefore {
		t.Errorf("e.cur.Seq moved from %d to %d across a REFUSED boundary", seqBefore, e.cur.Seq)
	}

	// ⑤ ONE CONTENT-BEARING HOME FOR ONE FACT. The payload's "session" key is
	// deleted. Two homes set from one variable at one instant are read by
	// different parties at different times, and then they can disagree.
	if strings.Contains(string(found.Payload), `"session"`) {
		t.Errorf("the refusal payload still carries a \"session\" key beside Node.Session. "+
			"That is two content-bearing homes for one fact:\n%s", found.Payload)
	}

	// And the reader agrees with the field, on the shape written TODAY.
	if got := RefusalSession(*found); got != first.ID {
		t.Errorf("RefusalSession = %q, want %q, on a node this engine just wrote", got, first.ID)
	}
}

// ---------------------------------------------------------------------------
// ⛔ THE MIGRATION HAZARD, AND IT IS PERMANENT.
//
// Refusal nodes written before this change carry the id in the PAYLOAD and
// carry Node.Session == "". They sit in an append-only, content-addressed log:
// rewriting one changes its hash and every hash downstream of it, so a
// migration that "fixes" them destroys the property the log exists to have.
// There is no date after which a reader may stop handling them.
//
// ⚠ SO THE FENCE IS OVER BOTH SHAPES, IN ONE TEST, AND THE OLD SHAPE IS BUILT
// THE WAY THE OLD CODE BUILT IT rather than described. Both nodes go through a
// real dag.Store, and Verify runs over them at the end: the last arm is that
// verification does NOT treat the old shape as a defect. A verifier that
// flagged an empty Node.Session would be reporting the log's correctness as its
// corruption.
// ---------------------------------------------------------------------------
func TestBothRefusalNodeShapesReadAndNeitherIsADefect(t *testing.T) {
	store, err := dag.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// THE OLD SHAPE, exactly as the pre-change recordRefusal wrote it: the
	// session in the payload, the field empty.
	oldPayload, err := json.Marshal(map[string]any{
		"status": "StatusRevoked", "sentinel": "ErrAuthorityRevoked", "reason": "auto-open",
		"reverified": true, "session": "s-before-the-change",
	})
	if err != nil {
		t.Fatal(err)
	}
	oldNode, err := store.Append(dag.Node{
		Type: dag.TypeAuthorityRefusal, Lineage: "lin-1", Session: "", Payload: oldPayload,
	})
	if err != nil {
		t.Fatal(err)
	}

	// THE NEW SHAPE: the session on the node, no such key in the payload.
	newPayload, err := json.Marshal(map[string]any{
		"status": "StatusRevoked", "sentinel": "ErrAuthorityRevoked", "reason": "auto-open",
		"reverified": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	newNode, err := store.Append(dag.Node{
		Type: dag.TypeAuthorityRefusal, Lineage: "lin-1", Session: "s-after-the-change", Payload: newPayload,
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name string
		node dag.Node
		want string
	}{
		{"the OLD shape — id in the payload, field empty", oldNode, "s-before-the-change"},
		{"the NEW shape — id on the node", newNode, "s-after-the-change"},
		{"neither — a refusal at a genesis boundary belongs to no session, in BOTH shapes",
			dag.Node{Type: dag.TypeAuthorityRefusal, Payload: json.RawMessage(`{"reason":"genesis"}`)}, ""},
		{"an unparseable payload reports UNKNOWN rather than guessing",
			dag.Node{Type: dag.TypeAuthorityRefusal, Payload: json.RawMessage(`{not json`)}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := RefusalSession(c.node); got != c.want {
				t.Errorf("RefusalSession = %q, want %q", got, c.want)
			}
		})
	}

	// ⚠ AND THE OLD SHAPE IS NOT REPORTED AS DAMAGE. Both nodes are in one
	// store and it verifies clean. The old node is also still reachable —
	// Walk("") returns it — which is what it always was; what it is not is
	// reachable from Walk("s-before-the-change"), and that is a fact about the
	// past that no reader can repair and none may call a defect.
	rep, err := store.Verify()
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() {
		t.Fatalf("a store holding one node of each shape failed verification: %+v", rep)
	}
	if rep.Nodes != 2 {
		t.Errorf("verified %d nodes, appended 2", rep.Nodes)
	}
	stale, err := store.Walk("s-before-the-change")
	if err != nil {
		t.Fatal(err)
	}
	if len(stale) != 0 {
		t.Errorf("Walk(%q) returned %d nodes. The old shape carries no Session, so it is "+
			"unreachable on the name axis PERMANENTLY — if this ever returns a node, something "+
			"rewrote an append-only log", "s-before-the-change", len(stale))
	}
}

// A refusal that could not be written down STILL REFUSED. The store error comes
// back JOINED with the sentinel — never the store error alone, and never nil.
//
// ⚠ The ordering is the property: a failure to append is NOT a reason to open
// the window. An engine that opened on a write failure would open on exactly
// the fault that removes the evidence it opened.
func TestAFailureToRecordTheRefusalIsNotAReasonToOpenTheWindow(t *testing.T) {
	e, id, _ := authorityEngine(t)
	e.store = nil // the append cannot succeed
	id.setInForce(validLease(t0))
	id.answers(revokedLease(t0.Add(2*testTTL)), nil)
	e.at(t0.Add(2 * testTTL))

	s, err := e.openWindow(context.Background(), testModel, "", "", "genesis")
	if err == nil {
		t.Fatal("the window opened when the refusal could not be recorded")
	}
	if s != nil {
		t.Error("a refused boundary returned a Session")
	}
	if !errors.Is(err, ErrAuthorityRevoked) {
		t.Errorf("err = %v; the store failure replaced the refusal sentinel instead of joining it. "+
			"A caller matching on the sentinel would read this as an unrelated storage fault", err)
	}
	if !strings.Contains(err.Error(), "could not be recorded") {
		t.Errorf("the joined error does not say the record failed: %v", err)
	}
	if e.cur != nil {
		t.Error("a refused genesis boundary set e.cur")
	}
}

// ---------------------------------------------------------------------------
// THE CLOCK SEAM, and the nil that reaches it.
// ---------------------------------------------------------------------------

// frame_test.go builds &Engine{cfg: ..., base: ..., Bus: ...} by struct literal,
// bypassing New, so e.now is genuinely nil on a construction path that already
// exists and already passes. A clock seam that panics there is a clock seam
// somebody deletes, so the read site falls back to time.Now.
//
// ⚠ AND THE FALLBACK IS ASSERTED TO BE THE WALL CLOCK, not merely asserted not
// to panic: a guard that returned the zero time would also not panic, and it
// would make every lease look expired forever.
func TestANilDecisionClockFallsBackToTheWallClockAndDoesNotPanic(t *testing.T) {
	e, id, _ := authorityEngine(t)
	e.now = nil

	before := time.Now()
	got := e.clock()
	after := time.Now()
	if got.Before(before) || got.After(after) {
		t.Errorf("clock() = %v, outside [%v, %v] — the nil guard does not return the wall clock", got, before, after)
	}

	// And a whole boundary crosses on it. A lease minted against real time is
	// live, so this is the positive arm on the fallback path.
	id.setInForce(validLease(time.Now()))
	s, err := e.openWindow(context.Background(), testModel, "", "", "genesis")
	if err != nil {
		t.Fatalf("a boundary on the nil-clock fallback refused: %v", err)
	}
	if s == nil {
		t.Fatal("no session")
	}
	if id.calls() != 0 {
		t.Errorf("the fallback path asked the authority %d times on a live lease", id.calls())
	}
}

// An engine holding no identity is a PROGRAMMING fault and gets its own error,
// not one of refusal()'s three outcomes.
//
// ⚠ THIS IS THE MASKING SHAPE, REFUSED IN ADVANCE. Routing a nil identity to
// ErrNoLease would give two mechanisms one observable outcome — "the engine was
// built wrong" and "the authority never answered" — and the never-minted arm
// above would then pass over either of them.
func TestAnEngineWithNoIdentityRefusesWithItsOwnError(t *testing.T) {
	e, _, _ := authorityEngine(t)
	e.id = nil

	_, err := e.openWindow(context.Background(), testModel, "", "", "genesis")
	if !errors.Is(err, ErrNoIdentity) {
		t.Fatalf("err = %v, want ErrNoIdentity", err)
	}
	for _, s := range []error{ErrNoLease, ErrLeaseLapsed, ErrAuthorityRevoked} {
		if errors.Is(err, s) {
			t.Errorf("a nil identity also matches %v, so the never-minted arm cannot tell the two apart", s)
		}
	}
}

// ---------------------------------------------------------------------------
// ONE SEAT, THREE CALL SITES.
// ---------------------------------------------------------------------------

// Start, Send and handoff all funnel through openWindow, so the check is
// written once. This is a STRUCTURAL assertion because the behavioural one
// cannot see it: a check written three times behaves identically to a check
// written once, right up to the day two of the three drift apart.
func TestTheCheckHasExactlyOneSeat(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	sites := map[string]int{}
	for _, de := range entries {
		name := de.Name()
		if de.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(b), "e.checkAuthority("); n > 0 {
			sites[name] = n
		}
	}
	if len(sites) != 1 || sites["session.go"] != 1 {
		t.Errorf("checkAuthority is called from %v; want exactly one call, in session.go's openWindow. "+
			"Three call sites funnel through one seat, and adding a second seat is how two of them "+
			"come to disagree", sites)
	}
	// The instrument's own zero: if the probe matched nothing anywhere it would
	// read green over a package that lost the check entirely.
	if len(sites) == 0 {
		t.Fatal("the probe found no call site at all, so it measured nothing")
	}
}

// ---------------------------------------------------------------------------
// THE ELAPSED-TIME ARM. A one-hour TTL is proved by driving a clock, never by
// experiencing one — and a successor who "fixes" a flaky arm by sleeping fails
// here rather than quietly making this file a test nobody runs.
// ---------------------------------------------------------------------------

func TestThisFileDrivesItsClockRatherThanWaitingOnOne(t *testing.T) {
	start := time.Now()
	e, id, _ := authorityEngine(t)
	id.setInForce(validLease(t0))
	e.at(t0.Add(30 * time.Minute))
	if _, err := e.openWindow(context.Background(), testModel, "", "", "genesis"); err != nil {
		t.Fatal(err)
	}
	// two full TTLs crossed, and the wall clock has not moved
	e.at(t0.Add(2 * testTTL))
	id.answers(unreachableLease(t0.Add(2*testTTL), t0.Add(testTTL)), errors.New("connection refused"))
	if _, err := e.openWindow(context.Background(), testModel, "", "", "auto-open"); !errors.Is(err, ErrLeaseLapsed) {
		t.Fatalf("err = %v, want ErrLeaseLapsed", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("this took %v to cross two %v leases. It is supposed to drive a clock, not experience "+
			"one; something in it is waiting", elapsed, testTTL)
	}
}

// ---------------------------------------------------------------------------
// THE REFUSAL VOCABULARY IS TWO — and ErrNoLease is not one of them.
// ---------------------------------------------------------------------------

// TestTheRefusalVocabularyIsTwoAndErrNoLeaseIsNotOneOfThem fences a COUNT that
// authority.go otherwise only claims in a comment.
//
// ⛔ AND IT FENCES THE OTHER HALF TOO: that the reclassification was a
// reclassification. ErrNoLease moved out of the refusal block and into the
// broken-invariant class beside ErrNoIdentity, and NOTHING about which error
// comes back for which lease state moved with it. A change to a declaration
// that quietly changed a verdict would be a deletion wearing a re-class, and
// the sweep below is what tells those two apart: it walks the WHOLE Status
// domain refusal() can be handed and pins every pair.
//
// ⚠ THE SWEEP CARRIES A POPULATION GUARD. A loop over a table asserts nothing
// about the table's completeness, and a sweep that visited four of five states
// passes every assertion inside it and reads exactly like one that visited all
// five.
func TestTheRefusalVocabularyIsTwoAndErrNoLeaseIsNotOneOfThem(t *testing.T) {
	// ① THE VOCABULARY. These two are what an operator can be handed as a
	// refusal by an authority, and they must stay mutually exclusive: an error
	// matching both tells them to fix two different things.
	refusals := []struct {
		name string
		err  error
	}{
		{"ErrAuthorityRevoked", ErrAuthorityRevoked},
		{"ErrLeaseLapsed", ErrLeaseLapsed},
	}
	if len(refusals) != 2 {
		t.Fatalf("this file thinks the refusal vocabulary has %d members", len(refusals))
	}
	for _, a := range refusals {
		for _, b := range refusals {
			if a.name == b.name {
				continue
			}
			if errors.Is(a.err, b.err) {
				t.Errorf("%s matches %s. The two refusal causes exist because the two "+
					"remediations differ — the directory and the link — and an error matching "+
					"both names neither", a.name, b.name)
			}
		}
	}

	// ② ErrNoLease IS NEITHER, IN BOTH DIRECTIONS. It is a broken-invariant
	// report: nobody minted a verdict, which is not something an authority did.
	// Reading it as a refusal is how "revocation stops the substrate" comes to
	// read GREEN over a substrate that stopped because the producer never ran.
	for _, r := range refusals {
		if errors.Is(ErrNoLease, r.err) {
			t.Errorf("ErrNoLease matches %s, so a never-minted lease is reportable as a refusal "+
				"by an authority", r.name)
		}
		if errors.Is(r.err, ErrNoLease) {
			t.Errorf("%s matches ErrNoLease, so a real refusal is reportable as a broken "+
				"invariant", r.name)
		}
	}
	// The other broken invariant is not a refusal either, and not ErrNoLease:
	// "the engine was built wrong" and "the authority never answered" are
	// different faults with different fixes.
	for _, other := range []error{ErrAuthorityRevoked, ErrLeaseLapsed, ErrNoLease} {
		if errors.Is(ErrNoIdentity, other) {
			t.Errorf("ErrNoIdentity matches %v", other)
		}
	}

	// ③ THE CLASSIFICATION IS EXACTLY AS THE LEASE-CHECK CHANGE LEFT IT. Every
	// Status this package can be handed, and the pair refusal() must produce
	// for it. StatusUnset still yields ErrNoLease — the reclassification
	// changed the declaration, the class, the comment and the message, and this
	// line is the one that says it changed nothing else.
	domain := []struct {
		status   ident.Status
		wantErr  error
		wantName string
	}{
		{ident.StatusUnset, ErrNoLease, "ErrNoLease"},
		{ident.StatusRevoked, ErrAuthorityRevoked, "ErrAuthorityRevoked"},
		{ident.StatusUnreachable, ErrLeaseLapsed, "ErrLeaseLapsed"},
		{ident.StatusValid, ErrLeaseLapsed, "ErrLeaseLapsed"},
		{ident.Status(9), ErrLeaseLapsed, "ErrLeaseLapsed"},
	}
	seen := 0
	for _, d := range domain {
		gotErr, gotName := refusal(ident.Lease{Status: d.status})
		seen++
		if !errors.Is(gotErr, d.wantErr) {
			t.Errorf("refusal(%s) = %v, want %v", statusText(d.status), gotErr, d.wantErr)
		}
		if gotName != d.wantName {
			t.Errorf("refusal(%s) named %q, want %q — the error a caller matches on and the "+
				"name an operator reads offline must not drift apart",
				statusText(d.status), gotName, d.wantName)
		}
	}
	if seen != 5 {
		t.Fatalf("the sweep visited %d states, want 5. A sweep that visited nothing passes every "+
			"assertion inside it", seen)
	}

	// ④ THE MESSAGE STILL CARRIES THE FACT, AND NOW CARRIES THE GUARANTEE.
	// "the producer never ran" is the fact and is not inferable from the stop;
	// naming ident.Open is what turns an impossible state handled silently into
	// an invariant violation an operator can act on.
	msg := ErrNoLease.Error()
	for _, must := range []string{"producer never ran", "ident.Open"} {
		if !strings.Contains(msg, must) {
			t.Errorf("ErrNoLease's message does not contain %q:\n%s", must, msg)
		}
	}
}
