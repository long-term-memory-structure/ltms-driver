package ident

import (
	"encoding/json"
	"errors"
	"testing"
)

// The canonical form of a real v4 UUID, used as the fixture everywhere below.
const canonical = "3f2b1c0d-4e5a-4b6c-8d7e-9f0a1b2c3d4e"

func TestUUIDRoundTripsThroughText(t *testing.T) {
	u, err := ParseUUID(canonical)
	if err != nil {
		t.Fatalf("ParseUUID(%q): %v", canonical, err)
	}
	if got := u.String(); got != canonical {
		t.Errorf("String() = %q, want %q", got, canonical)
	}
	if got := u.Short(); got != "3f2b1c0d" {
		t.Errorf("Short() = %q, want the first 8 hex characters", got)
	}

	text, err := u.MarshalText()
	if err != nil {
		t.Fatalf("MarshalText: %v", err)
	}
	var back UUID
	if err := back.UnmarshalText(text); err != nil {
		t.Fatalf("UnmarshalText(%q): %v", text, err)
	}
	if back != u {
		t.Errorf("text round trip lost the value: %v -> %v", u, back)
	}

	// install.json carries the TEXT form because it is world-readable for
	// admin enumeration. A UUID that marshalled as an array of 16 numbers
	// would satisfy every round-trip above and still be unreadable there.
	b, err := json.Marshal(struct {
		InstallID UUID `json:"install_id"`
	}{u})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if want := `{"install_id":"` + canonical + `"}`; string(b) != want {
		t.Errorf("json = %s, want %s", b, want)
	}
}

// ⚠ THE REJECTIONS ARE THE POINT. A parse that widens by one spelling gives
// the ownership predicate two texts for one identifier, and == compares the
// bytes it was handed. encoding/hex accepts upper case, so the upper-case rows
// are the ones that fail if this parser is ever "simplified" back onto it.
func TestParseUUIDRejectsAnythingButTheCanonicalForm(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{"empty", ""},
		{"upper-case hex — encoding/hex would have taken it", "3F2B1C0D-4E5A-4B6C-8D7E-9F0A1B2C3D4E"},
		{"one upper-case digit", "3f2b1c0D-4e5a-4b6c-8d7e-9f0a1b2c3d4e"},
		{"the Microsoft brace form", "{3f2b1c0d-4e5a-4b6c-8d7e-9f0a1b2c3d4e}"},
		{"the urn:uuid: prefix", "urn:uuid:3f2b1c0d-4e5a-4b6c-8d7e-9f0a1b2c3d4e"},
		{"unhyphenated 32 characters", "3f2b1c0d4e5a4b6c8d7e9f0a1b2c3d4e"},
		{"hyphens in the wrong places", "3f2b1c0d4-e5a-4b6c-8d7e-9f0a1b2c3d4e"},
		{"a hyphen replaced by a digit", "3f2b1c0d04e5a-4b6c-8d7e-9f0a1b2c3d4e"},
		{"one character short", "3f2b1c0d-4e5a-4b6c-8d7e-9f0a1b2c3d4"},
		{"one character long", "3f2b1c0d-4e5a-4b6c-8d7e-9f0a1b2c3d4ee"},
		{"trailing newline, as a file read would give it", canonical + "\n"},
		{"leading space", " " + canonical},
		{"a non-hex letter in range", "3f2b1c0g-4e5a-4b6c-8d7e-9f0a1b2c3d4e"},
		{"36 characters of nothing", "------------------------------------"},
		{"a plausible sentence", "not a uuid at all, but exactly 36 ch"},
	}
	for _, c := range cases {
		got, err := ParseUUID(c.in)
		if err == nil {
			t.Errorf("%s: ParseUUID(%q) returned %v and no error", c.name, c.in, got)
			continue
		}
		if !errors.Is(err, ErrMalformedUUID) {
			t.Errorf("%s: error %v does not match ErrMalformedUUID", c.name, err)
		}
		// A refused parse must not hand back something that looks usable.
		if !got.IsZero() {
			t.Errorf("%s: refused parse returned a non-zero UUID %v", c.name, got)
		}
	}
}

// The same grammar has to hold through the json door, or install.json is
// validated by whichever entry point happened to be used.
func TestUnmarshalTextRejectsWhatParseUUIDRejects(t *testing.T) {
	// ⚠ SEEDED NON-ZERO ON PURPOSE. A receiver left at UUID{} cannot tell
	// "the refusal wrote nothing" from "the refusal wrote the zero value",
	// and the failing parse returns UUID{}. Started at the zero value this
	// assertion reads green over a codec that clobbers its receiver on every
	// bad input — measured: it did.
	u, err := ParseUUID(canonical)
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	if err := u.UnmarshalText([]byte("3F2B1C0D-4E5A-4B6C-8D7E-9F0A1B2C3D4E")); !errors.Is(err, ErrMalformedUUID) {
		t.Errorf("UnmarshalText on upper case: err = %v, want ErrMalformedUUID", err)
	}
	if u.String() != canonical {
		t.Errorf("a failed UnmarshalText overwrote the receiver with %v", u)
	}

	var rec struct {
		InstallID UUID `json:"install_id"`
	}
	if err := json.Unmarshal([]byte(`{"install_id":"nope"}`), &rec); err == nil {
		t.Error("json.Unmarshal accepted a malformed install_id")
	}
	// The integer form is what a codec-less uint-ish type would have written.
	if err := json.Unmarshal([]byte(`{"install_id":7}`), &rec); err == nil {
		t.Error("json.Unmarshal accepted a numeric install_id")
	}
}

// UUID{} is the ONE invalid value, and the discipline only works if nothing
// mints it and IsZero actually sees it.
func TestZeroUUIDIsTheInvalidValue(t *testing.T) {
	if !(UUID{}).IsZero() {
		t.Fatal("UUID{}.IsZero() is false — the invalid value is unrecognisable")
	}
	u, err := NewUUID()
	if err != nil {
		t.Fatalf("NewUUID: %v", err)
	}
	if u.IsZero() {
		t.Fatal("NewUUID minted the invalid zero value")
	}

	// The zero value's TEXT form parses, because ParseUUID is syntactic and
	// IsZero is the validity test. If this ever changes, the codec pair stops
	// round-tripping over every value of the type and this test says so.
	zero, err := ParseUUID("00000000-0000-0000-0000-000000000000")
	if err != nil {
		t.Fatalf("the nil UUID's canonical text did not parse: %v", err)
	}
	if !zero.IsZero() {
		t.Error("the nil UUID's text parsed to something non-zero")
	}
}

// crypto/rand plus six bit operations, and the bits are the reason NewUUID can
// never collide with the invalid value. Version 4 in the high nibble of byte
// 6, the RFC variant in the top two bits of byte 8.
func TestNewUUIDSetsVersionAndVariantAndDoesNotRepeat(t *testing.T) {
	seen := map[UUID]bool{} // ★ also the compile-time proof that UUID is a usable map key
	for i := 0; i < 256; i++ {
		u, err := NewUUID()
		if err != nil {
			t.Fatalf("NewUUID: %v", err)
		}
		if v := u[6] >> 4; v != 4 {
			t.Fatalf("version nibble = %d, want 4 (%s)", v, u)
		}
		if variant := u[8] >> 6; variant != 0b10 {
			t.Fatalf("variant bits = %02b, want 10 (%s)", variant, u)
		}
		if seen[u] {
			t.Fatalf("NewUUID returned %s twice in %d mints", u, i+1)
		}
		seen[u] = true

		// Every minted value must survive its own text form.
		back, err := ParseUUID(u.String())
		if err != nil || back != u {
			t.Fatalf("minted %v did not round-trip: %v, %v", u, back, err)
		}
	}
}
