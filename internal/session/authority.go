package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// This file is ONE SEAM: internal/ident REPORTS the authority's verdict, and
// internal/session ACTS on it.
//
// ⓪ THE INVARIANT, and everything below is this sentence made mechanical:
//
//	No window opens unless the authority's lease is live at the instant it
//	opens; and the only thing that can make a lapsed lease live again is the
//	authority saying so on a fresh call.
//
// ⛔⛔ THE REFRESH IS LAZY, AND THAT IS THE DESIGN AND NOT AN OPTIMISATION.
// The lease is read FREE at every boundary — Issuer() is an accessor and makes
// no call — and Reverify() is reached ONLY where Live(now) is already false.
// The rule is conditional both times it is stated: the refresh site is
// internal/session, at the window boundary, and WHERE Live(now) IS FALSE the
// engine calls Verify; the re-minted Lease is written back through the same
// Issuer WHEN Live(now) IS FALSE.
//
// ⟹ the TTL is the re-ask interval, and that is what a TTL is for. An eager
// design — Verify on every boundary — would make the TTL price nothing and put
// a network call on the hot path of every window. A nearby contract (the
// lease-TTL change's, justifying the 1h default) contains the sentence "a
// reachable authority re-verifies at every boundary"; that clause is false
// against the spec, the 1h conclusion it supports is not, and the distinction
// is recorded rather than quietly resolved.
//
// The one test that separates the two designs is POSITIVE and it is in
// authority_test.go: with a LIVE lease, crossing a boundary leaves the fake
// issuer's Verify call count UNCHANGED. Everything else here is a refusal, and
// a suite made only of refusals is green over an implementation that refuses
// everything and over the eager design alike.

// ⛔ TWO REFUSAL SENTINELS, NOT ONE, BECAUSE THE TWO REMEDIATIONS DIFFER. An
// engine that refuses because the authority SAID NO and an engine that refuses
// because the authority COULD NOT BE ASKED are INDISTINGUISHABLE FROM THE
// OUTCOME — both stop. What distinguishes them is which of these came back, and
// both are wrapped with %w at the return site so errors.Is works at the call
// sites.
//
// ⚠ THERE WERE THREE HERE AND THERE ARE NOW TWO, AND THAT IS A RECLASSIFICATION
// AND NOT A BEHAVIOUR CHANGE. ErrNoLease sat in this block as "the producer
// never ran", which presented it as a third refusal CAUSE. It is not a cause. A
// never-minted lease is not something an authority did; it is a BROKEN
// INVARIANT, and it has moved to the class below that says so. refusal() still
// returns it for StatusUnset and every existing arm still passes: what changed
// is where it is declared, what class it belongs to, and what its message says.
//
// The vocabulary an operator can be handed AS A REFUSAL is exactly these two,
// and TestTheRefusalVocabularyIsTwoAndErrNoLeaseIsNotOneOfThem fences the count
// rather than leaving it asserted in this comment.
var (
	// ErrAuthorityRevoked — the authority SAID NO. Live() refuses a revoked
	// lease at any time, so an expiry still in the future does not soften this.
	// The remediation is the directory, not the network.
	ErrAuthorityRevoked = errors.New("the authority revoked this install's principal")

	// ErrLeaseLapsed — the authority COULD NOT BE ASKED and the last good
	// verdict has run out. The remediation is the link to the authority. The
	// substrate ran on the last good verdict until it expired, which is what
	// the lease TTL is for; it has now expired.
	ErrLeaseLapsed = errors.New("the authority could not be asked and the last good verdict has lapsed")
)

// ─────────────────────────────────────────────────────────────────────────────
// BROKEN INVARIANTS. Neither of these two reports anything an authority did.
// Each says that a state something upstream GUARANTEES CANNOT OCCUR has
// occurred, and each is declared apart from the refusal vocabulary so that it
// can never be read as one.
// ─────────────────────────────────────────────────────────────────────────────

// ErrNoIdentity is a PROGRAMMING error and deliberately NOT one of the two
// refusal sentinels above.
//
// session.New refuses a nil ident.Identity, but New is not the only path that
// builds an Engine in this package's tests, so a nil id is reachable here and
// e.id.Issuer() would panic on it. Folding it into ErrNoLease would be exactly
// the masking shape this project keeps finding: two mechanisms producing one
// observable outcome, and a test that cannot tell which fired. An engine that
// holds no identity and an engine whose authority never answered are different
// faults with different fixes, so they get different errors.
var ErrNoIdentity = errors.New("the engine holds no identity, so no authority can be consulted")

// ⛔⛔ ErrNoLease IS A BROKEN-INVARIANT REPORT AND NOT A REFUSAL BY AN AUTHORITY.
// It is still RETURNED — refusal() classifies StatusUnset to it, unchanged — and
// it is declared HERE, beside ErrNoIdentity, because what it reports is not
// something the authority said. It is a state that cannot exist, existing.
//
// THE ORIGINAL REASON IT EXISTS STANDS, AND IS WHY IT IS NOT DELETED. A lease
// that was never minted is ident.Lease{}: StatusUnset, and a zero ExpiresAt
// already in the past — so Live(now) is false, this engine stops, and
// "revocation stops the substrate" would read GREEN because the substrate
// stopped for a reason with nothing to do with revocation. That is the identity
// design's own revocation-check warning. Folding it into ErrLeaseLapsed would
// be exactly the masking shape ErrNoIdentity was split out to avoid — it would
// send an operator to fix THE LINK for a producer that never ran.
//
// ⛔ AND ITS PRODUCTION POPULATION IS EMPTY. That is not a defect to be widened
// away and it is not dead code. It is a WITNESS, and a witness has to carry
// three things in the code or be deleted instead. Here they are.
//
// ① THE UPSTREAM FACT THAT MAKES IT UNREACHABLE — and there are TWO, either of
// which alone would empty the population:
//
// ident.Open REFUSES TO MINT a StatusUnset lease. Its verdict switch has no
// arm for it: StatusValid and StatusUnreachable become leases, StatusRevoked
// is a fatal start error, and everything else — StatusUnset included — falls
// to a default returning ErrNoVerdict, in these words: "StatusUnset is
// \"nobody answered\" and it must not be minted into a lease". ⟹ no Identity
// that Open returns carries StatusUnset, at ① or at ⑤.
//
// And ident.Reverify cannot introduce it later either: all four arms of its
// switch assign StatusUnreachable, StatusValid, or the verdict the authority
// actually answered. StatusUnset is never written. ⟹ the post-Reverify lease
// that refusal() classifies cannot carry it either.
//
// ② WHERE THAT FACT IS FENCED, BY TEST NAME:
// TestOpenRefusesAVerdictThatIsNotOne, in internal/ident/open_test.go. It
// hands Open an issuer answering StatusUnset and requires ErrNoVerdict back
// and no claim left on the root. internal/ident was outside the change that
// wrote this: that test is CITED here, never touched.
// ⚠ Cited BY FUNCTION NAME and not by line. Line numbers in this tree move,
// and a witness whose citation rots is a witness nobody can check — which is
// the same failure as having no citation at all.
//
// ③ WHAT WOULD REVIVE IT: an ident.Identity CONSTRUCTED ANYWHERE BUT
// ident.Open. session.New takes the INTERFACE, so nothing in the type system
// requires the Identity an Engine holds to have passed Open's refusal.
//
// That is not hypothetical and it is not a future risk — it is live in this
// repository today. authority_test.go's fakeIdentity and
// internal/server/origin_test.go's both build an Identity by struct literal,
// and the never-minted arm of
// TestARefusedBoundaryConsumesNothingAndNamesTheRightRemediation reaches this
// error through exactly that door. What would revive it in PRODUCTION is the
// same door used once outside a test: a second constructor, a
// restore-a-lease-from-disk path, or an Identity assembled in cmd/ and handed
// to session.New. On the day any of those is written, this error is the thing
// that says so instead of the substrate stopping quietly.
//
// ⟹ AND ITS MESSAGE NAMES WHOSE INVARIANT BROKE. It used to say only that the
// producer never ran, which is true and is where an operator's search stops. It
// now also says that ident.Open GUARANTEES this cannot happen, so that reaching
// it points at the guarantee rather than at the network. An impossible state
// handled silently is an invariant violation reported as a routine error.
var ErrNoLease = errors.New("no authority verdict was ever minted: the producer never ran, " +
	"so this is NOT a refusal by any authority. AND THIS IS A BROKEN INVARIANT, NOT A ROUTINE " +
	"ERROR: ident.Open refuses to mint a StatusUnset lease (its verdict switch returns " +
	"ErrNoVerdict for it) and ident.Reverify never assigns that status, so no Identity that " +
	"came out of ident.Open can produce this. Reaching it means an ident.Identity was built " +
	"somewhere other than ident.Open — fix that, not the authority and not the link")

// clock is the read site of the decision clock, and the ONLY one.
//
// ⚠ THE NIL GUARD IS LOAD-BEARING AND IS NOT DEFENSIVE CLUTTER. frame_test.go
// builds &Engine{cfg: ..., base: ..., Bus: ...} by struct literal, bypassing
// New, so e.now is genuinely nil on a path that already exists and already
// passes. A clock seam that panics on that path is a clock seam somebody
// deletes.
func (e *Engine) clock() time.Time {
	if e.now == nil {
		return time.Now()
	}
	return e.now()
}

// checkAuthority is the window-boundary gate. It returns nil to OPEN and a
// wrapped sentinel to REFUSE, and it is openWindow's first act.
//
// THE WHOLE DECISION, IN ORDER:
//
//	① info := e.id.Issuer()        free, no call, at every boundary
//	② info.Lease.Live(now) → OPEN. Do not call Reverify. Stop here.
//	③ e.id.Reverify()              the network call, reached only from ②'s false arm
//	④ info.Lease.Live(now) → OPEN. The authority renewed it.
//	⑤ otherwise            → REFUSE, and RECORD the refusal.
//
// ⛔ err == nil FROM Reverify IS NOT PERMISSION TO OPEN. A revocation comes
// back from ident with a NIL ERROR — the call succeeded and the answer was no.
// The only thing that opens a window is Live(now), which is why the error from
// Reverify is carried into the record and never consulted as a verdict here.
//
// ⛔ AND THE REFUSAL DOES NOT SEAL AND DOES NOT EXIT. No Close, no session_end,
// no os.Exit: session is a library and cmd/driverd owns process lifetime. An
// unreachable authority is usually transient, and sealing an in-flight window
// on a network fault destroys a context that one later Verify would have made
// legal again — refusal is reversible, sealing is not. A daemon that stays up
// refusing every boundary is also strictly more legible than one that vanished:
// the operator can still read WHY off the status surface, and the substrate is
// genuinely stopped, because iterations, tools and spend all route through a
// window and there is no new window.
func (e *Engine) checkAuthority(reason string) error {
	if e.id == nil {
		return fmt.Errorf("session: refusing to open a window (%s): %w", reason, ErrNoIdentity)
	}

	// ONE clock read for both Live calls. ⓪ says "live at the instant it
	// opens" — one instant, so one reading of it.
	now := e.clock()

	// ① and ② — the free read. Issuer() is an accessor over the verdict cell;
	// it makes no call and costs nothing, which is why it is affordable at
	// EVERY boundary and why the expensive half can be conditional.
	if e.id.Issuer().Lease.Live(now) {
		return nil
	}

	// ③ — the only network call in this package, and it is reached only when
	// the lease in force is already not live. Reverify takes no arguments, so
	// nothing here can hand the authority a verdict to agree with.
	info, rerr := e.id.Reverify()

	// ④ — the authority may have renewed it. Note that this reads Live and not
	// the error: ErrAuthorityUnavailable and ErrNoVerdict are already folded
	// into StatusUnreachable by ident, and a revocation arrives with no error
	// at all.
	if info.Lease.Live(now) {
		return nil
	}

	// ⑤
	return e.refuseBoundary(info, reason, rerr)
}

// refusal names the sentinel for a lease state together with the string the
// record carries for it. One switch produces both, so the error a caller
// matches on and the name an operator reads offline cannot drift apart.
func refusal(l ident.Lease) (error, string) {
	switch l.Status {
	case ident.StatusRevoked:
		return ErrAuthorityRevoked, "ErrAuthorityRevoked"
	case ident.StatusUnset:
		return ErrNoLease, "ErrNoLease"
	default:
		// StatusUnreachable with a lapsed expiry is the case this arm is named
		// for. It also catches a StatusValid lease that is somehow not live
		// (a zero or negative TTL) and any status this package cannot read —
		// both are "the last good verdict has run out", and neither is the
		// authority saying no or the producer never having run. The status
		// itself is in the message and in the record, so the cases stay
		// distinguishable at the point of observation.
		return ErrLeaseLapsed, "ErrLeaseLapsed"
	}
}

// statusText renders an ident.Status for the refusal record. internal/ident was
// outside the change that wrote this and has no String method on Status, so
// the rendering lives here, in the package that writes the record, and carries
// the numeric value beside the name so a status this switch does not know
// still lands in the record as something an operator can look up.
func statusText(s ident.Status) string {
	switch s {
	case ident.StatusUnset:
		return "StatusUnset"
	case ident.StatusValid:
		return "StatusValid"
	case ident.StatusUnreachable:
		return "StatusUnreachable"
	case ident.StatusRevoked:
		return "StatusRevoked"
	default:
		return fmt.Sprintf("Status(%d)", uint8(s))
	}
}

// refuseBoundary is the ACT. It RECORDS the refusal and then returns it.
//
// ⚠ RECORDED, NOT MERELY RETURNED, AND THE ORDER IS LOAD-BEARING. A returned
// error can be dropped by a caller; the trace cannot. So the DAG node is
// appended BEFORE the error goes back, and a failure to append is NOT a reason
// to open the window: the store error comes back JOINED with the refusal
// sentinel, never alone and never as nil. A boundary that could not write down
// why it refused still refused.
func (e *Engine) refuseBoundary(info ident.IssuerInfo, reason string, rerr error) error {
	sentinel, name := refusal(info.Lease)
	l := info.Lease

	err := fmt.Errorf("session: refusing to open a window (%s): %w [status=%s checked_at=%s expires_at=%s]",
		reason, sentinel, statusText(l.Status), stamp(l.CheckedAt), stamp(l.ExpiresAt))

	// The bus first: it is in-process, it cannot fail, and an operator watching
	// the stream should not have to wait on a disk write to see the substrate
	// stop. EvError is reused rather than given a new kind — a refusal IS an
	// error to every existing consumer of that stream.
	e.publish(EvError, err.Error(), map[string]any{
		"authority_refusal": true,
		"sentinel":          name,
		"status":            statusText(l.Status),
		"reason":            reason,
		"reverified":        true,
	})

	if serr := e.recordRefusal(l, reason, name, rerr); serr != nil {
		return errors.Join(err, fmt.Errorf("session: the refusal could not be recorded: %w", serr))
	}
	return err
}

// recordRefusal appends the offline trace of a boundary that did not open.
//
// ⛔ dag.TypeNote WAS CONSIDERED AND REJECTED. It is the generic bucket, and a
// lifecycle refusal an operator has to find offline should not require a
// substring search through notes. The new type is one const in dag's vocabulary
// block, which is the whole of the change to that package.
//
// ⭐ Node.Session IS NOW SET, AND THE WORKAROUND THAT USED TO EMPTY IT IS GONE.
//
// The comment that stood here said the field was left empty on purpose, because
// dag.Store.Append moved refs/<session> to any node whose Session was set — and
// this node is not the session's head. The engine's in-memory Head still points
// at the last node of the window that is still open, and a record that silently
// moved a live window's head would have been a worse trace than none. That was
// true, and the sentence it ended on — the session id goes in the payload,
// "where it is a FACT and NOT A POINTER" — is now the rule for the field itself:
// Node.Session is an address component only. Append declares no headship, so the
// field this node was avoiding is the correct field, and the workaround is
// obsolete rather than merely unnecessary.
//
// ⟹ WHAT THIS BUYS, and it is the point rather than a side effect: the refusal
// is now reachable from Walk(<session>). It used to be reachable only from
// Walk(""), so an operator asking "what happened in session S" was handed a
// transcript with S's refusals missing — including through the HTTP surface,
// which passes ?session= straight into Walk (internal/server/server.go).
//
// ⛔ AND STILL NOT A HEAD, IN EITHER PLACE. The engine does not advance onto it:
// e.cur.Head is not assigned below, and this node's Parents name the head it
// hangs off rather than replacing it. Setting Session says which session the
// refusal belongs to and says nothing else about it.
//
// ⚠ Seq IS LEFT AT ZERO AND IS NOT A POSITION. This node takes no place in the
// session's sequence, because it did not advance the session — so e.cur.Seq is
// neither read nor incremented here. That leaves a node carrying Session S with
// Seq 0 alongside S's own session_start, also Seq 0. Nothing in this repository
// reads Seq (it is written to the index at dag.go and rendered, never keyed on),
// so this is a lie in waiting rather than a live defect — and it is the SAME
// defect as the one this change repairs, one field over: Seq is an address
// component and a position claim at once. Left open on purpose, with the
// trigger that would close it, not fixed here: dag.Node's field set is frozen
// (no field added, none removed, none re-typed).
func (e *Engine) recordRefusal(l ident.Lease, reason, name string, rerr error) error {
	if e.store == nil {
		return errors.New("the engine holds no DAG store")
	}

	// The verdict-call error, if there was one. It is TEXT in the record and
	// never a verdict: ident already folded ErrAuthorityUnavailable and
	// ErrNoVerdict into StatusUnreachable, and the status is the field that
	// decides. This is here so an operator can tell "could not connect" from
	// "answered something that is not a verdict" without re-running anything.
	verifyErr := ""
	if rerr != nil {
		verifyErr = rerr.Error()
	}

	var session, lineage string
	if e.cur != nil {
		session, lineage = e.cur.ID, e.cur.Lineage
	}
	if lineage == "" {
		lineage = e.lineage
	}

	payload, err := json.Marshal(map[string]any{
		"status":     statusText(l.Status),
		"status_num": uint8(l.Status),
		"sentinel":   name,
		"checked_at": stamp(l.CheckedAt),
		"expires_at": stamp(l.ExpiresAt),
		"issuer_ref": l.IssuerRef,
		"reason":     reason,
		// ⚠ reverified is TRUE here and it is not a constant dressed as a
		// field: this node is only ever written from the false arm of the
		// lazy guard, so by construction Reverify HAS been called on every
		// path that reaches it. The field is in the record because an
		// operator reading a refusal offline must be able to tell that the
		// authority was actually re-asked and still said no, rather than
		// that a cached answer was replayed at them.
		"reverified":   true,
		"verify_error": verifyErr,
		// ⛔ THE "session" KEY IS DELETED AND IS NOT COMING BACK. The id now
		// lives on the node, in Node.Session. Writing it here too would be two
		// content-bearing homes for one fact — and after this change they CAN
		// disagree, because they are set from the same variable at one instant
		// but read by different parties at different times. RefusalSession
		// below is the one reader, and it still accepts the old shape off disk.
		"now": stamp(e.clock()),
	})
	if err != nil {
		return err
	}

	var parents []string
	if e.cur != nil && e.cur.Head != "" {
		parents = []string{e.cur.Head}
	}
	_, err = e.store.Append(dag.Node{
		Type: dag.TypeAuthorityRefusal, Parents: parents, Lineage: lineage,
		Session: session, Payload: payload,
	})
	return err
}

// RefusalSession answers "which session does this authority-refusal node belong
// to", and it ACCEPTS BOTH SHAPES FOR THE LIFE OF THE STORE.
//
// ⛔ THE MIGRATION HAZARD IS PERMANENT, AND THAT IS A PROPERTY OF THE LOG AND
// NOT A DEADLINE THAT PASSES. Refusal nodes written before this change carry the
// id in the payload under "session" and carry Node.Session == "". They are in an
// append-only, content-addressed log: rewriting one changes its hash and every
// hash downstream of it, so a migration that "fixes" them destroys the exact
// property the log exists to have. They therefore cannot be corrected, only
// read — and there is no date after which a reader may stop handling them.
//
// ⟹ THE RULE, and it is the whole of it:
//
//	① Node.Session, when non-empty, is the answer. It is the current shape and
//	   it is an address the store itself indexes, so Walk finds the node by it.
//	② otherwise the payload's "session" key, when present and a non-empty
//	   string. This is the pre-change shape.
//	③ otherwise "" — genuinely unknown, which is what a refusal recorded with
//	   no window open looks like in BOTH shapes (recordRefusal leaves session
//	   empty when e.cur is nil, e.g. a refused genesis boundary).
//
// ⚠ ①-BEFORE-② IS NOT ARBITRARY AND IT IS NOT A PREFERENCE FOR THE NEW. No node
// can carry both — this code writes exactly one home and the old code wrote the
// other — so the order can only matter if a node is hand-built or forged. In
// that case the field the STORE indexes must win over a payload key it does not,
// or Walk(S) and this function would return different answers for one node.
//
// ⛔ AND THE OLD SHAPE IS NOT A DEFECT. Verification that treats a node with an
// empty Node.Session as malformed would be reporting the log's correctness as
// its corruption. There is exactly one thing to check about the old shape — that
// it is READABLE — and this function is where that is checked.
func RefusalSession(n dag.Node) string {
	if n.Session != "" {
		return n.Session
	}
	var p struct {
		Session string `json:"session"`
	}
	if err := json.Unmarshal(n.Payload, &p); err != nil {
		// A payload that does not parse is not evidence of anything about the
		// session, so this reports "unknown" rather than guessing. The node's
		// own bytes are still verifiable by dag.Store.Verify, which is the
		// party that owns "is this record intact".
		return ""
	}
	return p.Session
}

// stamp renders a time for the record, and renders the ZERO time as the empty
// string rather than as year 1. A never-minted lease's CheckedAt and ExpiresAt
// are both zero, and "0001-01-01T00:00:00Z" in a record reads as a timestamp
// somebody produced.
func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339Nano)
}
