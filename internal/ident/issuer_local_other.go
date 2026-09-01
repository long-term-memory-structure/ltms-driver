//go:build !unix

package ident

// The local track on a platform whose account database this activation cannot
// reach. It is the same device as ownership_other.go: the symbol exists on
// EVERY platform so that its absence can never be the silent reason a selector
// stopped working, and it refuses rather than answering.
//
// ⚠ WHY THE BUILD TAG IS unix/!unix AND NOT THREE PLATFORM FILES. v5 C-1
// (spec.md:437) writes the mapping as "local" -> issuer_{linux,windows,darwin}.go.
// This activation's contract supersedes it with the pair, and the pair is the
// house pattern already in this package (ownership_unix.go / ownership_other.go)
// using the standard library's OWN tag rather than a fourth one invented here.
// The unix tag covers linux, darwin and the BSDs, which share one account API —
// os/user over getpwuid_r — so one file is one implementation rather than three
// copies that can drift. Windows lands here because its authority is the SAM and
// its Principal.ID is a SID rather than "uid:gid" (v3 :306): a different
// authority, a different id form, and nothing on this machine can build or judge
// it.
//
// A STUB IS A PATH. notImplementedIssuer is reused rather than re-declared, so
// the local track's refusal is the SAME STRUCTURE as the AD track's with a
// different error value — one shape, two values, and no second stub that could
// drift from the first. Resolve returns Principal{}, which carries
// AuthorityUnset and which no codec will write; Verify returns StatusUnset,
// which is not a verdict. Both come with ErrLocalIssuerNotImplemented, so a
// caller that drops the error still cannot proceed as though the authority had
// answered.
func newLocalIssuer() Issuer { return notImplementedIssuer{err: ErrLocalIssuerNotImplemented} }
