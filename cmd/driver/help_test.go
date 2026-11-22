package main

// `driver help` LISTS EVERY COMMAND THE CLIENT TAKES.
//
// The population is read from main's own switch, so a command added there and not to the help text is caught
// without anyone remembering to list it. `driver sessions` was such a command: it worked, and neither `driver
// help` nor the README named it.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// commandsInMain is every string a case of main's command switch matches, in source order.
func commandsInMain(t *testing.T) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var cmds []string
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "main" {
			continue
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok {
				return true
			}
			if id, ok := sw.Tag.(*ast.Ident); !ok || id.Name != "cmd" {
				return true
			}
			for _, st := range sw.Body.List {
				for _, e := range st.(*ast.CaseClause).List {
					if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						s, err := strconv.Unquote(lit.Value)
						if err != nil {
							t.Fatal(err)
						}
						cmds = append(cmds, s)
					}
				}
			}
			return false
		})
	}
	return cmds
}

func TestHelpListsEveryCommand(t *testing.T) {
	out, err := captureStdout(t, func() error { usage(); return nil })
	if err != nil {
		t.Fatal(err)
	}
	cmds := commandsInMain(t)
	// A ZERO DENOMINATOR IS A RED: a sweep over no commands passes for the wrong reason.
	if len(cmds) < 10 {
		t.Fatalf("only %d commands read from main's switch (%q): the sweep has no population", len(cmds), cmds)
	}
	listed := 0
	for _, c := range cmds {
		switch c {
		case "help", "-h", "--help":
			continue
		}
		listed++
		if !strings.Contains(out, "\n  driver "+c+" ") {
			t.Errorf("`driver help` does not list `driver %s`, which main takes:\n%s", c, out)
		}
	}
	t.Logf("commands main takes, help aside: %d", listed)
}
