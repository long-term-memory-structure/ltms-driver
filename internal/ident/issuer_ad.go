package ident

// The AD issuer — the identity design's stub, the enterprise track's
// implementation.
//
// This file exists as a named home for the "ad" branch even though its body is
// one line, because the file is the OWNER statement: the enterprise track
// replaces this file and touches nothing else. A stub folded into the switch
// above would make the handover a diff against shared code instead of a file
// with one author.
//
// ⚠ No build tag. "ad" is a directory service, not a platform; the
// build-tagged issuer files are the LOCAL track's three, issuer_local_unix.go,
// issuer_local_other.go and the test issuer_local_unix_test.go, and the
// local-issuer change added them, not the change that added this file.

// newADIssuer returns the stub. It is a PATH, not a hole: Resolve and Verify
// both return ErrIssuerNotImplemented, never a zero Status that a caller could
// mistake for a verdict.
func newADIssuer() Issuer { return notImplementedIssuer{err: ErrIssuerNotImplemented} }
