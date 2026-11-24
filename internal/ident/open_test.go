package ident

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// ⛔ ONE — Open NEVER ISSUES AN IDENTITY.
// ---------------------------------------------------------------------------

// A missing install record is a FATAL START ERROR NAMING THE INSTALLER, not a
// cue to mint one. The behavioural arm: the error is the named path, it says
// who issues, and NOTHING WAS CREATED — no record, and no claim on a root this
// process has no business holding.
func TestOpenRefusesToMintAnIdentityForItself(t *testing.T) {
	root := newRootNoRecord(t)
	iss := agreeingIssuer(StatusValid)

	id, claim, err := Open(root, testExpectation(), iss)
	if !errors.Is(err, ErrNoInstallRecord) {
		t.Fatalf("Open error = %v, want ErrNoInstallRecord", err)
	}
	if id != nil || claim != nil {
		t.Fatalf("Open returned an Identity/Claim beside its error: %v, %v", id, claim)
	}
	if !strings.Contains(err.Error(), "INSTALLER") {
		t.Errorf("the refusal does not name the installer, so it does not say who CAN issue: %v", err)
	}
	if exists(t, installRecordPath(root)) {
		t.Error("Open created an install record. An identity this process minted for itself has nobody behind it but this process")
	}
	if exists(t, claimPath(root)) {
		t.Error("Open took the singleton claim on a root with no identity")
	}
	if exists(t, leasePath(root)) {
		t.Error("Open persisted a lease for an identity that does not exist")
	}
	if iss.resolveCalls != 0 || iss.verifyCalls != 0 {
		t.Errorf("Open asked the authority %d/%d times about an install that has no record", iss.resolveCalls, iss.verifyCalls)
	}
}

// ---------------------------------------------------------------------------
// ⛔ TWO — THE ROOT-OWNED RECORD WINS. Fatal, never a merge, never a default.
// ---------------------------------------------------------------------------

// driver.json is the operator's and install.json is root's, which is the only
// reason one fact is allowed to sit in both. Where they disagree the start is
// refused and the message names BOTH files — a message naming one leaves the
// reader to guess, and the answer is always the file the substrate could write.
func TestOpenIsFatalWhenTheOperatorFileDisagreesWithTheRecord(t *testing.T) {
	for _, c := range []struct {
		name  string
		edit  func(e *Expectation)
		names []string
	}{
		{
			"a different principal name",
			func(e *Expectation) { e.PrincipalName = "somebody-else" },
			[]string{"driver.json", "install.json", "somebody-else", "driver-uspcs"},
		},
		{
			"the AD selector against a locally-issued principal",
			func(e *Expectation) { e.Selector = "ad" },
			[]string{"driver.json", "install.json", "\"ad\"", "\"local\""},
		},
		{
			"a selector that is neither",
			func(e *Expectation) { e.Selector = "ldap" },
			[]string{"driver.json", "install.json", "\"ldap\""},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := newRoot(t, testRecord(t))
			exp := testExpectation()
			c.edit(&exp)
			iss := agreeingIssuer(StatusValid)

			_, _, err := Open(root, exp, iss)
			if !errors.Is(err, ErrExpectationDisagrees) {
				t.Fatalf("Open error = %v, want ErrExpectationDisagrees", err)
			}
			for _, want := range c.names {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal does not name %s: %v", want, err)
				}
			}
			if exists(t, claimPath(root)) {
				t.Error("a refused start left the root claimed")
			}
			if iss.resolveCalls != 0 {
				t.Error("Open asked the authority about a start it had already refused")
			}
		})
	}
}

// ★ THE LIVE ANSWER AGAINST THE RECORD. Resolve() and the record are two copies
// of one fact from sources with different owners, so the identical rule applies.
//
// ⚠ This is the premise every ACL argument in this system rests on and the one
// nothing else asserts: a daemon running as the wrong account passes every
// file-mode check ever written, because each of them tests a FILE rather than
// the PROCESS.
func TestOpenIsFatalWhenTheAuthorityResolvesADifferentAccount(t *testing.T) {
	for _, c := range []struct {
		name  string
		edit  func(p *Principal)
		names []string
	}{
		// Each string as the refusal prints it: the refusal also holds the install record's path, under the test's
		// temporary directory, and a bare name was found there whenever that directory's path held it.
		{"a different name", func(p *Principal) { p.Name = "alice" }, []string{`"alice"`, `"driver-uspcs"`}},
		{"a different uid", func(p *Principal) { p.ID = "1001:1001" }, []string{`"1001:1001"`, `"1000:1000"`}},
		{"a different authority", func(p *Principal) { p.Authority = AuthorityAD }, []string{"authority 2 and ", "install.json says 1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := newRoot(t, testRecord(t))
			iss := agreeingIssuer(StatusValid)
			resolved := testPrincipal()
			c.edit(&resolved)
			iss.resolved = resolved

			_, _, err := Open(root, testExpectation(), iss)
			if !errors.Is(err, ErrResolvedPrincipalMismatch) {
				t.Fatalf("Open error = %v, want ErrResolvedPrincipalMismatch", err)
			}
			for _, want := range c.names {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal does not name %s, so it names one source and not both: %v", want, err)
				}
			}
			if iss.verifyCalls != 0 {
				t.Error("Open verified an account it had already found to be the wrong one")
			}
			if exists(t, claimPath(root)) {
				t.Error("a refused start left the root claimed")
			}
		})
	}
}

// ---------------------------------------------------------------------------
// ⛔ THREE — StatusRevoked at open is FATAL, not a degraded mode.
// ---------------------------------------------------------------------------

func TestOpenIsFatalOnRevocation(t *testing.T) {
	root := newRoot(t, testRecord(t))
	iss := agreeingIssuer(StatusRevoked)

	id, claim, err := Open(root, testExpectation(), iss)
	if !errors.Is(err, ErrRevoked) {
		t.Fatalf("Open error = %v, want ErrRevoked", err)
	}
	if id != nil || claim != nil {
		t.Fatal("Open returned an Identity for a revoked account — a degraded mode nobody asked for")
	}
	if exists(t, leasePath(root)) {
		t.Error("Open persisted a lease for a revoked account")
	}
	if exists(t, claimPath(root)) {
		t.Error("a revoked start left the root claimed, so no corrected start could ever take it")
	}
}

// StatusUnset is "nobody answered" and must not become a lease. Without this
// arm, a fake issuer that returned nothing would mint Lease{Status: 0} and
// every negative assertion about stopping would pass over it.
func TestOpenRefusesAVerdictThatIsNotOne(t *testing.T) {
	root := newRoot(t, testRecord(t))
	if _, _, err := Open(root, testExpectation(), agreeingIssuer(StatusUnset)); !errors.Is(err, ErrNoVerdict) {
		t.Fatalf("Open error = %v, want ErrNoVerdict", err)
	}
	if exists(t, claimPath(root)) {
		t.Error("a refused start left the root claimed")
	}
}

// ★ A revocation-rule check — THE EMPTY-POPULATION RULE APPLIED TO A PRODUCER.
//
// ⚠ A lease that is never minted is Lease{}: StatusUnset, a zero ExpiresAt, so
// Live(now) is false, the engine stops, and "revocation stops the substrate"
// reads GREEN over a system where Verify never ran. THE CHECK IS THAT THE
// PRODUCER RAN, not that the consumer reacted — so every field is asserted, and
// the two that are derived are asserted against their derivation.
func TestOpenMintsTheFirstLease(t *testing.T) {
	rec := testRecord(t)
	root := newRoot(t, rec)
	exp := testExpectation()
	iss := agreeingIssuer(StatusValid)

	before := time.Now()
	id := openOK(t, root, exp, iss)
	after := time.Now()

	info := id.Issuer()
	l := info.Lease

	if l.Status != StatusValid {
		t.Errorf("Lease.Status = %d, want StatusValid(%d) — the verdict did not reach the lease", l.Status, StatusValid)
	}
	if l.CheckedAt.IsZero() {
		t.Error("Lease.CheckedAt is the zero time: the lease was never minted")
	}
	if l.CheckedAt.Before(before) || l.CheckedAt.After(after) {
		t.Errorf("Lease.CheckedAt = %v, outside the interval Open ran in [%v, %v]", l.CheckedAt, before, after)
	}
	if want := l.CheckedAt.Add(exp.LeaseTTL); !l.ExpiresAt.Equal(want) {
		t.Errorf("Lease.ExpiresAt = %v, want CheckedAt + LeaseTTL = %v", l.ExpiresAt, want)
	}
	if l.IssuerRef != info.Ref {
		t.Errorf("Lease.IssuerRef = %q and IssuerInfo.Ref = %q — a lease stamped with a reference that is not this authority's is discarded, so a mismatch here discards every lease",
			l.IssuerRef, info.Ref)
	}
	if info.Ref == "" {
		t.Error("IssuerInfo.Ref is empty, so the comparison above compares nothing")
	}
	if !l.Live(l.CheckedAt) {
		t.Error("the freshly minted lease is not Live at the instant it was checked")
	}

	// The lease that was persisted is the lease that is held. Read back from
	// the file rather than through anything that produced it.
	var onDisk Lease
	b, err := os.ReadFile(leasePath(root))
	if err != nil {
		t.Fatalf("var/lease.json was not written: %v", err)
	}
	if err := json.Unmarshal(b, &onDisk); err != nil {
		t.Fatalf("var/lease.json does not parse: %v", err)
	}
	if onDisk.Status != l.Status || onDisk.IssuerRef != l.IssuerRef || !onDisk.ExpiresAt.Equal(l.ExpiresAt) {
		t.Errorf("the persisted lease %+v is not the lease in force %+v", onDisk, l)
	}
	if fi, err := os.Stat(leasePath(root)); err != nil {
		t.Fatalf("stat var/lease.json: %v", err)
	} else if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("var/lease.json is mode %04o, want 0600 — it is read by nothing but this process", perm)
	}

	if iss.resolveCalls != 1 {
		t.Errorf("Resolve was called %d times, want exactly 1", iss.resolveCalls)
	}
	if iss.verifyCalls != 1 {
		t.Errorf("Verify was called %d times, want exactly 1", iss.verifyCalls)
	}
	if len(iss.verifiedWith) == 1 && iss.verifiedWith[0].Name != rec.Principal.Name {
		t.Errorf("Verify was asked about %q, want the ROOT-OWNED record's %q", iss.verifiedWith[0].Name, rec.Principal.Name)
	}
}

// StatusUnreachable is a lease, and the TTL is what prices it. This is the
// difference between "the authority says no" and "the authority could not be
// asked", and it is the difference the whole three-valued Status exists for.
func TestUnreachableOpensAndTheLeaseRunsOut(t *testing.T) {
	root := newRoot(t, testRecord(t))
	exp := testExpectation()
	id := openOK(t, root, exp, agreeingIssuer(StatusUnreachable))

	l := id.Issuer().Lease
	if l.Status != StatusUnreachable {
		t.Fatalf("Lease.Status = %d, want StatusUnreachable", l.Status)
	}
	if !l.Live(l.CheckedAt.Add(exp.LeaseTTL - time.Nanosecond)) {
		t.Error("an unreachable authority stopped the substrate before the TTL ran out")
	}
	if l.Live(l.CheckedAt.Add(exp.LeaseTTL)) {
		t.Error("the lease is still live AT its expiry")
	}
	if l.Live(l.CheckedAt.Add(2 * exp.LeaseTTL)) {
		t.Error("the lease outlived its TTL, so the harness clock is not enforcing it")
	}
}

// ★ THE DISCARDED LEASE, and it is asserted over the path that could honour one
// rather than over a discard branch: Open MINTS unconditionally, so a stored
// lease — however live, however far in the future, whatever authority it names
// — is never consulted. The stale file below would keep a revoked substrate
// running for a century if any path honoured it.
func TestOpenNeverHonoursAStoredLease(t *testing.T) {
	root := newRoot(t, testRecord(t))
	stale := Lease{
		Status:    StatusValid,
		CheckedAt: time.Now().Add(-time.Hour),
		ExpiresAt: time.Now().Add(100 * 365 * 24 * time.Hour),
		IssuerRef: "local:some-other-machine",
	}
	b, err := json.Marshal(stale)
	if err != nil {
		t.Fatalf("encoding the stale lease: %v", err)
	}
	if err := os.WriteFile(leasePath(root), b, 0o600); err != nil {
		t.Fatalf("planting the stale lease: %v", err)
	}

	iss := agreeingIssuer(StatusValid)
	id := openOK(t, root, testExpectation(), iss)

	if iss.verifyCalls != 1 {
		t.Errorf("Verify was called %d times, want 1 — a stored lease was honoured instead of the authority being asked", iss.verifyCalls)
	}
	l := id.Issuer().Lease
	if l.IssuerRef == stale.IssuerRef {
		t.Error("the lease in force carries ANOTHER authority's reference")
	}
	if l.ExpiresAt.Equal(stale.ExpiresAt) {
		t.Error("the lease in force expires when the planted one did — a hundred years of cached consent")
	}
	if !l.CheckedAt.After(stale.CheckedAt) {
		t.Error("the lease in force was not checked now")
	}
}

// ---------------------------------------------------------------------------
// The refusals that keep Open from deciding anything on a value nobody supplied
// ---------------------------------------------------------------------------

// ★ THE TTL ARM IS THE ONE THAT MATTERS: a zero TTL mints a lease that expired
// at the instant it was created, so the substrate stops for a reason that has
// nothing to do with the authority and every negative check still passes.
func TestOpenRejectsAnExpectationThatDecidesNothing(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(e *Expectation)
	}{
		{"no principal name", func(e *Expectation) { e.PrincipalName = "" }},
		{"no issuer selector", func(e *Expectation) { e.Selector = "" }},
		{"a zero lease TTL — the lease is dead the instant it is minted", func(e *Expectation) { e.LeaseTTL = 0 }},
		{"a negative lease TTL", func(e *Expectation) { e.LeaseTTL = -time.Second }},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := newRoot(t, testRecord(t))
			exp := testExpectation()
			c.edit(&exp)
			if _, _, err := Open(root, exp, agreeingIssuer(StatusValid)); !errors.Is(err, ErrMalformedExpectation) {
				t.Fatalf("Open error = %v, want ErrMalformedExpectation", err)
			}
		})
	}
}

func TestOpenRejectsANilIssuer(t *testing.T) {
	root := newRoot(t, testRecord(t))
	if _, _, err := Open(root, testExpectation(), nil); !errors.Is(err, ErrNoIssuer) {
		t.Fatalf("Open error = %v, want ErrNoIssuer", err)
	}
}

// ⛔ Open does not CREATE var/. That directory is <account>:<operator-group> 0710
// and the installer makes it: one this process created would be owned by this
// process, and the fence would be built out of the material it fences.
func TestOpenRefusesAnIncompleteInstallRootRatherThanBuildingOne(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "identity"), 0o755); err != nil {
		t.Fatalf("laying out identity/: %v", err)
	}
	writeRecord(t, root, testRecord(t))

	if _, _, err := Open(root, testExpectation(), agreeingIssuer(StatusValid)); !errors.Is(err, ErrInstallRootIncomplete) {
		t.Fatalf("Open error = %v, want ErrInstallRootIncomplete", err)
	}
	if exists(t, claimPath(root)) {
		t.Error("Open created run/ on its way to claiming the root")
	}
}

// An error out of the authority CLIENT is not a verdict. "Could not ask" and
// "was told no" reaching the same sentinel would collapse the distinction the
// three-valued Status is built on.
func TestAnErrorFromTheAuthorityIsNotAVerdict(t *testing.T) {
	t.Run("Resolve fails", func(t *testing.T) {
		root := newRoot(t, testRecord(t))
		iss := agreeingIssuer(StatusValid)
		iss.resolveErr = ErrLocalIssuerNotImplemented
		_, _, err := Open(root, testExpectation(), iss)
		if !errors.Is(err, ErrAuthorityUnavailable) {
			t.Fatalf("Open error = %v, want ErrAuthorityUnavailable", err)
		}
		if !errors.Is(err, ErrLocalIssuerNotImplemented) {
			t.Errorf("the authority's own error was dropped on the way out: %v", err)
		}
		if exists(t, claimPath(root)) {
			t.Error("a refused start left the root claimed")
		}
	})
	t.Run("Verify fails", func(t *testing.T) {
		root := newRoot(t, testRecord(t))
		iss := agreeingIssuer(StatusValid)
		iss.verifyErr = ErrIssuerNotImplemented
		_, _, err := Open(root, testExpectation(), iss)
		if !errors.Is(err, ErrAuthorityUnavailable) {
			t.Fatalf("Open error = %v, want ErrAuthorityUnavailable", err)
		}
		if errors.Is(err, ErrRevoked) {
			t.Error("an unreachable authority was reported as a revocation")
		}
		if exists(t, claimPath(root)) {
			t.Error("a refused start left the root claimed")
		}
	})
}

// ★ THE GAP, MADE A PATH RATHER THAN A GUESS. "ad:<domain FQDN>" is the
// declared form of the AD authority reference and NO specification names where
// that FQDN comes from. A value invented here would be a self-issued authority
// reference in the field that decides which leases belong to this authority.
func TestTheADAuthorityReferenceIsAPathNotAGuess(t *testing.T) {
	rec := testRecord(t)
	rec.Principal = rec.Principal.clone()
	rec.Principal.Authority = AuthorityAD
	root := newRoot(t, rec)

	exp := testExpectation()
	exp.Selector = "ad"

	_, _, err := Open(root, exp, &fakeIssuer{resolved: rec.Principal, status: StatusValid})
	if !errors.Is(err, ErrIssuerRefUnavailable) {
		t.Fatalf("Open error = %v, want ErrIssuerRefUnavailable", err)
	}
	if !strings.Contains(err.Error(), "FQDN") {
		t.Errorf("the refusal does not say what is missing: %v", err)
	}
	if exists(t, claimPath(root)) {
		t.Error("a refused start left the root claimed")
	}
}

// The local reference is fully specified, and it is derived rather than
// authored: the test computes it the way the spec words it and compares.
func TestTheLocalAuthorityReferenceIsHostQualified(t *testing.T) {
	host, err := os.Hostname()
	if err != nil {
		t.Skipf("this machine has no hostname to derive a reference from: %v", err)
	}
	root := newRoot(t, testRecord(t))
	id := openOK(t, root, testExpectation(), agreeingIssuer(StatusValid))
	if want := "local:" + host; id.Issuer().Ref != want {
		t.Errorf("IssuerInfo.Ref = %q, want %q", id.Issuer().Ref, want)
	}
}

// IssuerInfo carries the operator's selector VERBATIM beside the root-owned
// authority. They are two copies of one fact, kept because they come from files
// with different owners, and both must survive to the object that reports them.
func TestIssuerInfoCarriesBothOwnersCopies(t *testing.T) {
	root := newRoot(t, testRecord(t))
	id := openOK(t, root, testExpectation(), agreeingIssuer(StatusValid))
	info := id.Issuer()
	if info.Authority != AuthorityLocal {
		t.Errorf("IssuerInfo.Authority = %d, want the record's AuthorityLocal", info.Authority)
	}
	if info.Selector != testExpectation().Selector {
		t.Errorf("IssuerInfo.Selector = %q, want driver.json's %q verbatim", info.Selector, testExpectation().Selector)
	}
}
