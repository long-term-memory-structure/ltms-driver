package memory

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// ⛔⛔ THIS FILE IS THE FENCE FOR THE ABSENCES, AND IT IS ALSO WHERE THE MEMORY
// DESIGN'S UNSWEPT PROBES ARE REPLACED.
//
// An absence cannot be tested by using it. No input exercises a field that is
// not there and no call reaches a function nobody wrote, so each prohibition
// below is tested by INSPECTING the package — by parsing its source into an
// AST rather than by grepping its text.
//
// ★ THE INSTRUMENT IS THE FINDING. The memory design's own evidence recorded
// that three times in one document a `grep -c` over a Go symbol counted a
// COMMENT as code, entered it as a class, and amended its invariant table's
// probes — and a later measurement found that the sweep reached that table and
// stopped. The refusal list's own instruments are still bare name-greps over
// this package's files:
//
//	N2: /usr/bin/grep -c 'S1.close\|consolidat' internal/memory/*.go   must be 0
//	N6: /usr/bin/grep -rcE 'summari[sz]e|compact' internal/memory/     must be 0
//	N9: /usr/bin/grep -rc 'http\|html\|route' internal/memory/         must be 0
//
// ⚠ ALL THREE READ RED AGAINST THIS PACKAGE AS IT STANDS — MEASURED, not
// asserted. As written they read every Go file in internal/memory (N2) or
// every file under it (N6 and N9), this file's quotations of them included:
// N2 → memory.go 1, uri.go 1, write.go 1 and this file 5; N6 → memory.go 1,
// write.go 1 and this file 3; N9 → this file 4 and uri_test.go 2. Over
// memory.go alone, N2 → 1 and N6 → 1, both hits its PACKAGE DOC saying
// in words that it performs no consolidation and no summarisation. N9 → 0
// there, because that doc happens not to use the words "http", "html" or
// "route"; it is reported as 0 rather than folded into the claim, since a
// count restated without re-running is the failure next door.
//
// A probe that fires on the sentence declaring the refusal is that recorded
// class exactly, and declaring it swept did not sweep it.
// TestTheRefusalListsNameGrepsFireOnThisPackagesOwnDoc runs all three and records the
// numbers; every fence in this file is anchored on SYNTAX instead.

// pkgDirs are the two directories the internal/memory change owns. Both are parsed,
// because a prohibition that held in one and not the other would be a fence
// with a door in it.
var pkgDirs = []string{".", "./mark"}

// parseOurs returns the parsed non-test files of both directories, and the
// test files separately, because two of the fences below apply to test files
// too and one applies only to non-test code.
func parseOurs(t *testing.T) (nonTest, testOnly map[string]*ast.File) {
	t.Helper()
	nonTest = map[string]*ast.File{}
	testOnly = map[string]*ast.File{}
	fset := token.NewFileSet()
	for _, dir := range pkgDirs {
		pkgs, err := parser.ParseDir(fset, dir, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("parsing %s: %v", dir, err)
		}
		for _, p := range pkgs {
			for name, f := range p.Files {
				if strings.HasSuffix(name, "_test.go") {
					testOnly[name] = f
				} else {
					nonTest[name] = f
				}
			}
		}
	}
	// The subject probe: an empty parse would make every fence below green
	// over nothing.
	if len(nonTest) < 5 {
		t.Fatalf("parsed only %d non-test files across %v; the fences below would be green over nothing",
			len(nonTest), pkgDirs)
	}
	if len(testOnly) == 0 {
		t.Fatal("parsed no test files, so the test-file arms measure nothing")
	}
	return nonTest, testOnly
}

func importsOf(f *ast.File) []string {
	var out []string
	for _, im := range f.Imports {
		p, err := strconv.Unquote(im.Path.Value)
		if err != nil {
			continue
		}
		out = append(out, p)
	}
	return out
}

// ---------------------------------------------------------------------------
// ⛔ ONE — the import rule, and the source arm covers what the build arm cannot.
// ---------------------------------------------------------------------------

// TestNoForbiddenInternalImports is the import rule plus its neighbours, and it
// is a SECOND INSTRUMENT rather than a restatement of the first.
//
// ★ The memory design's import rule's command is `go list -deps github.com/long-term-memory-structure/ltms-driver/internal/memory | grep -c
// 'github.com/long-term-memory-structure/ltms-driver/internal/dag'` → 0. That command reads the package's dependency
// closure, and `go list -deps` on a package DOES NOT INCLUDE ITS TEST
// IMPORTS. So a _test.go file in this directory could import internal/dag,
// couple the two packages, and the import rule's own command would still print
// 0. This arm reads every file including the test files, which is the hole the
// build-level check leaves. Both are run and both are pasted; neither replaces
// the other.
func TestNoForbiddenInternalImports(t *testing.T) {
	nonTest, testOnly := parseOurs(t)

	// ⛔ Not ours, and not importable from here. dag is the import rule's
	// subject; the rest are the packages whose direction would invert if this
	// leaf reached for them.
	forbidden := []string{
		"github.com/long-term-memory-structure/ltms-driver/internal/dag",
		"github.com/long-term-memory-structure/ltms-driver/internal/perm",
		"github.com/long-term-memory-structure/ltms-driver/internal/session",
		"github.com/long-term-memory-structure/ltms-driver/internal/server",
		"github.com/long-term-memory-structure/ltms-driver/internal/tools",
		"github.com/long-term-memory-structure/ltms-driver/internal/config",
		"github.com/long-term-memory-structure/ltms-driver/internal/llm",
		"github.com/long-term-memory-structure/ltms-driver/internal/metrics",
	}
	check := func(where string, files map[string]*ast.File) {
		for name, f := range files {
			for _, im := range importsOf(f) {
				for _, bad := range forbidden {
					if im == bad {
						t.Errorf("%s (%s) imports %s", name, where, bad)
					}
				}
			}
		}
	}
	check("non-test", nonTest)
	check("TEST — invisible to `go list -deps`", testOnly)

	// The positive control: each forbidden path is a package of this module, as `go list` prints the module's
	// packages under internal/. A path that named no package, the path before a rename say, matched no import, and
	// this test passed.
	cmd := exec.Command("go", "list", "./internal/...")
	cmd.Dir = moduleRoot(t)
	out, err := cmd.Output()
	if err != nil {
		var stderr []byte
		if exit, ok := err.(*exec.ExitError); ok {
			stderr = exit.Stderr
		}
		t.Fatalf("go list ./internal/... in %s failed, so the forbidden paths are unchecked: %v\n%s", cmd.Dir, err, stderr)
	}
	listed := map[string]bool{}
	for _, p := range strings.Fields(string(out)) {
		listed[p] = true
	}
	for _, bad := range forbidden {
		if !listed[bad] {
			t.Errorf("%s is not among the %d packages `go list ./internal/...` prints, so no import can match it", bad, len(listed))
		}
	}
}

// moduleRoot walks up from the test's working directory to the go.mod.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getting the working directory: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("walked to the filesystem root without finding a go.mod")
		}
		dir = parent
	}
}

// TestTheImportListIsJustified makes "keep the import list minimal and justify
// every entry" mechanical: every import in a non-test file must be on this
// list, and each entry carries its reason. A new import is a test failure
// until someone writes the reason down.
func TestTheImportListIsJustified(t *testing.T) {
	nonTest, _ := parseOurs(t)

	allowed := map[string]string{
		// The one internal import, and its whole content is the install UUID
		// that every URI's authority segment renders. ident is itself a leaf
		// ("IT IS A LEAF. It imports nothing internal"), so the import rule
		// cannot be violated through it.
		"github.com/long-term-memory-structure/ltms-driver/internal/ident": "the install UUID that is the URI authority segment",
		// mark cites a transcript by memory.URI; that is the whole of the
		// dependency and it runs one way.
		"github.com/long-term-memory-structure/ltms-driver/internal/memory": "mark cites a transcript by its address",
		// owneronly is a leaf of the standard library; its whole content is the
		// two modes the writers here create with, set after creation.
		"github.com/long-term-memory-structure/ltms-driver/internal/owneronly": "the owner-only modes the writers create files and directories with",

		"bufio":         "mark.Scan reads a transcript line by line",
		"bytes":         "Sitemap.Render builds the jsonl; Matches compares bytes",
		"encoding/json": "the sitemap's wire form, and mark's one-object-per-line read",
		"errors":        "the package's named error sentinels, and errors.Is on fs.ErrExist",
		"fmt":           "error messages that carry the offending input",
		"io":            "mark.Scan takes an io.Reader so its subject is not a path",
		"io/fs":         "fs.FileMode for the two modes, fs.SkipAll, fs.ErrExist",
		"os":            "the writers, and Project's stat of each node",
		"path/filepath": "every path this package returns is built with Join and Clean",
		"sort":          "the projection is ordered by ADDRESS, not by readdir",
		"strconv":       "the line-span fragment's integers",
		"strings":       "the URI grammar and Slugify",
		"time":          "the time.Time a caller hands NodePath, narrowed by DayOf",
	}
	seen := map[string]bool{}
	for name, f := range nonTest {
		for _, im := range importsOf(f) {
			seen[im] = true
			if _, ok := allowed[im]; !ok {
				t.Errorf("%s imports %q, which is not on the justified list. "+
					"Add it with its reason, or do not import it.", name, im)
			}
		}
	}
	// And the list does not carry entries nothing uses — a justification for
	// an import that is gone is a fence around an empty room.
	for im := range allowed {
		if !seen[im] {
			t.Errorf("the justified list carries %q, which nothing imports any more", im)
		}
	}
	t.Logf("non-test imports, all justified: %d distinct", len(seen))
}

// TestMarkCannotTouchTheFilesystem is the memory design's rejection of a mark
// store as a structural fact rather than as a promise: "there is no Add, no
// store and no file" is enforced by the mark package importing nothing that can
// open one.
func TestMarkCannotTouchTheFilesystem(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, "./mark", nil, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	files := 0
	for _, p := range pkgs {
		for name, f := range p.Files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			files++
			for _, im := range importsOf(f) {
				switch im {
				case "os", "io/fs", "path/filepath", "os/exec", "database/sql":
					t.Errorf("%s imports %q — a mark store would start here", name, im)
				}
			}
		}
	}
	if files == 0 {
		t.Fatal("no non-test files in ./mark; this fence is over nothing")
	}
}

// ---------------------------------------------------------------------------
// ⛔ TWO — no lifecycle trigger. This package says WHERE, never WHEN.
// ---------------------------------------------------------------------------

// TestNothingHereReadsAClock is that refusal with a syntactic instrument.
//
// A lifecycle trigger needs to know what time it is. This package takes a
// time.Time as a PARAMETER — the subject day, handed in by the caller — and
// never asks for one. So the fence is: no call to a clock, anywhere in the
// non-test source. That is checkable on the AST, it cannot be tripped by a
// comment, and it fails the moment somebody writes the first line of a
// scheduler here.
func TestNothingHereReadsAClock(t *testing.T) {
	nonTest, _ := parseOurs(t)
	clocks := map[string][]string{
		"time": {"Now", "Since", "Until", "After", "Tick", "NewTimer", "NewTicker", "Sleep", "AfterFunc"},
	}
	found := 0
	for name, f := range nonTest {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			for _, fn := range clocks[pkg.Name] {
				if sel.Sel.Name == fn {
					t.Errorf("%s calls %s.%s — a lifecycle trigger starts with a clock, and N2 refuses one here",
						name, pkg.Name, sel.Sel.Name)
					found++
				}
			}
			return true
		})
	}
	if found == 0 {
		t.Log("no clock is read anywhere in the non-test source: the subject day arrives as a parameter")
	}
}

// TestNoLifecycleOrSelectorDeclarations is the lifecycle and selector refusals
// read off the DECLARED NAMES rather than off the file's text.
//
// ⚠ The distinction the name-grep cannot make is the whole point: memory.go's
// doc comment contains the word "consolidation" — in the sentence that REFUSES
// to implement one — and the refusal list's lifecycle grep counts it. This arm
// reads func, type, var and const names out of the AST, so prose is invisible
// to it and a declaration is not.
func TestNoLifecycleOrSelectorDeclarations(t *testing.T) {
	nonTest, _ := parseOurs(t)

	// N2 — lifecycle. N6 — a selector for what is worth remembering.
	// N7 — retrieval. N1 — a permission predicate.
	banned := []struct{ frag, ledger string }{
		{"consolidat", "N2 — lifecycle"},
		{"lifecycle", "N2 — lifecycle"},
		{"endsession", "N2 — lifecycle"},
		{"rotate", "N2 — lifecycle"},
		{"schedul", "N2 — lifecycle"},
		{"threshold", "N2 — lifecycle"},
		{"summari", "N6 — a selector"},
		{"compact", "N6 — a selector"},
		{"relevan", "N6 — a selector"},
		{"importan", "N6 — a selector"},
		{"worthremember", "N6 — a selector"},
		{"embed", "N7 — retrieval"},
		{"search", "N7 — retrieval"},
		{"rank", "N7 — retrieval"},
		{"mayuse", "N1 — a permission predicate"},
		{"inscope", "N1 — a permission predicate"},
		{"authoriz", "N1 — a permission predicate"},
		{"permitted", "N1 — a permission predicate"},
	}
	names := 0
	report := func(file, kind, name string) {
		names++
		low := strings.ToLower(name)
		for _, b := range banned {
			if strings.Contains(low, b.frag) {
				t.Errorf("%s declares %s %q, which contains %q — %s", file, kind, name, b.frag, b.ledger)
			}
		}
	}
	for file, f := range nonTest {
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				report(file, "func", d.Name.Name)
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						report(file, "type", s.Name.Name)
					case *ast.ValueSpec:
						for _, n := range s.Names {
							report(file, "value", n.Name)
						}
					}
				}
			}
		}
	}
	if names < 30 {
		t.Fatalf("only %d declarations inspected; the fence would be green over nothing", names)
	}
	t.Logf("declarations inspected: %d", names)
}

// ---------------------------------------------------------------------------
// ⛔ THREE — no ordering on Scheme.
// ---------------------------------------------------------------------------

// TestNoOrderingOnScheme is internal/ident's Kind register applied to Scheme.
// The numeric values are table indices, so no comparison against a REAL scheme
// may appear. Comparisons against the two sentinels — SchemeUnset and
// schemeMax — are the table's bounds check and are what the vocabulary is
// validated with, exactly as internal/ident's constructors do.
func TestNoOrderingOnScheme(t *testing.T) {
	nonTest, _ := parseOurs(t)
	members := map[string]bool{"SchemeMem": true, "SchemeTxt": true, "SchemeDag": true}
	ordering := map[token.Token]bool{token.LSS: true, token.GTR: true, token.LEQ: true, token.GEQ: true}
	for file, f := range nonTest {
		ast.Inspect(f, func(n ast.Node) bool {
			be, ok := n.(*ast.BinaryExpr)
			if !ok || !ordering[be.Op] {
				return true
			}
			for _, side := range []ast.Expr{be.X, be.Y} {
				if id, ok := side.(*ast.Ident); ok && members[id.Name] {
					t.Errorf("%s compares %s with %s — that is a ranking of the three disciplines, and nobody wrote one",
						file, id.Name, be.Op)
				}
			}
			return true
		})
	}
}

// ---------------------------------------------------------------------------
// ⚠ FOUR — the three name-greps of the refusal list, RUN, so the numbers are on
// the record.
// ---------------------------------------------------------------------------

// TestTheRefusalListsNameGrepsFireOnThisPackagesOwnDoc runs the memory design's own
// refusal-list instruments and records what they print. It does NOT fail on
// them: the finding is that the instrument is wrong, not that the package is.
//
// This is the class the memory design's own evidence recorded, caught a fourth,
// fifth and sixth time, in the section that declared it swept.
func TestTheRefusalListsNameGrepsFireOnThisPackagesOwnDoc(t *testing.T) {
	if _, err := exec.LookPath("/usr/bin/grep"); err != nil {
		t.Skip("/usr/bin/grep is not available")
	}
	for _, c := range []struct {
		ledger string
		args   []string
	}{
		{"N2", []string{"-rc", `S1.close\|consolidat`, "memory.go"}},
		{"N6", []string{"-rcE", `summari[sz]e|compact`, "."}},
		{"N9", []string{"-rc", `http\|html\|route`, "memory.go"}},
	} {
		out, _ := exec.Command("/usr/bin/grep", c.args...).Output()
		n := strings.TrimSpace(string(out))
		t.Logf("%s's own instrument  /usr/bin/grep %s  →  %s   (its rule says this must be 0)",
			c.ledger, strings.Join(c.args, " "), n)
	}
	t.Log("Every non-zero above is a DOC COMMENT stating the refusal, not code performing it. " +
		"The fences that actually hold are the AST arms in this file.")
}
