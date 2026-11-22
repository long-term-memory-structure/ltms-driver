package ident

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// ★ Live is swept over the WHOLE Status domain, derived from the sentinel
// rather than from a list of today's constants, and crossed with the three
// positions a clock can be in relative to an expiry. The live set is authored
// here — that is the specification's claim, and a test that derived it from the
// implementation would be asserting that the code equals itself.
func TestLiveOverTheWholeStatusDomain(t *testing.T) {
	live := map[Status]bool{StatusValid: true, StatusUnreachable: true}
	expires := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)

	for s := StatusUnset; s < statusMax; s++ {
		l := Lease{Status: s, CheckedAt: expires.Add(-time.Hour), ExpiresAt: expires, IssuerRef: "local:box"}
		for _, when := range []struct {
			name string
			now  time.Time
			want bool
		}{
			{"an hour before expiry", expires.Add(-time.Hour), live[s]},
			{"a nanosecond before expiry", expires.Add(-time.Nanosecond), live[s]},
			{"exactly at expiry", expires, false},
			{"a nanosecond after expiry", expires.Add(time.Nanosecond), false},
			{"a year after expiry", expires.AddDate(1, 0, 0), false},
		} {
			if got := l.Live(when.now); got != when.want {
				t.Errorf("Lease{Status:%d}.Live(%s) = %v, want %v", s, when.name, got, when.want)
			}
		}
	}
}

// ⚠ THE ZERO LEASE IS NOT LIVE, AND THAT IS EXACTLY WHY THE SUBSTRATE
// STOPPING IS NOT EVIDENCE OF ANYTHING. A lease nobody minted looks, to every
// consumer, like a lease that ran out. The producer having run is asserted at
// Open and cannot be asserted here.
func TestTheZeroLeaseIsNotLive(t *testing.T) {
	var l Lease
	if l.Live(time.Time{}) || l.Live(time.Now()) {
		t.Fatal("Lease{} is Live — the engine would run on a verdict nobody gave")
	}
}

// A revocation is not outranked by an expiry in the future. "The authority said
// no" and "the authority could not be asked" are different facts and only the
// second one is a lease that runs out.
func TestARevokedLeaseIsNeverLive(t *testing.T) {
	l := Lease{Status: StatusRevoked, CheckedAt: time.Now(), ExpiresAt: time.Now().AddDate(100, 0, 0)}
	if l.Live(time.Now()) {
		t.Fatal("a revoked lease with a century left on it is Live")
	}
}

func TestIssuerRefIsDerivedForLocalAndRefusedForAD(t *testing.T) {
	host, hostErr := os.Hostname()

	got, err := issuerRef(AuthorityLocal)
	switch {
	case hostErr != nil:
		if err == nil {
			t.Errorf("issuerRef(AuthorityLocal) = %q with no hostname available", got)
		}
	case err != nil:
		t.Errorf("issuerRef(AuthorityLocal): %v", err)
	case got != "local:"+host:
		t.Errorf("issuerRef(AuthorityLocal) = %q, want %q", got, "local:"+host)
	}

	for _, c := range []struct {
		name string
		in   AuthorityKind
		says string
	}{
		{"AD, whose FQDN has no producer in any specification", AuthorityAD, "FQDN"},
		{"the zero value", AuthorityUnset, "names no authority"},
		{"out of range", AuthorityKind(200), "names no authority"},
	} {
		ref, err := issuerRef(c.in)
		if !errors.Is(err, ErrIssuerRefUnavailable) {
			t.Errorf("%s: issuerRef error = %v, want ErrIssuerRefUnavailable", c.name, err)
		}
		if ref != "" {
			t.Errorf("%s: issuerRef returned %q beside its error — a plausible string is the defect here", c.name, ref)
		}
		if err != nil && !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: the refusal does not say what is missing: %v", c.name, err)
		}
	}
}

// The persisted lease round-trips, is 0600, and leaves no temporary file
// behind. run/ is the substrate's own directory and a stray *.tmp there is a
// file some later reader has to have a rule for.
func TestStoreLeaseWritesAtomicallyAt0600(t *testing.T) {
	root := newRoot(t, testRecord(t))
	want := Lease{
		Status:    StatusUnreachable,
		CheckedAt: time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC),
		ExpiresAt: time.Date(2026, 9, 1, 9, 30, 0, 0, time.UTC),
		IssuerRef: "local:box-a",
	}
	if err := storeLease(root, want); err != nil {
		t.Fatalf("storeLease: %v", err)
	}

	b, err := os.ReadFile(leasePath(root))
	if err != nil {
		t.Fatalf("reading it back: %v", err)
	}
	var got Lease
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("decoding it: %v", err)
	}
	if got.Status != want.Status || got.IssuerRef != want.IssuerRef ||
		!got.CheckedAt.Equal(want.CheckedAt) || !got.ExpiresAt.Equal(want.ExpiresAt) {
		t.Errorf("the lease round-tripped to %+v, want %+v", got, want)
	}

	fi, err := os.Stat(leasePath(root))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("var/lease.json is mode %04o, want 0600", perm)
	}

	entries, err := os.ReadDir(MutableDir(root))
	if err != nil {
		t.Fatalf("reading var/: %v", err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("storeLease left %s behind", e.Name())
		}
	}

	// A second store replaces the first rather than accumulating.
	want.Status = StatusValid
	if err := storeLease(root, want); err != nil {
		t.Fatalf("the second storeLease: %v", err)
	}
	b, _ = os.ReadFile(leasePath(root))
	var second Lease
	if err := json.Unmarshal(b, &second); err != nil {
		t.Fatalf("decoding the second: %v", err)
	}
	if second.Status != StatusValid {
		t.Errorf("the second store did not replace the first: %+v", second)
	}
}

// ⛔ storeLease does not create var/. A directory this process created would be
// owned by this process, and var/ is <account>:<operator-group> 0710, made so by
// the installer: the account owns it, and the group's members can reach an entry
// under it by name, as far as that entry's own mode allows, but cannot list it or
// change its entries.
func TestStoreLeaseDoesNotCreateTheDirectoryItWritesInto(t *testing.T) {
	root := t.TempDir()
	err := storeLease(root, Lease{Status: StatusValid, IssuerRef: "local:box"})
	if !errors.Is(err, ErrLeaseNotPersisted) {
		t.Fatalf("storeLease error = %v, want ErrLeaseNotPersisted", err)
	}
	if exists(t, MutableDir(root)) {
		t.Error("storeLease created var/, and it would be owned by this process")
	}
}
