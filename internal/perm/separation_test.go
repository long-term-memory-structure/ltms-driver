package perm

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// ⛔⛔ THIS FILE FENCES THE ONE CLAUSE THAT CONSTRAINS THE WHOLE BUILD.
//
// The identity design, above InScope's signature:
//
//	"InScope is DELIBERATELY a different function from Can, and it DOES read a
//	 path. … [the no-read rule] constrains Can and says nothing about InScope,
//	 and THAT SEPARATION IS THE REASON [THE NO-READ RULE] IS STATEABLE."
//
// The no-read rule — "a grant decision cannot read the request" — is enforced
// BY THE TYPE SYSTEM: Can's domain is tuples of closed enumerations, so it has
// nothing else it COULD read. InScope takes a string; it reads the request by
// construction. If InScope answered out of `grants`, a function that reads the
// request would be answering from the grant table, and the no-read rule would
// drop from a property of a type to a claim about which cells a request can
// reach — which is not checkable at all. Can answers WHETHER; InScope answers
// WHERE.
//
// ⟹ TWO INSTRUMENTS, because one instrument is one witness, and they fail
// independently:
//
//	① STRUCTURAL — an AST walk over the whole in-package call closure of
//	   InScope, refusing Can, MayUse, grants, mayUse and every Cap* name.
//	   Counter-checked against PLANTED violations at one hop and at two hops,
//	   so a walker that inspects nothing, or one that never follows a callee,
//	   cannot pass.
//	② BEHAVIOURAL — both arrays zeroed outright, every InScope answer compared
//	   against the same call before the zeroing. With the mutation's OWN
//	   population guard: Can must read true before and false after, or the arm
//	   is comparing two identical worlds.

// ---------------------------------------------------------------------------
// ① the structural arm
// ---------------------------------------------------------------------------

// grantTableNames is the ALLOW-LIST's complement, written out. It is a
// deny-list and it is honest about being one: a name nobody thought of is a
// name this misses. That is why arm ② exists and does not read the source at
// all.
func isGrantTableName(name string) bool {
	switch name {
	case "Can", "MayUse", "grants", "mayUse":
		return true
	}
	// Every capability constant, the Capability type, and capMax. A mention of
	// the capability axis anywhere in InScope's closure is the grant axis
	// leaking into the path question, whatever it is spelled.
	return strings.HasPrefix(name, "Cap") || name == "capMax"
}

// funcsByName indexes every function and method declared in the files, by NAME.
// Methods share the namespace with functions on purpose: it OVER-approximates
// the call graph — a method whose name collides with a function is followed
// too — and over-following is the safe direction for a fence.
func funcsByName(files []*ast.File) map[string]*ast.FuncDecl {
	out := map[string]*ast.FuncDecl{}
	for _, f := range files {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				out[fd.Name.Name] = fd
			}
		}
	}
	return out
}

// scanClosure walks outward from root through every in-package callee it can
// name, and reports the forbidden identifiers it meets. It returns the set of
// functions it actually REACHED, so a caller can assert the walk moved.
func scanClosure(decls map[string]*ast.FuncDecl, root string) (reached map[string]bool, offences []string) {
	reached = map[string]bool{}
	queue := []string{root}

	for len(queue) != 0 {
		name := queue[0]
		queue = queue[1:]
		if reached[name] {
			continue
		}
		fd, ok := decls[name]
		if !ok {
			continue
		}
		reached[name] = true

		ast.Inspect(fd.Body, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			if isGrantTableName(id.Name) {
				offences = append(offences, name+" → "+id.Name)
			}
			if _, isLocal := decls[id.Name]; isLocal {
				queue = append(queue, id.Name)
			}
			return true
		})
	}
	return reached, offences
}

func TestInScopeDoesNotConsultTheGrantTable(t *testing.T) {
	decls := funcsByName(parseOwnPackage(t))

	// POSITIVE CONTROL ONE: the subject must exist. A scan that cannot find
	// InScope reports zero offences for the wrong reason.
	if _, ok := decls["InScope"]; !ok {
		t.Fatal("the scan did not find InScope; it is looking at the wrong files, or the function was renamed")
	}

	reached, offences := scanClosure(decls, "InScope")

	// POSITIVE CONTROL TWO: the walk must have MOVED. InScope calls seal and
	// contains, which call clone and filepath helpers; a closure of size one is
	// a walk that never followed an edge, and every defect one hop away would
	// be invisible to it.
	if len(reached) < 2 {
		t.Fatalf("the closure of InScope is %v — the walk followed no callee, so this scan can only see the top-level body", keysOf(reached))
	}

	if len(offences) != 0 {
		t.Errorf("InScope's call closure names the grant table: %v\n"+
			"Can answers WHETHER and InScope answers WHERE. If InScope consults the grant table, the no-read rule — 'a grant decision cannot read the request' — stops being stateable.", offences)
	}
}

// ★ THE COUNTER-CHECK. A detector is worth what it detects, and the way to
// know is to plant the thing. Three plants: a violation one hop away, a
// violation TWO hops away (which only a closure walk finds), and a clean
// function (so the detector is not simply always-positive).
//
// This is the internal/memory change's seeded-token pattern: a walker that
// inspects nothing cannot pass.
func TestTheGrantTableFenceActuallyDetects(t *testing.T) {
	for _, c := range []struct {
		name     string
		src      string
		root     string
		wantSome bool
	}{
		{
			name: "a direct call to Can, one hop",
			src: `package perm
func probeDirect(a Actor) bool { return Can(a.Kind(), a.Role(), CapMemoryWrite) }`,
			root:     "probeDirect",
			wantSome: true,
		},
		{
			name: "a call to MayUse TWO hops away — only a closure walk finds this",
			src: `package perm
func probeOuter(a Actor) bool { return probeInner(a) }
func probeInner(a Actor) bool { return MayUse(a.Kind(), a.Role(), GradeTask) }`,
			root:     "probeOuter",
			wantSome: true,
		},
		{
			name: "a read of the array rather than the function",
			src: `package perm
func probeArray(a Actor) bool { return grants[a.Kind()][a.Role()][0] }`,
			root:     "probeArray",
			wantSome: true,
		},
		{
			// ★ THE PLANT A MUTANT EXPOSED THE ABSENCE OF. Without it, blinding
			// the Cap* arm of isGrantTableName SURVIVED the whole matrix: every
			// other plant also names Can, MayUse or grants, so the switch
			// covered for the prefix rule and an arm of the detector had no
			// test behind it at all. A detector arm with no plant is an empty
			// population reading green.
			name: "a capability constant NAMED but not called — no Can, no MayUse, no grants",
			src: `package perm
func probeCapOnly(a Actor) bool { c := CapMemoryWrite; return c == CapNet }`,
			root:     "probeCapOnly",
			wantSome: true,
		},
		{
			name: "a clean function — the detector must NOT fire",
			src: `package perm
func probeClean(a Actor, p string) bool { return probeHelper(a.Scope().Read(), p) }
func probeHelper(list []string, p string) bool { return len(list) != 0 && p != "" }`,
			root:     "probeClean",
			wantSome: false,
		},
	} {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "planted.go", c.src, 0)
		if err != nil {
			t.Fatalf("%s: the plant did not parse: %v", c.name, err)
		}
		decls := funcsByName([]*ast.File{f})
		reached, offences := scanClosure(decls, c.root)

		if !reached[c.root] {
			t.Fatalf("%s: the scan did not reach its own root %q", c.name, c.root)
		}
		switch {
		case c.wantSome && len(offences) == 0:
			t.Errorf("%s: the fence found NOTHING in a planted violation — it inspects nothing, and its green over the real InScope means nothing either", c.name)
		case !c.wantSome && len(offences) != 0:
			t.Errorf("%s: the fence fired on clean code: %v — an always-positive detector is not a fence", c.name, offences)
		}
	}
}

func keysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// ---------------------------------------------------------------------------
// ② the behavioural arm — no source is read at all
// ---------------------------------------------------------------------------

// verdict reduces an answer to the branch it took, so two runs can be compared
// without comparing message text. A test that asserted on an error's text would
// be a test of the message.
func verdict(err error) string {
	switch {
	case err == nil:
		return "admitted"
	case errors.Is(err, ErrMemoryRootWrite):
		return "ErrMemoryRootWrite"
	case errors.Is(err, ErrNotInScope):
		return "ErrNotInScope"
	case errors.Is(err, ErrInvalidMode):
		return "ErrInvalidMode"
	case errors.Is(err, ErrPathNotAbsolute):
		return "ErrPathNotAbsolute"
	}
	return "UNCLASSIFIED: " + err.Error()
}

// ★★ THE ARM THAT DOES NOT READ THE SOURCE. Zero both arrays and ask every
// question again. If InScope consults the grant table, at least one answer
// moves. This is independent of arm ① in instrument, in failure mode and in
// what a defect would have to look like to slip past both.
func TestZeroingTheGrantTablesDoesNotChangeInScope(t *testing.T) {
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory", RootExclusive)
	RegisterMemoryRoot("/install/workspace/tasks", RootDelegable)

	cases := []struct {
		name  string
		actor Actor
		path  string
		mode  Mode
	}{
		{"substrate writes under a root", substrateActor(t), "/install/memory/2026/x.md", ModeWrite},
		{"substrate reads under a root", substrateActor(t), "/install/memory/2026/x.md", ModeRead},
		{"substrate writes elsewhere", substrateActor(t), "/var/tmp/x", ModeWrite},
		{"subagent writes under a root", subagentActor(t), "/install/memory/2026/x.md", ModeWrite},
		{"subagent reads under a root", subagentActor(t), "/install/memory/2026/x.md", ModeRead},
		{"subagent writes its own task dir", subagentActor(t), "/install/workspace/tasks/t1/o.md", ModeWrite},
		{"subagent reads its knowledge store", subagentActor(t), "/install/knowledge/a.md", ModeRead},
		{"subagent writes its knowledge store", subagentActor(t), "/install/knowledge/a.md", ModeWrite},
		{"operator reads", operatorActor(t), "/install/driver.json", ModeRead},
		{"operator writes", operatorActor(t), "/install/driver.json", ModeWrite},
		{"an unset mode", substrateActor(t), "/install/memory/x", ModeUnset},
		{"a relative path", substrateActor(t), "relative/x", ModeRead},
	}

	before := make([]string, len(cases))
	for i, c := range cases {
		before[i] = verdict(InScope(c.actor, c.path, c.mode))
	}

	// POPULATION GUARD, first half: the table must be NON-EMPTY going in, or
	// zeroing it changes nothing and this arm is comparing two identical
	// worlds — the exact failure mode that let a `== false` sweep read green
	// over an absent array in this package's own history.
	if !Can(ident.KindSubstrate, RoleSubstrate, CapMemoryWrite) {
		t.Fatal("Can(KindSubstrate, RoleSubstrate, CapMemoryWrite) is already false; the grant table is empty and zeroing it proves nothing")
	}
	if !MayUse(ident.KindSubstrate, RoleSubstrate, GradeTask) {
		t.Fatal("MayUse(KindSubstrate, RoleSubstrate, GradeTask) is already false; the grade table is empty and zeroing it proves nothing")
	}

	savedGrants, savedMayUse := grants, mayUse
	defer func() { grants, mayUse = savedGrants, savedMayUse }()
	grants = [kindMax][roleMax][capMax]bool{}
	mayUse = [kindMax][roleMax][gradeMax]bool{}

	// POPULATION GUARD, second half: the mutation must have TAKEN EFFECT.
	if Can(ident.KindSubstrate, RoleSubstrate, CapMemoryWrite) || MayUse(ident.KindSubstrate, RoleSubstrate, GradeTask) {
		t.Fatal("the tables still answer true after being zeroed; the mutation did not land and the comparison below is worthless")
	}

	for i, c := range cases {
		if after := verdict(InScope(c.actor, c.path, c.mode)); after != before[i] {
			t.Errorf("%s: InScope answered %q with the grant table populated and %q with it zeroed — InScope is reading the grant table, and the no-read rule is no longer stateable",
				c.name, before[i], after)
		}
	}

	// And the last guard: no case may be UNCLASSIFIED, or the comparison above
	// is comparing two identical strings that both mean "I did not recognise
	// this".
	for i, c := range cases {
		if strings.HasPrefix(before[i], "UNCLASSIFIED") {
			t.Errorf("%s produced %s — verdict() cannot see this branch, so a change in it would compare equal", c.name, before[i])
		}
	}
}

// The type-level statement of the same separation, and the cheapest of the
// three: InScope's parameters are an Actor, a path and a Mode. There is no
// Capability and no Grade anywhere in the signature, so the grant axis cannot
// even be PASSED to it.
//
// ⚠ It is the weakest arm and is kept because it is the one that fails at
// COMPILE time in the consumer, which is where the arity ruling has to hold:
// the identity design's seam table writes `InScope(path, mode)`, and the
// memory-write requirement's word "only" is a predicate with nowhere to live
// in a two-argument form.
func TestInScopeTakesAnActorAPathAndAMode(t *testing.T) {
	var fn func(Actor, string, Mode) error = InScope
	if fn == nil {
		t.Fatal("unreachable; the assignment above is the assertion")
	}
}
