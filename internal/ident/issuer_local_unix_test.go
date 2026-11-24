//go:build unix

package ident

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// ⚠⚠ THE POPULATION OF EVERY LIVE ARM IN THIS FILE IS ONE.
//
// The subject is the machine the test is running on: one account, one uid, one
// group list, one account database. That is not a sample and it cannot be made
// into one from inside the process — there is no second account to resolve and
// no way to delete the one we are. Stated here once, restated by each live test
// through t.Logf so it appears in the run's own output rather than only in a
// comment nobody prints.
//
// ★ WHAT MAKES THE POPULATION OF ONE WORTH ANYTHING is that the fact is read
// TWICE, THROUGH TWO APIS: the shipped code asks the account database
// (os/user), and the test asks the kernel (os.Getuid, os.Getgid, os.Geteuid).
// Two readings of one fact through different instruments is the only self-check
// available when the subject is the live environment.
//
// ⟹ AND THE ARMS THAT ARE NOT LIVE ARE PURE. runningUID, localPrincipal,
// canonicalID, localSubject and localVerdict are separated from the lookups on
// purpose, so their populations are whatever the table constructs and do not
// depend on which machine this runs on. That is where StatusUnreachable and the
// privilege-transition refusal get a population at all.

// ---------------------------------------------------------------------------
// LIVE — the account this process is running as. Population: ONE, each time.
// ---------------------------------------------------------------------------

// ★ THE ACCEPTANCE TEST. NewIssuer("local") returns a working issuer, and the
// Principal it resolves is checked field by field against instruments that are
// not the one that produced it.
func TestNewIssuerLocalResolvesTheAccountThisProcessRunsAs(t *testing.T) {
	iss, err := NewIssuer("local")
	if err != nil {
		t.Fatalf(`NewIssuer("local") returned an error: %v`, err)
	}
	if iss == nil {
		t.Fatal(`NewIssuer("local") returned a nil Issuer`)
	}

	p, err := iss.Resolve(context.Background())
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	t.Logf("POPULATION 1: the account this test process runs as — uid %d, gid %d, resolved to %q (id %q, %d groups)",
		os.Getuid(), os.Getgid(), p.Name, p.ID, len(p.Groups))

	if p.Authority != AuthorityLocal {
		t.Errorf("Authority = %d, want AuthorityLocal (%d)", p.Authority, AuthorityLocal)
	}
	// The authority must be WRITABLE, which is the other half of the stub's
	// property: a real answer produces a Principal that a codec will persist.
	if _, err := p.Authority.MarshalText(); err != nil {
		t.Errorf("the resolved Principal's authority has no on-disk form: %v", err)
	}

	// ★ THE INDEPENDENT INSTRUMENT. The shipped code never calls os.Getuid or
	// os.Getgid — it takes all five fields out of one account-database record —
	// so this comparison is between the AUTHORITY's record and the KERNEL's
	// numbers, not between a value and itself.
	//
	// ⚠ The ":" is written out here rather than taken from principalIDSeparator
	// deliberately. The form is the identity design's — `POSIX: "uid:gid"` — a
	// fact about the specification, not about this package's constant;
	// deriving it from the constant would make a wrong constant invisible to
	// the one test whose job is to be independent of it.
	wantID := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	if p.ID != wantID {
		t.Errorf("ID = %q, and the kernel says %q. Every permission check in this system compares against that id", p.ID, wantID)
	}

	// ⚠ The one environment in which the gid arm above would legitimately
	// differ, stated so a future failure is read correctly: a process started
	// with its group overridden (systemd `Group=`, sg, setgid) has a real gid
	// that is NOT its account's primary group, and Resolve reports the
	// account's, which is what the installer wrote into install.json. That is
	// not this environment — measured below — and it is the boundary of the
	// claim, not a hole in it.
	if os.Getuid() != os.Geteuid() || os.Getgid() != os.Getegid() {
		t.Fatalf("this process is mid privilege transition (uid %d/%d, gid %d/%d); the assertions above are about a process that is not",
			os.Getuid(), os.Geteuid(), os.Getgid(), os.Getegid())
	}

	if p.Name == "" {
		t.Error("Name is empty, and it is what driver.json's identity.principal_name is held to")
	}
	// A SECOND, REVERSED reading through the authority: name → uid, where
	// Resolve went uid → name. A Name that does not resolve back to this uid is
	// a name this file produced rather than read.
	if back, err := user.Lookup(p.Name); err != nil {
		t.Errorf("the resolved name %q does not resolve back through the account database: %v", p.Name, err)
	} else if back.Uid != strconv.Itoa(os.Getuid()) {
		t.Errorf("the resolved name %q belongs to uid %s, and this process is uid %d", p.Name, back.Uid, os.Getuid())
	}

	// GUID is the AD objectGUID, and it is EMPTY on the local track.
	if p.GUID != "" {
		t.Errorf("GUID = %q; it is the AD objectGUID and it is EMPTY on the local track", p.GUID)
	}

	if len(p.Groups) == 0 {
		t.Fatal("Groups is empty. internal/perm reads it to decide who is an operator, and every account is in at least its primary group — an empty list is an instrument that did not measure")
	}
	if !slices.Contains(p.Groups, strconv.Itoa(os.Getgid())) {
		t.Errorf("Groups %v does not contain this process's gid %d", p.Groups, os.Getgid())
	}
}

// ⛔⛔ THE FENCE FOR "Resolve READS THE OS AND NOTHING ELSE", BEHAVIOURALLY.
//
// This is the test that would have caught the defect the design was changed to
// avoid. current() in $GOROOT/src/os/user/lookup_stubs.go — built whenever cgo
// is off or -tags osusergo is set — makes user.Current() fall back to
// os.Getenv("USER") plus os.UserHomeDir() when the uid has no entry in the
// account database, AND RETURN THAT WITH A NIL ERROR. A Resolve built on
// Current() would therefore answer "who am I" out of a variable the process's
// launcher sets, on a build flag this package does not choose.
//
// ⚠ Reach, stated: on a cgo build the fallback is unreachable, so this arm
// cannot fail here for the reason it exists. It is written anyway, because the
// property it pins — the answer does not move when the environment lies — is
// the property, and the build that can violate it is one `CGO_ENABLED=0` away.
// The structural fence in prohibitions_test.go is what covers it on THIS build:
// os.Getenv cannot be named in these files at all.
func TestResolveDoesNotMoveWhenTheEnvironmentLies(t *testing.T) {
	iss := localIssuer{}
	ctx := context.Background()

	before, err := iss.Resolve(ctx)
	if err != nil {
		t.Fatalf("Resolve, clean environment: %v", err)
	}

	for _, k := range []string{"USER", "LOGNAME", "HOME"} {
		t.Setenv(k, "not-the-account-this-process-runs-as")
	}

	after, err := iss.Resolve(ctx)
	if err != nil {
		t.Fatalf("Resolve, poisoned environment: %v", err)
	}
	t.Logf("POPULATION 2: one account, resolved twice — once clean, once with $USER, $LOGNAME and $HOME poisoned")

	if after.Name != before.Name || after.ID != before.ID || after.Authority != before.Authority {
		t.Errorf("Resolve moved when the environment lied: %+v became %+v. The account database is the authority and the environment is not", before, after)
	}
	if after.Name == "not-the-account-this-process-runs-as" {
		t.Error("Resolve answered out of $USER. The substrate would be taking its identity from whoever launched it")
	}
}

// The two methods must agree about the same account: what Resolve says this
// process is, Verify must still vouch for. A pair that disagreed would fail
// Open on the very identity it had just produced.
func TestResolveAndVerifyAgreeOnTheRunningAccount(t *testing.T) {
	iss := localIssuer{}
	ctx := context.Background()

	p, err := iss.Resolve(ctx)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	status, err := iss.Verify(ctx, p)
	if err != nil {
		t.Fatalf("Verify of the account we are running as: %v", err)
	}
	t.Logf("POPULATION 1: Verify of %q (%s) -> Status(%d)", p.Name, p.ID, status)
	if status != StatusValid {
		t.Errorf("Verify returned Status(%d) for the account this process is running as, want StatusValid (%d)", status, StatusValid)
	}
}

// ★ A REAL REVOKED PATH, END TO END, AGAINST THE REAL AUTHORITY — and it is not
// the one that cannot be built here.
//
// ⚠ THE TWO ARE DIFFERENT CASES AND THE DIFFERENCE IS STATED RATHER THAN
// BLURRED. What this constructs is "the authority does not know this
// principal", by naming a uid no account holds; user.LookupId really is called
// and really does answer UnknownUserIdError. What it does NOT construct is THE
// TRANSITION — an account valid when Open ran and revoked while the substrate
// is running — because that needs the account the test process is running as to
// be deleted, and it cannot delete itself. That arm is a live-stage check with
// the local authority: `usermod`/`userdel` against a real service account.
// It is named, not faked.
func TestVerifyIsRevokedWhenTheAuthorityDoesNotKnowThePrincipal(t *testing.T) {
	uid := uidNoAccountHolds(t)
	p := Principal{
		Authority: AuthorityLocal,
		Name:      "driver-uspcs",
		ID:        fmt.Sprintf("%d:%d", uid, uid),
	}
	t.Logf("POPULATION 1, CONSTRUCTED: uid %d, confirmed unknown to the live account database", uid)

	status, err := localIssuer{}.Verify(context.Background(), p)
	if err != nil {
		t.Fatalf("Verify of an unknown principal returned an error: %v — the authority ANSWERED, and the answer is a verdict", err)
	}
	if status != StatusRevoked {
		t.Errorf("Verify returned Status(%d) for a uid no account holds, want StatusRevoked (%d). StatusUnreachable here would keep the substrate running on an account that does not exist until the TTL ran out",
			status, StatusRevoked)
	}
}

// The same authority, asked about a principal whose NAME no longer binds to its
// uid. Constructible live: this process's own uid under somebody else's name.
func TestVerifyIsRevokedWhenTheNameNoLongerBindsToTheID(t *testing.T) {
	real, err := localIssuer{}.Resolve(context.Background())
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	rebound := real
	rebound.Name = real.Name + "-is-not-this-account"
	t.Logf("POPULATION 1, CONSTRUCTED: id %q (real) under name %q (not this account's)", rebound.ID, rebound.Name)

	status, err := localIssuer{}.Verify(context.Background(), rebound)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if status != StatusRevoked {
		t.Errorf("Verify returned Status(%d) for a uid rebound to a different name, want StatusRevoked (%d)", status, StatusRevoked)
	}
}

// uidNoAccountHolds finds a uid the live account database does not know, and
// FAILS rather than skipping if it cannot — a skip here would be this file
// deciding it had nothing to measure.
func uidNoAccountHolds(t *testing.T) int {
	t.Helper()
	const from, to = 60000, 61000
	for uid := from; uid < to; uid++ {
		_, err := user.LookupId(strconv.Itoa(uid))
		if err == nil {
			continue
		}
		var unknown user.UnknownUserIdError
		if errors.As(err, &unknown) {
			return uid
		}
		t.Fatalf("looking for a free uid, uid %d answered %v — that is the account database failing, not a free uid, and every verdict in this file rests on telling those apart", uid, err)
	}
	t.Fatalf("every uid in [%d,%d) is held by an account on this machine, so there is no unknown principal to construct", from, to)
	return -1
}

// ---------------------------------------------------------------------------
// REFUSALS — a malformed Principal is the CALLER's fault, never the
// AUTHORITY's verdict.
// ---------------------------------------------------------------------------

// ⛔ Measured, and it is why the validation runs BEFORE the lookup:
// user.LookupId("-1") answers UnknownUserIdError, which this file's own rule
// turns into StatusRevoked — a FATAL start error, in the authority's name, over
// a digit. And user.LookupId("abc") answers an error that is not
// UnknownUserIdError, which would read as StatusUnreachable and keep the
// substrate running on the TTL because of a typo.
func TestVerifyRefusesAPrincipalItCannotAskAbout(t *testing.T) {
	ok := Principal{Authority: AuthorityLocal, Name: "driver-uspcs", ID: "1000:1000"}
	edit := func(f func(*Principal)) Principal {
		p := ok
		f(&p)
		return p
	}
	// ⚠ EACH CASE ASSERTS THE MESSAGE IT IS ENTITLED TO, and that is the
	// ident.Open change's fix applied before the same defect could land here.
	// Several of these inputs are refusable by more than one arm —
	// "1000:1000:1000" is caught by the gid's canonical check, not by any
	// third-field guard; "" is caught by the separator's absence and would also
	// be caught by the uid's — and a table that asserted only "it refused"
	// could not tell which fired, so deleting an arm would leave it green. The
	// fragment is checked ALONGSIDE the sentinel, never instead of it: the
	// sentinel is the behaviour, the fragment is which door.
	cases := []struct {
		name     string
		p        Principal
		fragment string
	}{
		{"the AD authority's principal, put to the local authority's client", edit(func(p *Principal) { p.Authority = AuthorityAD }), "LOCAL authority's client"},
		{"the invalid zero authority", edit(func(p *Principal) { p.Authority = AuthorityUnset }), "LOCAL authority's client"},
		{"an authority out of range", edit(func(p *Principal) { p.Authority = authorityMax }), "LOCAL authority's client"},
		{"no name — half the binding the verdict is about", edit(func(p *Principal) { p.Name = "" }), "carries no name"},
		{"no id at all", edit(func(p *Principal) { p.ID = "" }), "there is no"},
		{"a uid with no gid", edit(func(p *Principal) { p.ID = "1000" }), "there is no"},
		{"three fields where the POSIX form has two", edit(func(p *Principal) { p.ID = "1000:1000:1000" }), "the gid"},
		{"a non-numeric uid — measured: LookupId answers a NON-UnknownUserId error", edit(func(p *Principal) { p.ID = "abc:1000" }), "the uid"},
		{"a non-numeric gid", edit(func(p *Principal) { p.ID = "1000:abc" }), "the gid"},
		{"a NEGATIVE uid — measured: LookupId answers UnknownUserIdError, i.e. REVOKED", edit(func(p *Principal) { p.ID = "-1:1000" }), "the uid"},
		{"a negative gid", edit(func(p *Principal) { p.ID = "1000:-1" }), "the gid"},
		{"a zero-padded uid, which is not what the account record returns", edit(func(p *Principal) { p.ID = "01000:1000" }), "the uid"},
		{"a signed uid, which parses and is not canonical", edit(func(p *Principal) { p.ID = "+1000:1000" }), "the uid"},
		{"a space, which strconv would not take but a reader might paste", edit(func(p *Principal) { p.ID = " 1000:1000" }), "the uid"},
		{"the separator alone", edit(func(p *Principal) { p.ID = ":" }), "the uid"},
		{"a uid that overflows an int", edit(func(p *Principal) { p.ID = "99999999999999999999:1000" }), "the uid"},
		{"the zero Principal — every field invalid at once", Principal{}, "LOCAL authority's client"},
	}
	for _, c := range cases {
		status, err := localIssuer{}.Verify(context.Background(), c.p)
		if err == nil {
			t.Errorf("%s: Verify(%+v) returned Status(%d) and NO ERROR — a refusal wearing a verdict's clothes", c.name, c.p, status)
			continue
		}
		if !errors.Is(err, ErrMalformedPrincipal) {
			t.Errorf("%s: error %v does not match ErrMalformedPrincipal", c.name, err)
		}
		if !strings.Contains(err.Error(), c.fragment) {
			t.Errorf("%s: refused by the wrong arm — the message is %q and this case is entitled to one naming %q", c.name, err, c.fragment)
		}
		// ⛔ THE PROPERTY THE VALUE-TYPES CHANGE ESTABLISHED AND THIS FILE
		// HOLDS: the named error arrives WITH the type's invalid zero value, so
		// a caller who drops the error still cannot proceed as though the
		// authority had answered.
		if status != StatusUnset {
			t.Errorf("%s: Verify returned Status(%d) beside its error; a refusal is not a verdict", c.name, status)
		}
	}
	t.Logf("POPULATION %d, all constructed, none of them touching the live account database", len(cases))
}

// A cancelled context is a refusal too, and it must carry the same invalid zero
// values. Without this, the ctx parameter on both methods would be a promise
// nothing keeps.
func TestBothMethodsRefuseACancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	iss := localIssuer{}

	p, err := iss.Resolve(ctx)
	if err == nil {
		t.Errorf("Resolve on a cancelled context returned %+v and no error", p)
	} else {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Resolve error %v does not match context.Canceled", err)
		}
		if !errors.Is(err, ErrLocalAccountLookup) {
			t.Errorf("Resolve error %v does not match ErrLocalAccountLookup — a caller cannot tell which door it came from", err)
		}
		if p.Authority != AuthorityUnset {
			t.Errorf("Resolve returned a Principal with authority %d beside its error", p.Authority)
		}
	}

	status, err := iss.Verify(ctx, Principal{Authority: AuthorityLocal, Name: "driver-uspcs", ID: "1000:1000"})
	if err == nil {
		t.Errorf("Verify on a cancelled context returned Status(%d) and no error", status)
	} else {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Verify error %v does not match context.Canceled", err)
		}
		if status != StatusUnset {
			t.Errorf("Verify returned Status(%d) beside its error", status)
		}
	}
}

// ⛔ THE PROPERTY, SWEPT ACROSS EVERY VERIFY PATH THIS FILE HAS. Never
// StatusUnset with a nil error — a caller who drops the error must still be
// unable to proceed — and its converse, which this implementation also holds:
// an error never arrives beside a usable verdict.
//
// It is a sweep rather than an assertion inside each test because the property
// is about the METHOD, not about any one case, and a new branch added later
// gets caught here only if the case list is the one place branches are listed.
func TestNoVerifyPathReturnsStatusUnsetWithANilError(t *testing.T) {
	live, err := localIssuer{}.Resolve(context.Background())
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	type probe struct {
		name string
		ctx  context.Context
		p    Principal
	}
	probes := []probe{
		{"the live account", context.Background(), live},
		{"a uid no account holds", context.Background(), Principal{Authority: AuthorityLocal, Name: "x", ID: fmt.Sprintf("%d:0", uidNoAccountHolds(t))}},
		{"a rebound name", context.Background(), func() Principal { p := live; p.Name += "-not"; return p }()},
		{"a foreign authority", context.Background(), Principal{Authority: AuthorityAD, Name: "x", ID: "1000:1000"}},
		{"an unparseable id", context.Background(), Principal{Authority: AuthorityLocal, Name: "x", ID: "nope"}},
		{"a negative uid", context.Background(), Principal{Authority: AuthorityLocal, Name: "x", ID: "-1:0"}},
		{"the zero Principal", context.Background(), Principal{}},
		{"a cancelled context", cancelled, live},
	}
	for _, pr := range probes {
		status, err := localIssuer{}.Verify(pr.ctx, pr.p)
		if status == StatusUnset && err == nil {
			t.Errorf("%s: Verify returned StatusUnset with a NIL ERROR — a caller that drops the error proceeds on a non-verdict", pr.name)
		}
		if err != nil && status != StatusUnset {
			t.Errorf("%s: Verify returned Status(%d) beside an error (%v); a refusal must not carry a usable verdict", pr.name, status, err)
		}
		if status >= statusMax {
			t.Errorf("%s: Verify returned Status(%d), which is outside the declared vocabulary", pr.name, status)
		}
	}
	t.Logf("POPULATION %d verify paths swept", len(probes))
}

// ---------------------------------------------------------------------------
// PURE — the arms whose population does not depend on this machine.
// ---------------------------------------------------------------------------

// ★ WHERE StatusUnreachable GETS A POPULATION. It cannot be produced end to end
// on a working machine: it needs an account database that fails WITHOUT saying
// "no such user", which on a real install means an NSS backend — LDAP, SSSD,
// systemd-homed — that is down. So the decision is taken as a pure function
// over the lookup's result and every arm of it is executed here.
//
// The rule this table holds the code to: a network partition is not a
// revocation. Revoked is fatal at Open; Unreachable is a
// lease the TTL runs out on. The whole difference is one errors.As.
func TestLocalVerdictIsThreeValuedOnTheRightAxis(t *testing.T) {
	p := Principal{Authority: AuthorityLocal, Name: "driver-uspcs", ID: "1000:1000"}
	bound := &user.User{Uid: "1000", Gid: "1000", Username: "driver-uspcs"}

	cases := []struct {
		name    string
		u       *user.User
		err     error
		want    Status
		wantErr bool
	}{
		{"the account is there and the binding has not moved", bound, nil, StatusValid, false},
		{"THE AUTHORITY ANSWERED NO — there is no such account", nil, user.UnknownUserIdError(1000), StatusRevoked, false},
		{"the same answer, WRAPPED, as a client that adds context would return it", nil, fmt.Errorf("looking up uid 1000: %w", user.UnknownUserIdError(1000)), StatusRevoked, false},
		{"THE AUTHORITY COULD NOT BE ASKED — an NSS backend timed out", nil, errors.New("nss: connection to sssd timed out"), StatusUnreachable, false},
		{"the same, wrapped", nil, fmt.Errorf("looking up uid 1000: %w", errors.New("i/o timeout")), StatusUnreachable, false},
		{"a permission error reading the database is NOT a revocation", nil, os.ErrPermission, StatusUnreachable, false},
		{"the uid has been rebound to a different account NAME", &user.User{Uid: "1000", Gid: "1000", Username: "somebody-else"}, nil, StatusRevoked, false},
		{"the account's PRIMARY GROUP has moved under the install", &user.User{Uid: "1000", Gid: "1001", Username: "driver-uspcs"}, nil, StatusRevoked, false},
		{"the account's UID has moved", &user.User{Uid: "1001", Gid: "1000", Username: "driver-uspcs"}, nil, StatusRevoked, false},
		{"neither a record nor an error — the lookup broke its own contract", nil, nil, StatusUnset, true},
	}
	for _, c := range cases {
		got, err := localVerdict(p, c.u, c.err)
		if got != c.want {
			t.Errorf("%s: localVerdict = Status(%d), want Status(%d)", c.name, got, c.want)
		}
		if (err != nil) != c.wantErr {
			t.Errorf("%s: localVerdict error = %v, wantErr = %v", c.name, err, c.wantErr)
		}
		if got == StatusUnset && err == nil {
			t.Errorf("%s: StatusUnset with a nil error", c.name)
		}
	}

	// ⚠ THE INSTRUMENT'S OWN ZERO. Without this the table above is consistent
	// with a localVerdict that returns one constant: three of the ten arms want
	// StatusRevoked and any always-Revoked implementation would pass those
	// three while failing the rest — but a reader cannot see that from a green
	// run. Counting the distinct verdicts the table actually elicited says it.
	seen := map[Status]int{}
	for _, c := range cases {
		got, _ := localVerdict(p, c.u, c.err)
		seen[got]++
	}
	if len(seen) != int(statusMax) {
		t.Errorf("this table elicited %d distinct statuses (%v) out of the %d the vocabulary declares; an arm of Verify has no population here",
			len(seen), seen, statusMax)
	}
	t.Logf("POPULATION %d constructed lookup results, eliciting %d distinct statuses: %v", len(cases), len(seen), seen)
}

// ⛔ A PRIVILEGE TRANSITION IS A REFUSAL, NOT A CHOICE — and the LIVE
// population of that refusal is ZERO, which is said out loud rather than left
// for a reader to assume.
//
// The test process's real and effective uid are equal and cannot be made to
// differ from inside it: that needs a setuid binary, which go test does not
// build and this activation may not install. So the decision is exercised as a
// pure function, where the disagreeing case is constructible, and the live arm
// is the agreement only.
func TestRunningUIDRefusesAPrivilegeTransition(t *testing.T) {
	cases := []struct {
		name            string
		real, effective int
		want            int
		wantErr         bool
	}{
		{"an ordinary process: they agree", 1000, 1000, 1000, false},
		{"root, where they also agree", 0, 0, 0, false},
		{"a setuid-root binary launched by a user", 1000, 0, -1, true},
		{"root that has dropped its effective uid", 0, 1000, -1, true},
	}
	for _, c := range cases {
		got, err := runningUID(c.real, c.effective)
		if (err != nil) != c.wantErr {
			t.Errorf("%s: runningUID(%d,%d) error = %v, wantErr = %v", c.name, c.real, c.effective, err, c.wantErr)
		}
		if got != c.want {
			t.Errorf("%s: runningUID(%d,%d) = %d, want %d", c.name, c.real, c.effective, got, c.want)
		}
		if err != nil && !errors.Is(err, ErrLocalAccountLookup) {
			t.Errorf("%s: error %v does not match ErrLocalAccountLookup", c.name, err)
		}
	}
	t.Logf("POPULATION 4 constructed; LIVE POPULATION OF THE REFUSAL: 0 — this process is uid %d/%d and cannot be made to disagree with itself",
		os.Getuid(), os.Geteuid())
}

// localPrincipal refuses a record it cannot mirror, rather than mirroring part
// of one. Every arm returns the INVALID zero Principal beside its error.
func TestLocalPrincipalRefusesARecordItCannotMirror(t *testing.T) {
	groups := []string{"1000", "998"}
	cases := []struct {
		name   string
		u      *user.User
		groups []string
	}{
		{"no record at all", nil, groups},
		{"a record with no username", &user.User{Uid: "1000", Gid: "1000"}, groups},
		{"a uid that is not decimal", &user.User{Uid: "root", Gid: "1000", Username: "root"}, groups},
		{"a gid that is not decimal", &user.User{Uid: "1000", Gid: "wheel", Username: "alice"}, groups},
		{"a zero-padded uid, which would not compare equal to install.json's", &user.User{Uid: "01000", Gid: "1000", Username: "alice"}, groups},
		{"a negative uid", &user.User{Uid: "-1", Gid: "1000", Username: "alice"}, groups},
		{"NO GROUPS AT ALL — an instrument that did not measure", &user.User{Uid: "1000", Gid: "1000", Username: "alice"}, nil},
		{"an empty, non-nil group list, which is the same absence", &user.User{Uid: "1000", Gid: "1000", Username: "alice"}, []string{}},
	}
	for _, c := range cases {
		p, err := localPrincipal(c.u, c.groups)
		if err == nil {
			t.Errorf("%s: localPrincipal returned %+v and no error", c.name, p)
			continue
		}
		if !errors.Is(err, ErrLocalAccountLookup) {
			t.Errorf("%s: error %v does not match ErrLocalAccountLookup", c.name, err)
		}
		if p.Authority != AuthorityUnset {
			t.Errorf("%s: refused and still returned authority %d", c.name, p.Authority)
		}
		if _, marshalErr := p.Authority.MarshalText(); marshalErr == nil {
			t.Errorf("%s: the refused Principal has a writable authority — it would persist as a real record", c.name)
		}
	}

	// The positive arm, so the eight above are not a suite that refuses
	// everything. A guard that never passes is indistinguishable from a guard
	// that never measures.
	//
	// ⚠ ITS uid AND gid DIFFER, AND THAT IS THE MUTATION ROUND'S FINDING. The
	// fixture was 1000:1000 and the account this test runs as is also 1000:1000,
	// so swapping the two halves of the assembled ID changed nothing anywhere in
	// the suite. A fixture whose two fields hold the same value cannot
	// distinguish them, and this is the third place in this file where that
	// shape was found by mutating rather than by reading.
	good, err := localPrincipal(&user.User{Uid: "1000", Gid: "2000", Username: "driver-uspcs"}, groups)
	if err != nil {
		t.Fatalf("localPrincipal refused a well-formed record: %v", err)
	}
	if good.ID != "1000:2000" {
		t.Errorf("ID = %q, want %q — uid first, gid second (the identity design)", good.ID, "1000:2000")
	}
	if good.Name != "driver-uspcs" || good.Authority != AuthorityLocal || good.GUID != "" {
		t.Errorf("localPrincipal built %+v from a well-formed record", good)
	}
	if !reflect.DeepEqual(good.Groups, groups) {
		t.Errorf("Groups = %v, want %v", good.Groups, groups)
	}
	t.Logf("POPULATION %d refusals + 1 acceptance, all constructed", len(cases))
}

// canonicalID is EXACT, not merely numeric. Everything it rejects parses as a
// number, and none of it is what an account record returns — so accepting it
// would make Verify's byte comparison against that record fail on a value it
// had just called well-formed.
func TestCanonicalIDIsExactNotMerelyNumeric(t *testing.T) {
	good := []string{"0", "1", "1000", "65534", "4294967294"}
	bad := []string{"", " ", "01000", " 1000", "1000 ", "+1000", "-1", "-0", "abc", "1000:1000", "1e3", "0x3e8", "99999999999999999999"}
	for _, s := range good {
		if err := canonicalID(s); err != nil {
			t.Errorf("canonicalID(%q) = %v, want nil — that is the form an account record returns", s, err)
		}
	}
	for _, s := range bad {
		if err := canonicalID(s); err == nil {
			t.Errorf("canonicalID(%q) = nil; it is not the form an account record returns", s)
		}
	}
	t.Logf("POPULATION %d accepted + %d rejected, all constructed", len(good), len(bad))
}

// ---------------------------------------------------------------------------
// THE SHAPE — reflection, for what no behavioural test can reach.
// ---------------------------------------------------------------------------

// ⛔ THE SUBSTRATE CANNOT ISSUE ITSELF, ON THE CONCRETE TYPE TOO.
//
// TestIssuerHasNoMintingMethod reflects over the INTERFACE, and an interface
// cannot see a method that is not in it: a Mint added to localIssuer would
// satisfy that test completely and still be callable by anything holding the
// concrete value — which, inside this package, is everything. This is the fence
// for the half that test cannot reach.
//
// The zero-field assertion is the same absence from the other side: a field is
// state, and state on this type would be an answer that something other than
// the authority had set.
func TestTheLocalIssuerConcreteTypeHasNoProducerEither(t *testing.T) {
	rt := reflect.TypeOf(localIssuer{})
	if rt.NumField() != 0 {
		t.Errorf("localIssuer has %d fields; every answer it gives is fetched from the authority when it is asked, so there is nothing for a field to hold but a value something else set", rt.NumField())
	}

	want := []string{"Resolve", "Verify"}
	for _, probe := range []reflect.Type{rt, reflect.PointerTo(rt)} {
		var got []string
		for i := 0; i < probe.NumMethod(); i++ {
			got = append(got, probe.Method(i).Name)
		}
		sort.Strings(got)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%v's method set is %v, want exactly %v — a producer here makes the substrate its own authority, and the interface test cannot see it", probe, got, want)
		}
	}

	// And the selector really does return THIS type, so the fence is on the
	// object NewIssuer hands out rather than on one nothing reaches.
	iss, err := NewIssuer("local")
	if err != nil {
		t.Fatalf(`NewIssuer("local"): %v`, err)
	}
	if got := reflect.TypeOf(iss); got != rt {
		t.Errorf(`NewIssuer("local") returned %v, and the type this test fences is %v`, got, rt)
	}
}

// ★★ VERIFY'S SUBJECT IS THE PRINCIPAL IT WAS HANDED, NEVER THIS PROCESS —
// AND THIS TEST EXISTS BECAUSE THE MUTATION ROUND PROVED THE SUITE COULD NOT
// TELL. Replacing the lookup key with os.Getuid() left every other test in this
// file GREEN: the live case names this process anyway, and both revoked cases
// were caught by localVerdict's name and id comparisons before the wrong lookup
// could show. Two mechanisms, one outcome, exactly the shape the value-types
// change, the permission model's second build and the ident.Open change each
// met once.
//
// Separating them needs a SECOND REAL ACCOUNT — one this process is not — so
// that "looked up p" and "looked up me" give different answers. That is also
// the only arm in this file whose live population is TWO.
//
// ⚠ It matters beyond tidiness: internal/session calls Verify, through
// Identity.Reverify, at every window boundary where the lease in force is no
// longer live, with the ROOT-OWNED record's principal, as Open's iss.Verify
// call does. A Verify that answered about the running process would report
// StatusValid for a principal it had never looked at, and the lease would be
// renewed forever on an account that had been deleted.
func TestVerifysSubjectIsThePrincipalAndNotThisProcess(t *testing.T) {
	other := anAccountThisProcessIsNot(t)
	p := Principal{
		Authority: AuthorityLocal,
		Name:      other.Username,
		ID:        other.Uid + ":" + other.Gid,
	}
	t.Logf("POPULATION 2 live accounts: this process is uid %d, and the principal under test is %q (%s)",
		os.Getuid(), p.Name, p.ID)

	status, err := localIssuer{}.Verify(context.Background(), p)
	if err != nil {
		t.Fatalf("Verify of a real account that is not this process: %v", err)
	}
	if status != StatusValid {
		t.Errorf("Verify returned Status(%d) for %q, a real account this authority knows, want StatusValid (%d). "+
			"A Verify that looked up THIS PROCESS instead of the principal would answer about the wrong account and could not be caught by any case that names this one",
			status, p.Name, StatusValid)
	}
}

// anAccountThisProcessIsNot finds a real account with a different uid, and
// FAILS rather than skipping — a skip would be this file deciding the machine
// had nothing to measure, which is how a suite comes to have a population it
// never counted.
func anAccountThisProcessIsNot(t *testing.T) *user.User {
	t.Helper()
	me := os.Getuid()
	for uid := 0; uid < 1000; uid++ {
		if uid == me {
			continue
		}
		u, err := user.LookupId(strconv.Itoa(uid))
		if err == nil && u.Username != "" {
			return u
		}
	}
	t.Fatalf("no account other than uid %d was found in [0,1000) on this machine, so Verify's subject cannot be separated from this process", me)
	return nil
}

// ★ localSubject's ACCEPT path returns a VALUE, and until the mutation round
// nothing asserted it. Swapping the uid half for the gid half stayed green
// across the whole suite, because every principal the other tests construct has
// uid == gid — a fixture that cannot distinguish the thing it is checking, over
// a population where the two halves happen to be the same number.
func TestLocalSubjectReturnsTheUIDAndNotTheGID(t *testing.T) {
	cases := []struct {
		id   string
		want int
	}{
		{"1000:2000", 1000},
		{"2000:1000", 2000},
		{"0:1000", 0},
		{"1000:0", 1000},
	}
	for _, c := range cases {
		got, err := localSubject(Principal{Authority: AuthorityLocal, Name: "driver-uspcs", ID: c.id})
		if err != nil {
			t.Errorf("localSubject(%q): %v", c.id, err)
			continue
		}
		if got != c.want {
			t.Errorf("localSubject(%q) = %d, want %d — the uid is the half the authority is keyed by", c.id, got, c.want)
		}
	}
	t.Logf("POPULATION %d constructed ids, every one of them with uid != gid", len(cases))
}
