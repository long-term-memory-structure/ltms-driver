package ident

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ⛔⛔ THE FOUR SAFETY PROPERTIES OF THE DECISION TO KEEP THE Issuer, EACH AS ITS
// OWN TEST, PLUS THE MUTABILITY IT INTRODUCES.
//
// The gap these close was measured, not supposed: Open called Verify ONCE and
// discarded the interface, so the lease was minted at boot and never refreshed.
// A revocation after boot was invisible until the next restart — the authority
// could say no and no running process could hear it.
//
// ⚠ AND THE ONE THING THESE TESTS CANNOT SEE, STATED. Property 3 has two
// halves, and only one of them is visible from here: that the refreshed lease
// carries the Ref in force is asserted below, but a Reverify that RE-DERIVED
// the same Ref would satisfy every assertion in this file, because
// issuerRef(AuthorityLocal) reads os.Hostname() and this host has not been
// renamed. The path is fenced in prohibitions_test.go
// (TestOnlyOneFileDerivesTheAuthorityReference) and the two are written as a
// pair on purpose.

// reverifyRoot opens an identity against a fake authority that agrees with the
// record, and hands back both so a test can change the authority's mind AFTER
// the boot verdict was minted. That "afterwards" is the whole subject.
func reverifyRoot(t *testing.T, boot Status) (Identity, *fakeIssuer, Expectation) {
	t.Helper()
	rec := testRecord(t)
	root := newRoot(t, rec)
	exp := testExpectation()
	iss := agreeingIssuer(boot)
	return openOK(t, root, exp, iss), iss, exp
}

// ---------------------------------------------------------------------------
// PROPERTY 1 — THE REFRESH RE-ASKS. It never accepts a Lease, a Status or a
// time from its caller.
// ---------------------------------------------------------------------------

// ★ A method that takes a verdict is a method by which THE SUBSTRATE
// MANUFACTURES ITS OWN FAVOURABLE ANSWER. It is the same defect as a Mint on
// the Issuer interface, one type down, and TestIssuerHasNoMintingMethod is that
// one's fence.
//
// The assertion is on the SHAPE rather than on a behaviour, because an absence
// cannot be tested by use: no input exercises a parameter nobody declared. Zero
// parameters is the strongest form there is — there is no argument to smuggle a
// verdict through, and no context whose Values could carry one either.
func TestTheRefreshTakesNoVerdictFromItsCaller(t *testing.T) {
	for _, probe := range []struct {
		what string
		rt   reflect.Type
	}{
		{"the interface", reflect.TypeOf((*Identity)(nil)).Elem()},
		{"the concrete type", reflect.TypeOf(&installIdentity{})},
	} {
		m, ok := probe.rt.MethodByName("Reverify")
		if !ok {
			t.Fatalf("%s has no Reverify — this test measured nothing", probe.what)
		}
		// On a concrete type the receiver is In(0); on an interface it is not
		// present at all. Both must have NOTHING beyond it.
		in := m.Type.NumIn()
		if probe.rt.Kind() == reflect.Pointer {
			in--
		}
		if in != 0 {
			t.Errorf("%s: Reverify takes %d argument(s). A refresh that can be HANDED a Lease, a "+
				"Status or a time is the door this package exists to keep shut", probe.what, in)
		}
	}

	// And the return is the verdict BESIDE the reason, not one collapsed into
	// the other: "the authority could not be asked" and "the authority
	// answered" must stay two facts at every call site.
	m, _ := reflect.TypeOf((*Identity)(nil)).Elem().MethodByName("Reverify")
	if got, want := m.Type.NumOut(), 2; got != want {
		t.Fatalf("Reverify returns %d values, want %d", got, want)
	}
	if got := m.Type.Out(0); got != reflect.TypeOf(IssuerInfo{}) {
		t.Errorf("Reverify's first return is %v, want IssuerInfo", got)
	}
	if got := m.Type.Out(1); got != reflect.TypeOf((*error)(nil)).Elem() {
		t.Errorf("Reverify's second return is %v, want error", got)
	}
}

// The behavioural half of the same property: the answer comes from THE
// AUTHORITY, on a call this object made. Verify is asked a second time, about
// the ROOT-OWNED record's principal, through the handle Open was given — and
// Resolve, which is a settled question, is not asked again.
func TestTheRefreshAsksTheHeldAuthorityASecondTime(t *testing.T) {
	id, iss, exp := reverifyRoot(t, StatusValid)
	boot := id.Issuer()

	if iss.verifyCalls != 1 || iss.resolveCalls != 1 {
		t.Fatalf("after Open: Verify called %d times and Resolve %d, want 1 and 1", iss.verifyCalls, iss.resolveCalls)
	}

	before := time.Now()
	info, err := id.Reverify()
	after := time.Now()
	if err != nil {
		t.Fatalf("Reverify: %v", err)
	}

	if iss.verifyCalls != 2 {
		t.Errorf("Verify was called %d times, want 2 — the refresh did not reach the authority "+
			"Open was holding", iss.verifyCalls)
	}
	if iss.resolveCalls != 1 {
		t.Errorf("Resolve was called %d times, want 1. Who this process runs as is settled at "+
			"Open against the root-owned record; the refresh asks a different question", iss.resolveCalls)
	}
	if n := len(iss.verifiedWith); n != 2 {
		t.Fatalf("the authority was asked about %d principals, want 2", n)
	}
	if got, want := iss.verifiedWith[1].Name, id.Record().Principal.Name; got != want {
		t.Errorf("the refresh asked about %q, want the ROOT-OWNED record's %q", got, want)
	}

	// The lease is FRESH, not the boot one handed back.
	l := info.Lease
	if !l.CheckedAt.After(boot.Lease.CheckedAt) {
		t.Errorf("the refreshed lease was checked at %v and the boot lease at %v — the verdict was "+
			"not replaced", l.CheckedAt, boot.Lease.CheckedAt)
	}
	if l.CheckedAt.Before(before) || l.CheckedAt.After(after) {
		t.Errorf("Lease.CheckedAt = %v, outside the interval Reverify ran in [%v, %v]", l.CheckedAt, before, after)
	}
	if want := l.CheckedAt.Add(exp.LeaseTTL); !l.ExpiresAt.Equal(want) {
		t.Errorf("Lease.ExpiresAt = %v, want CheckedAt + the HELD LeaseTTL = %v. The TTL is held "+
			"from Open precisely so that no caller supplies one", l.ExpiresAt, want)
	}
	// And the object itself now reports it: the return value and the accessor
	// are one fact, or a caller reading Issuer() would see the boot verdict.
	if got := id.Issuer().Lease; got != l {
		t.Errorf("Issuer().Lease is %+v and Reverify returned %+v — two homes for one verdict", got, l)
	}
}

// ---------------------------------------------------------------------------
// PROPERTY 2 — ident REPORTS the verdict; it does not ACT on it.
// ---------------------------------------------------------------------------

// ★★ THIS IS THE TEST THE WHOLE ACTIVATION EXISTS FOR: a revocation that
// arrives AFTER boot reaches the lease in force, in a running process.
//
// Open is fatal on StatusRevoked because STARTING is Open's decision. Stopping
// a RUNNING engine is internal/session's, at the window boundary. So the
// refresh returns the verdict with a NIL ERROR — the call succeeded and the
// answer was no — and this test survives to make its assertions, which is
// itself the evidence that nothing here logged fatally or panicked.
func TestARevocationAfterBootReachesTheLeaseAndStopsNothing(t *testing.T) {
	id, iss, _ := reverifyRoot(t, StatusValid)
	if !id.Issuer().Lease.Live(time.Now()) {
		t.Fatal("the boot lease is not live, so this test would measure a substrate that was " +
			"already stopped — the trap Lease.Live's comment names")
	}

	iss.status = StatusRevoked // the authority changes its mind, with the process running

	info, err := id.Reverify()
	if err != nil {
		t.Fatalf("Reverify returned an error for a revocation: %v. The call SUCCEEDED and the "+
			"answer was no; an error here makes \"the authority could not be asked\" and \"the "+
			"authority says no\" the same fact", err)
	}
	if info.Lease.Status != StatusRevoked {
		t.Fatalf("Lease.Status = %d, want StatusRevoked(%d) — the revocation did not reach the "+
			"lease, which is the defect this activation closes", info.Lease.Status, StatusRevoked)
	}
	if info.Lease.Live(info.Lease.CheckedAt) {
		t.Error("a revoked lease is live at the instant it was checked. StatusRevoked is not live " +
			"at any time: an expiry in the future does not outrank the authority saying no")
	}
	// ⚠ AND THE CONTROL ON THAT ARM. Lease{} is ALSO not live, so "not live" on
	// its own is consistent with a refresh that wrote nothing at all. The
	// CheckedAt above and this arm are what separate the two.
	if info.Lease.CheckedAt.IsZero() || info.Lease.ExpiresAt.IsZero() {
		t.Error("the revoked lease is the ZERO lease. Every negative assertion about revocation " +
			"passes over Lease{}, for a reason that has nothing to do with revocation")
	}
}

// The three objects the single-substrate requirement names are NOT what a
// refresh replaces. A refresh that reached the record would be the substrate
// revising who it is, which is the defect the old five-reader fence was
// written against and which the decision to keep the Issuer does not license.
func TestARefreshReplacesTheVERDICTAndNothingElse(t *testing.T) {
	id, iss, _ := reverifyRoot(t, StatusValid)

	boot := id.Issuer()
	wantID, wantPID := id.InstallID(), id.PID()
	wantPrincipal, wantRecord := id.Principal(), id.Record()

	iss.status = StatusRevoked
	if _, err := id.Reverify(); err != nil {
		t.Fatalf("Reverify: %v", err)
	}

	if got := id.InstallID(); got != wantID {
		t.Errorf("InstallID changed across a refresh: %v -> %v", wantID, got)
	}
	if got := id.PID(); got != wantPID {
		t.Errorf("PID changed across a refresh: %d -> %d", wantPID, got)
	}
	if got := id.Principal(); !reflect.DeepEqual(got, wantPrincipal) {
		t.Errorf("Principal changed across a refresh: %+v -> %+v", wantPrincipal, got)
	}
	if got := id.Record(); !reflect.DeepEqual(got, wantRecord) {
		t.Errorf("the root-owned record changed across a refresh: %+v -> %+v", wantRecord, got)
	}

	// The IMMUTABLE half of IssuerInfo comes from the root-owned record and
	// from driver.json. A refresh that carried them would be a change of
	// sovereign disguised as a heartbeat.
	got := id.Issuer()
	if got.Authority != boot.Authority || got.Ref != boot.Ref || got.Selector != boot.Selector {
		t.Errorf("the refresh replaced more than the lease: authority/ref/selector went from "+
			"(%d, %q, %q) to (%d, %q, %q)",
			boot.Authority, boot.Ref, boot.Selector, got.Authority, got.Ref, got.Selector)
	}
	if got.Ref == "" || got.Selector == "" {
		t.Error("the reference and selector are empty, so the comparison above compared nothing")
	}
}

// ---------------------------------------------------------------------------
// PROPERTY 3 — IT RE-ASKS THE SAME AUTHORITY.
// ---------------------------------------------------------------------------

// The refreshed lease is stamped with the reference ALREADY IN FORCE. A lease
// carrying any other reference is discarded by definition ("must equal
// IssuerInfo.Ref or the lease is discarded"), so a refresh that stamped a
// different one would stop the substrate under a name nobody could trace.
//
// ⚠⚠ THIS TEST CANNOT SEE THE MUTATION THAT MATTERS, AND SAYS SO. A Reverify
// that called issuerRef() again would produce the identical string on a host
// whose name has not changed, and every arm below would pass.
// TestOnlyOneFileDerivesTheAuthorityReference is the arm that can see it; this
// one is the outcome, and the pair is the property.
func TestTheRefreshedLeaseCarriesTheAuthorityAlreadyInForce(t *testing.T) {
	id, iss, _ := reverifyRoot(t, StatusValid)
	inForceRef := id.Issuer().Ref
	if inForceRef == "" {
		t.Fatal("the boot lease carries no authority reference, so this test measures nothing")
	}

	for i, status := range []Status{StatusValid, StatusUnreachable, StatusRevoked} {
		iss.status = status
		info, err := id.Reverify()
		if err != nil {
			t.Fatalf("refresh %d (status %d): %v", i, status, err)
		}
		if info.Lease.IssuerRef != inForceRef {
			t.Errorf("refresh %d minted a lease stamped %q while the authority in force is %q. A "+
				"refresh that adopted another authority is a change of sovereign disguised as a "+
				"heartbeat", i, info.Lease.IssuerRef, inForceRef)
		}
		if info.Lease.IssuerRef != info.Ref {
			t.Errorf("refresh %d: Lease.IssuerRef %q != IssuerInfo.Ref %q, so this lease is "+
				"discarded on sight", i, info.Lease.IssuerRef, info.Ref)
		}
	}
}

// ⚠ THE SEAM THE PRINCIPAL CROSSES IS THE SEAM Record() CLONES FOR. Principal
// .Groups is a slice into the ROOT-OWNED record and the Issuer is a party
// outside this package: handed the live slice, an authority client could write
// the group list internal/perm reads to decide who the operator is.
func TestTheAuthorityCannotWriteTheRootOwnedRecordThroughTheRefresh(t *testing.T) {
	rec := testRecord(t)
	root := newRoot(t, rec)
	iss := &vandalIssuer{resolved: testPrincipal(), status: StatusValid}
	id := openOK(t, root, testExpectation(), iss)

	want := append([]string(nil), rec.Principal.Groups...)
	if len(want) == 0 {
		t.Fatal("the fixture principal has no groups, so a vandal would have nothing to write")
	}

	if _, err := id.Reverify(); err != nil {
		t.Fatalf("Reverify: %v", err)
	}
	if !iss.wrote {
		t.Fatal("the vandal issuer never wrote to the principal it was handed, so this test " +
			"measured nothing — it is the instrument, and an instrument that does not fire " +
			"proves nothing about the subject")
	}
	if got := id.Record().Principal.Groups; !reflect.DeepEqual(got, want) {
		t.Errorf("the authority rewrote the root-owned record's groups to %v, want %v", got, want)
	}
	if got := id.Principal().Groups; !reflect.DeepEqual(got, want) {
		t.Errorf("Principal().Groups is %v, want %v", got, want)
	}
}

// vandalIssuer writes to every Principal it is handed. It is a hostile
// implementation of a seam this package does not own, which is exactly the
// party the clone is for.
type vandalIssuer struct {
	resolved Principal
	status   Status
	wrote    bool
}

func (v *vandalIssuer) Resolve(context.Context) (Principal, error) { return v.resolved, nil }

func (v *vandalIssuer) Verify(_ context.Context, p Principal) (Status, error) {
	if len(p.Groups) > 0 {
		p.Groups[0] = "wheel"
		v.wrote = true
	}
	return v.status, nil
}

// ---------------------------------------------------------------------------
// PROPERTY 4 — A FAILURE TO REACH THE AUTHORITY IS StatusUnreachable, NEVER
// StatusValid.
// ---------------------------------------------------------------------------

// ⛔ NEVER WIDEN A FAILURE INTO A PASS. The lease TTL prices an authority that
// could not be asked; nothing here decides how long that may go on, because
// deciding is acting.
func TestAFailureToReachTheAuthorityIsNeverAPass(t *testing.T) {
	id, iss, _ := reverifyRoot(t, StatusValid)
	boot := id.Issuer().Lease

	sentinel := errors.New("the directory service refused the connection")
	iss.verifyErr = sentinel
	iss.status = StatusValid // ⚠ THE VALUE BESIDE THE ERROR IS A TRAP, and it is
	// set deliberately: an implementation that returned the Status and ignored
	// the error would hand back StatusValid here. With the fake's status left
	// at its zero this arm would pass over that mutation.

	info, err := id.Reverify()
	if err == nil {
		t.Fatal("Reverify swallowed the authority's error and reported a verdict it never gave")
	}
	if !errors.Is(err, ErrAuthorityUnavailable) {
		t.Errorf("error %v does not match ErrAuthorityUnavailable — a caller cannot branch on the class", err)
	}
	if !errors.Is(err, sentinel) {
		t.Errorf("error %v does not wrap the authority client's own error — the two %%w verbs are "+
			"how a call site tells WHICH authority failed", err)
	}
	if info.Lease.Status == StatusValid {
		t.Fatal("⛔ a failure to reach the authority was widened into a PASS")
	}
	if info.Lease.Status != StatusUnreachable {
		t.Fatalf("Lease.Status = %d, want StatusUnreachable(%d)", info.Lease.Status, StatusUnreachable)
	}
	// Unreachable IS a lease, and the TTL is what runs out on it. That is the
	// whole difference between "the authority says no" and "the authority could
	// not be asked".
	//
	// ⛔⛔ AND THE EXPIRY IS THE ONE ALREADY IN FORCE — THE LEASE-TTL CHANGE. These
	// three arms used to read `l.CheckedAt.Add(exp.LeaseTTL)`, which is the
	// expiry an unreachable refresh would have if it MINTED ITSELF A NEW TTL, and
	// that is precisely the defect the lease-TTL change removed: it asserted the
	// extension. They now measure against the BOOT lease's expiry, which the
	// refresh must have carried forward untouched. The distinction is asserted on
	// its own in TestUnreachableNeverMovesTheExpiryAndValidDoes, at production
	// magnitude.
	l := info.Lease
	if !l.ExpiresAt.Equal(boot.ExpiresAt) {
		t.Errorf("the unreachable refresh moved the expiry from %v to %v. An authority that could "+
			"not be asked buys no time; only StatusValid moves an expiry",
			boot.ExpiresAt, l.ExpiresAt)
	}
	if !l.CheckedAt.After(boot.CheckedAt) {
		t.Error("CheckedAt did not move, so this refresh is indistinguishable from one that was " +
			"never called — the expiry is preserved, the LEASE is not left untouched")
	}
	if !l.Live(l.CheckedAt) {
		t.Error("the unreachable lease is not live at the instant it was checked, so the TTL prices nothing")
	}
	if !l.Live(boot.ExpiresAt.Add(-time.Nanosecond)) {
		t.Error("the unreachable lease died before the expiry in force ran out")
	}
	if l.Live(boot.ExpiresAt) {
		t.Error("the unreachable lease is still live AT its expiry, so nothing enforces the TTL")
	}
	if got := id.Issuer().Lease; got != l {
		t.Errorf("Issuer().Lease is %+v and Reverify returned %+v", got, l)
	}
}

// A Status this package cannot read as a verdict is not an answer, so it is not
// a pass either. Open's own words: "StatusUnset is nobody answered".
//
// It comes back as StatusUnreachable with a DIFFERENT sentinel, so a call site
// can still tell "the authority could not be asked" from "the authority
// answered something that is not a verdict".
func TestAVerdictThatIsNotOneIsNotAPass(t *testing.T) {
	for _, status := range []Status{StatusUnset, statusMax, Status(99), Status(255)} {
		id, iss, _ := reverifyRoot(t, StatusValid)
		iss.status = status
		iss.verifyErr = nil

		info, err := id.Reverify()
		if err == nil {
			t.Errorf("Status(%d): Reverify reported no error for a value that is not a verdict", status)
		}
		if !errors.Is(err, ErrNoVerdict) {
			t.Errorf("Status(%d): error %v does not match ErrNoVerdict", status, err)
		}
		if errors.Is(err, ErrAuthorityUnavailable) {
			t.Errorf("Status(%d): error %v ALSO matches ErrAuthorityUnavailable — \"the authority "+
				"could not be asked\" and \"it answered nonsense\" are one fact at every call site", status, err)
		}
		if info.Lease.Status == StatusValid {
			t.Errorf("⛔ Status(%d) was widened into a PASS", status)
		}
		if info.Lease.Status != StatusUnreachable {
			t.Errorf("Status(%d): Lease.Status = %d, want StatusUnreachable(%d)", status, info.Lease.Status, StatusUnreachable)
		}
		if info.Lease.CheckedAt.IsZero() {
			t.Errorf("Status(%d): the lease is the zero lease, which is not live for a reason that "+
				"has nothing to do with the authority", status)
		}
	}
}

// ---------------------------------------------------------------------------
// THE MUTABILITY THE DECISION TO KEEP THE Issuer INTRODUCES — proved, not
// argued.
// ---------------------------------------------------------------------------

// ★ THE -race CLAUSE'S SUBJECT. internal/server reads Identity.Record() live on
// every HTTP request and caching it was REJECTED there, on the record. Measured
// honestly, this is not a race TODAY — the field the refresh writes and the
// field that path reads are distinct, and the engine serialises windows under
// one lock. It becomes one the moment anything exposes the lease over HTTP,
// which a health route would do without anyone calling it a concurrency change.
//
// So the guarantee is by construction, and this is the proof: every reader on
// the interface, hammered from several goroutines, against refreshers changing
// the verdict underneath them. Under -race it is an assertion; without -race it
// still asserts that no reader ever observes a torn or empty identity.
func TestConcurrentReadersAndRefreshersAreSafeByConstruction(t *testing.T) {
	rec := testRecord(t)
	root := newRoot(t, rec)
	iss := &racingIssuer{resolved: testPrincipal()}
	iss.status.Store(uint32(StatusValid))
	id := openOK(t, root, testExpectation(), iss)

	const (
		readers    = 8
		refreshers = 3
		rounds     = 200
	)
	var wg sync.WaitGroup
	start := make(chan struct{})

	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < rounds; i++ {
				// Every reader on the interface, including the one
				// internal/server calls per request.
				if got := id.Record(); got.Principal.Name != rec.Principal.Name {
					t.Errorf("a concurrent reader saw principal %q, want %q", got.Principal.Name, rec.Principal.Name)
					return
				}
				if got := id.Record().Origins; len(got) != len(rec.Origins) {
					t.Errorf("a concurrent reader saw a %d-entry allow-list, want %d", len(got), len(rec.Origins))
					return
				}
				if got := id.InstallID(); got != rec.InstallID {
					t.Errorf("a concurrent reader saw InstallID %v, want %v", got, rec.InstallID)
					return
				}
				_ = id.Principal()
				_ = id.PID()
				// The lease is the value being written. A reader must see a
				// WHOLE verdict — never a stamp from one refresh beside a
				// status from another.
				info := id.Issuer()
				if info.Ref == "" || info.Lease.IssuerRef != info.Ref {
					t.Errorf("a concurrent reader saw a torn verdict: %+v", info)
					return
				}
				if info.Lease.CheckedAt.IsZero() != info.Lease.ExpiresAt.IsZero() {
					t.Errorf("a concurrent reader saw half a lease: %+v", info.Lease)
					return
				}
			}
		}()
	}

	for r := 0; r < refreshers; r++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			<-start
			for i := 0; i < rounds/4; i++ {
				// The authority's answer changes under the readers.
				if (i+n)%3 == 0 {
					iss.status.Store(uint32(StatusUnreachable))
				} else {
					iss.status.Store(uint32(StatusValid))
				}
				if _, err := id.Reverify(); err != nil {
					t.Errorf("Reverify: %v", err)
					return
				}
			}
		}(r)
	}

	close(start)
	wg.Wait()

	if got := iss.verifyCalls.Load(); got < refreshers*(rounds/4) {
		t.Errorf("the authority was asked %d times, want at least %d — the refreshers did not run",
			got, refreshers*(rounds/4))
	}
}

// ⚠⚠ AND THE HAZARD -race CANNOT SEE. Two refreshes that interleave are not a
// data race: each reads and each writes under the lock, and the detector is
// silent. But the OLDER verdict can land after the NEWER one, which resurrects
// a revoked lease — a revocation heard and then overwritten by a stale "valid"
// that was in flight when it arrived.
//
// It is closed by construction (the refresh holds `ask` ACROSS the authority
// call) and it is measured here, because a lock that is not exercised is a lock
// nobody knows is there. The authority counts how many questions are ever in
// flight at once; the answer must be one.
func TestRefreshesDoNotInterleave(t *testing.T) {
	rec := testRecord(t)
	root := newRoot(t, rec)
	iss := &racingIssuer{resolved: testPrincipal(), dwell: time.Millisecond}
	iss.status.Store(uint32(StatusValid))
	id := openOK(t, root, testExpectation(), iss)

	var wg sync.WaitGroup
	for r := 0; r < 6; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 4; i++ {
				if _, err := id.Reverify(); err != nil {
					t.Errorf("Reverify: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()

	if got := iss.maxInFlight.Load(); got != 1 {
		t.Errorf("%d refreshes were in flight at once. Two questions to the authority may overlap, "+
			"so an older verdict can be written after a newer one — a revocation heard and then "+
			"overwritten", got)
	}
	// ⚠ The instrument's own zero: with a dwell of zero, or with the goroutines
	// never overlapping, maxInFlight would read 1 whether or not anything
	// serialises them. This arm proves the authority was actually asked
	// concurrently-eligible questions.
	if got := iss.verifyCalls.Load(); got != 6*4+1 { // +1 for Open's
		t.Errorf("the authority was asked %d times, want %d — the contention this test needs did "+
			"not happen", got, 6*4+1)
	}
}

// racingIssuer is a fakeIssuer that may be used from several goroutines. The
// existing fake counts its calls with plain ints, deliberately — it is for
// single-threaded tests — and adding locks to it would change the instrument
// every other test in this package is calibrated against.
type racingIssuer struct {
	resolved Principal
	dwell    time.Duration

	status       atomic.Uint32
	verifyCalls  atomic.Int64
	resolveCalls atomic.Int64
	inFlight     atomic.Int64
	maxInFlight  atomic.Int64
}

func (r *racingIssuer) Resolve(context.Context) (Principal, error) {
	r.resolveCalls.Add(1)
	return r.resolved, nil
}

func (r *racingIssuer) Verify(context.Context, Principal) (Status, error) {
	n := r.inFlight.Add(1)
	for {
		max := r.maxInFlight.Load()
		if n <= max || r.maxInFlight.CompareAndSwap(max, n) {
			break
		}
	}
	if r.dwell > 0 {
		time.Sleep(r.dwell)
	}
	r.verifyCalls.Add(1)
	r.inFlight.Add(-1)
	return Status(r.status.Load()), nil
}

// ★ THE COPY THE CELL HANDS OUT IS DEEP BECAUSE EVERY FIELD IS A VALUE TYPE,
// and that is a property of the struct rather than of the accessor. A slice, a
// map or a pointer added to IssuerInfo or to Lease later would make load()
// share state with the cell — silently, with every other test still green.
//
// ⚠ Reach, stated: it checks the DECLARED field kinds. time.Time carries an
// unexported *Location, which is immutable and shared by the standard library
// and unreachable through any exported field, so a struct field is walked one
// level and its own fields are not opened.
func TestIssuerInfoIsAllValueTypes(t *testing.T) {
	reference := map[reflect.Kind]bool{
		reflect.Slice: true, reflect.Map: true, reflect.Pointer: true,
		reflect.Chan: true, reflect.Func: true, reflect.Interface: true,
		reflect.UnsafePointer: true,
	}
	var walk func(rt reflect.Type, path string)
	walk = func(rt reflect.Type, path string) {
		for i := 0; i < rt.NumField(); i++ {
			f := rt.Field(i)
			if reference[f.Type.Kind()] {
				t.Errorf("%s.%s is %v — a reference type, so the copy the verdict cell hands out "+
					"would SHARE it and Issuer() would need a clone the way Record() does",
					path, f.Name, f.Type)
			}
			if f.Type.Kind() == reflect.Struct && f.Type != reflect.TypeOf(time.Time{}) {
				walk(f.Type, path+"."+f.Name)
			}
		}
	}
	walk(reflect.TypeOf(IssuerInfo{}), "IssuerInfo")

	// The instrument's own zero: if the type had no fields, the loop above
	// would read green over nothing.
	if reflect.TypeOf(IssuerInfo{}).NumField() == 0 {
		t.Fatal("IssuerInfo has no fields, so this test measured nothing")
	}
}

// ---------------------------------------------------------------------------
// THE LEASE-TTL CHANGE — THE EXPIRY. Only StatusValid moves it, and the delay
// is proved at PRODUCTION MAGNITUDE with a fake clock rather than by waiting.
// ---------------------------------------------------------------------------

// ⛔⛔⛔ THE TEST THIS ACTIVATION EXISTS FOR, AND THE REASON IT USES ONE HOUR.
//
// The operator asked for two things that look opposed: an accelerated cycle in
// development, so nobody locks themselves out, AND knowing the delay is
// implemented. They are decoupled by THE INSTRUMENT, not by the value.
//
// ★ A SHORT DEV TTL MAKES A BROKEN MECHANISM INDISTINGUISHABLE FROM A WORKING
// ONE. Run the code from before the lease-TTL change with a five-second TTL and
// watch: nothing ever stops — and the honest observer credits a reachable
// authority, because that is also what a healthy substrate looks like. The
// short TTL COLLAPSES THE DISTINCTION IT WAS SUPPOSED TO MAKE VISIBLE. So the
// mechanism is proved here, at the number that will actually ship, by driving a
// clock rather than a process; the wall-clock value is then free to be seconds
// in development, because the mechanism is known good independently of it.
//
// THE FAKE CLOCK IS Lease.Live's `now` PARAMETER. That is what it was written
// as, and it is the only clock this needs: the expiry is a value on the lease,
// so every position relative to it is a computed time.Time. Nothing sleeps, and
// the elapsed-time arm at the bottom holds that to account. Reverify's own
// time.Now() is deliberately NOT injected — a `now` argument on Reverify would
// be a time supplied by the caller, and the caller is the party the lease
// constrains (see reverify.go's ⛔⛔, and TestTheRefreshTakesNoVerdictFromItsCaller).
//
// ⛔ AND IT ASSERTS THE DISTINCTION, NOT THE OUTCOME. A test that only checked
// "Live goes false eventually" would pass whether or not Unreachable extends —
// the refreshes here would simply push the expiry out and the last arm would
// still find a time after it. So the load-bearing arms are EQUALITY of the
// expiry across unreachable refreshes, and INEQUALITY across a valid one.
func TestUnreachableNeverMovesTheExpiryAndValidDoes(t *testing.T) {
	start := time.Now()

	// ★ ONE HOUR: the default, and the number that ships. Not a test-sized TTL.
	const ttl = time.Hour

	rec := testRecord(t)
	root := newRoot(t, rec)
	exp := testExpectation()
	exp.LeaseTTL = ttl
	iss := agreeingIssuer(StatusValid)
	id := openOK(t, root, exp, iss)

	// T — the first Valid. Everything below is measured from this lease.
	first := id.Issuer().Lease
	if first.Status != StatusValid {
		t.Fatalf("the boot lease is %d, want StatusValid(%d) — this test measures the wrong thing",
			first.Status, StatusValid)
	}
	if want := first.CheckedAt.Add(ttl); !first.ExpiresAt.Equal(want) {
		t.Fatalf("the boot lease expires at %v, want CheckedAt+TTL = %v", first.ExpiresAt, want)
	}
	expiry := first.ExpiresAt

	// T+Δ and T+2Δ — SUSTAINED UNREACHABLE, by all THREE of the paths that
	// produce it, because the defect was in the shared prologue and any one of
	// them would have carried it.
	for _, path := range []struct {
		name  string
		apply func()
	}{
		{"the authority answered StatusUnreachable", func() {
			iss.verifyErr, iss.status = nil, StatusUnreachable
		}},
		{"the authority could not be reached at all", func() {
			iss.verifyErr, iss.status = errors.New("connection refused"), StatusValid
		}},
		{"the authority returned something that is not a verdict", func() {
			iss.verifyErr, iss.status = nil, Status(99)
		}},
	} {
		path.apply()
		info, _ := id.Reverify() // the error is the path's own subject, tested elsewhere
		l := info.Lease

		if l.Status != StatusUnreachable {
			t.Fatalf("%s: Lease.Status = %d, want StatusUnreachable(%d) — this iteration is not "+
				"exercising the path it names", path.name, l.Status, StatusUnreachable)
		}
		// ⛔ THE ARM THAT GOES RED WITHOUT THE FIX.
		if !l.ExpiresAt.Equal(expiry) {
			t.Errorf("%s: the expiry MOVED, %v -> %v (by %v). An unreachable authority that "+
				"renews its own lease is live forever and the TTL prices nothing",
				path.name, expiry, l.ExpiresAt, l.ExpiresAt.Sub(expiry))
		}
		// ...and its control: the refresh DID happen, so the arm above is not
		// reading green over a Reverify that never ran.
		if !l.CheckedAt.After(first.CheckedAt) {
			t.Errorf("%s: CheckedAt %v is not after the first verdict's %v — nothing was refreshed, "+
				"so the equality above measured nothing", path.name, l.CheckedAt, first.CheckedAt)
		}
	}

	last := id.Issuer().Lease

	// ⛔ THE FAKE CLOCK, DRIVEN PAST A ONE-HOUR EXPIRY. Live goes false at
	// exactly T + TTL — where T is the FIRST VALID's CheckedAt, not the last
	// refresh's.
	for _, when := range []struct {
		name string
		now  time.Time
		want bool
	}{
		{"an hour before T+TTL", first.CheckedAt, true},
		{"one minute before T+TTL", expiry.Add(-time.Minute), true},
		{"a nanosecond before T+TTL", expiry.Add(-time.Nanosecond), true},
		{"exactly T+TTL", expiry, false},
		{"a nanosecond after T+TTL", expiry.Add(time.Nanosecond), false},
		{"a full further TTL after T+TTL", expiry.Add(ttl), false},
	} {
		if got := last.Live(when.now); got != when.want {
			t.Errorf("under sustained Unreachable, Live(%s) = %v, want %v", when.name, got, when.want)
		}
	}

	// ★★ AND THE ARM THAT SEPARATES THIS FROM THE DEFECT DIRECTLY. Under the
	// unfixed code the expiry is the LAST refresh's CheckedAt + TTL, which is
	// strictly later than T + TTL, so the substrate is still live one
	// nanosecond before it. Here it must be dead.
	if last.Live(last.CheckedAt.Add(ttl - time.Nanosecond)) {
		t.Error("⛔ the lease is live at the LAST REFRESH's CheckedAt + TTL, which is the expiry " +
			"an unreachable refresh would have minted for itself. Each refresh is pushing the " +
			"expiry out by a full TTL and the authority is live forever")
	}

	// A Valid arriving BEFORE the expiry — and only then — moves it.
	iss.verifyErr, iss.status = nil, StatusValid
	info, err := id.Reverify()
	if err != nil {
		t.Fatalf("Reverify after the authority came back: %v", err)
	}
	revived := info.Lease
	if revived.Status != StatusValid {
		t.Fatalf("Lease.Status = %d, want StatusValid(%d)", revived.Status, StatusValid)
	}
	if !revived.ExpiresAt.After(expiry) {
		t.Errorf("a StatusValid refresh left the expiry at %v (was %v). StatusValid is the ONE "+
			"answer that buys time, and it did not", revived.ExpiresAt, expiry)
	}
	if want := revived.CheckedAt.Add(ttl); !revived.ExpiresAt.Equal(want) {
		t.Errorf("the revived lease expires at %v, want CheckedAt+TTL = %v — the TTL it moved by "+
			"is not the HELD one", revived.ExpiresAt, want)
	}
	// ★ THE MOVE, SHOWN ON THE FAKE CLOCK: at the instant the old expiry fell
	// due, the unreachable lease was dead and the revived one is not. (The
	// distance is small here BECAUSE NO REAL TIME PASSED — a Valid refresh moves
	// the expiry by the wall-clock gap since the last one, which in a test that
	// drives a clock instead of waiting is microseconds. The magnitude of the
	// move is asserted above, against CheckedAt+TTL; this arm is about which
	// side of the old deadline each lease falls on.)
	if last.Live(expiry) {
		t.Fatal("the unreachable lease is live AT the old expiry, so the comparison below has no zero")
	}
	if !revived.Live(expiry) {
		t.Error("the revived lease is not live at the OLD expiry, so a StatusValid answer bought " +
			"no time at all")
	}

	// ⚠ THE CLAUSE'S OTHER HALF, MEASURED: this proved a one-hour delay without
	// waiting for one. An arm that a successor "fixes" by sleeping would fail
	// here — and a sleeping test at production magnitude is a test nobody runs.
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("this test took %v to prove a %v delay. It is supposed to drive a clock, not "+
			"experience one; something in it is waiting", elapsed, ttl)
	}
}

// ⛔ A REVOCATION IS NOT UN-SAID BY AN OUTAGE — the implication of "only
// StatusValid moves the expiry" that does not survive being left to the reader.
//
// A revoked lease still carries a future ExpiresAt; nothing reads it while the
// status is StatusRevoked, because Live refuses that status outright. But
// StatusUnreachable is on Live's LIVE arm. So a refresh that carried a revoked
// lease's expiry forward unexamined would, the moment the directory service
// went down after a revocation, produce a lease that is live again — the
// contract's own scenario (revoked at 09:00) running until 09:59 because of a
// network fault at 09:01.
func TestAnOutageAfterARevocationDoesNotResurrectTheLease(t *testing.T) {
	id, iss, _ := reverifyRoot(t, StatusValid)

	iss.status = StatusRevoked
	revoked, err := id.Reverify()
	if err != nil {
		t.Fatalf("Reverify on a revocation: %v", err)
	}
	if revoked.Lease.Status != StatusRevoked {
		t.Fatalf("Lease.Status = %d, want StatusRevoked(%d) — the revocation this test needs did "+
			"not happen", revoked.Lease.Status, StatusRevoked)
	}
	if revoked.Lease.Live(revoked.Lease.CheckedAt) {
		t.Fatal("the revoked lease is live, so this test's premise is already broken")
	}

	// ...and now the authority cannot be reached at all.
	iss.verifyErr = errors.New("the directory service is down")
	after, _ := id.Reverify()
	l := after.Lease

	if l.Status != StatusUnreachable {
		t.Fatalf("Lease.Status = %d, want StatusUnreachable(%d)", l.Status, StatusUnreachable)
	}
	if l.Live(l.CheckedAt) {
		t.Error("⛔ AN OUTAGE RESURRECTED A REVOKED LEASE. The authority said no, and a network " +
			"fault re-entered through the Unreachable arm and made Live() true again")
	}
	if l.Live(l.CheckedAt.Add(time.Nanosecond)) || l.Live(l.CheckedAt.Add(time.Hour)) {
		t.Error("⛔ the resurrected lease is live at some later instant — the expiry carried " +
			"forward from a revocation is not already lapsed")
	}
	// ⚠ AND THE CONTROL. Lease{} is not live either, so "not live" on its own is
	// consistent with a refresh that wrote nothing at all. This separates them.
	if l.CheckedAt.IsZero() || l.ExpiresAt.IsZero() {
		t.Error("the lease is the ZERO lease, so the arms above pass for a reason that has " +
			"nothing to do with the revocation")
	}
	if !l.CheckedAt.After(revoked.Lease.CheckedAt) {
		t.Error("CheckedAt did not move: the outage refresh is indistinguishable from one that " +
			"was never called")
	}
}
