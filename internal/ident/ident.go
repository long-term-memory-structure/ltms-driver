// Package ident is the driver's identity leaf: the value types an installation
// is named by, and the seam through which an account authority is asked who
// this process is running as.
//
// Three properties are load-bearing rather than stylistic, and each one is a
// decision recorded elsewhere that this package is the implementation of:
//
//   - IT IS A LEAF. It imports nothing internal and no third-party module.
//     UUID is sixteen bytes from crypto/rand plus six bit operations, not
//     github.com/google/uuid, because the identity package that argues the
//     fence must be outside the process should not import its identifier's
//     definition from a party with no exposure to this install.
//
//   - EVERY ZERO VALUE IS INVALID. KindUnset, AuthorityUnset, StatusUnset and
//     UUID{} name "nobody said" and never "the usual one". A default that
//     reads green over a case nobody constructed is the defect this package
//     exists to prevent, so the constructors and the codecs reject rather
//     than fall back.
//
//   - THE SUBSTRATE CANNOT ISSUE ITSELF. Issuer has Resolve and Verify and no
//     Mint, Create or Set. An identity that is held must be believed; an
//     identity that is issued moves accountability to the issuer.
//
// ⚠ THE LOCAL ISSUER IS BUILT FOR unix ONLY, AND THE AD ONE IS A STUB. Open,
// Claim, Identity, InstallRecord, Expectation, IssuerInfo and Lease are built
// and tested here against a fake Issuer and a temporary root.
// NewIssuer("local") returns a working issuer over the local account database
// wherever the unix build tag holds (issuer_local_unix.go), and elsewhere a
// stub whose Resolve and Verify return ErrLocalIssuerNotImplemented
// (issuer_local_other.go). NewIssuer("ad") returns, on every platform, a stub
// whose methods return ErrIssuerNotImplemented (issuer_ad.go); NewIssuer
// itself returns no error for either. The Issuer reaching Open as a PARAMETER
// is what makes the rest testable without a platform issuer — a fake this
// package constructed from a string would not be a fake, it would be a build
// tag.
package ident

import "errors"

// The package's named errors. Every one of them is a PATH: a caller that gets
// one knows which door it came from and can branch on it with errors.Is. Only
// ErrIssuerNotImplemented is named by the specification; the rest are named
// here rather than left as bare strings because a test that asserts on an
// error's text is a test of the message, not of the behaviour.
var (
	// ErrMalformedUUID is the base of every ParseUUID / UnmarshalText refusal.
	// Wrapped with the offending input, so the sentinel is matchable and the
	// message is still diagnostic.
	ErrMalformedUUID = errors.New("ident: malformed UUID")

	// ErrUnknownAuthority is returned by AuthorityKind's codec for anything
	// that is not exactly "local" or "ad", AuthorityUnset included.
	ErrUnknownAuthority = errors.New("ident: unknown authority")

	// ErrUnknownIssuer is returned by NewIssuer for a selector that is not in
	// the table. An unknown selector is an error, never a default.
	ErrUnknownIssuer = errors.New("ident: unknown issuer selector")

	// ErrIssuerNotImplemented is the AD stub's error. A STUB IS A PATH: it
	// returns this, never a zero Status and never a usable zero Principal.
	// The enterprise track implements the authority behind it.
	ErrIssuerNotImplemented = errors.New("ident: the AD issuer is not implemented")

	// ErrLocalIssuerNotImplemented is the local track's error — the same shape
	// as the AD stub with a different value, so a caller can tell which of the
	// two sovereignty tracks it is missing.
	//
	// ⚠ ITS MEANING HAS NARROWED, and the sentinel is kept rather than replaced
	// because a second value for one fact is how two call sites come to
	// disagree. It used to mean "the local issuer is a later activation's". It
	// now means "NOT ON THIS PLATFORM": issuer_local_unix.go implements the
	// local authority wherever the unix build tag holds, and
	// issuer_local_other.go carries this error everywhere else — Windows, whose
	// authority is the SAM and whose Principal.ID is a SID rather than
	// "uid:gid".
	ErrLocalIssuerNotImplemented = errors.New("ident: the local issuer is not implemented on this platform")

	// ErrLocalAccountLookup is the LOCAL AUTHORITY FAILING TO ANSWER — the
	// account database could not be read, the uid this process runs as has no
	// record in it, or the record it returned is not usable. It is the local
	// track's own sentinel, and it is what ErrAuthorityUnavailable wraps when
	// Open asks: the two are deliberately different facts, because "the
	// authority could not be asked" is the class and "the local account lookup
	// failed" is the door.
	//
	// ⛔ IT IS NOT A VERDICT. StatusUnreachable is the authority failing to
	// answer a question this package could ask; this error is the question
	// never having been askable. Verify returns it with StatusUnset, never
	// alone.
	ErrLocalAccountLookup = errors.New("ident: the local account database could not answer")

	// ErrMalformedPrincipal is a Principal that carries no askable subject: a
	// foreign authority, no name, or an id that is not the POSIX "uid:gid"
	// form. It is separate from ErrMalformedRecord because a Principal reaches
	// Verify from callers that are not the install record, and separate from
	// every Status because A REFUSAL IS THE CALLER'S FAULT AND A VERDICT IS THE
	// AUTHORITY'S. Measured: user.LookupId("-1") answers UnknownUserIdError, so
	// a malformed id that reached the lookup would come back as StatusRevoked —
	// a fatal start error, in the authority's name, over a digit.
	ErrMalformedPrincipal = errors.New("ident: the principal carries no askable subject")

	// ⟹ The errors below are Open's paths and its neighbours'. Every one of
	// them is a REFUSAL: this package has no path that recovers by choosing a
	// value nobody supplied.

	// ErrNoInstallRecord is the missing identity/install.json. It names the
	// installer, because that is who issues an identity — never this process.
	ErrNoInstallRecord = errors.New("ident: this install has no identity record")

	// ErrMalformedRecord covers a record that is present and unusable: it does
	// not parse, declares an unknown schema, or omits a value the ownership
	// predicate compares with ==.
	ErrMalformedRecord = errors.New("ident: the install record is not usable")

	// ErrInstallRootIncomplete is a directory the elevated installer owns and
	// this process must not create. var/ is <account>:<operator-group> 0710, and a
	// directory this process created would be owned by this process.
	ErrInstallRootIncomplete = errors.New("ident: the install root is incomplete")

	// ErrMalformedExpectation is driver.json's identity block failing to say
	// anything checkable — an empty name or selector, or a TTL that mints a
	// lease already expired.
	ErrMalformedExpectation = errors.New("ident: the identity expectation is not usable")

	// ErrExpectationDisagrees is the operator-owned claim against the
	// root-owned record. THE ROOT-OWNED RECORD WINS: this is fatal, never a
	// merge and never a default.
	ErrExpectationDisagrees = errors.New("ident: driver.json disagrees with the install record")

	// ErrResolvedPrincipalMismatch is the LIVE authority's answer against the
	// root-owned record. It is the premise every ACL argument in this system
	// rests on, and the one nothing else asserts.
	ErrResolvedPrincipalMismatch = errors.New("ident: this process is running as the wrong account")

	// ErrRevoked is StatusRevoked at open: a fatal start error, not a degraded
	// mode.
	ErrRevoked = errors.New("ident: the authority has revoked this install's account")

	// ErrNoVerdict is a Verify that returned StatusUnset — "nobody answered",
	// which must not be minted into a lease.
	ErrNoVerdict = errors.New("ident: the authority returned no verdict")

	// ErrNoIssuer is a nil Issuer at Open. The seam is a parameter precisely so
	// a fake can be injected; a nil one is the caller forgetting the authority
	// exists.
	ErrNoIssuer = errors.New("ident: Open was given no Issuer")

	// ErrAuthorityUnavailable wraps an error returned BY the authority client
	// at Resolve or Verify. It is distinct from a verdict: the difference
	// between "could not ask" and "was told no" is the whole reason Status has
	// three live values.
	ErrAuthorityUnavailable = errors.New("ident: the authority could not be asked")

	// ErrIssuerRefUnavailable is a stable authority reference that cannot be
	// derived. ★ The AD form, "ad:<domain FQDN>", has no producer in any
	// specification, and a value this process invented for that field is a
	// self-issued authority reference.
	ErrIssuerRefUnavailable = errors.New("ident: the authority reference cannot be derived")

	// ErrLeaseNotPersisted is a minted lease that did not reach run/lease.json.
	ErrLeaseNotPersisted = errors.New("ident: the lease could not be persisted")

	// ErrClaimHeld is the singleton refusal: another process holds this root.
	ErrClaimHeld = errors.New("ident: the singleton claim on this root is held")

	// ErrClaimNotHeld is a Release of a claim this process does not hold. It is
	// an error rather than a no-op because a caller that has lost track of the
	// claim has lost track of who may write the store.
	ErrClaimNotHeld = errors.New("ident: this process does not hold the claim")

	// ErrNotOwnedBySameAuthority is a file the substrate is asked to trust and
	// may itself write or replace.
	ErrNotOwnedBySameAuthority = errors.New("ident: not owned by the issuing authority")

	// ErrOwnershipUnverifiable is the refusal where ownership cannot be
	// MEASURED — an AD SID against a uid, or a platform with no owner in its
	// file information. A pass here would report a check that never ran.
	ErrOwnershipUnverifiable = errors.New("ident: ownership cannot be verified here")
)
