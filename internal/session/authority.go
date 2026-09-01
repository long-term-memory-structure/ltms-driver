package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"driver/internal/dag"
	"driver/internal/ident"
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
// A1 v5 states the rule twice and both times it is conditional: "the refresh
// site is internal/session, at the window boundary — WHERE Live(now) IS FALSE
// the engine calls Verify" (spec.md:455) and "the re-minted Lease written back
// through the same Issuer WHEN Live(now) IS FALSE" (spec.md:867).
//
// ⟹ the TTL is the re-ask interval, and that is what a TTL is for. An eager
// design — Verify on every boundary — would make the TTL price nothing and put
// a network call on the hot path of every window. A nearby contract (C7's,
// justifying the 1h default) contains the sentence "a reachable authority
// re-verifies at every boundary"; that clause is false against the spec, the
// 1h conclusion it supports is not, and the distinction is recorded rather
// than quietly resolved.
//
// The one test that separates the two designs is POSITIVE and it is in
// authority_test.go: with a LIVE lease, crossing a boundary leaves the fake
// issuer's Verify call count UNCHANGED. Everything else here is a refusal, and
// a suite made only of refusals is green over an implementation that refuses
// everything and over the eager design alike.

// ⛔ THREE SENTINELS, NOT ONE, BECAUSE THE THREE REMEDIATIONS DIFFER. An engine
// that refuses because the authority said no and an engine that refuses because
// nobody ever asked are INDISTINGUISHABLE FROM THE OUTCOME — both stop. What
// distinguishes them is which of these came back, and every one of them is
// wrapped with %w at the return site so errors.Is works at the call sites.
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

	// ⛔⛔ ErrNoLease IS NOT A REFUSAL BY AN AUTHORITY AND MUST NEVER BE READ AS
	// ONE. A lease that was never minted is ident.Lease{}: StatusUnset, and a
	// zero ExpiresAt already in the past — so Live(now) is false, this engine
	// stops, and "revocation stops the substrate" would read GREEN because the
	// substrate stopped for a reason with nothing to do with revocation. This
	// is A1 v5's own check-C warning and it is the whole reason there is a
	// third sentinel here rather than two. Its message says the PRODUCER never
	// ran, because that is the fact and it is not inferable from the stop.
	ErrNoLease = errors.New("no authority verdict was ever minted: the producer never ran, " +
		"so this is NOT a refusal by any authority — ident.Open mints the first lease and " +
		"nothing here can mint one")
)

// ErrNoIdentity is a PROGRAMMING error and deliberately NOT one of the three
// sentinels above.
//
// session.New refuses a nil ident.Identity, but New is not the only path that
// builds an Engine in this package's tests, so a nil id is reachable here and
// e.id.Issuer() would panic on it. Folding it into ErrNoLease would be exactly
// the masking shape this project keeps finding: two mechanisms producing one
// observable outcome, and a test that cannot tell which fired. An engine that
// holds no identity and an engine whose authority never answered are different
// faults with different fixes, so they get different errors.
var ErrNoIdentity = errors.New("the engine holds no identity, so no authority can be consulted")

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

	// ONE clock read for both Live calls. §⓪ says "live at the instant it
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

// statusText renders an ident.Status for the refusal record. internal/ident is
// read-only and finished and has no String method on Status, so the rendering
// lives here, in the package that writes the record, and carries the numeric
// value beside the name so a status this switch does not know still lands in
// the record as something an operator can look up.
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
// ⚠ Node.Session IS LEFT EMPTY ON PURPOSE. dag.Store.Append moves
// refs/<session> to the appended node whenever Session is set, and this node is
// not the session's head — the engine's in-memory Head still points at the last
// node of the window that is still open. A record that silently moved a live
// window's head would be a worse trace than none. The session id is carried in
// the payload instead, where it is a fact and not a pointer, and the node is
// still ordered in log.jsonl and still reachable from Walk("").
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
		"session":      session,
		"now":          stamp(e.clock()),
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
		Payload: payload,
	})
	return err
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
