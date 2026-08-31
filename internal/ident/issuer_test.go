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

// The local track is a stub too in this activation — it needs a real OS
// account — and it has the SAME SHAPE with a DIFFERENT ERROR VALUE, so a
// caller can tell which of the two sovereignty tracks it is missing.
func TestLocalSelectorIsAStubWithItsOwnError(t *testing.T) {
	iss, err := NewIssuer("local")
	if err != nil {
		t.Fatalf(`NewIssuer("local") returned an error: %v`, err)
	}
	if iss == nil {
		t.Fatal(`NewIssuer("local") returned a nil Issuer`)
	}

	ctx := context.Background()
	if _, err := iss.Resolve(ctx); !errors.Is(err, ErrLocalIssuerNotImplemented) {
		t.Errorf("Resolve error = %v, want ErrLocalIssuerNotImplemented", err)
	}
	s, err := iss.Verify(ctx, Principal{})
	if !errors.Is(err, ErrLocalIssuerNotImplemented) {
		t.Errorf("Verify error = %v, want ErrLocalIssuerNotImplemented", err)
	}
	if s != StatusUnset {
		t.Errorf("Verify returned Status(%d); a stub returns no verdict at all", s)
	}

	// The two errors are DISTINCT. One sentinel for both tracks would make
	// "the AD integration is missing" and "the local account lookup is
	// missing" the same fact at every call site.
	if errors.Is(err, ErrIssuerNotImplemented) {
		t.Error("the local stub's error matches the AD stub's — the two tracks are indistinguishable")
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
