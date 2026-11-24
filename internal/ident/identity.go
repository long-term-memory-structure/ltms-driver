package ident

import "time"

// Identity is what the single-substrate requirement asks for, and it is THREE
// objects with three different lifetimes, not one field with three names:
//
//   - InstallID names THIS INSTALLATION. Issued by the elevated installer,
//     once; survives reboot, upgrade and every handoff; never reused.
//   - Principal is the OS or AD security principal. Issued by the authority;
//     OUTLIVES the installation and can be revoked out from under it.
//   - PID is the kernel's, for one process run, reused aggressively.
//
// ⛔ PID IS NOT IDENTITY AND MUST NOT BECOME ONE. It is carried because the
// single-substrate requirement names it, and its only job is the singleton
// lock. A stale pid names a DIFFERENT process with confidence, which is worse
// than naming nothing: every comparison against it succeeds and is wrong. The
// fence is structural — os.Getpid is reachable from exactly one file in this
// package, claim.go, and TestPIDIsNotIdentity is what keeps that true.
type Identity interface {
	InstallID() UUID       // the single-substrate requirement's "uuid" — names THIS INSTALLATION
	Principal() Principal  // the single-substrate requirement's "AD entity" — the OS security principal
	PID() int              // the single-substrate requirement's "pid" — the LIVENESS CLAIM, not the identity
	Issuer() IssuerInfo    // WHO issued Principal, and the verdict currently in force
	Record() InstallRecord // the root-owned install record, as a DEEP COPY

	// Reverify RE-ASKS the authority and replaces the lease in force with the
	// answer. By the decision to keep the Issuer, it is the ONLY method here
	// that is not a pure reader, and it is not a writer either — it takes no
	// arguments, so nothing can be handed to it. See reverify.go, which is the
	// whole of its reasoning.
	Reverify() (IssuerInfo, error)
}

// installIdentity is the identity of an opened install root. Every field is
// filled at Open from a source outside this process, and NOTHING ON IT IS
// SETTABLE BY THIS PROCESS: there is no path by which the substrate revises who
// it is.
//
// ⚠ ONE FIELD IS MUTABLE AND IT IS NOT AN EXCEPTION TO THAT SENTENCE. The
// decision to keep the Issuer made the cached VERDICT replaceable, and the
// verdict was never this process's to hold: the only value that can ever be
// written into it is what the authority returned to a Verify call this object
// made through the handle Open gave it. The three objects the single-substrate
// requirement names — the InstallID, the Principal and the pid — are as
// immutable as they were. See verdictCell in reverify.go for how the
// mutability is made safe by construction rather than by an argument about
// today's call graph.
type installIdentity struct {
	record InstallRecord
	pid    int

	// authority is THE AUTHORITY HANDLE, KEPT. Open used to call Verify once
	// and throw this away, which is why a revocation after boot was invisible
	// until the next restart. The decision to keep the Issuer, option (a): this
	// object holds it, and it is the ONLY holder — the rejected alternative
	// handed a second copy to internal/session, and two holders are two places
	// a substrate can be asked who it is.
	authority Issuer

	// leaseTTL is the operator's Expectation.LeaseTTL, HELD rather than passed
	// back in at each refresh. A TTL parameter on Reverify would be a time
	// supplied by the caller, and the caller is the party the lease constrains.
	leaseTTL time.Duration

	// verdict is the ONE mutable cell. Never read directly; every accessor
	// below goes through load().
	verdict *verdictCell
}

// InstallID is the root-owned record's, and only ever that.
func (i *installIdentity) InstallID() UUID { return i.record.InstallID }

// Principal returns THE ROOT-OWNED RECORD'S principal — the ruling that
// matters, because Principal has two producers. Issuer.Resolve()'s answer is
// compared against this at Open and a mismatch is fatal there; it never
// becomes the value returned here. Without the ruling, a daemon started under
// the wrong account would classify its own in-process callers as the operator,
// with every check green.
//
// The clone is not decoration: Groups is a slice into the root-owned record.
func (i *installIdentity) Principal() Principal { return i.record.Principal.clone() }

// PID is the running process's, carried for the singleton claim. Nothing in
// this package decides anything by comparing it.
func (i *installIdentity) PID() int { return i.pid }

// Issuer is the metadata plus the lease in force. Every field is a value type,
// so the copy Go makes here is already deep — which is why this accessor has
// no clone and Record() does, and TestIssuerInfoIsAllValueTypes is what keeps
// that true as the struct changes.
//
// ⚠ IT READS THROUGH THE CELL AND CACHES NOTHING. Since the decision to keep
// the Issuer, the lease can be replaced under a running process, so a value
// copied out at construction time would be the boot verdict wearing the current
// one's name — the invisible revocation this whole change exists to remove,
// moved one field along.
func (i *installIdentity) Issuer() IssuerInfo { return i.verdict.load() }

// Record hands out a DEEP COPY of the root-owned install record.
//
// The caller must not be able to reach the record through what it is given:
// internal/server reads Record().Origins as the closed CORS allow-list, and a
// set the substrate can widen is a set the substrate issued. A struct copy
// alone shares the map and both slices, so the copy is made in clone.
func (i *installIdentity) Record() InstallRecord { return i.record.clone() }
