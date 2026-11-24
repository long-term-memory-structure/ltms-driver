package server

// ⛔ THE STRUCTURAL FENCE — and it is the SECOND method, deliberately the weaker
// one.
//
// origin_test.go measures the property at the entry point: it sends real
// requests through Handler() and reads the headers off real responses. That is
// the instrument that decides. This file reads the PACKAGE'S OWN SOURCE, and it
// exists for the one thing a wire test structurally cannot do — assert an
// ABSENCE over code no request reaches.
//
// ⚠ AND IT IS HONEST ABOUT ITS REACH, because the local-issuer change paid for
// that lesson: its AST ban on os.Getenv could not see user.Current() reaching
// os.Getenv inside the standard library. AN INSTRUMENT THAT CANNOT SEE A FORM
// IS NOT THE SAME AS A FORM THAT IS NOT THERE. A wildcard assembled at runtime
// — "\x2a", a string built by concatenation, a value read from a file — is
// invisible to every arm below and is caught only by
// TestNoResponseEverCarriesTheWildcard, which looks at what actually came back.
// This file catches the LITERAL, which is the spelling a future edit would most
// plausibly reach for.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// packageFiles parses this package's non-test sources.
func packageFiles(t *testing.T) (*token.FileSet, []*ast.File, []string) {
	t.Helper()
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	var names []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}
		files = append(files, f)
		names = append(names, name)
	}
	// ⚠ A ZERO DENOMINATOR IS A RED, NOT A GREEN. Every arm below is a sweep,
	// and a sweep over no files passes for the wrong reason.
	if len(files) == 0 {
		t.Fatal("no non-test source files found in internal/server, so every arm in this file " +
			"would be green over a population of zero")
	}
	return fset, files, names
}

// TestNoWildcardLiteralIsWrittenIntoAnAllowOriginHeader walks every call in the
// package and fails on any header write that pairs an Access-Control-Allow-*
// name with a "*" literal.
//
// Rejected alternative 13, restated as a fence: a wildcard is incompatible with
// credentialed requests BY SPECIFICATION, so it cannot coexist with the session
// cookie at all, and it would let any page the operator happens to visit issue
// credentialed calls to a daemon holding shell. The decision is closed; this
// arm is what keeps a later edit from re-opening it by hand.
func TestNoWildcardLiteralIsWrittenIntoAnAllowOriginHeader(t *testing.T) {
	fset, files, names := packageFiles(t)
	t.Logf("scanning %d source files: %s", len(files), strings.Join(names, " "))

	// The constant names this package uses for the headers, plus the literal
	// spellings, so a call written either way is seen.
	suspect := map[string]bool{
		"hdrAllowOrigin":                   true,
		"hdrAllowMethods":                  true,
		"hdrAllowHeaders":                  true,
		"Access-Control-Allow-Origin":      true,
		"Access-Control-Allow-Methods":     true,
		"Access-Control-Allow-Headers":     true,
		"access-control-allow-origin":      true,
		"Access-Control-Allow-Credentials": true,
	}

	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "Set", "Add":
			default:
				return true
			}
			if !isSuspectHeader(call.Args[0], suspect) {
				return true
			}
			for _, arg := range call.Args[1:] {
				if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if strings.Trim(lit.Value, "`\"") == "*" {
						t.Errorf("%s: a CORS allow header is set to the wildcard literal. "+
							"A wildcard is incompatible with credentialed requests by "+
							"specification and would hand this daemon to every page the "+
							"operator visits", fset.Position(lit.Pos()))
					}
				}
			}
			return true
		})
	}
}

func isSuspectHeader(arg ast.Expr, suspect map[string]bool) bool {
	switch v := arg.(type) {
	case *ast.Ident:
		return suspect[v.Name]
	case *ast.BasicLit:
		return v.Kind == token.STRING && suspect[strings.Trim(v.Value, "`\"")]
	}
	return false
}

// TestTheAllowListHasExactlyOneReadSite is the "AND FROM NOWHERE ELSE" half of
// the invariant, read structurally.
//
// The wire test proves the list currently read is the record's. This arm proves
// there is only ONE place in the package that reads it, so that a second reader
// — a cached field, a config lookup, a helper that assembles a list of its own —
// cannot be added without this failing. One read site is what makes the wire
// test's finding a statement about the package rather than about one route.
func TestTheAllowListHasExactlyOneReadSite(t *testing.T) {
	fset, files, _ := packageFiles(t)

	var sites []string
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Origins" {
				return true
			}
			sites = append(sites, fset.Position(sel.Pos()).String())
			return true
		})
	}

	if len(sites) != 1 {
		t.Errorf("the allow-list is read at %d sites, want exactly 1: %s\n"+
			"The invariant is \"read from Identity.Record().Origins AND FROM NOWHERE ELSE\"; a "+
			"second reader inside this process is a second content-bearing home for the list, "+
			"which is the defect of a second copy of the origin list, one scope down", len(sites), strings.Join(sites, ", "))
		return
	}
	if base := filepath.Base(strings.SplitN(sites[0], ":", 2)[0]); base != "origin.go" {
		t.Errorf("the allow-list is read in %s, not origin.go", base)
	}
	t.Logf("one read site: %s", sites[0])
}

// TestTheServerHoldsNoOriginList is the field-level half of the same absence.
//
// A `origins []string` (or map) field on Server would be exactly the cache that
// TestTheAllowListIsReadFromTheRecordNotCached catches at runtime — caught here
// as a declaration, which is where it would be written.
func TestTheServerHoldsNoOriginList(t *testing.T) {
	fset, files, _ := packageFiles(t)

	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok || ts.Name.Name != "Server" {
				return true
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, field := range st.Fields.List {
				for _, name := range field.Names {
					if strings.Contains(strings.ToLower(name.Name), "origin") ||
						strings.Contains(strings.ToLower(name.Name), "allowlist") {
						t.Errorf("%s: Server holds a field named %q. The allow-list is read "+
							"from the record on every request and is not kept here — a copy "+
							"inside this process is a copy this process can widen",
							fset.Position(name.Pos()), name.Name)
					}
				}
			}
			return false
		})
	}
}
