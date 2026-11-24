package perm

import (
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// ⛔⛔ THE RULE THIS WHOLE FILE IS WRITTEN UNDER: NO TEST AND NO ASSERTION IN
// THIS PACKAGE MAY CONTAIN A WIDTH AS A LITERAL DIGIT. Every width is derived
// from its sentinel — len(Grades()) == int(gradeMax), never == 4.
//
// This is not style, and it is not caution. A previous specification revision
// asserted the grade axis as 5 in six places against a four-member enum, and
// the check introduced to prevent recurrence hard-coded the same wrong digit,
// so the anti-recurrence instrument went RED against a correct implementation
// and GREEN only against a fifth Grade no document declares.
//
// len(Grades()) == 4 is STILL the defect: it is a literal that happens to be
// right today and goes wrong silently the day someone adds a member. A width
// written down twice can disagree with itself; a width derived cannot.

// wantGrant is the expectation for grants, WRITTEN OUT INDEPENDENTLY of the
// array it checks. It does not read grants, it does not read mayUse, and it is
// a different shape of code — a decision tree rather than a table — so that a
// transcription error cannot be common to both.
//
// It is the specification's capability table, which has four columns: the four
// (Kind, Role) pairs that NewActor can construct. Every other plane of the
// array — the KindUnset plane, the RoleUnset plane, and every unpaired
// (Kind, Role) combination — is false, and this function says so by falling
// through to its final return rather than by listing them.
func wantGrant(k ident.Kind, r Role, c Capability) bool {
	switch {
	case k == ident.KindSubstrate && r == RoleSubstrate:
		// The substrate holds every capability. Its fence is the OS ACL, not
		// this table.
		return true
	case k == ident.KindSubagent && r == RoleResearch:
		// "No web search except for Research agents" — one cell, and it is the
		// reason RoleResearch is a distinct role rather than a flag.
		return c == CapNet
	}
	// KindOperator at RoleOperator holds NOTHING, which is a position and not
	// an oversight: the operator's authority is exercised on the filesystem,
	// outside this process. KindSubagent at RoleGeneric holds nothing either:
	// a generic subagent's whole surface is what mayUse hands it.
	return false
}

// wantMayUse is the same thing for the grade array, and it is a SEPARATE
// function checked by a SEPARATE test on purpose. A single arm once covered
// the capability array and read green over the grade array because the grade
// array did not exist — a total function over a finite domain backed by no
// storage returns false for every tuple, and false was the answer the sweep
// wanted. Two arms with two independently written expectations cannot cover
// for each other.
func wantMayUse(k ident.Kind, r Role, g Grade) bool {
	switch {
	case k == ident.KindSubstrate && r == RoleSubstrate:
		// Every real grade. GradeUnset is false here as it is everywhere.
		return g == GradeSubstrate || g == GradeTask || g == GradeResearch
	case k == ident.KindSubagent && r == RoleGeneric:
		return g == GradeTask
	case k == ident.KindSubagent && r == RoleResearch:
		return g == GradeTask || g == GradeResearch
	}
	return false
}

// TestCanEnumeratesItsWholeDomain is a check of the no-read rule. It walks
// every tuple Can accepts and compares against wantGrant, never against grants.
//
// ⚠ The domain is walked through Kinds() and Roles(), so the sweep grows with
// the enums. The capability axis has no published population — Capability is
// never supplied by a caller, so nothing outside this package enumerates it —
// and it is walked against its sentinel.
func TestCanEnumeratesItsWholeDomain(t *testing.T) {
	cells := 0
	for _, k := range Kinds() {
		for _, r := range Roles() {
			for c := CapMemoryWrite; c < capMax; c++ {
				cells++
				if got, want := Can(k, r, c), wantGrant(k, r, c); got != want {
					t.Errorf("Can(%v, %v, %v) = %v, want %v", k, r, c, got, want)
				}
			}
		}
	}
	// THE POPULATION GUARD. A sweep that visited nothing passes every
	// assertion inside it, and reads exactly like a sweep that found nothing
	// wrong. The expected count is DERIVED from the three sentinels.
	if want := int(kindMax) * int(roleMax) * int(capMax); cells != want {
		t.Fatalf("the sweep visited %d cells, want kindMax*roleMax*capMax = %d", cells, want)
	}
}

// TestMayUseEnumeratesItsWholeDomain is a check of the no-read rule, the
// separate arm.
func TestMayUseEnumeratesItsWholeDomain(t *testing.T) {
	cells := 0
	for _, k := range Kinds() {
		for _, r := range Roles() {
			for _, g := range Grades() {
				cells++
				if got, want := MayUse(k, r, g), wantMayUse(k, r, g); got != want {
					t.Errorf("MayUse(%v, %v, %v) = %v, want %v", k, r, g, got, want)
				}
			}
		}
	}
	if want := int(kindMax) * int(roleMax) * int(gradeMax); cells != want {
		t.Fatalf("the sweep visited %d cells, want kindMax*roleMax*gradeMax = %d", cells, want)
	}
}

// ★ THE GUARD THE SWEEPS CANNOT REACH, found by mutation.
//
// The two sweeps above walk Kinds(), Roles() and Grades() — which is exactly
// the in-range domain — so the bounds check in Can and MayUse had no test at
// all, and an off-by-one there turned it into an out-of-range index. A rights
// lookup that PANICS on a value any caller can cast is worse than one that
// answers no, and the value is castable: these are defined integer types, and
// `perm.Role(200)` compiles anywhere.
//
// ⚠ The boundary case is the sentinel itself, which is why this test can only
// live inside the package: kindMax is unexported, deliberately, so no consumer
// can write this test and this is the only place it can be written.
func TestTheLookupsRefuseWhatIsOutsideTheirDomain(t *testing.T) {
	// The exact boundary — the first value past the end of each axis — and a
	// value far outside it. Both must answer false, and neither may panic.
	for _, c := range []struct {
		name string
		fn   func() bool
	}{
		{"Can at the Kind boundary", func() bool { return Can(kindMax, RoleSubstrate, CapShell) }},
		{"Can past the Kind boundary", func() bool { return Can(ident.Kind(200), RoleSubstrate, CapShell) }},
		{"Can at the Role boundary", func() bool { return Can(ident.KindSubstrate, roleMax, CapShell) }},
		{"Can past the Role boundary", func() bool { return Can(ident.KindSubstrate, Role(200), CapShell) }},
		{"Can at the Capability boundary", func() bool { return Can(ident.KindSubstrate, RoleSubstrate, capMax) }},
		{"Can past the Capability boundary", func() bool { return Can(ident.KindSubstrate, RoleSubstrate, Capability(2000)) }},
		{"MayUse at the Kind boundary", func() bool { return MayUse(kindMax, RoleSubstrate, GradeTask) }},
		{"MayUse past the Kind boundary", func() bool { return MayUse(ident.Kind(200), RoleSubstrate, GradeTask) }},
		{"MayUse at the Role boundary", func() bool { return MayUse(ident.KindSubstrate, roleMax, GradeTask) }},
		{"MayUse past the Role boundary", func() bool { return MayUse(ident.KindSubstrate, Role(200), GradeTask) }},
		{"MayUse at the Grade boundary", func() bool { return MayUse(ident.KindSubstrate, RoleSubstrate, gradeMax) }},
		{"MayUse past the Grade boundary", func() bool { return MayUse(ident.KindSubstrate, RoleSubstrate, Grade(200)) }},
	} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s PANICKED: %v — the bounds check is not covering this axis", c.name, r)
				}
			}()
			if c.fn() {
				t.Errorf("%s answered true", c.name)
			}
		}()
	}

	// THE POSITIVE CONTROL. Twelve arms all asserting "false" are satisfied by
	// a lookup that returns false for everything, which is the shape a missing
	// array has. The two cells nearest the boundary that are genuinely true:
	if !Can(ident.KindSubstrate, RoleSubstrate, CapShell) {
		t.Fatal("Can answers false for a granted cell; the twelve arms above were green over a dead lookup")
	}
	if !MayUse(ident.KindSubstrate, RoleSubstrate, GradeTask) {
		t.Fatal("MayUse answers false for a granted cell; the twelve arms above were green over a dead lookup")
	}
}

// TestTheArraysHaveTheirEnumsDimensions is a check of the no-read rule, in the
// DERIVED form the contract requires rather than the literal-digit form the
// specification printed. The property asserted is identical; what is dropped is
// the digits, which is precisely what went wrong before.
//
// ⚠ These look like tautologies and are not. Each one fails if an array is
// declared with a hand-written size instead of its sentinel, which is the only
// way the array and the enum can come apart.
func TestTheArraysHaveTheirEnumsDimensions(t *testing.T) {
	if len(grants) != int(kindMax) {
		t.Errorf("grants has %d planes, want kindMax = %d", len(grants), kindMax)
	}
	if len(mayUse) != int(kindMax) {
		t.Errorf("mayUse has %d planes, want kindMax = %d", len(mayUse), kindMax)
	}
	if len(grants) != len(mayUse) {
		t.Errorf("the two arrays disagree on the Kind axis: %d vs %d", len(grants), len(mayUse))
	}
	if len(grants[0]) != int(roleMax) {
		t.Errorf("grants rows are %d wide, want roleMax = %d", len(grants[0]), roleMax)
	}
	if len(mayUse[0]) != int(roleMax) {
		t.Errorf("mayUse rows are %d wide, want roleMax = %d", len(mayUse[0]), roleMax)
	}
	if len(grants[0]) != len(mayUse[0]) {
		t.Errorf("the two arrays disagree on the Role axis: %d vs %d", len(grants[0]), len(mayUse[0]))
	}
	// ★ The two that carry the historic defect, each derived from its own
	// sentinel and from nothing else.
	if len(grants[0][0]) != int(capMax) {
		t.Errorf("grants cells are %d deep, want capMax = %d", len(grants[0][0]), capMax)
	}
	if len(mayUse[0][0]) != int(gradeMax) {
		t.Errorf("mayUse cells are %d deep, want gradeMax = %d", len(mayUse[0][0]), gradeMax)
	}
	// ⚠ And the axes are NOT interchangeable: capMax and gradeMax are
	// different widths, and an array indexed by the wrong one still compiles
	// if the two ever coincide. Asserting they differ is what keeps this test
	// meaningful if a capability is ever removed.
	if int(capMax) == int(gradeMax) {
		t.Error("capMax and gradeMax have become equal; the two arms above no longer distinguish the axes")
	}
}

// TestThePopulationsAreDerivedNotAuthored is a check of the no-read rule, and
// it exists because a frozen sibling specification constrains how these three
// may be implemented.
//
// A hand-written slice literal satisfies a length check today and silently
// under-fires the day a member is added: the consumer's exhaustive sweep would
// cover five of six and report PASS, and the consumer cannot detect that from
// outside this package. This is the short-population failure with the LIST,
// rather than the loop, as its subject.
func TestThePopulationsAreDerivedNotAuthored(t *testing.T) {
	if len(Kinds()) != int(kindMax) {
		t.Errorf("len(Kinds()) = %d, want kindMax = %d", len(Kinds()), kindMax)
	}
	if len(Roles()) != int(roleMax) {
		t.Errorf("len(Roles()) = %d, want roleMax = %d", len(Roles()), roleMax)
	}
	if len(Grades()) != int(gradeMax) {
		t.Errorf("len(Grades()) = %d, want gradeMax = %d", len(Grades()), gradeMax)
	}

	// DECLARATION ORDER INCLUDING the Unset sentinel, because the Unset cases
	// are exactly the ones a consumer's exhaustive check must not silently
	// skip. Asserted at the head of each slice, and asserted as strictly
	// increasing indices — which is a statement about the SLICE's order, not
	// about any ordering of the enum: the whole point of returning a slice is
	// that the ordering stops at these functions.
	if got := Kinds()[0]; got != ident.KindUnset {
		t.Errorf("Kinds()[0] = %v, want KindUnset — the Unset case must not be skipped", got)
	}
	if got := Roles()[0]; got != RoleUnset {
		t.Errorf("Roles()[0] = %v, want RoleUnset — the Unset case must not be skipped", got)
	}
	if got := Grades()[0]; got != GradeUnset {
		t.Errorf("Grades()[0] = %v, want GradeUnset — the Unset case must not be skipped", got)
	}

	// Each slice is a permutation of its index range with no repeats and no
	// holes — which a literal that dropped or duplicated a member would fail
	// while still having the right length only by accident.
	seenK := map[ident.Kind]bool{}
	for i, k := range Kinds() {
		if seenK[k] {
			t.Errorf("Kinds() repeats %v", k)
		}
		seenK[k] = true
		if uint8(k) != uint8(i) {
			t.Errorf("Kinds()[%d] = %v; the slice is not the index range", i, k)
		}
	}
	seenR := map[Role]bool{}
	for i, r := range Roles() {
		if seenR[r] {
			t.Errorf("Roles() repeats %v", r)
		}
		seenR[r] = true
		if uint8(r) != uint8(i) {
			t.Errorf("Roles()[%d] = %v; the slice is not the index range", i, r)
		}
	}
	seenG := map[Grade]bool{}
	for i, g := range Grades() {
		if seenG[g] {
			t.Errorf("Grades() repeats %v", g)
		}
		seenG[g] = true
		if uint8(g) != uint8(i) {
			t.Errorf("Grades()[%d] = %v; the slice is not the index range", i, g)
		}
	}

	// The returned slices must not alias package state. A consumer that
	// appended to Roles() must not be able to change what the next consumer
	// sees.
	first := Roles()
	first[0] = RoleResearch
	if Roles()[0] != RoleUnset {
		t.Error("Roles() returns a shared slice; a consumer mutated the population")
	}
}

// ★ THE ASSERTION A FROZEN SIBLING SPECIFICATION IS WAITING ON, written here
// because it cannot be written where it sits: the enum terminator is
// unexported, so `every r in roleMax` does not compile from another package.
//
// A subagent never holds a substrate-graded tool at any role. ⚠ THE
// POPULATION COMES FROM Roles(), never from a literal list — an authored list
// does not grow when a role is added, and this exact check would then sweep
// five roles out of six and report PASS with a sixth role admitted.
func TestSubagentNeverHoldsGradeSubstrateAtAnyRole(t *testing.T) {
	roles := Roles()
	for _, r := range roles {
		if MayUse(ident.KindSubagent, r, GradeSubstrate) {
			t.Errorf("subagent may use GradeSubstrate at role %v", r)
		}
	}
	// The population guard the consumer's own corrected form carries, in the
	// derived spelling this package is held to.
	if len(roles) != int(roleMax) {
		t.Fatalf("the role population is %d, want roleMax = %d — an empty sweep reads green", len(roles), roleMax)
	}
	// A POSITIVE CONTROL. The sweep above is a sweep of falses, and a sweep of
	// falses over a table that is false EVERYWHERE proves nothing. This is the
	// nearest true cell: the same grade, the same array, a different Kind.
	if !MayUse(ident.KindSubstrate, RoleSubstrate, GradeSubstrate) {
		t.Fatal("the substrate cannot use GradeSubstrate either — mayUse is empty, and the sweep above was green over nothing")
	}
}
