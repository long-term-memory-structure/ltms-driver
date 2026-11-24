package perm

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"strings"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// ⛔ THERE IS DELIBERATELY NO TEST HERE ASSERTING AN ORDER on any of these
// types. Writing one would create the ordering the types refuse to have.
//
// ⛔ AND THERE IS DELIBERATELY NO `if roleMax != 5` HERE EITHER, which is the
// form the sibling identity package uses for its own width. In THIS package a
// width as a literal digit is the defect, so the population is pinned by NAME
// instead: each test lists its members, checks they are distinct and in range,
// and asserts that the named set COVERS the sentinel. That catches a member
// added without a name, a name removed, and a duplicated iota — with no digit
// anywhere.

func TestRolePopulationIsCoveredByName(t *testing.T) {
	named := map[Role]string{
		RoleUnset:     "RoleUnset",
		RoleOperator:  "RoleOperator",
		RoleSubstrate: "RoleSubstrate",
		RoleGeneric:   "RoleGeneric",
		RoleResearch:  "RoleResearch",
	}
	assertCoversSentinel(t, "Role", len(named), int(roleMax))
	if RoleUnset != 0 {
		t.Errorf("RoleUnset = %d; the invalid value must be the zero value", RoleUnset)
	}
	for r, name := range named {
		if r >= roleMax {
			t.Errorf("%s = %d is outside the table (roleMax = %d)", name, r, roleMax)
		}
		if got := r.String(); got != name {
			t.Errorf("Role(%d).String() = %q, want %q — a diagnostic that names the wrong constant is worse than none", r, got, name)
		}
	}
}

func TestGradePopulationIsCoveredByName(t *testing.T) {
	named := map[Grade]string{
		GradeUnset:     "GradeUnset",
		GradeSubstrate: "GradeSubstrate",
		GradeTask:      "GradeTask",
		GradeResearch:  "GradeResearch",
	}
	assertCoversSentinel(t, "Grade", len(named), int(gradeMax))
	if GradeUnset != 0 {
		t.Errorf("GradeUnset = %d; the invalid value must be the zero value", GradeUnset)
	}
	for g, name := range named {
		if g >= gradeMax {
			t.Errorf("%s = %d is outside the table (gradeMax = %d)", name, g, gradeMax)
		}
		if got := g.String(); got != name {
			t.Errorf("Grade(%d).String() = %q, want %q", g, got, name)
		}
	}
}

// ⚠ Capability is the ONE enum of the four with no Unset member, and that
// asymmetry is the reason a reader re-deriving these widths by eye gets them
// wrong. It is asserted here rather than assumed: a CapUnset added later would
// shift every capability index by one and silently re-address the whole grant
// array.
func TestCapabilityPopulationIsCoveredByNameAndHasNoUnset(t *testing.T) {
	named := map[Capability]string{
		CapMemoryWrite: "CapMemoryWrite",
		CapHistoryRead: "CapHistoryRead",
		CapShell:       "CapShell",
		CapGit:         "CapGit",
		CapSpawn:       "CapSpawn",
		CapDesktop:     "CapDesktop",
		CapNet:         "CapNet",
	}
	assertCoversSentinel(t, "Capability", len(named), int(capMax))
	if CapMemoryWrite != 0 {
		t.Error("the capability enum's zero value is no longer CapMemoryWrite — a CapUnset has been inserted, and every grant cell has moved")
	}
	for c, name := range named {
		if c >= capMax {
			t.Errorf("%s = %d is outside the table (capMax = %d)", name, c, capMax)
		}
		if got := c.String(); got != name {
			t.Errorf("Capability(%d).String() = %q, want %q", c, got, name)
		}
	}
	// The absence, asserted the only way an absence can be: by counting the
	// members and by checking that no member spells itself "unset".
	for c := CapMemoryWrite; c < capMax; c++ {
		if strings.Contains(strings.ToLower(c.String()), "unset") {
			t.Errorf("Capability(%d) is named %q; this enum has no Unset member", c, c.String())
		}
	}
}

func TestModePopulationIsCoveredByName(t *testing.T) {
	named := map[Mode]string{
		ModeUnset: "ModeUnset",
		ModeRead:  "ModeRead",
		ModeWrite: "ModeWrite",
	}
	assertCoversSentinel(t, "Mode", len(named), int(modeMax))
	if ModeUnset != 0 {
		t.Errorf("ModeUnset = %d; the invalid value must be the zero value", ModeUnset)
	}
	for m, name := range named {
		if got := m.String(); got != name {
			t.Errorf("Mode(%d).String() = %q, want %q", m, got, name)
		}
	}
}

// ★ RootKind, ADDED BY THE ROOT-KIND DECISION OF 2026-09-02, and held to the
// same form.
//
// ⚠⚠ THIS TEST IS ALSO A TRIPWIRE ON A LINE IN ANOTHER FILE. inscope.go's rule
// ① is written `if root.kind != RootExclusive { continue }` — the decision's own
// wording, "InScope's rule ① narrows to EXCLUSIVE roots only" — which means any
// kind that line does not recognise is treated as DELEGABLE, the WIDER answer.
// That is safe only while the live population is exactly {RootExclusive,
// RootDelegable}, and this test is what fails when it stops being. A THIRD
// RootKind IS A DECISION AT inscope.go's RULE ①, NOT A NEW CONSTANT HERE.
func TestRootKindPopulationIsCoveredByName(t *testing.T) {
	named := map[RootKind]string{
		RootUnset:     "RootUnset",
		RootExclusive: "RootExclusive",
		RootDelegable: "RootDelegable",
	}
	assertCoversSentinel(t, "RootKind", len(named), int(rootKindMax))
	if RootUnset != 0 {
		t.Errorf("RootUnset = %d; the invalid value must be the zero value — a kind parameter's zero is what a caller supplies by forgetting", RootUnset)
	}
	for k, name := range named {
		if k >= rootKindMax {
			t.Errorf("%s = %d is outside the population (rootKindMax = %d)", name, k, rootKindMax)
		}
		if got := k.String(); got != name {
			t.Errorf("RootKind(%d).String() = %q, want %q", k, got, name)
		}
	}

	// The zero is the ONLY invalid member, and valid() says so in both
	// directions. A one-sided check would pass over a valid() that returns
	// false for everything.
	if RootUnset.valid() {
		t.Error("RootUnset.valid() is true; the zero value must be a refusal")
	}
	live := 0
	for k := RootUnset + 1; k < rootKindMax; k++ {
		if !k.valid() {
			t.Errorf("%v.valid() is false; every member but the zero is legal to register", k)
			continue
		}
		live++
	}
	if live == 0 {
		t.Fatal("no live RootKind was found; valid() is false for everything and the loop above proved nothing")
	}
	if rootKindMax.valid() {
		t.Error("rootKindMax.valid() is true; the sentinel is a width, not a member")
	}
}

// assertCoversSentinel is the shared arm, written once so the five population
// tests above cannot drift into five different strictnesses. It carries the population
// guard: a named set of size zero would satisfy nothing and is caught here
// rather than in each caller.
func assertCoversSentinel(t *testing.T, typeName string, named, sentinel int) {
	t.Helper()
	if named == 0 {
		t.Fatalf("%s: the test names no members at all", typeName)
	}
	if named != sentinel {
		t.Fatalf("%s: the named constants cover %d of %d table cells — a member was added or removed without its name", typeName, named, sentinel)
	}
}

// ★★ THE ONE INSTRUMENT THAT LOOKS ACROSS THE PACKAGE BOUNDARY, and the one
// this package most needs.
//
// perm declares its own kindMax, because ident's is unexported on purpose. So
// there are TWO copies of the Kind width in this repository, and two copies can
// disagree: if ident ever appends a fifth Kind AFTER KindSubagent, ident's
// width moves to five and perm's `ident.KindSubagent + 1` stays four. Every
// array here would silently stop covering the new Kind, and EVERY TEST IN THIS
// PACKAGE WOULD STILL BE GREEN, because they all derive from this sentinel.
// The Go type system cannot see it; a name list written here could not see it
// either, because a new constant would be absent from the list as well.
//
// ⟹ this test reads ident's source and counts what is actually declared there.
// It is deliberately a SOURCE scan and not a reflection one: reflection cannot
// enumerate a package's constants, and go/types would need the whole build
// graph to answer a question one const block already answers.
func TestKindWidthTracksIdent(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, "../ident", func(fi fs.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatalf("parsing ../ident: %v", err)
	}
	// POPULATION GUARD ①: a parse that found no package reads exactly like a
	// parse that found no problem.
	pkg, ok := pkgs["ident"]
	if !ok {
		t.Fatalf("../ident did not parse as package ident; found %d packages", len(pkgs))
	}

	found := map[string]bool{}
	for _, f := range pkg.Files {
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for _, n := range vs.Names {
					// The exported Kind constants: "Kind" followed by an
					// upper-case letter. This deliberately excludes ident's
					// own unexported kindMax terminator, which is not a value.
					if len(n.Name) > len("Kind") && strings.HasPrefix(n.Name, "Kind") && n.Name[len("Kind")] >= 'A' && n.Name[len("Kind")] <= 'Z' {
						found[n.Name] = true
					}
				}
			}
		}
	}

	// POPULATION GUARD ②: zero found constants is RED. A renamed file, a moved
	// const block or a changed prefix must fail loudly rather than agree with
	// an empty set.
	if len(found) == 0 {
		t.Fatal("found no exported Kind constants in ../ident — this instrument has stopped measuring, which is not the same as finding nothing wrong")
	}
	if len(found) != int(kindMax) {
		names := make([]string, 0, len(found))
		for n := range found {
			names = append(names, n)
		}
		t.Fatalf("ident declares %d Kind constants %v but perm's kindMax is %d — the two copies of this width have DRIFTED, and every array in this package has silently stopped covering a Kind", len(found), names, kindMax)
	}

	// And the four this package actually addresses are still the four it
	// addresses. A rename in ident breaks the build; a REORDER does not, and a
	// reorder re-addresses every cell of both arrays.
	for _, want := range []string{"KindUnset", "KindOperator", "KindSubstrate", "KindSubagent"} {
		if !found[want] {
			t.Errorf("ident no longer declares %s", want)
		}
	}
	if ident.KindUnset != 0 {
		t.Errorf("ident.KindUnset = %d; perm's arrays assume the invalid value is the zero index", ident.KindUnset)
	}
}
