package perm

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// ⛔⛔ THIS FILE IS THE FENCE FOR FOUR ABSENCES.
//
// An absence cannot be tested by using it. No input exercises a field that is
// not there, no call reaches a function nobody wrote, and no fixture triggers
// an operator nobody typed. So each prohibition below is tested by INSPECTING
// the package rather than by running it — by reflection where reflection can
// see the thing, and by reading the package's own source where it cannot.
//
// ⚠ The source-reading arms are honest about their reach, each in its own
// comment. An instrument that cannot see a form is not the same as a form that
// is not there, and saying so is the difference between a fence and a claim.

// ---------------------------------------------------------------------------
// ⛔ ONE — Can and MayUse take no Actor, no struct, no string, no slice.
// ---------------------------------------------------------------------------

// A total function over a finite domain cannot read anything else. That is how
// "a grant decision cannot read the request" is enforced by the type system
// rather than by anyone's restraint — so the type is what this test reads.
func TestGrantDecisionsCannotReadTheRequest(t *testing.T) {
	for _, c := range []struct {
		name string
		fn   any
		in   []reflect.Type
	}{
		{"Can", Can, []reflect.Type{
			reflect.TypeOf(ident.KindUnset),
			reflect.TypeOf(RoleUnset),
			reflect.TypeOf(CapMemoryWrite),
		}},
		{"MayUse", MayUse, []reflect.Type{
			reflect.TypeOf(ident.KindUnset),
			reflect.TypeOf(RoleUnset),
			reflect.TypeOf(GradeUnset),
		}},
	} {
		ft := reflect.TypeOf(c.fn)
		if ft.Kind() != reflect.Func {
			t.Errorf("%s is not a func", c.name)
			continue
		}
		if ft.IsVariadic() {
			t.Errorf("%s is variadic; its domain is no longer finite", c.name)
		}
		if ft.NumIn() != len(c.in) {
			t.Errorf("%s takes %d arguments, want %d — a widened signature is a decision that CAN read the request", c.name, ft.NumIn(), len(c.in))
			continue
		}
		for i, want := range c.in {
			got := ft.In(i)
			if got != want {
				t.Errorf("%s argument %d is %v, want %v", c.name, i, got, want)
			}
			// The prohibition restated positively, so that a NEW parameter of
			// a forbidden shape fails here even if the arity check above is
			// updated by someone who did not read this comment.
			switch got.Kind() {
			case reflect.String, reflect.Slice, reflect.Map, reflect.Struct,
				reflect.Interface, reflect.Ptr, reflect.Chan, reflect.Func, reflect.Array:
				t.Errorf("%s argument %d has kind %v — a grant decision may take only closed enumerations", c.name, i, got.Kind())
			}
		}
		if ft.NumOut() != 1 || ft.Out(0).Kind() != reflect.Bool {
			t.Errorf("%s returns %d values; a rights lookup answers yes or no", c.name, ft.NumOut())
		}
	}

	// ★ And the type that MUST NOT appear in either signature, named
	// explicitly because it is the one a well-meaning refactor would add.
	actorType := reflect.TypeOf(Actor{})
	for _, c := range []struct {
		name string
		fn   any
	}{{"Can", Can}, {"MayUse", MayUse}} {
		ft := reflect.TypeOf(c.fn)
		for i := 0; i < ft.NumIn(); i++ {
			if ft.In(i) == actorType {
				t.Errorf("%s takes an Actor; the decision now reads a struct someone constructed", c.name)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// ⛔ TWO — NewActor is the single validating door.
// ---------------------------------------------------------------------------

// Reflection half: no exported field, so no composite literal from another
// package can produce an Actor with anything in it.
func TestActorAndScopeHaveNoExportedFields(t *testing.T) {
	for _, rt := range []reflect.Type{reflect.TypeOf(Actor{}), reflect.TypeOf(Scope{})} {
		if rt.NumField() == 0 {
			t.Fatalf("%v has no fields at all; this test would pass over an empty struct", rt)
		}
		for i := 0; i < rt.NumField(); i++ {
			f := rt.Field(i)
			if f.IsExported() {
				t.Errorf("%v.%s is exported — a foreign package can now build one without passing the door", rt, f.Name)
			}
		}
	}
	// The field count is pinned by NAME, the way an absence has to be: a new
	// field is a new thing the constructor does not validate.
	assertFieldNames(t, reflect.TypeOf(Actor{}), "kind", "install", "id", "role", "scope")
	assertFieldNames(t, reflect.TypeOf(Scope{}), "unbounded", "read", "write")
}

func assertFieldNames(t *testing.T, rt reflect.Type, want ...string) {
	t.Helper()
	if rt.NumField() != len(want) {
		t.Fatalf("%v has %d fields, want exactly %d: %v", rt, rt.NumField(), len(want), fieldNames(rt))
	}
	for i, name := range want {
		if got := rt.Field(i).Name; got != name {
			t.Errorf("%v field %d is %q, want %q", rt, i, got, name)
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

// Source half: reflection cannot enumerate a package's functions, so the
// package's own declarations are read. Any exported function returning an
// Actor other than NewActor is a second door.
//
// ⚠ REACH: it sees exported FUNCTIONS and METHODS declared in this package's
// non-test files. It does not see a door opened by a future exported struct
// field of type Actor, which the field test above covers, nor one opened in
// another package, which is impossible while every field here is unexported.
func TestNewActorIsTheOnlyDoor(t *testing.T) {
	files := parseOwnPackage(t)
	doors, funcs := []string{}, 0
	for _, f := range files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || !fd.Name.IsExported() {
				continue
			}
			funcs++
			if fd.Type.Results == nil {
				continue
			}
			for _, res := range fd.Type.Results.List {
				if id, ok := res.Type.(*ast.Ident); ok && id.Name == "Actor" && fd.Name.Name != "NewActor" {
					doors = append(doors, fd.Name.Name)
				}
			}
		}
	}
	// POPULATION GUARD: a scan that found no exported functions found no
	// second door for the wrong reason.
	if funcs == 0 {
		t.Fatal("the scan found no exported functions in this package; it has stopped measuring")
	}
	if len(doors) != 0 {
		t.Errorf("these exported functions also produce an Actor: %v — NewActor is no longer the single validating door", doors)
	}
	// The positive control: NewActor itself must be found, and must return an
	// error alongside, or it is not a validating door.
	if !hasValidatingNewActor(files) {
		t.Fatal("NewActor was not found returning (Actor, error); the scan above was green over a package with no door at all")
	}
}

func hasValidatingNewActor(files []*ast.File) bool {
	for _, f := range files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Name.Name != "NewActor" || fd.Type.Results == nil {
				continue
			}
			var got []string
			for _, res := range fd.Type.Results.List {
				if id, ok := res.Type.(*ast.Ident); ok {
					got = append(got, id.Name)
				}
			}
			if len(got) == 2 && got[0] == "Actor" && got[1] == "error" {
				return true
			}
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// ⛔ THREE — the sentinels stay unexported.
// ---------------------------------------------------------------------------

// An exported bound invites arithmetic on enum values, which is the ordering
// this package refuses to have. The consumers get Kinds(), Roles() and
// Grades() — collections with no arithmetic on them — and the bound stays here.
func TestTheSentinelsAreUnexported(t *testing.T) {
	files := parseOwnPackage(t)
	want := map[string]bool{"kindMax": false, "roleMax": false, "gradeMax": false, "capMax": false, "modeMax": false, "rootKindMax": false}
	consts := 0
	for _, f := range files {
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
					consts++
					if _, isSentinel := want[n.Name]; isSentinel {
						want[n.Name] = true
					}
					// Any EXPORTED constant whose name ends in Max is a bound
					// escaping the package, whatever it is called.
					if n.IsExported() && strings.HasSuffix(n.Name, "Max") {
						t.Errorf("%s is an exported bound; an exported bound invites arithmetic on enum values", n.Name)
					}
				}
			}
		}
	}
	// POPULATION GUARD, and the positive control in one: all five sentinels
	// must have been FOUND, or the scan looked at the wrong thing.
	if consts == 0 {
		t.Fatal("the scan found no constants at all; it has stopped measuring")
	}
	for name, found := range want {
		if !found {
			t.Errorf("the scan did not find %s; it is looking at the wrong files, or the sentinel was renamed", name)
		}
	}
}

// ★ AND THE ONE THE LENGTH CHECK CANNOT MAKE, found by mutation M09.
//
// `len(Roles()) == int(roleMax)` is the check the specification prescribes for
// "derived, not authored", and IT DOES NOT MAKE THAT DISTINCTION: a hand-
// written literal listing today's five members satisfies it exactly. The check
// only fires once a sixth member exists — which is to say, after the failure
// it was written to prevent has already happened, and with a frozen consumer's
// sweep having reported PASS over five roles out of six in the meantime.
//
// ⟹ the property is STRUCTURAL and is asserted structurally: each of the three
// functions must contain a loop and must contain no composite literal. That is
// what "derived" means, and it is decidable today rather than after a member is
// added.
//
// ⚠ REACH: it reads the three function bodies in this package. A derivation
// moved into a helper this scan does not follow would read as a literal-free
// body with no loop, and fail — which is the safe direction: it over-fires on a
// refactor and self-corrects at review, rather than under-firing on a literal.
func TestThePopulationsAreLoopsNotLiterals(t *testing.T) {
	want := map[string]bool{"Kinds": false, "Roles": false, "Grades": false}
	for _, f := range parseOwnPackage(t) {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			if _, isTarget := want[fd.Name.Name]; !isTarget {
				continue
			}
			want[fd.Name.Name] = true

			loops, literals := 0, 0
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch v := n.(type) {
				case *ast.ForStmt, *ast.RangeStmt:
					loops++
				case *ast.CompositeLit:
					literals++
					t.Errorf("%s contains a composite literal at %s — the population is AUTHORED, and an authored list does not grow when this package does",
						fd.Name.Name, ownFset.Position(v.Pos()))
				}
				return true
			})
			if loops == 0 {
				t.Errorf("%s contains no loop; it is not deriving its population from the sentinel", fd.Name.Name)
			}
		}
	}
	// POPULATION GUARD and positive control: all three must have been FOUND.
	for name, found := range want {
		if !found {
			t.Errorf("the scan did not find %s(); it is looking at the wrong files, or the function was renamed", name)
		}
	}
}

// ---------------------------------------------------------------------------
// ⛔ FOUR — NO ORDERING on Kind, Role or Grade.
// ---------------------------------------------------------------------------

// Every right is a cell in an authored table, never a consequence of a
// constant's position. A rights check that reads `k > KindSubagent` is a rights
// table nobody wrote, and it re-ranks silently the moment a constant is
// inserted anywhere but the end.
//
// ⚠ THIS IS AN ALLOW-LIST, NOT A DENY-LIST, and that is deliberate: a
// deny-list over a chosen set of spellings reads green over the spelling
// nobody thought of. Every ordered comparison in the package's non-test files
// is enumerated, and each one must match a permitted form:
//
//   - one operand is a SENTINEL — that is a comparison against a WIDTH, which
//     is the derivation and the bounds check, and is explicitly not the rule
//     this prohibition states; or
//   - every operand is a len(…) call or a numeric literal — arithmetic on
//     lengths, which has nothing to do with enum rank.
//
// Everything else fails, with its file and line.
//
// ⚠ REACH, stated rather than left to be discovered. It reads THIS package's
// non-test files only. It does not see an ordering expressed as a function
// call rather than an operator, it does not see one written in another
// package over this package's exported constants, and it does not see one
// inside a test file. The first is the real gap; the second is bounded by
// there being no exported bound to compare against; the third is why the test
// files here contain none.
func TestNoOrderingOnTheEnums(t *testing.T) {
	sentinels := map[string]bool{"kindMax": true, "roleMax": true, "gradeMax": true, "capMax": true, "modeMax": true, "rootKindMax": true}

	compared := 0
	for _, f := range parseOwnPackage(t) {
		ast.Inspect(f, func(n ast.Node) bool {
			be, ok := n.(*ast.BinaryExpr)
			if !ok {
				return true
			}
			switch be.Op {
			case token.LSS, token.GTR, token.LEQ, token.GEQ:
			default:
				return true
			}
			compared++

			operands := []ast.Expr{be.X, be.Y}
			for _, o := range operands {
				if id, ok := o.(*ast.Ident); ok && sentinels[id.Name] {
					return true // a comparison against a width
				}
			}
			for _, o := range operands {
				if !isLenOrLiteral(o) {
					t.Errorf("%s: ordered comparison %q is neither a bound check nor length arithmetic — no ordering is defined on Kind, Role, Grade, Capability, Mode or RootKind",
						ownFset.Position(be.Pos()), exprText(be))
					return true
				}
			}
			return true
		})
	}

	// POPULATION GUARD. A scan that found no comparisons reads exactly like a
	// scan that found nothing wrong. This package HAS ordered comparisons —
	// the two bounds checks in Can and MayUse, the three derivation loops and
	// the range checks in NewActor — so zero means the scan broke.
	if compared == 0 {
		t.Fatal("the scan found no ordered comparisons at all; it has stopped measuring, which is not the same as finding nothing wrong")
	}
}

// isLenOrLiteral reports the second permitted operand class: a len(…) call or
// a numeric literal. Deliberately narrow — anything it does not recognise is
// reported rather than assumed innocent.
func isLenOrLiteral(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.BasicLit:
		return v.Kind == token.INT
	case *ast.CallExpr:
		id, ok := v.Fun.(*ast.Ident)
		return ok && id.Name == "len"
	}
	return false
}

func exprText(be *ast.BinaryExpr) string {
	return strings.TrimSpace(nodeText(be.X)) + " " + be.Op.String() + " " + strings.TrimSpace(nodeText(be.Y))
}

func nodeText(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.BasicLit:
		return v.Value
	case *ast.SelectorExpr:
		return nodeText(v.X) + "." + v.Sel.Name
	case *ast.CallExpr:
		return nodeText(v.Fun) + "(…)"
	case *ast.ParenExpr:
		return "(" + nodeText(v.X) + ")"
	}
	return "…"
}

// ---------------------------------------------------------------------------
// the shared parse
// ---------------------------------------------------------------------------

var ownFset = token.NewFileSet()

// parseOwnPackage reads this package's own NON-TEST source. The working
// directory of a Go test is its package directory, which is what makes "."
// correct here and portable across machines.
//
// ⚠ Test files are excluded on purpose. A prohibition is about the package's
// behaviour, and a test that constructs a forbidden form in order to check
// that it is forbidden must not be reported as the forbidden form.
func parseOwnPackage(t *testing.T) []*ast.File {
	t.Helper()
	pkgs, err := parser.ParseDir(ownFset, ".", func(fi fs.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatalf("parsing this package: %v", err)
	}
	pkg, ok := pkgs["perm"]
	if !ok {
		t.Fatalf("this directory did not parse as package perm; found %d packages", len(pkgs))
	}
	out := make([]*ast.File, 0, len(pkg.Files))
	for _, f := range pkg.Files {
		out = append(out, f)
	}
	if len(out) == 0 {
		t.Fatal("the parse produced no files; every scan built on it would read green over nothing")
	}
	return out
}
