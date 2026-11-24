package ident

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Lease is the cached positive.
//
// A cached answer is a HELD credential, so it carries its own expiry and the
// harness clock enforces it — not the substrate's judgement. That is
// mechanical by design: the party the lease constrains is the party that would
// otherwise decide when it ran out.
//
// It gets json tags and NO codec, because it crosses var/lease.json, which the
// daemon writes as <account>:<the account's primary group> 0600 (storeLease) and
// nothing but this process reads: Status may stay an integer on that file.
// install.json is the file that needs text forms, and it is not this one.
type Lease struct {
	Status    Status    `json:"status"`
	CheckedAt time.Time `json:"checked_at"`
	ExpiresAt time.Time `json:"expires_at"`
	IssuerRef string    `json:"issuer_ref"` // must equal IssuerInfo.Ref or the lease is discarded
}

// Live reports whether the substrate may keep running on this lease at now.
//
// ⚠ THE ZERO VALUE IS NOT LIVE, AND THAT IS THE TRAP THIS METHOD IS WRITTEN
// AROUND. A Lease that was never minted is Lease{}: StatusUnset, and a zero
// ExpiresAt already in the past. Both arms below return false for it — which
// is correct, and which is exactly why "revocation stops the substrate" cannot
// be evidenced by observing that the substrate stopped. It stops on Lease{}
// too, for a reason that has nothing to do with revocation. The producer
// having run is asserted separately, at Open.
//
// StatusRevoked is not live at any time: the authority said no, and an expiry
// in the future does not outrank that. StatusUnreachable IS live until it
// expires — that is the whole difference between "the authority says no" and
// "the authority could not be asked", and it is the difference the TTL exists
// to price.
//
// ⚠ AND THAT DIFFERENCE LIVES IN Reverify, NOT HERE. This method reads an
// expiry; it does not set one. Putting StatusValid and StatusUnreachable on one
// arm is only safe while the expiry an unreachable lease carries is the one the
// last GOOD verdict set — which is the lease-TTL change's fix, and before it
// every unreachable refresh minted a full new TTL and this arm was an unbounded
// pass. If the two statuses ever need different arms here, the thing that
// changed is in reverify.go.
func (l Lease) Live(now time.Time) bool {
	switch l.Status {
	case StatusValid, StatusUnreachable:
		return now.Before(l.ExpiresAt)
	default:
		return false
	}
}

// IssuerInfo is metadata ABOUT the authority that issued Principal, plus the
// verdict currently in force. It is NOT the Issuer interface: Issuer is the
// live client for talking to the authority; IssuerInfo is what the identity
// object can answer WITHOUT making a call.
//
// ⚠ Authority and Selector are deliberately TWO CONTENT-BEARING COPIES of one
// fact, and that is admissible here for exactly one reason: they come from
// FILES WITH DIFFERENT OWNERS. Authority is read from root-owned
// identity/install.json; Selector is driver.json's `issuer` value verbatim, and
// driver.json is the operator's. So they CAN disagree, and a disagreement is a
// real, nameable misconfiguration — an AD-issued principal running under the
// local issuer, or the reverse. Open is fatal on it and the root-owned record
// wins. A copy in a file the substrate could write would be a copy the
// substrate issued.
type IssuerInfo struct {
	Authority AuthorityKind // which authority issued Principal — from the ROOT-OWNED record
	Ref       string        // stable, comparable authority reference; see issuerRef
	Selector  string        // driver.json's `issuer` value VERBATIM: "local" | "ad"
	Lease     Lease         // the cached Verify() verdict currently in force
}

// issuerRef derives the stable, comparable authority reference from the
// root-owned record's authority. It is the value Lease.IssuerRef is stamped
// with at the mint site, and the value a lease is compared against.
//
// ⛔ THE AD FORM HAS NO SOURCE IN THE SPECIFICATION AND IS NOT GUESSED HERE.
// The declared form is "ad:<domain FQDN>", and no document names a producer
// for that FQDN: the record carries principal.name ("DOMAIN\\svc-uspcs", a
// NetBIOS name), principal.guid (an objectGUID) and issued_by
// ("installer@<host>") — none of which is a domain FQDN. Deriving one from
// principal.name would put a value THIS PROCESS invented into the field that
// decides whether a stored lease belongs to this authority, which is the
// self-issuance this package exists to prevent, one field down.
//
// So the AD branch is a PATH, in this package's established register: a named
// error out of a real function, never a plausible string. The enterprise track
// owns the AD track, and the field's producer belongs with it.
func issuerRef(a AuthorityKind) (string, error) {
	switch a {
	case AuthorityLocal:
		host, err := os.Hostname()
		if err != nil {
			return "", fmt.Errorf("%w: reading the hostname for the local authority reference: %v",
				ErrIssuerRefUnavailable, err)
		}
		if host == "" {
			return "", fmt.Errorf("%w: the local authority reference is \"local:<hostname>\" and "+
				"the hostname is empty", ErrIssuerRefUnavailable)
		}
		return "local:" + host, nil
	case AuthorityAD:
		return "", fmt.Errorf("%w: the AD authority reference is \"ad:<domain FQDN>\" and no "+
			"specification names where that FQDN comes from. It comes with the AD issuer, which is not built yet",
			ErrIssuerRefUnavailable)
	default:
		return "", fmt.Errorf("%w: AuthorityKind(%d) names no authority", ErrIssuerRefUnavailable, uint8(a))
	}
}

// leasePath is the ONE place var/lease.json's location is spelled.
func leasePath(root string) string { return filepath.Join(MutableDir(root), "lease.json") }

// storeLease persists the minted lease at var/lease.json, 0600.
//
// The write is temp-file-then-rename so a crash cannot leave a half-written
// record where a whole one is expected. That matters less here than it would
// elsewhere — Open re-mints unconditionally and never honours what it finds —
// but a torn file is still a file some later reader has to have a rule for,
// and not producing one is cheaper than writing the rule.
//
// ⛔ It does not create var/. That directory is <account>:<operator-group> 0710 and
// the INSTALLER makes it: a directory this process created would be owned by
// this process, and the fence that directory is would be pointed at nobody.
func storeLease(root string, l Lease) error {
	dir := MutableDir(root)
	f, err := os.CreateTemp(dir, "lease-*.json.tmp")
	if err != nil {
		return fmt.Errorf("%w: creating a temporary file in %s: %v", ErrLeaseNotPersisted, dir, err)
	}
	tmp := f.Name()
	defer os.Remove(tmp) // a no-op once the rename has succeeded

	b, err := json.Marshal(l)
	if err != nil {
		f.Close()
		return fmt.Errorf("%w: encoding the lease: %v", ErrLeaseNotPersisted, err)
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return fmt.Errorf("%w: writing %s: %v", ErrLeaseNotPersisted, tmp, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("%w: closing %s: %v", ErrLeaseNotPersisted, tmp, err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return fmt.Errorf("%w: setting mode on %s: %v", ErrLeaseNotPersisted, tmp, err)
	}
	if err := os.Rename(tmp, leasePath(root)); err != nil {
		return fmt.Errorf("%w: renaming %s into place: %v", ErrLeaseNotPersisted, tmp, err)
	}
	return nil
}
