//go:build unix

package ident

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"strconv"
	"strings"
)

// The LOCAL sovereignty track's issuer: the local OS account database is the
// authority, and this file is the client for talking to it.
//
// ⛔⛔ IT READS THE OS AND NOTHING ELSE. Not identity/install.json, not the
// Expectation, not driver.json, not run/lease.json, not any value this project
// wrote. Open's job is to COMPARE this file's answer against the root-owned
// record; a Resolve that had already read that record would be comparing the
// record with itself, and the whole ownership argument — two facts, two owners,
// the root-owned one wins — would be one fact wearing two names.
//
// That is a prohibition, so it is fenced structurally rather than hoped for.
// TestTheLocalIssuerCannotReachAnythingThisProjectWrote walks this file's AST
// for the package's own record vocabulary, and
// TestTheLocalIssuerCanOnlyAskTheAccountDatabase pins its import set and the
// set of os functions it may call. Both reach the !unix sibling too, because
// go/parser ignores build tags.
//
// ⚠ AND `user.Current()` IS NOT USED, FOR A MEASURED REASON.
// current() in $GOROOT/src/os/user/lookup_stubs.go — the implementation built
// whenever cgo is off or -tags osusergo is set — falls back to
// os.Getenv("USER") and os.UserHomeDir() when the uid has no entry in the
// account database, and returns that with a NIL ERROR. Under a build flag this
// package does not control, Current() therefore answers "who am I" out of an
// environment variable the launcher sets. user.LookupId has no such path on
// either build, so it is what this file asks.
// TestResolveDoesNotMoveWhenTheEnvironmentLies is the behavioural half of that
// fence.

// localIssuer is the local OS account authority's client. It is a STRUCT WITH
// NO FIELDS on purpose: every answer it gives is fetched from the authority at
// the moment it is asked, so there is no state on it that could be set by
// anything, and nothing to configure into a different answer.
//
// ⛔ Its method set is Resolve and Verify and nothing else. Issuer's absence of
// a producer is fenced by TestIssuerHasNoMintingMethod, but that test reflects
// over the INTERFACE: a Mint added to this concrete type would satisfy it and
// still be callable by anyone holding the concrete value.
// TestTheLocalIssuerConcreteTypeHasNoProducerEither is the fence for that.
type localIssuer struct{}

// newLocalIssuer is the "local" branch of NewIssuer's table. Its !unix sibling
// has the same signature and returns the stub, so the selector is a PATH on
// every platform: NewIssuer("local") never returns nil, and on a platform whose
// account database this activation cannot reach it returns a real object whose
// methods carry ErrLocalIssuerNotImplemented.
func newLocalIssuer() Issuer { return localIssuer{} }

// principalIDSeparator is the one place Principal.ID's POSIX form "uid:gid"
// (the identity design) is spelled. The formatter and the parser both derive
// from it, because a separator written down twice can disagree with itself.
// ⟹ it moved to layout.go and became exported when the ELEVATED INSTALLER
// arrived: that party WRITES this string into the record and localVerdict below
// compares the result byte for byte. Kept as an alias here so this file reads
// as it did.
const principalIDSeparator = PrincipalIDSeparator

// Resolve answers WHO THIS PROCESS IS RUNNING AS, out of the local account
// database and out of nothing else.
//
// ★ ALL FIVE FIELDS COME FROM ONE LOOKUP. Principal is "the AUTHORITY'S record
// of an account, MIRRORED" (its doc comment), so every field mirrors the same
// record and they cannot disagree with each other. Reading the id from the
// kernel and the name from the account database would put two content-bearing
// copies of one binding inside one struct — the defect IssuerInfo's comment
// permits for Authority/Selector only because those two come from files with
// DIFFERENT OWNERS, which is not the case here.
//
// ⟹ os.Getuid/os.Getgid are consequently the INDEPENDENT INSTRUMENT, and they
// live in the test rather than here. Two readings of one fact through two APIs
// is the only self-check available when the subject is the live machine, and it
// is only a check if the shipped code did not already use both.
func (localIssuer) Resolve(ctx context.Context) (Principal, error) {
	if err := ctx.Err(); err != nil {
		return Principal{}, fmt.Errorf("%w: the caller's context ended before the local account "+
			"database was asked who this process is running as: %w", ErrLocalAccountLookup, err)
	}

	uid, err := runningUID(os.Getuid(), os.Geteuid())
	if err != nil {
		return Principal{}, err
	}

	u, err := user.LookupId(strconv.Itoa(uid))
	if err != nil {
		return Principal{}, fmt.Errorf("%w: the local account database has no record for uid %d, "+
			"which is the uid this process is running as: %v", ErrLocalAccountLookup, uid, err)
	}

	// The account's group ids, from the SAME record. These are the authority's
	// memberships for the ACCOUNT, which is what a Principal mirrors — not the
	// process's supplementary groups, which a caller can narrow with setgroups
	// and which would make Principal.Groups a fact about this process rather
	// than about the account the install was issued to.
	groups, err := u.GroupIds()
	if err != nil {
		return Principal{}, fmt.Errorf("%w: reading the group ids of %q from the local account "+
			"database: %v", ErrLocalAccountLookup, u.Username, err)
	}

	return localPrincipal(u, groups)
}

// Verify asks whether the authority still vouches for p.
//
// ⚠ ITS SUBJECT IS THE ARGUMENT, NEVER THIS PROCESS. Open calls it with
// rec.Principal — the ROOT-OWNED record's principal (Open's iss.Verify call) —
// not with what Resolve returned, and internal/session calls it, through
// Identity.Reverify, at a window boundary where the lease in force is no longer
// live, with the same value. A Verify that consulted os.Getuid would be
// answering a question about the caller instead of about p, and would report
// StatusValid for a principal it had never looked at.
//
// ★ THE THREE-VALUED SPLIT IS THE ONE DECISION IN THIS FILE THAT COSTS
// SOMETHING TO GET WRONG. The identity design: "a network partition is not a
// revocation." StatusRevoked is fatal at Open, so reading a transient NSS
// failure as revocation stops the substrate for a reason the authority never
// gave; reading a deleted account as unreachable keeps it running on an account
// that no longer exists until the TTL runs out. The whole distinction rests on
// one type test, in localVerdict.
func (localIssuer) Verify(ctx context.Context, p Principal) (Status, error) {
	if err := ctx.Err(); err != nil {
		return StatusUnset, fmt.Errorf("%w: the caller's context ended before the local account "+
			"database was asked to verify %q: %w", ErrLocalAccountLookup, p.Name, err)
	}

	// ⚠ VALIDATED BEFORE THE LOOKUP, and this ordering is load-bearing.
	// Measured: user.LookupId("-1") returns UnknownUserIdError, which this
	// file's own rule turns into StatusRevoked — a FATAL start error produced
	// by a malformed digit, with the authority's name on a verdict it never
	// gave. And user.LookupId("abc") returns an error that is NOT
	// UnknownUserIdError, which would read as StatusUnreachable, so a typo
	// would keep the substrate running on the TTL. A refusal is the caller's
	// fault; a verdict is the authority's, and they must not be confused.
	uid, err := localSubject(p)
	if err != nil {
		return StatusUnset, err
	}

	u, lookupErr := user.LookupId(strconv.Itoa(uid))
	return localVerdict(p, u, lookupErr)
}

// runningUID reduces the process's real and effective uid to the ONE account
// this process is running as, or refuses.
//
// ⛔ A DISAGREEMENT IS A REFUSAL, NOT A CHOICE. The effective uid is what the
// kernel checks file access against, so it is the one every ACL argument in
// this system is about; the real uid is what the account database is
// conventionally keyed by. Where they differ this process is mid privilege
// transition and there is no single account it "is running as" — and silently
// picking one would put a value this file chose into the field Open compares
// against the root-owned record. It is separated from Resolve so that the
// refusal has a population: the live process cannot be made to disagree with
// itself without a setuid binary, so the arms are exercised as a pure function
// and the LIVE population of the refusal is stated as ZERO in its test.
func runningUID(real, effective int) (int, error) {
	if real != effective {
		return -1, fmt.Errorf("%w: this process's real uid is %d and its effective uid is %d. "+
			"A process mid privilege transition is not running as one account, and choosing "+
			"either one here would be this file deciding an identity rather than reading it",
			ErrLocalAccountLookup, real, effective)
	}
	return effective, nil
}

// localPrincipal turns one account-database record into a Principal, or
// refuses. Pure, so every arm below has a population that does not depend on
// which machine the test runs on.
func localPrincipal(u *user.User, groups []string) (Principal, error) {
	if u == nil {
		return Principal{}, fmt.Errorf("%w: the local account database returned neither a record "+
			"nor an error", ErrLocalAccountLookup)
	}
	if u.Username == "" {
		return Principal{}, fmt.Errorf("%w: the local account database returned a record for uid "+
			"%q with an empty username, and principal.name is what driver.json's "+
			"identity.principal_name is held to", ErrLocalAccountLookup, u.Uid)
	}
	if err := canonicalID(u.Uid); err != nil {
		return Principal{}, fmt.Errorf("%w: the account record's uid: %v", ErrLocalAccountLookup, err)
	}
	if err := canonicalID(u.Gid); err != nil {
		return Principal{}, fmt.Errorf("%w: the account record's gid: %v", ErrLocalAccountLookup, err)
	}
	// ⚠ AN EMPTY GROUP LIST IS A REFUSAL AND NOT AN EMPTY PRINCIPAL. Groups is
	// read by internal/perm to decide who is an operator, so a Principal
	// carrying none would be a POLICY claim this file invented out of an
	// instrument that returned nothing — a guard reading green over a
	// population of zero. Every account is in at least its primary group, so a
	// list of length zero means the lookup did not happen, not that the account
	// is in nothing.
	if len(groups) == 0 {
		return Principal{}, fmt.Errorf("%w: the local account database returned no group ids at "+
			"all for %q. Every account is in at least its primary group, so an empty list is an "+
			"instrument that did not measure, not an account that belongs to nothing",
			ErrLocalAccountLookup, u.Username)
	}
	return Principal{
		Authority: AuthorityLocal,
		Name:      u.Username,
		ID:        u.Uid + principalIDSeparator + u.Gid,
		// GUID is EMPTY on the local track: it is the AD objectGUID, and
		// there is no local analogue. Inventing one would be a
		// self-issued identifier in the struct whose whole value is that this
		// process did not author it.
		GUID:   "",
		Groups: groups,
	}, nil
}

// localSubject extracts the uid this Principal is about, or refuses to ask.
//
// It refuses rather than guessing because everything it rejects would otherwise
// reach user.LookupId and come back as a VERDICT — see Verify's comment on the
// measured "-1" and "abc" cases.
func localSubject(p Principal) (int, error) {
	if p.Authority != AuthorityLocal {
		return -1, fmt.Errorf("%w: this is the LOCAL authority's client and the principal %q "+
			"carries authority %d. Answering about a principal a different authority issued "+
			"would be one authority vouching for another's record",
			ErrMalformedPrincipal, p.Name, uint8(p.Authority))
	}
	if p.Name == "" {
		return -1, fmt.Errorf("%w: the principal carries no name, and the name is half of the "+
			"binding this verdict is about", ErrMalformedPrincipal)
	}
	// ⚠ THE SEPARATOR IS THE ONLY THING TESTED HERE, AND THAT IS A FINDING
	// FROM THIS FILE'S OWN MUTATION ROUND. The obvious extra guard —
	// `|| strings.Contains(gidText, principalIDSeparator)`, for an id with a
	// third field — was written, and a mutation deleting it stayed GREEN:
	// strings.Cut splits on the FIRST separator, so a third field lands inside
	// gidText, where canonicalID rejects it for not being decimal. Two
	// mechanisms, one outcome, and the test could not tell which fired. It was
	// removed rather than re-tested, because a condition that can never be the
	// reason for a refusal reads as load-bearing and is not.
	uidText, gidText, found := strings.Cut(p.ID, principalIDSeparator)
	if !found {
		return -1, fmt.Errorf("%w: principal.id is %q and the POSIX form is %q — there is no %q in it",
			ErrMalformedPrincipal, p.ID, "uid"+principalIDSeparator+"gid", principalIDSeparator)
	}
	if err := canonicalID(uidText); err != nil {
		return -1, fmt.Errorf("%w: principal.id %q: the uid: %v", ErrMalformedPrincipal, p.ID, err)
	}
	if err := canonicalID(gidText); err != nil {
		return -1, fmt.Errorf("%w: principal.id %q: the gid: %v", ErrMalformedPrincipal, p.ID, err)
	}
	uid, _ := strconv.Atoi(uidText) // canonicalID has already parsed it
	return uid, nil
}

// canonicalID holds one half of an "uid:gid" to the exact decimal form the
// installer writes and the account database returns.
//
// The round trip through strconv is what makes it EXACT rather than merely
// numeric: "01000", " 1000" and "+1000" all parse to 1000 and none of them is
// what u.Uid+":"+u.Gid produces, so accepting them would make Verify's
// byte comparison against the account record fail on a value it had just called
// well-formed. Negative is rejected outright; measured, user.LookupId("-1")
// answers UnknownUserIdError, which this file's rule would turn into a fatal
// StatusRevoked.
func canonicalID(s string) error {
	n, err := strconv.Atoi(s)
	if err != nil {
		return fmt.Errorf("%q is not a decimal id: %v", s, err)
	}
	if n < 0 {
		return fmt.Errorf("%q is negative, and no account has a negative id", s)
	}
	if strconv.Itoa(n) != s {
		return fmt.Errorf("%q is not in canonical decimal form (%q is)", s, strconv.Itoa(n))
	}
	return nil
}

// localVerdict is the three-valued decision, separated from the lookup so that
// EVERY ARM HAS A POPULATION.
//
// StatusUnreachable cannot be produced end-to-end on a working machine — it
// needs an account database that fails without saying "no such user", which on
// a real install means an NSS backend (LDAP, SSSD, systemd-homed) that is down.
// A branch that no test ever executes is a branch nobody has read, so the
// decision is taken here as a pure function over the lookup's RESULT, and its
// three arms are exercised directly.
func localVerdict(p Principal, u *user.User, lookupErr error) (Status, error) {
	if lookupErr != nil {
		// ★ THE ONE TYPE TEST THE WHOLE SPLIT RESTS ON. UnknownUserIdError is
		// the authority ANSWERING, and the answer is "there is no such
		// account": that is a revocation, and it is fatal at Open. Every other
		// error is the authority FAILING TO ANSWER, which the lease TTL prices
		// instead. UnknownUserIdError is a value type, not a pointer, so
		// errors.As takes the address of a value of it.
		var unknown user.UnknownUserIdError
		if errors.As(lookupErr, &unknown) {
			return StatusRevoked, nil
		}
		return StatusUnreachable, nil
	}
	if u == nil {
		// Neither a record nor an error. StatusUnset WITH an error, never
		// alone: a caller that drops the error still cannot proceed as though
		// the authority had answered.
		return StatusUnset, fmt.Errorf("%w: the local account database returned neither a record "+
			"nor an error for %q", ErrLocalAccountLookup, p.Name)
	}

	// ⚠ TWO SEPARATE TESTS, DELIBERATELY NOT ONE DISJUNCTION. They are two
	// different revocations — a uid rebound to another account, and an account
	// whose primary group moved under the install — and a single `||` would let
	// either arm's deletion keep passing on a test that only ever constructed
	// the other. Each has its own case in the suite for exactly that reason.
	if u.Username != p.Name {
		return StatusRevoked, nil
	}
	if u.Uid+principalIDSeparator+u.Gid != p.ID {
		return StatusRevoked, nil
	}

	// ★ The tuple compared here is (Name, uid, gid) — EXACTLY the tuple
	// agreeWithResolved (open.go) already treats as fatal. Verify and
	// Open must not hold two different opinions about what "this principal"
	// means, and Groups is deliberately NOT in it: group membership is "the
	// policy handles — opaque to us" (Principal.Groups), internal/perm decides
	// on it, and making a usermod -aG a fatal daemon stop would be this file
	// ruling on policy.
	return StatusValid, nil
}
