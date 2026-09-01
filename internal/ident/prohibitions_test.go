package ident

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// ⛔⛔ THIS FILE IS THE FENCE FOR FOUR ABSENCES AND ONE SHAPE.
//
// An absence cannot be tested by using it: no input exercises a mint that
// nobody wrote, and no fixture reaches an import that is not there. So each
// prohibition below is checked by INSPECTING the package — by reflection where
// reflection can see the thing, and by reading the package's own source where
// it cannot.
//
// ⚠ Each source-reading arm is honest about its reach in its own comment. An
// instrument that cannot see a form is not the same as a form that is not
// there, and saying so is the difference between a fence and a claim.

var ownFset = token.NewFileSet()

// ownSource parses this package's NON-TEST files. Test files are excluded on
// purpose: a fixture may mint a UUID — that is what a fixture is for — while
// the shipped package may not.
func ownSource(t *testing.T) map[string]*ast.File {
	t.Helper()
	pkgs, err := parser.ParseDir(ownFset, ".", func(fi fs.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, parser.ParseComments)
	if err != nil {
		t.Fatalf("parsing this package's own source: %v", err)
	}
	files := map[string]*ast.File{}
	for _, pkg := range pkgs {
		for path, f := range pkg.Files {
			files[filepath.Base(path)] = f
		}
	}
	if len(files) == 0 {
		t.Fatal("parsed zero non-test files — the instrument found nothing to inspect, which is not the same as finding nothing wrong")
	}
	return files
}

// ---------------------------------------------------------------------------
// ⛔ ONE — Open NEVER ISSUES AN IDENTITY, and there is no path from it to one.
// ---------------------------------------------------------------------------

// ★ THE PACKAGE'S WHOLE THESIS, MADE STRUCTURAL. An identity that is HELD must
// be believed, and there is nobody to disbelieve a process that named itself;
// an identity that is ISSUED moves accountability to a party with exposure, who
// can say no.
//
// The behavioural test (a missing record is refused and nothing is created)
// covers the path it walks. This one covers every path there is: NewUUID is the
// package's ONE minting site, and if no shipped file so much as NAMES it, no
// control flow — present or future, from Open or from anywhere else — can reach
// a mint. Decidable today, rather than after somebody adds the call.
//
// ⚠ Its reach, stated: it sees the identifier. A mint reached through
// reflection, through a function value stored elsewhere, or through code
// generated at build time would not appear here. It over-fires if a legitimate
// caller is ever added — which is the safe direction, and the fix is to argue
// the case in this test rather than to delete it.
func TestNoShippedFileCanReachTheMintingSite(t *testing.T) {
	const mint = "NewUUID"
	for name, f := range ownSource(t) {
		ast.Inspect(f, func(n ast.Node) bool {
			if fd, ok := n.(*ast.FuncDecl); ok && fd.Name.Name == mint {
				return false // its own declaration, in uuid.go; it does not call itself
			}
			if id, ok := n.(*ast.Ident); ok && id.Name == mint {
				t.Errorf("%s names %s at %s. The substrate would be minting its own identity, and a held identity has to be believed",
					name, mint, ownFset.Position(id.Pos()))
			}
			return true
		})
	}
}

// The same absence from the other side: the randomness a mint needs reaches
// exactly one file. A second importer of crypto/rand in this package is a
// second minting site by construction, whatever it calls itself.
func TestRandomnessReachesOneFileOnly(t *testing.T) {
	const home = "uuid.go"
	for name, f := range ownSource(t) {
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("%s: unquoting an import: %v", name, err)
			}
			if strings.HasPrefix(path, "crypto/rand") || strings.HasPrefix(path, "math/rand") {
				if name != home {
					t.Errorf("%s imports %s; the only file entitled to mint is %s", name, path, home)
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------
// ⛔ TWO — PID IS NOT IDENTITY. Its only job is the singleton lock.
// ---------------------------------------------------------------------------

// PIDs are recycled, so a stale pid names a DIFFERENT process with confidence:
// every comparison against it succeeds and is wrong. "Its only job is the
// singleton lock" is a claim about WHERE the number may be read, so that is
// what is measured — os.Getpid reaches exactly one shipped file, the one that
// takes the claim.
//
// ⚠ Reach, stated: this sees the call site. It does not follow the number once
// it has been read, so the discipline it enforces is that there is only one
// place from which it can start travelling — which is why Identity.PID() takes
// its value FROM THE CLAIM rather than asking a second time.
func TestThePIDIsReadInOnePlaceOnly(t *testing.T) {
	const home = "claim.go"
	var sites []string
	for name, f := range ownSource(t) {
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Getpid" {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || pkg.Name != "os" {
				return true
			}
			sites = append(sites, name+" at "+ownFset.Position(sel.Pos()).String())
			if name != home {
				t.Errorf("%s reads os.Getpid at %s. The pid's only job is the singleton lock, and %s is where the lock is taken",
					name, ownFset.Position(sel.Pos()), home)
			}
			return true
		})
	}
	if len(sites) == 0 {
		t.Errorf("os.Getpid is read NOWHERE in this package, so this test measured an empty population. %s is supposed to read it", home)
	}
}

// ---------------------------------------------------------------------------
// ⛔ THREE — the shapes reflection can see.
// ---------------------------------------------------------------------------

// Identity is THREE objects with three different lifetimes plus the two
// accessors that report who issued them. The method set is pinned exactly: a
// setter, a refresher or a Mint added here would make the identity something
// this process revises, which is the same defect as issuing it.
func TestIdentityHasFiveReadersAndNoWriters(t *testing.T) {
	rt := reflect.TypeOf((*Identity)(nil)).Elem()
	var got []string
	for i := 0; i < rt.NumMethod(); i++ {
		m := rt.Method(i)
		got = append(got, m.Name)
		if m.Type.NumIn() != 0 {
			t.Errorf("Identity.%s takes %d arguments; every method here is a READER of what an authority decided", m.Name, m.Type.NumIn())
		}
		if m.Type.NumOut() != 1 {
			t.Errorf("Identity.%s returns %d values, want 1", m.Name, m.Type.NumOut())
		}
	}
	sort.Strings(got)
	want := []string{"InstallID", "Issuer", "PID", "Principal", "Record"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Identity's method set is %v, want exactly %v", got, want)
	}
}

// ★ Record returns a VALUE, not a pointer. This is the deep copy's other half
// and reflection is the only instrument that can see it: a *InstallRecord would
// hand out the record itself however carefully clone were written, and every
// value-level assertion about copying would still pass on the first call.
func TestRecordAndPrincipalHandOutValues(t *testing.T) {
	rt := reflect.TypeOf((*Identity)(nil)).Elem()
	for _, name := range []string{"Record", "Principal"} {
		m, ok := rt.MethodByName(name)
		if !ok {
			t.Fatalf("Identity has no %s", name)
		}
		out := m.Type.Out(0)
		if out.Kind() == reflect.Pointer {
			t.Errorf("Identity.%s returns %v — a pointer hands out the record itself, and no clone anywhere can prevent that", name, out)
		}
	}
}

// ★ I9's SUBJECT PROBE, as a compile-and-reflect fact: Open takes THREE
// parameters and the third is the Issuer interface. That is the injection point
// the whole revocation suite rests on — a fake Open constructed from a selector
// string would not be a fake, it would be a build tag, reachable only by
// rebuilding the binary under a condition production never has.
func TestOpenTakesTheAuthorityAsAParameter(t *testing.T) {
	ft := reflect.TypeOf(Open)
	if ft.NumIn() != 3 {
		t.Fatalf("Open takes %d parameters, want 3", ft.NumIn())
	}
	issuer := reflect.TypeOf((*Issuer)(nil)).Elem()
	if got := ft.In(2); got != issuer {
		t.Fatalf("Open's third parameter is %v, want %v", got, issuer)
	}
	if ft.NumOut() != 3 {
		t.Fatalf("Open returns %d values, want (Identity, Claim, error)", ft.NumOut())
	}
	if got := ft.Out(0); got != reflect.TypeOf((*Identity)(nil)).Elem() {
		t.Errorf("Open's first return is %v, want Identity", got)
	}
	if got := ft.Out(1); got != reflect.TypeOf((*Claim)(nil)).Elem() {
		t.Errorf("Open's second return is %v, want Claim", got)
	}
}

// ---------------------------------------------------------------------------
// ⛔ FOUR — THIS PACKAGE IS A LEAF, and it says so in its own doc comment.
// ---------------------------------------------------------------------------

// The operator's instrument for this is `go list -deps`. This one is
// independent of the toolchain and runs with the tests: no shipped file imports
// anything from this module, and none imports a third-party module. A leaf that
// stopped being one would otherwise be discovered by whoever ran the other
// command next.
//
// ⚠ Reach, stated: it reads the import declarations of the non-test files. A
// dependency acquired by a test file is not a dependency of the package, and is
// deliberately out of scope.
func TestThePackageIsStillALeaf(t *testing.T) {
	for name, f := range ownSource(t) {
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("%s: unquoting an import: %v", name, err)
			}
			if strings.HasPrefix(path, "driver/") {
				t.Errorf("%s imports %s. This package is the thing the rings are drawn around, and it imports nothing internal", name, path)
			}
			// A third-party module path has a dot in its first segment; the
			// standard library never does.
			if first, _, _ := strings.Cut(path, "/"); strings.Contains(first, ".") {
				t.Errorf("%s imports %s — this tree's first third-party dependency, landing in the package that argues the fence must be outside the process", name, path)
			}
		}
	}
}
