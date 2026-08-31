package ident

import "testing"

// Kind is a TABLE INDEX, not a rank. Two properties keep it that way, and both
// are the kind of thing that stays true by accident until it does not:
//
//   - the population is exactly four, kindMax is its width, and a fifth value
//     inserted anywhere but the end silently re-numbers a rights table;
//   - the zero value is KindUnset and is invalid, so a Kind nobody set can
//     never be mistaken for a Kind somebody chose.
//
// ⛔ There is deliberately no test here asserting an order. Writing one would
// create the ordering the type refuses to have.
func TestKindIsAnAuthoredTableIndex(t *testing.T) {
	if kindMax != 4 {
		t.Fatalf("kindMax = %d, want 4 — the rights table's width changed", kindMax)
	}
	if KindUnset != 0 {
		t.Errorf("KindUnset = %d; the invalid value must be the zero value", KindUnset)
	}

	// Distinctness, checked rather than assumed: a duplicated iota value would
	// collapse two actor classes into one cell and nothing else would notice.
	seen := map[Kind]string{}
	for k, name := range map[Kind]string{
		KindUnset:     "KindUnset",
		KindOperator:  "KindOperator",
		KindSubstrate: "KindSubstrate",
		KindSubagent:  "KindSubagent",
	} {
		if prev, dup := seen[k]; dup {
			t.Errorf("%s and %s are both Kind(%d)", prev, name, k)
		}
		seen[k] = name
		if k >= kindMax {
			t.Errorf("%s = %d is outside the table (kindMax = %d)", name, k, kindMax)
		}
	}
	if len(seen) != int(kindMax) {
		t.Errorf("the named constants cover %d of %d table cells", len(seen), kindMax)
	}
}

// The same discipline on Status: the zero value is not a verdict. A lease file
// that is truncated or absent unmarshals to StatusUnset, and Live(now) must
// not be consulted on it — the fence for that is here, where the type is,
// rather than at whichever reader happens to remember.
func TestStatusZeroValueIsNotAVerdict(t *testing.T) {
	if StatusUnset != 0 {
		t.Errorf("StatusUnset = %d; the invalid value must be the zero value", StatusUnset)
	}
	if statusMax != 4 {
		t.Fatalf("statusMax = %d, want 4", statusMax)
	}
	for _, s := range []Status{StatusValid, StatusUnreachable, StatusRevoked} {
		if s == StatusUnset {
			t.Errorf("a real verdict collides with StatusUnset")
		}
		if s >= statusMax {
			t.Errorf("Status(%d) is outside the enumeration", s)
		}
	}
}

// AuthorityKind's population, for the same reason and by the same means: the
// codec's tables are indexed by it.
func TestAuthorityPopulationIsTwoPlusTheInvalidZero(t *testing.T) {
	if authorityMax != 3 {
		t.Fatalf("authorityMax = %d, want 3 (unset + local + ad)", authorityMax)
	}
	if AuthorityUnset != 0 {
		t.Errorf("AuthorityUnset = %d; the invalid value must be the zero value", AuthorityUnset)
	}
	if AuthorityLocal == AuthorityAD {
		t.Fatal("the two sovereignty tracks are the same constant")
	}
	// Every value in the table except the zero has an on-disk spelling, and
	// the spellings are distinct. A blank cell would marshal to "" and read
	// back as an error nobody could diagnose.
	seen := map[string]AuthorityKind{}
	for k := AuthorityUnset + 1; k < authorityMax; k++ {
		text, err := k.MarshalText()
		if err != nil {
			t.Errorf("AuthorityKind(%d) has no on-disk form: %v", k, err)
			continue
		}
		if len(text) == 0 {
			t.Errorf("AuthorityKind(%d) marshals to the empty string", k)
		}
		if prev, dup := seen[string(text)]; dup {
			t.Errorf("AuthorityKind(%d) and AuthorityKind(%d) share the spelling %q", prev, k, text)
		}
		seen[string(text)] = k
	}
}
