package ident

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func TestAuthorityKindTextCodecRoundTrips(t *testing.T) {
	for _, c := range []struct {
		k    AuthorityKind
		text string
	}{
		{AuthorityLocal, "local"},
		{AuthorityAD, "ad"},
	} {
		b, err := c.k.MarshalText()
		if err != nil {
			t.Errorf("MarshalText(%d): %v", c.k, err)
			continue
		}
		if string(b) != c.text {
			t.Errorf("MarshalText(%d) = %q, want %q", c.k, b, c.text)
		}
		var back AuthorityKind
		if err := back.UnmarshalText([]byte(c.text)); err != nil {
			t.Errorf("UnmarshalText(%q): %v", c.text, err)
			continue
		}
		if back != c.k {
			t.Errorf("%q round-tripped to %d, want %d", c.text, back, c.k)
		}
	}
}

// ⚠ EXACT AND LOWER-CASE. install.json is world-readable and root-owned, and a
// codec that fell back to AuthorityUnset — or worse, to AuthorityLocal — would
// start the substrate under an authority nobody chose, with every check green.
// "Local" is the row that a case-insensitive "convenience" would break.
func TestAuthorityKindRejectsEverythingElse(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{"the empty string", ""},
		{"title case", "Local"},
		{"upper case", "LOCAL"},
		{"upper-case ad", "AD"},
		{"the zero value spelled out", "unset"},
		{"the zero value's own slot in the table", ""},
		{"trailing space", "local "},
		{"leading space", " local"},
		{"trailing newline, as a file read gives it", "local\n"},
		{"the integer form encoding/json would have written", "1"},
		{"an authority we do not have", "ldap"},
		{"a plausible near miss", "localhost"},
		{"the selector's own name", "issuer"},
	}
	for _, c := range cases {
		a := AuthorityAD // seeded non-zero, so a silent no-op is visible
		err := a.UnmarshalText([]byte(c.in))
		if err == nil {
			t.Errorf("%s: UnmarshalText(%q) accepted it, giving %d", c.name, c.in, a)
			continue
		}
		if !errors.Is(err, ErrUnknownAuthority) {
			t.Errorf("%s: error %v does not match ErrUnknownAuthority", c.name, err)
		}
		if a != AuthorityAD {
			t.Errorf("%s: a refused UnmarshalText overwrote the receiver with %d", c.name, a)
		}
	}
}

// AuthorityUnset has no on-disk form and must not acquire one by default. A
// record whose authority nobody set fails to WRITE, rather than producing a
// world-readable file that reads as complete.
func TestAuthorityUnsetHasNoOnDiskForm(t *testing.T) {
	if b, err := AuthorityUnset.MarshalText(); err == nil {
		t.Errorf("AuthorityUnset marshalled to %q", b)
	} else if !errors.Is(err, ErrUnknownAuthority) {
		t.Errorf("error %v does not match ErrUnknownAuthority", err)
	}
	if b, err := AuthorityKind(200).MarshalText(); err == nil {
		t.Errorf("an out-of-range AuthorityKind marshalled to %q", b)
	}
	if _, err := json.Marshal(Principal{Name: "alice"}); err == nil {
		t.Error("a Principal with no authority marshalled cleanly")
	}
}

// This is the defect the identity design's codec item exists to close, in its
// own words: install.json's on-disk form is `"authority":"local"`, a STRING,
// and the type is a uint8. Without the codec, encoding/json refuses the string
// and writes 1 back.
func TestPrincipalCrossesInstallJSONAsText(t *testing.T) {
	p := Principal{
		Authority: AuthorityLocal,
		Name:      "driver-uspcs",
		ID:        "1000:1000",
		Groups:    []string{"driver"},
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	const want = `{"authority":"local","name":"driver-uspcs","id":"1000:1000","guid":"","groups":["driver"]}`
	if string(b) != want {
		t.Errorf("on-disk form =\n  %s\nwant\n  %s", b, want)
	}

	var back Principal
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round trip changed the record: %+v -> %+v", p, back)
	}

	// The integer form is refused in BOTH directions, which is what makes the
	// text form the only spelling on disk rather than the preferred one.
	if err := json.Unmarshal([]byte(`{"authority":1,"name":"x"}`), &back); err == nil {
		t.Error(`json.Unmarshal accepted {"authority":1}`)
	}
	if err := json.Unmarshal([]byte(`{"authority":"Local","name":"x"}`), &back); err == nil {
		t.Error(`json.Unmarshal accepted {"authority":"Local"}`)
	}
}

// ★ THE FENCE FOR AN ABSENCE, and it is load-bearing on a second spec.
//
// Principal mirrors a record the AUTHORITY issued. A role is a fact about this
// system's relation to an account, not about the account, so adding one here
// would put a value we author inside an object whose whole value is that we
// did not author it — and it would publish it in world-readable install.json
// as though the authority had asserted it. The UI's wire types mirror this
// absence deliberately; a Role added here invalidates that set silently.
//
// An absence cannot be tested by using it, so it is tested by counting.
func TestPrincipalHasNoRoleField(t *testing.T) {
	rt := reflect.TypeOf(Principal{})
	want := []string{"Authority", "Name", "ID", "GUID", "Groups"}
	if rt.NumField() != len(want) {
		t.Fatalf("Principal has %d fields, want exactly %d: %v", rt.NumField(), len(want), fieldNames(rt))
	}
	for i, name := range want {
		if got := rt.Field(i).Name; got != name {
			t.Errorf("field %d is %q, want %q", i, got, name)
		}
	}
	for _, forbidden := range []string{"Role", "Roles", "role"} {
		if _, ok := rt.FieldByName(forbidden); ok {
			t.Errorf("Principal has acquired a %q field — decision ① is reversed and the UI's wire types are now wrong", forbidden)
		}
	}
}

func fieldNames(rt reflect.Type) []string {
	out := make([]string, rt.NumField())
	for i := range out {
		out[i] = rt.Field(i).Name
	}
	return out
}
