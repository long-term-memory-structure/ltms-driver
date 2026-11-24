package ident

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// ⛔⛔ THIS FILE IS THE ONE MUTABLE CELL IN THIS PACKAGE, AND THE ONE QUESTION
// THAT REOPENS AFTER Open HAS RETURNED.
//
// A design decision of 2026-09-01, option (a): installIdentity KEEPS the
// Issuer, and Identity grows ONE method. ONE HOLDER OF THE AUTHORITY HANDLE.
//
// The gap it closes, stated as it was measured: Open called Verify once, stored
// the verdict, and DISCARDED THE INTERFACE. So the lease was minted at boot and
// never refreshed, and StatusRevoked after boot was invisible until the next
// restart — the authority could say no and nothing in the process could hear
// it. The specification said the engine calls Verify "through the Issuer Open
// is holding"; nothing was holding it.
//
// The rejected alternative was to pass the Issuer separately into session.New.
// It needed no change here, and that was the only thing in its favour: it
// creates a SECOND HOLDER OF THE AUTHORITY HANDLE outside the package that owns
// it, and two holders are two places a substrate can be asked who it is.

// verdictCell is the ONE mutable cell in this package, and it exists so that
// the mutability the decision to keep the Issuer introduces is safe BY
// CONSTRUCTION rather than by an argument about today's call graph.
//
// ★ THE ARGUMENT THAT IS DELIBERATELY NOT RELIED ON. Measured honestly, there
// is no data race today: the field the refresh writes (the Lease) and the field
// internal/server reads on every HTTP request (the record, through
// Identity.Record()) are distinct, and the engine serialises windows under one
// lock. That is a true statement about the call graph AS IT IS TODAY, and it
// stops being true the moment anything exposes the lease over HTTP — which a
// health or status route would do naturally, without anyone thinking of it as a
// concurrency change. A property that holds because of what nobody has written
// yet is not a property.
//
// So the state is behind a type with NO exported surface and exactly TWO
// operations, and every reader in the package goes through load():
//
//   - mu guards the CELL. Readers take it shared; the write takes it
//     exclusively and holds it for the duration of one struct assignment.
//   - ask serialises REFRESHES AGAINST ONE ANOTHER and is held ACROSS the
//     authority call. It is a second lock rather than a wider scope on the
//     first for two independent reasons, and both are load-bearing:
//     ① a reader must never wait on a network round-trip to a directory
//     service — the HTTP path reads this identity per request;
//     ② without it, two refreshes may interleave so that an OLDER verdict is
//     written after a NEWER one, which would resurrect a revoked lease. That
//     is not a data race and -race cannot see it, so it is closed by
//     construction here and asserted separately by a test that measures how
//     many refreshes are ever in flight at once.
//
// ⚠ LOCK ORDER: ask, then mu. Never the reverse. Readers take mu alone, so no
// reader can be behind a refresher's ask.
type verdictCell struct {
	ask sync.Mutex

	mu sync.RWMutex
	// inForce is the verdict currently in force, and this is the ONLY file in
	// the package that names it — TestTheVerdictCellIsSealed is the fence.
	// Every other access is load() or replaceLease().
	inForce IssuerInfo
}

// newVerdictCell seats the IssuerInfo Open established. It returns a POINTER:
// a verdictCell contains locks, so a value copy of it after first use would be
// a second cell wearing the first one's name.
func newVerdictCell(info IssuerInfo) *verdictCell {
	return &verdictCell{inForce: info}
}

// load hands back the verdict in force.
//
// The copy Go makes here is already deep: every field of IssuerInfo and of the
// Lease inside it is a value type. That is why this accessor has no clone and
// Record() does, and it is checked by TestIssuerInfoIsAllValueTypes rather than
// assumed — a reference type added to IssuerInfo later would make this copy
// share state with the cell, silently.
func (c *verdictCell) load() IssuerInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.inForce
}

// replaceLease writes the fresh verdict and returns the whole IssuerInfo now in
// force.
//
// ⛔ IT REPLACES THE LEASE AND NOTHING ELSE. Authority, Ref and Selector are the
// root-owned record's and the operator's; they are not the authority's answer to
// a Verify call, and a refresh that carried them would be a change of sovereign
// disguised as a heartbeat. The single assignment below is the whole of that
// guarantee, and it is why this method takes a Lease rather than an IssuerInfo.
func (c *verdictCell) replaceLease(l Lease) IssuerInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.inForce.Lease = l
	return c.inForce
}

// Reverify RE-ASKS THE AUTHORITY that issued this install's principal whether
// it still vouches for it, and replaces the lease in force with the answer.
//
// ★ THE NAME, AND WHAT WAS REJECTED. "RefreshLease" and "Renew" were the
// obvious spellings and both name an OUTCOME — a lease that came back good.
// This method is a QUESTION, and StatusRevoked is one of its answers; a name
// that promises a renewal would read as a guarantee at every call site that
// ever ignores the return value. Reverify names the ACT (Issuer.Verify, again,
// through the same handle) and promises nothing about the verdict.
//
// ⛔⛔ IT TAKES NO ARGUMENTS, AND THAT IS THE WHOLE OF PROPERTY 1. A refresh
// that accepted a Lease, a Status or a time would be a method by which THE
// SUBSTRATE MANUFACTURES ITS OWN FAVOURABLE ANSWER — the same defect as a Mint
// on the Issuer interface, one type down, and this package exists to make it
// impossible. Issuer has no Mint, Create or Set (TestIssuerHasNoMintingMethod);
// this method is not allowed to become one, and a method with no parameters
// cannot be handed a verdict by anybody. The TTL it needs is HELD from Open for
// exactly this reason: a TTL parameter would be a time from the caller, and the
// caller is the party the lease constrains.
//
// ⛔ IT REPORTS THE VERDICT AND DOES NOT ACT ON IT. Open treats StatusRevoked
// as a fatal start error because STARTING is Open's decision. Stopping a
// RUNNING engine is internal/session's, at the window boundary, and that is the
// lease-check change's work, with a different clock. So a revocation comes back here
// as a value with a nil error — the call SUCCEEDED, and the answer was no —
// and nothing in this file logs fatally, panics, or stops anything.
//
// ⛔ IT RE-ASKS THE SAME AUTHORITY. Two halves, both structural:
//   - the handle is the one Open was given, never a fresh NewIssuer(selector).
//   - the fresh lease is stamped with the Ref ALREADY IN FORCE, and this file
//     does not call issuerRef. Re-deriving it would read os.Hostname() again,
//     so a machine renamed since boot would mint a lease under a DIFFERENT
//     authority reference and every stored lease would be discarded — a change
//     of sovereign disguised as a heartbeat. TestOnlyOneFileDerivesTheAuthorityReference
//     is the fence, because the outcome test cannot see it: on a host whose
//     name has not changed, a re-derivation returns the identical string.
//
// ⛔ A FAILURE TO REACH THE AUTHORITY IS StatusUnreachable, NEVER StatusValid.
// The TTL prices it from there — that is what Expectation.LeaseTTL is for — and
// how many consecutive unreachable windows the engine will tolerate is a
// decision, so it belongs to the party that acts. Not here.
//
// ⛔⛔ AND ONLY StatusValid MOVES THE EXPIRY. This is the whole of the lease-TTL
// change, and it was a live defect: the fresh lease used to be built with
// ExpiresAt = now+TTL BEFORE the switch, so every branch inherited a full new
// expiry — including all three that end in StatusUnreachable. Since Lease.Live
// puts StatusValid and StatusUnreachable on the SAME arm, an authority that
// could not be reached was live forever: each refresh pushed the expiry out by
// another TTL, and StatusUnreachable was behaviourally identical to
// StatusValid. The TTL priced nothing, and the two comments that say otherwise
// — Live's "the difference the TTL exists to price" and the default branch's
// "it is never widened into a pass" — were both correct as design and both
// defeated by this function.
//
// So the expiry a refresh carries is THE ONE ALREADY IN FORCE, and exactly one
// line below moves it. "How many unreachable windows are tolerated" therefore
// has no count and never needed one: the threshold is the existing lease's
// expiry, and the substrate runs on the LAST GOOD VERDICT until it lapses.
//
// ⚠ ONE IMPLICATION OF THAT SENTENCE IS NOT OPTIONAL, and it is handled below
// rather than left to the reader: the last verdict in force may be a
// StatusRevoked one, and revoked leases still carry a future ExpiresAt. Carried
// forward unexamined, an outage arriving one minute after a revocation would
// re-enter through the Unreachable arm and make Live() TRUE again — a
// revocation un-said by a network fault. "Revoked is dead immediately" would
// then be false in the file that claims it.
//
// ⚠ A Status this package cannot read as a verdict is treated the same way, and
// the reasoning is Open's own: "StatusUnset is nobody answered". A verdict that
// is not one is not an answer, so it is not a pass; it comes back as
// StatusUnreachable WITH ErrNoVerdict, which is a different sentinel from
// ErrAuthorityUnavailable so that a call site can still tell "the authority
// could not be asked" from "the authority answered something that is not a
// verdict". The alternative — leaving the lease untouched — was rejected
// because it makes a refresh that failed indistinguishable from one that was
// never called, at a call site that only reads Status.
func (i *installIdentity) Reverify() (IssuerInfo, error) {
	// Held ACROSS the authority call: two refreshes must not interleave, or an
	// older verdict can land after a newer one. Readers never take this.
	i.verdict.ask.Lock()
	defer i.verdict.ask.Unlock()

	// One read, under ask, of the two immutable fields the fresh lease and its
	// error messages need. They cannot change — only the Lease is writable —
	// but reading them once keeps this function to a single view of the cell.
	held := i.verdict.load()

	// ⚠ THE PRINCIPAL IS CLONED BEFORE IT CROSSES THE SEAM. Principal.Groups is
	// a slice into the ROOT-OWNED record, and the Issuer is a party outside
	// this package: handing it the live slice would let an authority client
	// write the group list that internal/perm reads to decide who the operator
	// is. Record() hands out a deep copy for exactly this reason, and the seam
	// that leaves the package is the same seam.
	status, verifyErr := i.authority.Verify(context.Background(), i.record.Principal.clone())

	now := time.Now()

	// THE EXPIRY IN FORCE, carried forward. Every branch below starts from the
	// expiry the lease already had; the StatusValid case is the ONLY one that
	// replaces it.
	//
	// The revoked case is the implication named above: a lease the authority
	// said no to keeps a future ExpiresAt, and nothing reads it while the status
	// is StatusRevoked, because Live refuses that status outright. The instant a
	// later refresh changes the status to StatusUnreachable, that dead expiry
	// would become a live one. So a revocation carries forward an expiry of
	// `now` — already lapsed at the instant it is written, and NOT the zero
	// time, so the "this is just the zero lease" control that every negative
	// assertion in this package leans on still discriminates.
	inForce := held.Lease.ExpiresAt
	if held.Lease.Status == StatusRevoked {
		inForce = now
	}

	fresh := Lease{
		CheckedAt: now,
		ExpiresAt: inForce,
		IssuerRef: held.Ref,
	}

	switch {
	case verifyErr != nil:
		fresh.Status = StatusUnreachable
		return i.verdict.replaceLease(fresh), fmt.Errorf(
			"%w: re-asking the %q authority to verify %q: %w",
			ErrAuthorityUnavailable, held.Selector, i.record.Principal.Name, verifyErr)

	case status == StatusValid:
		// ⛔⛔ THE ONE LINE IN THIS PACKAGE THAT MOVES AN EXPIRY AFTER Open, and
		// it is reached only when the authority said YES on this call. A TTL
		// spent on any other answer is a TTL that prices nothing.
		fresh.Status = StatusValid
		fresh.ExpiresAt = now.Add(i.leaseTTL)
		return i.verdict.replaceLease(fresh), nil

	case status == StatusUnreachable, status == StatusRevoked:
		// Both are verdicts and both are reported. Revoked is not an error
		// here: the call succeeded and the answer was no. Neither moves the
		// expiry — an authority that could not be asked buys no time, and one
		// that said no is not live at any time.
		fresh.Status = status
		return i.verdict.replaceLease(fresh), nil

	default:
		fresh.Status = StatusUnreachable
		return i.verdict.replaceLease(fresh), fmt.Errorf(
			"%w: the %q authority returned Status(%d), which is not a verdict. It is held as "+
				"StatusUnreachable and the lease TTL prices it; it is never widened into a pass",
			ErrNoVerdict, held.Selector, uint8(status))
	}
}
