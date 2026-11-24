package perm

import (
	"errors"
	"reflect"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// scopeFor returns the one scope shape each Kind is allowed to hold, so the
// pairing sweep below varies ONE axis at a time. Without it, a rejected pair
// could be rejected for its scope rather than for its pairing and the test
// would still be green — the wrong reason passing for the right one.
func scopeFor(k ident.Kind) Scope {
	switch k {
	case ident.KindSubstrate:
		return UnboundedScope()
	case ident.KindSubagent:
		s, err := NewScope([]string{"/task/t1"}, []string{"/task/t1"})
		if err != nil {
			panic("perm: the test's own bounded scope is invalid: " + err.Error())
		}
		return s
	}
	// KindOperator and KindUnset both take the empty shape.
	return NoScope()
}

// ★ THE PAIRING TABLE, ENUMERATED. Twenty pairs, exactly six accepted. A
// pairing enumerated in a test is a rule; a pairing left to a constructor's
// comment is a convention, and the operator/substrate distinction is worth
// nothing as a convention.
//
// ⚠ THE POPULATION IS DERIVED. Kinds() × Roles(), never a literal list of
// twenty — a fifth Kind or a sixth Role must ENLARGE this sweep, not slip past
// the end of it.
func TestNewActorEnforcesTheKindRolePairing(t *testing.T) {
	legal := map[[2]int]bool{
		{int(ident.KindOperator), int(RoleOperator)}:   true,
		{int(ident.KindSubstrate), int(RoleSubstrate)}: true,
		{int(ident.KindSubagent), int(RoleGeneric)}:    true,
		{int(ident.KindSubagent), int(RoleResearch)}:   true,
	}

	install, err := ident.NewUUID()
	if err != nil {
		t.Fatalf("minting an install id: %v", err)
	}

	pairs, accepted := 0, 0
	for _, k := range Kinds() {
		for _, r := range Roles() {
			pairs++
			a, err := NewActor(k, install, "id", r, scopeFor(k))
			want := legal[[2]int{int(k), int(r)}]
			switch {
			case want && err != nil:
				t.Errorf("NewActor(%v, %v) refused a legal pair: %v", k, r, err)
			case !want && err == nil:
				t.Errorf("NewActor(%v, %v) accepted an illegal pair, giving %+v", k, r, a)
			}
			if err == nil {
				accepted++
				// A constructed actor reports back what it was given. An
				// accessor that returned a different value would make every
				// downstream rights lookup answer about a different party.
				if a.Kind() != k || a.Role() != r {
					t.Errorf("NewActor(%v, %v) produced an actor reporting (%v, %v)", k, r, a.Kind(), a.Role())
				}
				if a.Install() != install {
					t.Errorf("NewActor(%v, %v) lost the install id", k, r)
				}
				if a.ID() != "id" {
					t.Errorf("NewActor(%v, %v) produced ID() = %q", k, r, a.ID())
				}
			}
		}
	}

	// POPULATION GUARDS, both derived. The first catches a sweep that visited
	// nothing; the second catches a table that accepted everything or nothing
	// — either of which passes every assertion in the loop.
	if want := int(kindMax) * int(roleMax); pairs != want {
		t.Fatalf("the sweep visited %d pairs, want kindMax*roleMax = %d", pairs, want)
	}
	if accepted != len(legal) {
		t.Fatalf("the sweep accepted %d pairs, want the %d in the table", accepted, len(legal))
	}
}

// The two Unset values are rejected on both axes, and they are rejected with
// THEIR OWN named errors rather than with the pairing error — a caller that
// gets one must know which door it came from.
func TestNewActorRejectsTheUnsetValues(t *testing.T) {
	sc := UnboundedScope()
	if _, err := NewActor(ident.KindUnset, ident.UUID{}, "id", RoleSubstrate, sc); !errors.Is(err, ErrInvalidKind) {
		t.Errorf("KindUnset gave %v, want ErrInvalidKind", err)
	}
	if _, err := NewActor(ident.KindSubstrate, ident.UUID{}, "id", RoleUnset, sc); !errors.Is(err, ErrInvalidRole) {
		t.Errorf("RoleUnset gave %v, want ErrInvalidRole", err)
	}
	// Out of range on both axes, which is the same refusal by a different
	// route: a value cast from an integer nobody validated.
	if _, err := NewActor(ident.Kind(200), ident.UUID{}, "id", RoleSubstrate, sc); !errors.Is(err, ErrInvalidKind) {
		t.Errorf("Kind(200) gave %v, want ErrInvalidKind", err)
	}
	if _, err := NewActor(ident.KindSubstrate, ident.UUID{}, "id", Role(200), sc); !errors.Is(err, ErrInvalidRole) {
		t.Errorf("Role(200) gave %v, want ErrInvalidRole", err)
	}
	// A refused NewActor returns the ZERO Actor, which is not a usable one:
	// KindUnset is in it, and no rights lookup answers true for KindUnset. A
	// caller that drops the error still cannot proceed as though it had an
	// actor.
	a, err := NewActor(ident.KindUnset, ident.UUID{}, "id", RoleUnset, sc)
	if err == nil {
		t.Fatal("the doubly-unset call succeeded")
	}
	if a.Kind() != ident.KindUnset || a.Role() != RoleUnset || a.ID() != "" {
		t.Errorf("a refused NewActor returned a populated Actor: %+v", a)
	}
	for _, c := range []Capability{CapShell, CapNet, CapSpawn} {
		if Can(a.Kind(), a.Role(), c) {
			t.Errorf("the zero Actor holds %v", c)
		}
	}
}

// ★ THE SCOPE↔KIND RULE, in both directions for each of the three shapes.
// One direction alone is half a rule: "the substrate may hold UnboundedScope"
// is satisfied by a constructor that lets everybody hold it.
func TestNewActorEnforcesTheScopeShape(t *testing.T) {
	bounded, err := NewScope([]string{"/task/t1", "/knowledge"}, []string{"/task/t1"})
	if err != nil {
		t.Fatalf("NewScope: %v", err)
	}
	shapes := map[string]Scope{
		"UnboundedScope": UnboundedScope(),
		"NoScope":        NoScope(),
		"bounded":        bounded,
	}
	// The one shape each legal (Kind, Role) pair may hold.
	want := map[ident.Kind]string{
		ident.KindOperator:  "NoScope",
		ident.KindSubstrate: "UnboundedScope",
		ident.KindSubagent:  "bounded",
	}
	role := map[ident.Kind]Role{
		ident.KindOperator:  RoleOperator,
		ident.KindSubstrate: RoleSubstrate,
		ident.KindSubagent:  RoleGeneric,
	}

	tried, ok := 0, 0
	for k, wantShape := range want {
		for name, sc := range shapes {
			tried++
			_, err := NewActor(k, ident.UUID{}, "id", role[k], sc)
			if name == wantShape {
				if err != nil {
					t.Errorf("%v with %s was refused: %v", k, name, err)
					continue
				}
				ok++
				continue
			}
			if err == nil {
				t.Errorf("%v accepted %s; that shape belongs to another party", k, name)
				continue
			}
			if !errors.Is(err, ErrScopeKindMismatch) {
				t.Errorf("%v with %s gave %v, want ErrScopeKindMismatch", k, name, err)
			}
		}
	}
	if tried != len(want)*len(shapes) {
		t.Fatalf("the sweep tried %d combinations, want %d", tried, len(want)*len(shapes))
	}
	if ok != len(want) {
		t.Fatalf("%d of %d kinds accepted their own shape", ok, len(want))
	}

	// ⚠ NoScope() IS NOT UnboundedScope(), and Unbounded() distinguishes them.
	// This is the arm that catches a nil-versus-empty encoding of a three-way
	// distinction.
	if NoScope().Unbounded() {
		t.Error("NoScope() reports itself unbounded")
	}
	if !UnboundedScope().Unbounded() {
		t.Error("UnboundedScope() does not report itself unbounded")
	}
	if reflect.DeepEqual(NoScope(), UnboundedScope()) {
		t.Error("NoScope() and UnboundedScope() are the same value")
	}
}

// ⚠ A DECISION RECORDED AS A TEST, not a property the specification states.
//
// NewActor's two stated duties are the pairing and the scope shape. NEITHER
// specification states a rule for `install` or `id`, and the two construction
// sites written out verbatim elsewhere supply values this constructor cannot
// check. So it validates neither, and this test pins that as a CHOICE rather
// than leaving it to be discovered.
//
// ⟹ IF A LATER SPECIFICATION STATES SUCH A RULE, THIS IS THE TEST IT SHOULD
// TURN RED, and this is where the rule goes. Its failure is a prompt, not a
// regression.
func TestNewActorDoesNotValidateInstallOrID(t *testing.T) {
	a, err := NewActor(ident.KindSubstrate, ident.UUID{}, "", RoleSubstrate, UnboundedScope())
	if err != nil {
		t.Fatalf("NewActor refused a zero install and an empty id: %v\n"+
			"If that refusal is now the rule, this test is the record that it was NOT the rule "+
			"when the package was written, and it should be replaced rather than relaxed.", err)
	}
	if !a.Install().IsZero() {
		t.Error("the zero install did not survive construction")
	}
	if a.ID() != "" {
		t.Error("the empty id did not survive construction")
	}
}

// The actor's scope is a COPY at every boundary. An actor whose scope a caller
// can widen after construction is an actor whose scope was never validated,
// and "unconstructible" would be a claim about the constructor rather than
// about the value.
func TestActorScopeCannotBeWidenedAfterConstruction(t *testing.T) {
	read := []string{"/task/t1", "/knowledge"}
	write := []string{"/task/t1"}
	sc, err := NewScope(read, write)
	if err != nil {
		t.Fatalf("NewScope: %v", err)
	}
	a, err := NewActor(ident.KindSubagent, ident.UUID{}, "sub-1", RoleGeneric, sc)
	if err != nil {
		t.Fatalf("NewActor: %v", err)
	}

	// ① mutate the caller's own slices, which NewScope was handed.
	read[0] = "/etc"
	write[0] = "/etc"
	if got := a.Scope().Read()[0]; got != "/task/t1" {
		t.Errorf("mutating the caller's read slice changed the actor's scope to %q", got)
	}
	if got := a.Scope().Write()[0]; got != "/task/t1" {
		t.Errorf("mutating the caller's write slice changed the actor's scope to %q", got)
	}

	// ② mutate the Scope value the caller still holds.
	sc.Read()[0] = "/etc"
	if got := a.Scope().Read()[0]; got != "/task/t1" {
		t.Errorf("mutating the constructor's Scope changed the actor's scope to %q", got)
	}

	// ③ mutate what the accessor returned.
	a.Scope().Read()[0] = "/etc"
	got := a.Scope().Read()
	if got[0] != "/task/t1" {
		t.Errorf("mutating the accessor's result changed the actor's scope to %q", got[0])
	}

	// ★ ④ AND THE ARM THE FIRST THREE DO NOT ACTUALLY TEST, found by mutation
	// M15: all three above go through Read()/Write(), WHICH CLONE ON THEIR
	// OWN, so Actor.Scope()'s clone was masked by the next clone downstream —
	// removing it left every arm green. This one reaches the returned Scope's
	// unexported slice directly, which only a test inside the package can do,
	// and it is the only arm that fails when Scope() stops copying.
	a.Scope().read[0] = "/etc"
	if got := a.Scope().read[0]; got != "/task/t1" {
		t.Errorf("Actor.Scope() returned the actor's own slice; mutating it changed the scope to %q", got)
	}
	a.Scope().write[0] = "/etc"
	if got := a.Scope().write[0]; got != "/task/t1" {
		t.Errorf("Actor.Scope() returned the actor's own write slice; mutating it changed the scope to %q", got)
	}

	// A POSITIVE CONTROL for all three: the accessor must actually be carrying
	// the paths. Three arms asserting "the value did not change" are all
	// satisfied by an accessor that returns an empty slice.
	if len(got) != len(read) {
		t.Fatalf("Actor.Scope().Read() has %d entries; the three arms above were green over an empty scope", len(got))
	}
}
