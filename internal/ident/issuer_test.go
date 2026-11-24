package ident

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"testing"
)

// ★ A STUB IS A PATH, NOT A HOLE. This is the test the whole selector exists
// for: the AD track is unimplemented, and the way a caller learns that is a
// NAMED ERROR out of a real object — never a nil Issuer that panics three call
// sites later, and never a zero Status a caller could read as a verdict.
func TestADStubIsAPathNotAHole(t *testing.T) {
	iss, err := NewIssuer("ad")
	if err != nil {
		t.Fatalf(`NewIssuer("ad") returned an error: %v`, err)
	}
	if iss == nil {
		t.Fatal(`NewIssuer("ad") returned a nil Issuer — the defect this package exists to prevent`)
	}

	ctx := context.Background()
	p, err := iss.Resolve(ctx)
	if !errors.Is(err, ErrIssuerNotImplemented) {
		t.Errorf("Resolve error = %v, want ErrIssuerNotImplemented", err)
	}
	// The value beside the error is the type's INVALID zero: AuthorityUnset,
	// which no codec will write. A caller that drops the error still cannot
	// proceed as though the authority had answered.
	if p.Authority != AuthorityUnset {
		t.Errorf("Resolve returned a Principal with authority %d; a stub must not look answered", p.Authority)
	}
	if _, marshalErr := p.Authority.MarshalText(); marshalErr == nil {
		t.Error("the stub's Principal has a writable authority — it would persist as a real record")
	}

	s, err := iss.Verify(ctx, Principal{Authority: AuthorityLocal, Name: "x"})
	if !errors.Is(err, ErrIssuerNotImplemented) {
		t.Errorf("Verify error = %v, want ErrIssuerNotImplemented", err)
	}
	if s != StatusUnset {
		t.Errorf("Verify returned Status(%d); a stub returns no verdict at all", s)
	}
}

// ⚠ THIS TEST REPLACES TestLocalSelectorIsAStubWithItsOwnError, WHICH ASSERTED
// THE STUB THE LOCAL-ISSUER CHANGE WAS BUILT TO REMOVE. It was not deleted to make a
// run green: it was a correct test of a state that no longer exists, and it is
// reported as replaced rather than quietly dropped.
//
// What it asserted that is still true has been re-sited, not lost:
//
//   - "a caller can tell which of the two sovereignty tracks is missing" — the
//     two sentinels are DISTINCT — is now asserted on the sentinels themselves,
//     below, where it holds on every platform rather than only where the local
//     track happens to be a stub.
//   - "NewIssuer("local") never returns a nil Issuer" is asserted here.
//
// What it can no longer assert is the local track's error, because on this
// platform there is no longer an error to assert. The !unix sibling still
// carries it, and nothing on this machine compiles that file — so the pair is
// held together structurally instead, by TestTheLocalIssuerPairCannotDrift.
func TestLocalSelectorIsAPathOnEveryPlatform(t *testing.T) {
	iss, err := NewIssuer("local")
	if err != nil {
		t.Fatalf(`NewIssuer("local") returned an error: %v`, err)
	}
	if iss == nil {
		t.Fatal(`NewIssuer("local") returned a nil Issuer — the defect this package exists to prevent`)
	}
}

// The two tracks' sentinels are DISTINCT, and this is the half of the replaced
// test that survives everywhere. One sentinel for both would make "the AD
// integration is missing" and "the local account lookup is missing" the same
// fact at every call site, and no platform's build tag can change that.
func TestTheTwoTracksSentinelsAreDistinct(t *testing.T) {
	if errors.Is(ErrLocalIssuerNotImplemented, ErrIssuerNotImplemented) {
		t.Error("the local track's sentinel matches the AD track's — the two tracks are indistinguishable")
	}
	if errors.Is(ErrIssuerNotImplemented, ErrLocalIssuerNotImplemented) {
		t.Error("the AD track's sentinel matches the local track's — the two tracks are indistinguishable")
	}
	// ⚠ The instrument's own zero: errors.Is is reflexive, so if the two
	// assertions above were run against ONE sentinel they would both fire. This
	// arm proves the comparison can distinguish anything at all — without it,
	// two green arms above are consistent with a comparison that always says no.
	if !errors.Is(ErrLocalIssuerNotImplemented, ErrLocalIssuerNotImplemented) {
		t.Fatal("errors.Is is not reflexive here, so the two arms above measured nothing")
	}
}

// AN UNKNOWN SELECTOR IS AN ERROR, NEVER A DEFAULT. A silent fallback to
// "local" would run the corporate track's install on the local authority and
// every check downstream would be green about the wrong directory.
func TestNewIssuerRejectsAnySelectorNotInTheTable(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{"empty — the zero value of the config field", ""},
		{"nonsense", "nonsense"},
		{"title case", "Local"},
		{"upper case", "AD"},
		{"trailing space", "local "},
		{"trailing newline, as a file read gives it", "ad\n"},
		{"an authority we do not have", "ldap"},
		{"the platform file's name", "issuer_linux"},
		{"a near miss", "locale"},
		{"the numeric form", "1"},
	}
	for _, c := range cases {
		iss, err := NewIssuer(c.in)
		if err == nil {
			t.Errorf("%s: NewIssuer(%q) returned %v and no error", c.name, c.in, iss)
			continue
		}
		if !errors.Is(err, ErrUnknownIssuer) {
			t.Errorf("%s: error %v does not match ErrUnknownIssuer", c.name, err)
		}
		if iss != nil {
			t.Errorf("%s: NewIssuer(%q) returned both an error and a non-nil Issuer", c.name, c.in)
		}
	}
}

// ★ THE FENCE FOR THE SECOND ABSENCE. Issuer has Resolve and Verify and no
// Mint, Create or Set: THE SUBSTRATE CANNOT ISSUE ITSELF. A producer added
// here would make the identity held rather than issued, and a held identity
// has to be believed. Counted, because an absence cannot be tested by use.
func TestIssuerHasNoMintingMethod(t *testing.T) {
	rt := reflect.TypeOf((*Issuer)(nil)).Elem()
	var got []string
	for i := 0; i < rt.NumMethod(); i++ {
		got = append(got, rt.Method(i).Name)
	}
	sort.Strings(got)
	want := []string{"Resolve", "Verify"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Issuer's method set is %v, want exactly %v — a producer on this interface makes the substrate its own authority", got, want)
	}
}
