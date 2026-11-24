package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// ⛔⛔ THIS FILE IS THE FENCE FOR ONE ABSENCE: THE SUBSTRATE CANNOT REACH THE
// MINTING SITE.
//
// The InstallID is minted "by the elevated installer, once" and never reused
// (the identity design). Minting it HERE is correct and is the point; what
// would be wrong is any path by which cmd/driverd — running as the substrate —
// could reach this code, because an identity a process minted for itself has
// nobody behind it but that process.
//
// ★★ AND THE INSTRUMENT IS CHOSEN FOR A MEASURED REASON. The local-issuer
// change's structural ban on os.Getenv inside internal/ident could not see
// user.Current() reaching os.Getenv INSIDE THE STANDARD LIBRARY, one frame
// down: a fence sees the spelling it scans, not the reachability it means. So
// the primary arm here is not a scan of import lines — it is the TOOLCHAIN'S
// OWN TRANSITIVE CLOSURE, taken at the substrate's entry points. The AST arm is
// the secondary one, and its reach is stated where it is written.

// moduleRoot walks up from the test's working directory to the go.mod.
//
// It FAILS rather than falling back to a relative path: every arm below is a
// search over a file set, and a search rooted at the wrong directory finds
// nothing and reads green — which is the exact failure this file exists to
// prevent.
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
			t.Fatal("walked to the filesystem root without finding a go.mod, so every search below " +
				"would have been rooted at nothing")
		}
		dir = parent
	}
}

// ---------------------------------------------------------------------------
// ⛔ ARM ONE — REACHABILITY, ASKED AT THE ENTRY POINT.
// ---------------------------------------------------------------------------

// substrateEntryPoints are the three packages the substrate runs as itself.
// cmd/driverd is the daemon; internal/session and internal/server are the two
// packages the contract names alongside it, and they are listed separately
// rather than left to driverd's closure so that a future importer of either one
// is still covered.
var substrateEntryPoints = []string{"./cmd/driverd", "./internal/session", "./internal/server"}

// ★ THE TOOLCHAIN ANSWERS, NOT A SCAN. `go list -deps` is the TRANSITIVE
// closure: it sees a package reached through four intermediaries exactly as
// well as one named in an import line, which an AST walk over the entry point's
// own file does not.
//
// ⚠ Reach, stated, and it is worth stating because it is generous in the safe
// direction and narrow in the other: `package main` cannot be imported by
// anything, so while the minting stays in a main package this arm CANNOT fail.
// That is the property — being a separate binary is what makes the prohibition
// structural rather than disciplinary — and this arm is what notices if the
// minting is ever moved into an importable package that the substrate then
// reaches. ARM TWO is what notices a copy of the mint appearing somewhere else
// entirely.
func TestTheSubstrateCannotReachTheInstaller(t *testing.T) {
	root := moduleRoot(t)

	for _, entry := range substrateEntryPoints {
		t.Run(entry, func(t *testing.T) {
			cmd := exec.Command("go", "list", "-deps", entry)
			cmd.Dir = root
			out, err := cmd.CombinedOutput()
			if err != nil {
				// A FAILURE, NOT A SKIP. The instrument being unavailable is
				// not evidence that the property holds; a skipped arm is a
				// green over a population of zero with a nicer name on it.
				t.Fatalf("go list -deps %s failed, so this arm measured NOTHING: %v\n%s", entry, err, out)
			}

			c := closure{entry: entry, self: strings.Replace(entry, ".", "github.com/long-term-memory-structure/ltms-driver", 1), deps: strings.Fields(string(out))}
			for _, fault := range c.faults() {
				t.Error(fault)
			}
			t.Logf("POPULATION %d packages in %s's transitive closure, none of them the installer's", len(c.deps), entry)
		})
	}

	// The positive control on installerPkg itself: it must be the path `go list` prints for this command. A constant
	// that named no package, the path before a rename say, matched nothing in any closure, and this test passed.
	cmd := exec.Command("go", "list", "./cmd/driver-install")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		var stderr []byte
		if exit, ok := err.(*exec.ExitError); ok {
			stderr = exit.Stderr
		}
		t.Fatalf("go list ./cmd/driver-install failed, so installerPkg is unchecked: %v\n%s", err, stderr)
	}
	if got := strings.TrimSpace(string(out)); got != installerPkg {
		t.Errorf("go list ./cmd/driver-install prints %q, and installerPkg is %q, which no closure can contain", got, installerPkg)
	}
}

// installerPkg is the package path nothing the substrate runs may reach.
const installerPkg = "github.com/long-term-memory-structure/ltms-driver/cmd/driver-install"

// closure is one `go list -deps` answer, separated from the judgement of it.
//
// ⚠ THE SPLIT IS A MUTATION-ROUND FINDING, and it is the same one arm two
// produced: with the rules inline, deleting the POSITIVE CONTROL — the arm that
// fires when the closure does not even contain the package it was asked about —
// stayed GREEN, because on a healthy tree that arm never fires. A control whose
// deletion changes nothing is not a control. As a pure function it can be handed
// the broken closures directly.
type closure struct {
	entry string   // "./cmd/driverd", as asked
	self  string   // "github.com/long-term-memory-structure/ltms-driver/cmd/driverd", as go list spells it
	deps  []string // everything go list printed
}

// faults reports everything wrong with this closure, INSTRUMENT FIRST — an
// empty or wrong-subject closure is a fault in the measurement, and reporting
// it beside a finding would let a reader take a broken instrument for a clean
// dependency graph.
func (c closure) faults() []string {
	if len(c.deps) < 2 {
		return []string{fmt.Sprintf("the closure of %s has %d packages in it, which is not a closure",
			c.entry, len(c.deps))}
	}
	// `go list -deps X` always includes X. Holding the answer to that is a
	// control that pins no part of TODAY's import graph — which matters,
	// because that graph moves: internal/ident was not in driverd's closure
	// when this was written, and joined it when ident.Open was wired into
	// boot.
	var sawSelf bool
	for _, dep := range c.deps {
		if dep == c.self {
			sawSelf = true
		}
	}
	if !sawSelf {
		return []string{fmt.Sprintf("the closure of %s does not contain %s itself (%d packages "+
			"listed). The instrument returned something, and it was not this package's dependencies",
			c.entry, c.self, len(c.deps))}
	}

	var out []string
	for _, dep := range c.deps {
		if dep == installerPkg || strings.HasPrefix(dep, installerPkg+"/") {
			out = append(out, fmt.Sprintf("%s reaches %s. The substrate would have a path to the "+
				"site that MINTS the InstallID, and an identity a process minted for itself has "+
				"nobody behind it but that process", c.entry, dep))
		}
	}
	return out
}

// Every arm of closure.faults, over answers `go list` cannot produce here. This
// is the population the inline version did not have.
func TestTheClosureJudgesEveryBrokenAnswer(t *testing.T) {
	healthy := []string{"errors", "fmt", "github.com/long-term-memory-structure/ltms-driver/internal/config", "github.com/long-term-memory-structure/ltms-driver/cmd/driverd"}

	for _, c := range []struct {
		name    string
		closure closure
		wantN   int
		wantSub string
	}{
		{"an empty answer", closure{"./cmd/driverd", "github.com/long-term-memory-structure/ltms-driver/cmd/driverd", nil}, 1, "not a closure"},
		{"a one-package answer", closure{"./cmd/driverd", "github.com/long-term-memory-structure/ltms-driver/cmd/driverd", []string{"fmt"}}, 1, "not a closure"},
		{"an answer about some other package", closure{"./cmd/driverd", "github.com/long-term-memory-structure/ltms-driver/cmd/driverd", []string{"errors", "fmt", "github.com/long-term-memory-structure/ltms-driver/internal/dag"}}, 1, "does not contain"},
		{"the substrate reaching the installer", closure{"./cmd/driverd", "github.com/long-term-memory-structure/ltms-driver/cmd/driverd", append(append([]string{}, healthy...), installerPkg)}, 1, installerPkg},
		{"the substrate reaching a package UNDER the installer", closure{"./cmd/driverd", "github.com/long-term-memory-structure/ltms-driver/cmd/driverd", append(append([]string{}, healthy...), installerPkg+"/mint")}, 1, installerPkg + "/mint"},
		{"a healthy closure", closure{"./cmd/driverd", "github.com/long-term-memory-structure/ltms-driver/cmd/driverd", healthy}, 0, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := c.closure.faults()
			if len(got) != c.wantN {
				t.Fatalf("faults() returned %d complaints, want %d: %v", len(got), c.wantN, got)
			}
			if c.wantSub == "" {
				return
			}
			// ★ Assert the message each case is entitled to. Three of these
			// states end in one complaint each and a count alone cannot say
			// which arm fired.
			var found bool
			for _, g := range got {
				if strings.Contains(g, c.wantSub) {
					found = true
				}
			}
			if !found {
				t.Errorf("no complaint mentions %q: %v", c.wantSub, got)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// ⛔ ARM TWO — WHERE THE MINT IS NAMED AT ALL, ACROSS THE WHOLE MODULE.
// ---------------------------------------------------------------------------

// mintHome is the file that DECLARES the mint, and installerDir is the only
// place in the tree entitled to call it. Both are relative to the module root.
const (
	mintHome     = "internal/ident/uuid.go"
	installerDir = "cmd/driver-install"
	mint         = "NewUUID"
)

// ★ ARM TWO exists because arm one cannot see a package that does not exist
// yet. `go list -deps` answers about today's graph; this arm answers about
// today's SOURCE, and a second call site appearing in a package the substrate
// already reaches would be caught here before it is caught there.
//
// ⚠ Reach, stated: it sees the IDENTIFIER, in non-test files. A mint reached
// through reflection or through a function value stored elsewhere would not
// appear, and a test file is deliberately out of scope — a fixture may mint,
// that is what a fixture is for. It over-fires if a legitimate second caller is
// ever added, which is the safe direction, and the fix is to argue the case
// here rather than to delete the arm.
func TestTheMintIsNamedOnlyByItsDeclarationAndThisCommand(t *testing.T) {
	root := moduleRoot(t)
	fset := token.NewFileSet()

	var scanned int
	sites := map[string]int{} // module-relative file -> how many times it names the mint

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// Not source: version control, the run ledger, editor settings.
			switch d.Name() {
			case ".git", "meta", ".vscode":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		scanned++
		f, perr := parser.ParseFile(fset, path, nil, 0)
		if perr != nil {
			return perr
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return rerr
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == mint {
				sites[filepath.ToSlash(rel)]++
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walking the module for shipped source: %v", err)
	}

	// The parentheses are the compiler's, not a style choice: a composite
	// literal directly after `range` opens the loop body.
	survey := mintSurvey{scanned: scanned, sites: sites}
	for _, fault := range survey.faults() {
		t.Error(fault)
	}
	t.Logf("POPULATION %d shipped .go files scanned; %s is named in %d of them: %v", scanned, mint, len(sites), keysOf(sites))
}

// mintSurvey is what the walk above measured, separated from the judgement of
// it.
//
// ⚠ THE SPLIT IS A MUTATION-ROUND FINDING, and it is this file's own subject
// turned on itself. With the rules written inline, a mutation deleting the
// instrument's self-check — the arm that fails when the mint is named NOWHERE —
// stayed GREEN, because in a healthy tree that arm never fires. A condition
// that can never be the reason for a refusal reads as load-bearing and is not.
// As a pure function over a survey it can be handed the broken states directly,
// and each of them has a population.
type mintSurvey struct {
	scanned int
	sites   map[string]int
}

// faults returns everything wrong with this survey, INSTRUMENT FIRST.
//
// The order matters: "the walk parsed nothing" and "the mint is named nowhere"
// are faults in the measurement, and reporting them alongside the findings
// would let a reader take a broken instrument for a clean tree.
func (s mintSurvey) faults() []string {
	if s.scanned == 0 {
		return []string{"the walk parsed zero shipped .go files, so this arm searched nothing"}
	}
	if s.sites[mintHome] == 0 {
		return []string{fmt.Sprintf("%s does not name %s, so either the mint moved or this test is "+
			"searching for a symbol that no longer exists — and every arm below would be green over "+
			"an empty set", mintHome, mint)}
	}

	var out []string
	var here int
	var strangers []string
	for file, n := range s.sites {
		switch {
		case file == mintHome:
		case strings.HasPrefix(file, installerDir+"/"):
			here += n
		default:
			strangers = append(strangers, file)
		}
	}
	sort.Strings(strangers)
	for _, file := range strangers {
		out = append(out, fmt.Sprintf("%s names %s. The InstallID is issued by the ELEVATED "+
			"INSTALLER, once, and by nothing else — a second minting site is a second party "+
			"claiming the authority to say who this installation is", file, mint))
	}

	// ⚠ THE POSITIVE CONTROL FOR THIS COMMAND'S OWN HALF. If the installer
	// stopped calling the mint, every arm above would still be green — over a
	// tree in which nothing issues an identity at all, which is the state this
	// whole activation exists to end.
	if here == 0 {
		out = append(out, fmt.Sprintf("no shipped file under %s names %s. This command is the ONE "+
			"party entitled to mint, and a tree where nobody does is a tree where ident.Open can "+
			"never succeed", installerDir, mint))
	}
	return out
}

// Every arm of faults, over surveys the real tree cannot produce. This is the
// population the inline version did not have.
func TestTheMintSurveyJudgesEveryBrokenState(t *testing.T) {
	healthy := map[string]int{mintHome: 1, installerDir + "/install.go": 1}

	for _, c := range []struct {
		name    string
		survey  mintSurvey
		wantN   int
		wantSub string
	}{
		{"a walk that parsed nothing", mintSurvey{0, healthy}, 1, "searched nothing"},
		{"a tree where the mint is named nowhere", mintSurvey{54, map[string]int{}}, 1, mintHome},
		{"a mint that moved out of its declared home", mintSurvey{54, map[string]int{"internal/ident/mint.go": 1, installerDir + "/install.go": 1}}, 1, mintHome},
		{"a second minting site in the substrate's reach", mintSurvey{54, map[string]int{mintHome: 1, installerDir + "/install.go": 1, "internal/session/spawn.go": 1}}, 1, "internal/session/spawn.go"},
		{"two second sites, reported separately", mintSurvey{54, map[string]int{mintHome: 1, installerDir + "/install.go": 1, "internal/session/spawn.go": 1, "internal/server/api.go": 1}}, 2, "internal/server/api.go"},
		{"an installer that stopped minting", mintSurvey{54, map[string]int{mintHome: 1}}, 1, installerDir},
		{"the healthy tree", mintSurvey{54, healthy}, 0, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := c.survey.faults()
			if len(got) != c.wantN {
				t.Fatalf("faults() returned %d complaints, want %d: %v", len(got), c.wantN, got)
			}
			if c.wantSub == "" {
				return
			}
			// ★ ASSERT THE MESSAGE EACH CASE IS ENTITLED TO, not merely that
			// something failed. Two of these states are reachable through
			// different arms and a count alone cannot tell which fired — the
			// shape three coders before this one were caught by.
			var found bool
			for _, g := range got {
				if strings.Contains(g, c.wantSub) {
					found = true
				}
			}
			if !found {
				t.Errorf("no complaint mentions %q: %v", c.wantSub, got)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// ⛔ ARM THREE — THE STRUCTURAL REASON ARM ONE CANNOT FAIL TODAY.
// ---------------------------------------------------------------------------

// A main package is unimportable by construction: `go build` refuses
// `import "github.com/long-term-memory-structure/ltms-driver/cmd/driver-install"` outright. That is what makes the
// separation a property of the language rather than of anybody's restraint, and
// it is the sentence arm one's stated reach depends on — so it is asserted
// rather than believed. A refactor that made this an importable library package
// would leave arm one green and this one red, which is the whole reason the two
// are written separately.
func TestThisCommandIsUnimportableByConstruction(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi fs.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatalf("parsing this command's own source: %v", err)
	}
	if len(pkgs) == 0 {
		t.Fatal("parsed zero non-test files in this directory — the instrument found nothing to inspect")
	}
	for name, pkg := range pkgs {
		if name != "main" {
			t.Errorf("this directory declares package %q (%v). Only package main is unimportable, "+
				"and being unimportable is what stops the substrate from linking the minting site "+
				"into its own binary", name, keysOf(pkg.Files))
		}
	}
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
