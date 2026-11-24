package ident

import (
	"context"
	"fmt"
)

// Status is the authority's verdict on a Principal.
type Status uint8

const (
	StatusUnset       Status = iota // zero value INVALID
	StatusValid                     // the authority still vouches for the account
	StatusUnreachable               // the authority could not be asked; the lease TTL decides
	StatusRevoked                   // the authority says no. Fatal at Open.
	statusMax
)

// Issuer is the seam between the two sovereignty tracks: the local OS account
// database on one, a directory service on the other.
//
// ⛔ Note what is ABSENT: there is no Mint, no Create, no Set. THE SUBSTRATE
// CANNOT ISSUE ITSELF. Both methods are questions put to a party outside this
// process, and the answers are the only identity this system has. Adding a
// producer here would make the identity held rather than issued, and a held
// identity has to be believed. TestIssuerHasNoMintingMethod is the fence.
type Issuer interface {
	Resolve(ctx context.Context) (Principal, error)          // who am I RUNNING AS
	Verify(ctx context.Context, p Principal) (Status, error) // is it still good
}

// NewIssuer is the construction site. The selector→implementation mapping is
// written out rather than left to the build tags, because "the AD issuer is a
// stub here and implemented elsewhere" is an OWNER statement, not a dispatch
// rule:
//
//	"local" → issuer_local_{unix,other}.go     (the local OS account authority)
//	"ad"    → issuer_ad.go                      (stubbed here; the enterprise track implements)
//
// AN UNKNOWN SELECTOR IS AN ERROR, NEVER A DEFAULT.
//
// ⚠ THE TWO SELECTORS NO LONGER RETURN THE SAME THING. "local" now returns a
// working issuer wherever the unix build tag holds, because the local OS
// account database is a real authority that needs no directory service; on
// every other platform it returns the stub, with the same shape and a different
// error. "ad" is still the stub everywhere: it needs a directory, which go test
// cannot supply, and the enterprise track owns it. The two error values stay
// distinct so a caller can tell which of the two tracks it is missing.
//
// A STUB IS A PATH. NewIssuer never returns a nil Issuer with a nil error for
// a selector it recognises — a selector that silently returns nil is the
// defect this package exists to prevent, because the failure would surface as
// a nil-pointer panic at some later call site with no name on it.
func NewIssuer(selector string) (Issuer, error) {
	switch selector {
	case "local":
		return newLocalIssuer(), nil
	case "ad":
		return newADIssuer(), nil
	default:
		return nil, fmt.Errorf("%w: %q is neither %q nor %q", ErrUnknownIssuer, selector, "local", "ad")
	}
}

// notImplementedIssuer is the stub shape, parameterised by the error it
// carries so the two tracks are one structure with two values rather than two
// structures that could drift apart.
//
// Every method returns its named error together with the type's INVALID zero
// value — Principal{} carries AuthorityUnset, which no codec will write, and
// StatusUnset is not a verdict. A caller that drops the error still cannot
// proceed as though the authority had answered.
type notImplementedIssuer struct{ err error }

func (i notImplementedIssuer) Resolve(context.Context) (Principal, error) {
	return Principal{}, i.err
}

func (i notImplementedIssuer) Verify(context.Context, Principal) (Status, error) {
	return StatusUnset, i.err
}
