package ident

import (
	"context"
	"fmt"
	"os"
	"time"
)

// Expectation is what the SUBSTRATE-SIDE configuration — driver.json's
// identity block — CLAIMS about this install.
//
// It is PASSED IN rather than read, so internal/ident acquires no internal
// import and stays a leaf. That is the same device that keeps
// VerifyOwnedBySameAuthority taking a path, and it is why cmd/driverd
// assembles this value: a config.Config method returning an ident type would
// give internal/config an internal import and turn the leaf claim false.
//
// ⛔ IT IS A CLAIM, NOT A SOURCE. Open compares it against the root-owned
// record and THE ROOT-OWNED RECORD WINS. A disagreement is a fatal start
// error, never a merge and never a default — the file the operator can write
// does not get to name who this process is.
type Expectation struct {
	PrincipalName string        // driver.json identity.principal_name
	Selector      string        // driver.json identity.issuer — "local" | "ad"
	LeaseTTL      time.Duration // driver.json identity.lease_ttl, for StatusUnreachable
}

// Open loads the install record, takes the singleton claim on this root, and
// establishes the identity this process runs under.
//
// ⛔⛔ IT NEVER ISSUES AN IDENTITY. A missing install record is a fatal start
// error naming the installer, not a cue to mint one. This is the package's
// whole thesis: an identity that is HELD has to be believed, and there is
// nobody to disbelieve a process that named itself; an identity that is ISSUED
// moves accountability to a party with exposure, who can say no. There is no
// path from here to NewUUID, and TestOpenNeverIssuesAnIdentity asserts that
// structurally rather than hoping.
//
// The Issuer is a PARAMETER and not a lookup inside this function. That is
// deliberate and it is the one signature the specification changed: the
// integration test for revocation runs against a FAKE issuer, and a fake this
// function constructs from a string is not a fake, it is a build tag.
//
// What it does with the Issuer, in order and exactly once each:
//
//	① Resolve — who this process is RUNNING AS — compared against the
//	  root-owned record on Authority, Name and ID. A mismatch is fatal and
//	  names both sources. Every ACL argument in this system is a statement
//	  about the uid the daemon actually runs as; if that uid is not the
//	  record's, every fence points at the wrong account and every file-mode
//	  check still reads green, because each tests a FILE's mode rather than
//	  the PROCESS's identity.
//	② Verify — and MINT THE FIRST LEASE from the verdict. StatusRevoked is a
//	  fatal start error, not a degraded mode.
//	③ store the lease at IssuerInfo.Lease and persist it to var/lease.json.
//
// ⛔ AND IT KEEPS THE Issuer. The handle is what Identity.Reverify
// re-asks, so that a revocation can reach a RUNNING substrate rather than
// waiting for the next restart. Open still asks exactly once; the second and
// every later question is Reverify's, and calling it is internal/session's
// decision at the window boundary, not this function's.
//
// On any failure after the claim is taken, the claim is RELEASED. A root left
// locked by a start that did not finish is a root nobody can start.
func Open(root string, exp Expectation, iss Issuer) (Identity, Claim, error) {
	if iss == nil {
		return nil, nil, fmt.Errorf("%w: Open was passed a nil Issuer, so there is no authority "+
			"to ask and nothing to be issued by", ErrNoIssuer)
	}
	if err := exp.validate(); err != nil {
		return nil, nil, err
	}
	if err := requireInstalledDir(MutableDir(root)); err != nil {
		return nil, nil, err
	}

	rec, err := loadInstallRecord(root)
	if err != nil {
		return nil, nil, err
	}
	if err := agreeWithRecord(root, exp, rec); err != nil {
		return nil, nil, err
	}

	ref, err := issuerRef(rec.Principal.Authority)
	if err != nil {
		return nil, nil, err
	}
	info := IssuerInfo{Authority: rec.Principal.Authority, Ref: ref, Selector: exp.Selector}

	// The identity design: "Open loads the install record and TAKES THE
	// SINGLETON CLAIM on this root." The claim comes after the record because a
	// root with no record is not a root this process may lock, and before the
	// authority calls because two processes must not be interrogating one
	// authority about one root.
	claim, err := takeClaim(root, rec.InstallID)
	if err != nil {
		return nil, nil, err
	}
	release := func(cause error) (Identity, Claim, error) {
		if relErr := claim.Release(); relErr != nil {
			return nil, nil, fmt.Errorf("%w (and the claim could not be released: %v)", cause, relErr)
		}
		return nil, nil, cause
	}

	ctx := context.Background()

	// ① Resolve, ONCE.
	resolved, err := iss.Resolve(ctx)
	if err != nil {
		// TWO %w verbs: a caller must be able to match the class
		// (ErrAuthorityUnavailable) and the authority client's own sentinel —
		// "the AD integration is missing" and "the local account lookup is
		// missing" are different facts at every call site.
		return release(fmt.Errorf("%w: asking the %q authority who this process is running as: %w",
			ErrAuthorityUnavailable, exp.Selector, err))
	}
	if err := agreeWithResolved(root, rec, resolved); err != nil {
		return release(err)
	}

	// ② Verify, ONCE, and mint the FIRST lease.
	//
	// ⚠ THE PRINCIPAL IS CLONED BEFORE IT CROSSES THE SEAM, and this was found
	// by the refresh's own hostile-issuer test rather than reasoned out here.
	// Principal.Groups is a slice, and the record it points into is the one
	// this function is about to hand to the rest of the process: an Issuer —
	// a party outside this package, on the seam whose whole point is that it
	// may be an AD client nobody here wrote — that writes to the Principal it
	// is handed rewrites the ROOT-OWNED record IN MEMORY, after
	// agreeWithResolved has already compared it and found it good. Groups is
	// the field the operator decision is made from. Record() hands out a deep
	// copy for exactly this reason; the seam that LEAVES the package is the
	// same seam.
	status, err := iss.Verify(ctx, rec.Principal.clone())
	if err != nil {
		return release(fmt.Errorf("%w: asking the %q authority to verify %q: %w",
			ErrAuthorityUnavailable, exp.Selector, rec.Principal.Name, err))
	}
	switch status {
	case StatusRevoked:
		return release(fmt.Errorf("%w: the %q authority has revoked %q. This is a fatal start "+
			"error and not a degraded mode: the account this install runs as no longer exists to "+
			"the party that issued it", ErrRevoked, exp.Selector, rec.Principal.Name))
	case StatusValid, StatusUnreachable:
		// Both are leases. Unreachable is one the TTL will run out on.
	default:
		return release(fmt.Errorf("%w: the %q authority returned Status(%d), which is not a "+
			"verdict. StatusUnset is \"nobody answered\" and it must not be minted into a lease",
			ErrNoVerdict, exp.Selector, uint8(status)))
	}

	now := time.Now()
	info.Lease = Lease{
		Status:    status,
		CheckedAt: now,
		ExpiresAt: now.Add(exp.LeaseTTL),
		IssuerRef: info.Ref,
	}

	// ③ Persist. A lease that lives only in memory is a lease no restart can
	// be held to.
	if err := storeLease(root, info.Lease); err != nil {
		return release(err)
	}

	// The pid is READ FROM THE CLAIM rather than asked for a second time.
	// Identity.PID() and Claim.Holder()'s pid are one fact, and a second call
	// to os.Getpid would be a second content-bearing copy of it — two places
	// that can disagree, over the number whose only job is the singleton.
	//
	// ⛔ AND THE Issuer IS KEPT. This line used to end the handle's life:
	// Open called Verify once and dropped the interface, so the lease was
	// minted at boot and never refreshed and a revocation after boot was
	// invisible until the next restart. The TTL is kept beside it because the
	// refresh must not be handed one. Identity.Reverify is the surface; nothing
	// in this package calls it, because acting on a verdict is not this
	// package's decision.
	return &installIdentity{
		record:    rec,
		pid:       claim.holder.PID,
		authority: iss,
		leaseTTL:  exp.LeaseTTL,
		verdict:   newVerdictCell(info),
	}, claim, nil
}

// validate refuses an Expectation that cannot decide anything.
//
// ★ THE TTL ARM IS THE ONE THAT MATTERS. A zero LeaseTTL mints a lease whose
// ExpiresAt equals its CheckedAt — dead the instant it is created — so
// Live(now) is false forever and the substrate stops for a reason that has
// nothing to do with the authority. Every negative assertion about revocation
// would pass over it. A producer whose output is empty is the failure this
// validation exists to make loud.
//
// ⚠ WHAT A ZERO TTL MEANS HERE CHANGED WITH THE LEASE-TTL CHANGE, AND THIS ARM
// DID NOT. internal/config now defaults identity.lease_ttl (and that field
// alone — the identity fields still have no default), so a caller assembling an
// Expectation from a loaded Config no longer reaches this arm by OMITTING the
// key: an omitted key is an hour. A zero arriving here is therefore an EXPLICIT
// `"lease_ttl": "0s"`, or an assembler that built an Expectation without
// filling it — and both are exactly what this arm should refuse. The default
// decides what "nobody said" means; this function decides whether what was said
// is usable, and it remains the only place that decides that.
func (e Expectation) validate() error {
	switch {
	case e.PrincipalName == "":
		return fmt.Errorf("%w: driver.json's identity.principal_name is empty, so there is "+
			"nothing to hold the root-owned record to", ErrMalformedExpectation)
	case e.Selector == "":
		return fmt.Errorf("%w: driver.json's identity.issuer is empty. An unknown selector is an "+
			"error, never a default", ErrMalformedExpectation)
	case e.LeaseTTL <= 0:
		return fmt.Errorf("%w: driver.json's identity.lease_ttl is %v. A non-positive TTL mints a "+
			"lease that has already expired, and every check that the substrate stopped would "+
			"pass over it", ErrMalformedExpectation, e.LeaseTTL)
	}
	return nil
}

// requireInstalledDir refuses to proceed when a directory the INSTALLER owns
// is absent — and refuses rather than creating it. A directory this process
// created would be owned by this process, and var/ is <account>:<operator-group>
// 0710, made so by the installer: the account owns it, and the group's members
// can reach an entry under it by name, as far as that entry's own mode allows,
// but cannot list it or create, rename or delete anything in it. Creating it
// here would make the substrate the author of the directory the installer is
// supposed to have made.
//
// ★ AND IT IS WHAT MAKES THE run/ → var/ RENAME FAIL CLOSED. A daemon carrying
// this code and pointed at a root the installer has not re-made does not create
// an empty var/ beside the operator's un-migrated run/ and carry on with an
// empty store; it stops here, naming the installer.
func requireInstalledDir(dir string) error {
	fi, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("%w: %s: the install root is incomplete and the ELEVATED INSTALLER "+
			"creates it, with an owner and a mode this process must not choose: %v",
			ErrInstallRootIncomplete, dir, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%w: %s exists and is not a directory", ErrInstallRootIncomplete, dir)
	}
	return nil
}

// agreeWithRecord holds driver.json's claims to identity/install.json.
//
// The two files have DIFFERENT OWNERS, which is the only reason the same fact
// is allowed to appear in both. Where they disagree the root-owned one wins and
// the start is fatal, and the error names BOTH files — a message naming one of
// them leaves the reader to guess which they should change, and the answer is
// always the one the substrate could have written.
func agreeWithRecord(root string, exp Expectation, rec InstallRecord) error {
	recPath := installRecordPath(root)

	if exp.PrincipalName != rec.Principal.Name {
		return fmt.Errorf("%w: driver.json identity.principal_name is %q and %s principal.name "+
			"is %q. The root-owned record wins and this start is refused",
			ErrExpectationDisagrees, exp.PrincipalName, recPath, rec.Principal.Name)
	}

	// The Authority/Selector pair: install.json's authority is what ISSUED the
	// principal; driver.json's issuer is which client this process would use to
	// talk to an authority. An AD-issued principal running under the local
	// issuer is a real, nameable misconfiguration, and it is the reason the
	// second copy of this fact is permitted to exist at all.
	authorityForm, err := rec.Principal.Authority.MarshalText()
	if err != nil {
		return fmt.Errorf("%w: %s principal.authority has no on-disk form: %v",
			ErrMalformedRecord, recPath, err)
	}
	if exp.Selector != string(authorityForm) {
		return fmt.Errorf("%w: driver.json identity.issuer is %q and %s principal.authority is "+
			"%q. These are two copies of one fact in two files with two different owners; the "+
			"root-owned record wins and this start is refused",
			ErrExpectationDisagrees, exp.Selector, recPath, authorityForm)
	}
	return nil
}

// agreeWithResolved holds the LIVE answer to the root-owned record.
//
// Resolve() and InstallRecord.Principal are two copies of one fact from
// sources with different owners — one the authority answers live, one root
// wrote to disk — so the identical rule applies: fatal on disagreement, the
// root-owned record wins, and the message names both sources.
//
// ⚠ This is the premise every ACL argument in this system rests on. A daemon
// running as the wrong account passes every file-mode check ever written,
// because each of them tests a file rather than the process.
func agreeWithResolved(root string, rec InstallRecord, resolved Principal) error {
	recPath := installRecordPath(root)
	want, got := rec.Principal, resolved
	switch {
	case want.Authority != got.Authority:
		return fmt.Errorf("%w: the authority resolved this process to authority %d and %s says "+
			"%d", ErrResolvedPrincipalMismatch, uint8(got.Authority), recPath, uint8(want.Authority))
	case want.Name != got.Name:
		return fmt.Errorf("%w: the authority resolved this process to %q and %s says %q. The "+
			"daemon is running as an account this install was not issued to",
			ErrResolvedPrincipalMismatch, got.Name, recPath, want.Name)
	case want.ID != got.ID:
		return fmt.Errorf("%w: the authority resolved this process to id %q and %s says %q. "+
			"Every permission check in this system compares against that id",
			ErrResolvedPrincipalMismatch, got.ID, recPath, want.ID)
	}
	return nil
}
