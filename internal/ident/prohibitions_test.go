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

// ---------------------------------------------------------------------------
// ⛔ FIVE — Resolve READS THE OS AND NOTHING ELSE.
// ---------------------------------------------------------------------------
//
// This is the prohibition the local issuer exists under, and it is an ABSENCE:
// no input exercises a file the code does not open. Open's whole job is to
// COMPARE the issuer's answer against the root-owned record, and if the issuer
// had already read that record the comparison would be with itself — the
// ownership argument, two facts with two owners and the root-owned one winning,
// collapsed into one fact wearing two names. So it is checked by INSPECTING the
// files, twice, through two instruments that fail independently: what they may
// NAME, and what they may IMPORT AND CALL.
//
// ★ These arms reach the !unix sibling, which the compiler on this machine
// never builds: go/parser has no build-constraint handling, so ownSource
// returns every .go file in the directory. It is the only instrument in the
// package that can see that file at all.

// localIssuerSource is the subset of the package's own source that implements
// the local track.
//
// ⚠ It FAILS rather than returning nothing when it matches no file. A guard
// firing green over an empty file set is the shape this whole file exists to
// prevent, and a rename is exactly how the set would silently become empty.
func localIssuerSource(t *testing.T) map[string]*ast.File {
	t.Helper()
	const prefix = "issuer_local_"
	out := map[string]*ast.File{}
	for name, f := range ownSource(t) {
		if strings.HasPrefix(name, prefix) {
			out[name] = f
		}
	}
	if len(out) < 2 {
		t.Fatalf("found %d file(s) named %s*.go (%v). The local track is a build-tagged PAIR — the "+
			"unix implementation and its sibling — and an instrument that matched fewer than both "+
			"measured nothing about the one it missed", len(out), prefix, keysOf(out))
	}
	return out
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// declaredInPackage collects every top-level name this package declares, so a
// test can ask whether the symbol it is hunting for EXISTS.
func declaredInPackage(t *testing.T) map[string]string {
	t.Helper()
	where := map[string]string{}
	for name, f := range ownSource(t) {
		for _, d := range f.Decls {
			switch decl := d.(type) {
			case *ast.FuncDecl:
				if decl.Recv == nil {
					where[decl.Name.Name] = name
				}
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						where[s.Name.Name] = name
					case *ast.ValueSpec:
						for _, id := range s.Names {
							where[id.Name] = name
						}
					}
				}
			}
		}
	}
	return where
}

// ⛔ ARM ONE — NO PATH FROM THE LOCAL ISSUER TO ANYTHING THIS PROJECT WROTE.
//
// Same instrument as TestNoShippedFileCanReachTheMintingSite, aimed at a
// different absence: if the local issuer's files do not so much as NAME the
// record, the expectation, the lease or their loaders, then no control flow —
// present or future, from Resolve or from anywhere else in those files — can
// reach a value this project authored. Decidable today, rather than after
// somebody adds the call.
//
// ⚠⚠ AND THE INSTRUMENT CHECKS ITSELF FIRST. A list of forbidden identifiers is
// a population, and a misspelling in it is a search for a symbol that cannot be
// found — which reads green over nothing, in the file whose subject is exactly
// that failure. So every name below must be DECLARED somewhere in this package,
// and the test fails if one is not.
//
// ⚠ Reach, stated: it sees identifiers. A value reached through reflection, a
// function value stored elsewhere, or a raw path literal handed to a stdlib
// reader would not appear here — which is what ARM TWO is for, and why the two
// are written as separate tests rather than as two loops in one.
func TestTheLocalIssuerCannotReachAnythingThisProjectWrote(t *testing.T) {
	// Everything this project authored and could be tempted to consult when
	// asked "who am I": the root-owned record, the operator's expectation, the
	// persisted lease, and every function that touches them.
	forbidden := []string{
		"InstallRecord", "loadInstallRecord", "installRecordPath", "recordSchema",
		"Expectation", "agreeWithRecord", "agreeWithResolved", "requireInstalledDir",
		"Lease", "storeLease", "leasePath", "IssuerInfo", "issuerRef",
		"Identity", "installIdentity", "Claim", "takeClaim", "NewUUID", "Open",
	}

	declared := declaredInPackage(t)
	for _, name := range forbidden {
		if _, ok := declared[name]; !ok {
			t.Errorf("this test forbids the identifier %q and NOTHING IN THIS PACKAGE DECLARES IT. "+
				"The search is for a symbol that does not exist, so its green arm measured an empty "+
				"population — rename or drop it", name)
		}
	}

	banned := map[string]bool{}
	for _, name := range forbidden {
		banned[name] = true
	}
	for name, f := range localIssuerSource(t) {
		ast.Inspect(f, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok || !banned[id.Name] {
				return true
			}
			t.Errorf("%s names %s at %s. The issuer that answers \"who am I\" would be reading a "+
				"value this project wrote, and Open's comparison against the root-owned record "+
				"would be a comparison with itself", name, id.Name, ownFset.Position(id.Pos()))
			return true
		})
	}
}

// ⛔ ARM TWO — WHAT THE LOCAL ISSUER MAY IMPORT, AND WHICH os FUNCTIONS IT MAY
// CALL. Independent of arm one: this one would catch a raw path literal handed
// to os.ReadFile, which names none of the package's own symbols.
//
// ★ THE SHARP ENTRY IS os.Getenv, and it is banned for a MEASURED reason.
// $GOROOT/src/os/user/lookup_stubs.go:23-64 — the implementation built whenever
// cgo is off or -tags osusergo is set — makes user.Current() fall back to
// os.Getenv("USER") and os.UserHomeDir() when the uid has no account-database
// entry, and return that WITH A NIL ERROR. Under a build flag this package does
// not control, Current() therefore answers "who am I" out of a variable the
// launcher sets. This arm makes that unreachable from these files by
// construction rather than by remembering.
//
// The allow-list is CLOSED in both directions: an unlisted import fails, and an
// unlisted os function fails. Adding one is an argument to be made in this test,
// which is the safe direction.
func TestTheLocalIssuerCanOnlyAskTheAccountDatabase(t *testing.T) {
	// stdlib packages that cannot open, read, list or decode a file. os is
	// listed because the process's own uid has no other source; which of its
	// functions may be called is pinned separately below.
	allowedImports := map[string]bool{
		"context": true, "errors": true, "fmt": true, "os": true,
		"os/user": true, "strconv": true, "strings": true,
	}
	// os functions that report THIS PROCESS's credentials to it. Everything
	// else on os — ReadFile, Open, Stat, ReadDir, DirFS, Getenv, UserHomeDir —
	// is a way to read something outside the account database.
	allowedOSCalls := map[string]bool{"Getuid": true, "Geteuid": true, "Getgid": true, "Getegid": true}
	// ⚠⚠ AND THE ACCOUNT API'S OWN SURFACE IS CLOSED TOO — A FINDING FROM THIS
	// PACKAGE'S MUTATION ROUND. Banning os.Getenv above does NOT stop the
	// hazard it was written for: user.Current() reaches os.Getenv("USER")
	// INSIDE THE STANDARD LIBRARY (lookup_stubs.go:23-64, built whenever cgo is
	// off), so a mutation swapping user.LookupId for user.Current stayed green
	// against every test in this package — the structural fence did not see it
	// because the call it forbids is one frame down, and the behavioural fence
	// could not fail because this machine builds the cgo path. A deny-list of
	// os functions was the wrong shape; the entry point had to be closed.
	allowedUserCalls := map[string]bool{
		"LookupId":           true, // uid -> record; no environment path on either build
		"User":               true, // the record TYPE, in a signature
		"UnknownUserIdError": true, // the type test the Revoked/Unreachable split rests on
	}

	// ⚠⚠ THE FENCE ON THE FENCE, and it is here because the mutation round
	// found the allow-lists to be unguarded DATA: adding one word to the map
	// above ("Getenv": true) reopened the exact hole this test was written to
	// close, and the whole suite stayed green. An allow-list nobody checks is a
	// value whose zero the next reader sets. These names may never be on it,
	// and widening it is now an argument someone has to make here.
	for _, forbidden := range []string{"Getenv", "LookupEnv", "Environ", "UserHomeDir", "UserConfigDir",
		"ReadFile", "Open", "OpenFile", "ReadDir", "DirFS", "Stat", "Lstat", "WriteFile", "Create"} {
		if allowedOSCalls[forbidden] {
			t.Errorf("os.%s is on the local issuer's allow-list. It is a way for the file that "+
				"answers \"who am I\" to answer out of something other than the account database", forbidden)
		}
	}
	for _, forbidden := range []string{"Current", "Lookup", "LookupGroup", "LookupGroupId"} {
		if allowedUserCalls[forbidden] {
			t.Errorf("user.%s is on the local issuer's allow-list. MEASURED: user.Current falls "+
				"back to os.Getenv(\"USER\") with a NIL ERROR whenever cgo is off, and a lookup by "+
				"NAME answers about whatever name it was given rather than about this process", forbidden)
		}
	}

	var sawAccountAPI, sawOSCall, sawUserCall int
	for name, f := range localIssuerSource(t) {
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("%s: unquoting an import: %v", name, err)
			}
			if !allowedImports[path] {
				t.Errorf("%s imports %q, which is not on the local issuer's closed list. This file "+
					"answers \"who am I\" and every import that can open, decode or list a file is a "+
					"way for it to answer out of something this project wrote", name, path)
			}
			if path == "os/user" {
				sawAccountAPI++
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			switch pkg.Name {
			case "os":
				sawOSCall++
				if !allowedOSCalls[sel.Sel.Name] {
					t.Errorf("%s names os.%s at %s. The only thing this file may take from os is "+
						"the credentials of the process itself; everything else reaches outside the "+
						"account database", name, sel.Sel.Name, ownFset.Position(sel.Pos()))
				}
			case "user":
				sawUserCall++
				if !allowedUserCalls[sel.Sel.Name] {
					t.Errorf("%s names user.%s at %s, which is not on the local issuer's closed "+
						"list. MEASURED: user.Current falls back to os.Getenv(\"USER\") and returns "+
						"it with a NIL ERROR whenever cgo is off, so the account API's own surface "+
						"has to be closed — forbidding os.Getenv in this file does not reach a call "+
						"the standard library makes one frame down",
						name, sel.Sel.Name, ownFset.Position(sel.Pos()))
				}
			}
			return true
		})
	}

	// ⚠ THE POSITIVE GUARDS. Both loops above are satisfied by a file that
	// imports nothing and calls nothing — which is precisely the state a
	// deleted implementation would leave, and it would read green. So: the
	// account API must actually be imported by exactly one of the pair (the
	// implementation; the sibling is a stub and imports nothing), and at least
	// one os call must have been inspected, or the allow-list judged an empty
	// population.
	if sawAccountAPI != 1 {
		t.Errorf("%d of the local issuer's files import os/user, want exactly 1. The account "+
			"database is the AUTHORITY on this track — a pair where none of them asks it is a pair "+
			"whose import allow-list passed over nothing", sawAccountAPI)
	}
	if sawOSCall == 0 {
		t.Error("no os.* selector appears in the local issuer's files, so the os allow-list above " +
			"was applied to an empty population and its green arm means nothing")
	}
	if sawUserCall == 0 {
		t.Error("no user.* selector appears in the local issuer's files, so the account-API " +
			"allow-list was applied to an empty population — the same green-over-nothing this " +
			"whole file exists to prevent")
	}
}

// ⛔ ARM THREE — THE BUILD-TAGGED PAIR CANNOT DRIFT.
//
// newLocalIssuer is declared once per platform and the compiler on any one
// machine sees exactly one of them, so nothing in an ordinary build or test run
// can notice the two disagreeing. A sibling that lost the function, changed its
// arity or returned a concrete type instead of the interface would break a
// platform nobody here compiles — and would break it at NewIssuer, the one
// place the whole package promises never to return a nil Issuer.
//
// This is the same device as ownership_unix.go / ownership_other.go: the symbol
// exists on every platform so its absence can never be the silent reason a
// selector stopped working.
func TestTheLocalIssuerPairCannotDrift(t *testing.T) {
	const fn = "newLocalIssuer"
	found := map[string]*ast.FuncDecl{}
	for name, f := range localIssuerSource(t) {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if ok && fd.Recv == nil && fd.Name.Name == fn {
				found[name] = fd
			}
		}
	}
	if len(found) != len(localIssuerSource(t)) {
		t.Fatalf("%s is declared in %v and the local track's files are %v. Every platform file must "+
			"declare it, or NewIssuer(\"local\") fails to build on the platform that is missing it",
			fn, keysOf(found), keysOf(localIssuerSource(t)))
	}
	for name, fd := range found {
		if got := fd.Type.Params.NumFields(); got != 0 {
			t.Errorf("%s: %s takes %d parameters, want 0", name, fn, got)
		}
		if fd.Type.Results.NumFields() != 1 {
			t.Fatalf("%s: %s returns %d values, want 1", name, fn, fd.Type.Results.NumFields())
		}
		id, ok := fd.Type.Results.List[0].Type.(*ast.Ident)
		if !ok || id.Name != "Issuer" {
			t.Errorf("%s: %s returns %v, want the Issuer INTERFACE. A concrete return type here "+
				"would make one platform's constructor a different thing from the other's, and "+
				"NewIssuer's promise that a selector it recognises never yields nil is stated on "+
				"the interface", name, fn, fd.Type.Results.List[0].Type)
		}
	}
	// ★ AND THE PAIR MUST PARTITION EVERY PLATFORM, asserted from the build
	// tags themselves rather than from a count.
	//
	// This replaces a `len(files) < 2` guard that the mutation round killed:
	// the literal 2 is a number somebody wrote down, and deleting the check
	// left the suite green over a pair that had silently become a single file.
	// "unix" and "!unix" is the property — every GOOS satisfies exactly one of
	// them — and it is what makes NewIssuer("local") a PATH on platforms nobody
	// here compiles. A renamed sibling, a deleted one, or a tag narrowed to
	// "linux" all break the partition and none of them breaks a count.
	tags := map[string]string{}
	for name, f := range localIssuerSource(t) {
		var got string
		for _, group := range f.Comments {
			for _, c := range group.List {
				if strings.HasPrefix(c.Text, "//go:build ") {
					got = strings.TrimSpace(strings.TrimPrefix(c.Text, "//go:build "))
				}
			}
		}
		if got == "" {
			t.Errorf("%s carries no //go:build constraint, so it is compiled on every platform "+
				"alongside its sibling and %s is declared twice", name, fn)
			continue
		}
		if prev, dup := tags[got]; dup {
			t.Errorf("%s and %s both build under %q, so one platform gets two %s and another gets none",
				name, prev, got, fn)
		}
		tags[got] = name
	}
	want := []string{"!unix", "unix"}
	if got := keysOf(tags); !reflect.DeepEqual(got, want) {
		t.Errorf("the local track's build constraints are %v, want exactly %v — a set that is not a "+
			"partition of every platform leaves NewIssuer(\"local\") either undefined or "+
			"doubly-defined somewhere, and no machine here compiles the half that breaks",
			got, want)
	}

	t.Logf("POPULATION %d platform files inspected: %v under constraints %v — including the one this machine never compiles",
		len(found), keysOf(localIssuerSource(t)), keysOf(tags))
}
