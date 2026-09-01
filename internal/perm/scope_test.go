package perm

import (
	"errors"
	"reflect"
	"testing"
)

// write ⊆ read, in the SET-INCLUSION reading the constructor documents. Each
// row states which of the two refusals it is exercising, so a row that starts
// failing for the other reason is visible rather than merely red.
func TestNewScopeValidatesWriteAgainstRead(t *testing.T) {
	cases := []struct {
		name  string
		read  []string
		write []string
		want  error // nil = accepted
	}{
		{"the ordinary subagent scope", []string{"/task/t1", "/knowledge"}, []string{"/task/t1"}, nil},
		{"read-only, which is a legal shape", []string{"/knowledge"}, nil, nil},
		{"read-only with an empty non-nil write list", []string{"/knowledge"}, []string{}, nil},
		{"every read path also writable", []string{"/task/t1"}, []string{"/task/t1"}, nil},

		{"a write path that is nowhere in read", []string{"/task/t1"}, []string{"/etc"}, ErrWriteNotInRead},
		{"a write path BENEATH a read path — containment is not the rule here", []string{"/task"}, []string{"/task/sub"}, ErrWriteNotInRead},
		{"a write path ABOVE a read path", []string{"/task/t1"}, []string{"/task"}, ErrWriteNotInRead},
		{"one good write path and one bad", []string{"/task/t1"}, []string{"/task/t1", "/etc"}, ErrWriteNotInRead},
		{"a near miss with a trailing slash", []string{"/task/t1"}, []string{"/task/t1/"}, ErrWriteNotInRead},

		{"no read paths at all — that shape is NoScope()", nil, nil, ErrEmptyScope},
		{"an empty read list with a write path", []string{}, []string{"/etc"}, ErrEmptyScope},
	}
	accepted := 0
	for _, c := range cases {
		s, err := NewScope(c.read, c.write)
		if c.want == nil {
			if err != nil {
				t.Errorf("%s: NewScope refused it: %v", c.name, err)
				continue
			}
			accepted++
			if s.Unbounded() {
				t.Errorf("%s: NewScope produced an UNBOUNDED scope", c.name)
			}
			if s.isNone() {
				t.Errorf("%s: NewScope produced the NoScope shape", c.name)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: NewScope accepted it, giving %+v", c.name, s)
			continue
		}
		if !errors.Is(err, c.want) {
			t.Errorf("%s: error %v does not match %v", c.name, err, c.want)
		}
		// A refused NewScope returns the ZERO Scope, which is NoScope() — the
		// least privileged of the three. A caller that drops the error gets no
		// reach rather than the reach it asked for.
		if !s.isNone() || s.Unbounded() {
			t.Errorf("%s: a refused NewScope returned %+v, not the empty shape", c.name, s)
		}
	}
	// POPULATION GUARD. A table where every row expects an error is satisfied
	// by a constructor that refuses everything.
	if accepted == 0 {
		t.Fatal("no row was accepted; the table cannot distinguish a working constructor from one that refuses everything")
	}
	if accepted == len(cases) {
		t.Fatal("every row was accepted; the table cannot distinguish a validating constructor from one that validates nothing")
	}
}

// The three shapes are TOTAL and DISJOINT — every Scope this package can
// produce is exactly one of them. That is what lets NewActor answer one rule
// per Kind instead of two rules over one value.
func TestTheThreeScopeShapesAreDisjoint(t *testing.T) {
	bounded, err := NewScope([]string{"/task/t1"}, nil)
	if err != nil {
		t.Fatalf("NewScope: %v", err)
	}
	for _, c := range []struct {
		name      string
		s         Scope
		unbounded bool
		none      bool
	}{
		{"UnboundedScope()", UnboundedScope(), true, false},
		{"NoScope()", NoScope(), false, true},
		{"the zero value", Scope{}, false, true},
		{"NewScope(…)", bounded, false, false},
	} {
		if got := c.s.Unbounded(); got != c.unbounded {
			t.Errorf("%s.Unbounded() = %v, want %v", c.name, got, c.unbounded)
		}
		if got := c.s.isNone(); got != c.none {
			t.Errorf("%s.isNone() = %v, want %v", c.name, got, c.none)
		}
		if c.s.Unbounded() && c.s.isNone() {
			t.Errorf("%s is both shapes at once", c.name)
		}
	}

	// ★ THE ZERO VALUE IS NoScope(), and that is load-bearing rather than
	// incidental: Scope{} is the only composite literal a foreign package can
	// write, since every field is unexported, and it lands on the LEAST
	// privileged of the three shapes — the one NewActor accepts only for the
	// party whose every grant cell is false.
	if !reflect.DeepEqual(Scope{}, NoScope()) {
		t.Error("the zero Scope is no longer NoScope(); a foreign package's Scope{} now means something else")
	}
}

// The read and write lists are copies at every boundary. NewScope clones what
// it is handed, and the accessors clone what they return.
func TestScopeListsAreCopiesInBothDirections(t *testing.T) {
	read := []string{"/task/t1", "/knowledge"}
	write := []string{"/task/t1"}
	s, err := NewScope(read, write)
	if err != nil {
		t.Fatalf("NewScope: %v", err)
	}
	read[0] = "/etc"
	write[0] = "/etc"
	if got := s.Read()[0]; got != "/task/t1" {
		t.Errorf("mutating the caller's read slice changed the scope to %q", got)
	}
	if got := s.Write()[0]; got != "/task/t1" {
		t.Errorf("mutating the caller's write slice changed the scope to %q", got)
	}
	s.Read()[1] = "/etc"
	if got := s.Read()[1]; got != "/knowledge" {
		t.Errorf("mutating the accessor's result changed the scope to %q", got)
	}
	// The positive control the three arms above need: an accessor returning an
	// empty slice would satisfy none of them, but one returning a slice of the
	// right length full of the right values is what is actually claimed.
	if len(s.Read()) != len(read) || len(s.Write()) != len(write) {
		t.Fatalf("Read()/Write() returned %d/%d entries, want %d/%d", len(s.Read()), len(s.Write()), len(read), len(write))
	}
}
