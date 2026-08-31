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
// ⚠ THIS PACKAGE IS HALF BUILT, DELIBERATELY. Open, Claim, Identity,
// InstallRecord, Expectation, IssuerInfo, Lease and the platform issuers need
// a real install root and a real OS account, which go build and go test cannot
// judge. They are a second activation's; what is here is what stages 1 and 2
// can hold to account.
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
	// A7 implements the authority behind it.
	ErrIssuerNotImplemented = errors.New("ident: the AD issuer is not implemented")

	// ErrLocalIssuerNotImplemented is the local stub's error — the same shape
	// as the AD stub with a different value, so a caller can tell which of the
	// two sovereignty tracks it is missing. The local issuer is the platform
	// files' work and needs a real OS account, so it is a second activation's.
	ErrLocalIssuerNotImplemented = errors.New("ident: the local issuer is not implemented")
)
