package perm

import (
	"errors"
	"testing"

	"driver/internal/ident"
)

// The three parties, built through the only door there is. They are helpers
// rather than package vars because NewActor can fail and a package var cannot
// report it — a fixture that silently degrades to the zero Actor would make
// every test below pass against NoScope().

func substrateActor(t *testing.T) Actor {
	t.Helper()
	a, err := NewActor(ident.KindSubstrate, ident.UUID{}, "uspcs", RoleSubstrate, UnboundedScope())
	if err != nil {
		t.Fatalf("building the substrate actor: %v", err)
	}
	return a
}

func operatorActor(t *testing.T) Actor {
	t.Helper()
	a, err := NewActor(ident.KindOperator, ident.UUID{}, "op", RoleOperator, NoScope())
	if err != nil {
		t.Fatalf("building the operator actor: %v", err)
	}
	return a
}

// subagentActor holds the shape A2 §3.5 describes: READ on its task dir and on
// one knowledge store, WRITE on its task dir alone — clause 12(b)'s "designated
// task specific folder".
func subagentActor(t *testing.T) Actor {
	t.Helper()
	sc, err := NewScope(
		[]string{"/install/workspace/tasks/t1", "/install/knowledge"},
		[]string{"/install/workspace/tasks/t1"},
	)
	if err != nil {
		t.Fatalf("building the subagent scope: %v", err)
	}
	a, err := NewActor(ident.KindSubagent, ident.UUID{}, "sub1", RoleGeneric, sc)
	if err != nil {
		t.Fatalf("building the subagent actor: %v", err)
	}
	return a
}

// ---------------------------------------------------------------------------
// The Mode axis, and the path's shape.
// ---------------------------------------------------------------------------

// ModeUnset is REFUSED rather than defaulted, and the direction matters: the
// tempting default is "read", and Scope.Read is the WIDER of an actor's two
// lists. Defaulting would silently widen every call site that forgot to set a
// mode.
func TestInScopeRefusesAnUnsetOrOutOfRangeMode(t *testing.T) {
	resetMemoryRoots(t)
	a := substrateActor(t)

	// POSITIVE CONTROL: this actor and path are admitted under a legal mode,
	// so a refusal below is about the MODE and not about the actor.
	if err := InScope(a, "/anywhere", ModeRead); err != nil {
		t.Fatalf("the control case was refused: %v", err)
	}

	for _, m := range []Mode{ModeUnset, modeMax, modeMax + 7} {
		if err := InScope(a, "/anywhere", m); !errors.Is(err, ErrInvalidMode) {
			t.Errorf("InScope(_, _, %v) = %v, want ErrInvalidMode", m, err)
		}
	}
}

// A relative path is refused rather than resolved. Resolving it would mean
// resolving against THIS process's working directory, which is not a fact about
// the actor, the workspace or the install root.
func TestInScopeRefusesARelativePath(t *testing.T) {
	resetMemoryRoots(t)
	a := substrateActor(t)

	for _, p := range []string{"", "notes.md", "./notes.md", "../escape", "workspace/tasks/t1/x"} {
		if err := InScope(a, p, ModeRead); !errors.Is(err, ErrPathNotAbsolute) {
			t.Errorf("InScope(_, %q, ModeRead) = %v, want ErrPathNotAbsolute", p, err)
		}
	}
}

// ---------------------------------------------------------------------------
// Rule ② — the actor's own Scope. The three shapes, each with its Kind.
// ---------------------------------------------------------------------------

func TestInScopeAgainstEachScopeShape(t *testing.T) {
	resetMemoryRoots(t)

	for _, c := range []struct {
		name    string
		actor   Actor
		path    string
		mode    Mode
		wantErr error
	}{
		// The substrate: unbounded. Its reach is bounded by its principal and
		// the OS ACL, not by a path list inside a process that grants that
		// principal a shell.
		{"substrate reads anywhere", substrateActor(t), "/etc/passwd", ModeRead, nil},
		{"substrate writes anywhere", substrateActor(t), "/install/store/log.jsonl", ModeWrite, nil},

		// The operator: NoScope. Nothing, in process. Its authority is
		// exercised on the filesystem, where the substrate cannot reach.
		{"operator reads nothing", operatorActor(t), "/install/driver.json", ModeRead, ErrNotInScope},
		{"operator writes nothing", operatorActor(t), "/install/driver.json", ModeWrite, ErrNotInScope},

		// The subagent: bounded, two lists, and they are DIFFERENT lists.
		{"subagent reads its task dir", subagentActor(t), "/install/workspace/tasks/t1/out.md", ModeRead, nil},
		{"subagent reads the knowledge store", subagentActor(t), "/install/knowledge/a/b.md", ModeRead, nil},
		{"subagent writes its task dir", subagentActor(t), "/install/workspace/tasks/t1/out.md", ModeWrite, nil},
		{"subagent may NOT write the knowledge store it may read", subagentActor(t), "/install/knowledge/a/b.md", ModeWrite, ErrNotInScope},
		{"subagent may not reach another subagent's task dir", subagentActor(t), "/install/workspace/tasks/t2/out.md", ModeRead, ErrNotInScope},
		{"subagent may not reach the workspace root", subagentActor(t), "/install/workspace/notes.md", ModeWrite, ErrNotInScope},
		{"the root itself is in scope", subagentActor(t), "/install/workspace/tasks/t1", ModeWrite, nil},
	} {
		err := InScope(c.actor, c.path, c.mode)
		switch {
		case c.wantErr == nil && err != nil:
			t.Errorf("%s: InScope(...) = %v, want nil", c.name, err)
		case c.wantErr != nil && !errors.Is(err, c.wantErr):
			t.Errorf("%s: InScope(...) = %v, want %v", c.name, err, c.wantErr)
		}
	}
}

// ★ THE PREFIX TRAP, TESTED BECAUSE THE CHEAP INSTRUMENT FAILS IT.
// strings.HasPrefix admits "/a/bc" as contained in "/a/b". filepath.Rel does
// not, and it is the instrument internal/tools' Ctx.resolve already uses — one
// containment question answered two ways is two answers that can disagree.
func TestContainmentIsNotAStringPrefix(t *testing.T) {
	resetMemoryRoots(t)
	a := subagentActor(t)

	for _, p := range []string{
		"/install/workspace/tasks/t1x/out.md", // sibling that shares a prefix
		"/install/workspace/tasks/t10",        // ditto, no separator
		"/install/knowledgeable/secret.md",    // the read list's trap
		"/install/workspace/tasks/t1/../t2/x", // climbs out after cleaning
		"/install/workspace/tasks/t1/../../x", // ditto, further
	} {
		if err := InScope(a, p, ModeRead); !errors.Is(err, ErrNotInScope) {
			t.Errorf("InScope(subagent, %q, ModeRead) = %v, want ErrNotInScope — a shared string prefix is not containment", p, err)
		}
	}

	// POSITIVE CONTROL: the paths that genuinely ARE beneath the same entries
	// are admitted, so the test above is not green because everything is
	// refused.
	for _, p := range []string{
		"/install/workspace/tasks/t1/out.md",
		"/install/workspace/tasks/t1/deep/er/still.md",
		"/install/workspace/tasks/t1/../t1/out.md",
	} {
		if err := InScope(a, p, ModeRead); err != nil {
			t.Errorf("InScope(subagent, %q, ModeRead) = %v, want nil", p, err)
		}
	}
}

// ---------------------------------------------------------------------------
// Rule ① — clause 14(e). "ONLY the main UUID … would have writing rights in
// those locations", and `only` is the predicate this actor parameter exists for.
// ---------------------------------------------------------------------------

func TestClause14eAdmitsOnlyTheSubstrateForWrites(t *testing.T) {
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory")
	RegisterMemoryRoot("/install/transcripts")

	const inRoot = "/install/memory/2026/09/02/s1/0001-note.md"

	// The substrate writes.
	if err := InScope(substrateActor(t), inRoot, ModeWrite); err != nil {
		t.Errorf("the substrate was refused a write under a memory root: %v", err)
	}
	// Nobody else does — and the refusal is 14(e)'s, not the scope rule's,
	// because 14(e) is checked FIRST so that its message names the root.
	for _, c := range []struct {
		name  string
		actor Actor
	}{
		{"subagent", subagentActor(t)},
		{"operator", operatorActor(t)},
	} {
		err := InScope(c.actor, inRoot, ModeWrite)
		if !errors.Is(err, ErrMemoryRootWrite) {
			t.Errorf("%s writing under a memory root: got %v, want ErrMemoryRootWrite", c.name, err)
		}
	}
}

// ⚠ 14(e) IS ABOUT WRITING RIGHTS AND NOTHING ELSE. A read under a memory root
// falls through to the actor's own Scope, which is where a read is decided.
// Extending the root rule to reads would be a rule no document states.
func TestClause14eDoesNotTouchReads(t *testing.T) {
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/knowledge")

	// The subagent's Scope names /install/knowledge as readable, and the root
	// rule must not override it.
	if err := InScope(subagentActor(t), "/install/knowledge/a/b.md", ModeRead); err != nil {
		t.Errorf("a READ under a memory root was refused: %v — 14(e) constrains writing rights", err)
	}
	// The same actor, same path, writing: refused, and by the root rule.
	if err := InScope(subagentActor(t), "/install/knowledge/a/b.md", ModeWrite); !errors.Is(err, ErrMemoryRootWrite) {
		t.Errorf("a WRITE under the same root: got %v, want ErrMemoryRootWrite", err)
	}
}

// The two rules are CONJUNCTIVE: passing 14(e) does not excuse an actor from
// its own Scope. The substrate passes both by being unbounded; this pins that
// an actor with a bounded scope must still satisfy it after 14(e) is silent.
func TestTheTwoRulesAreConjunctive(t *testing.T) {
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory")

	// Not under any root, so 14(e) is silent — and the Scope still refuses.
	if err := InScope(subagentActor(t), "/install/workspace/tasks/t2/x", ModeWrite); !errors.Is(err, ErrNotInScope) {
		t.Errorf("got %v, want ErrNotInScope — 14(e)'s silence is not a grant", err)
	}
}

// ★★ THE OVER-REACH, TESTED AS THE DEFECT IT IS RATHER THAN LEFT TO BE FOUND.
//
// A2 registers THREE roots at boot — Root.Memory(), Root.Transcripts() and
// Root.Tasks() — and Root.Tasks() is <install-root>/workspace/tasks, the PARENT
// of the one directory clause 12(b) permits a subagent to write. So the blanket
// 14(e) rule refuses a write that A2's own writer-class table permits.
//
// It cannot be repaired in this package: RegisterMemoryRoot takes one string
// and no kind, so once the three paths are through that door perm cannot tell
// the substrate-only roots from the task root. The over-firing direction was
// taken deliberately — a loud refusal at the boundary that names the root,
// rather than a subagent writing under memory/ with nothing observing it.
//
// ⚠ THIS TEST ASSERTS THE CURRENT BEHAVIOUR, NOT THE DESIRED ONE. It is the
// tripwire for whoever wires cmd/driverd: the day Root.Tasks() is registered,
// this is the test that says what breaks and why. See out/NOTES.md §4.
func TestRegisteringTheTASKSRootRefusesTheSubagentWriteClause12bPermits(t *testing.T) {
	resetMemoryRoots(t)

	// Boot, as A2 §3.3 specifies it: three calls, the third being Root.Tasks().
	RegisterMemoryRoot("/install/memory")
	RegisterMemoryRoot("/install/transcripts")
	RegisterMemoryRoot("/install/workspace/tasks")

	const ownTaskDir = "/install/workspace/tasks/t1/out.md"

	// POSITIVE CONTROL: with only the two substrate-only roots registered, the
	// same write is ADMITTED. That is what isolates the defect to the third
	// registration rather than to the subagent's scope.
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory")
	RegisterMemoryRoot("/install/transcripts")
	if err := InScope(subagentActor(t), ownTaskDir, ModeWrite); err != nil {
		t.Fatalf("with two roots the subagent's own task write was refused (%v) — the defect below is then NOT about Root.Tasks()", err)
	}

	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory")
	RegisterMemoryRoot("/install/transcripts")
	RegisterMemoryRoot("/install/workspace/tasks")

	err := InScope(subagentActor(t), ownTaskDir, ModeWrite)
	if !errors.Is(err, ErrMemoryRootWrite) {
		t.Fatalf("got %v; this test PINS the known over-reach and it has changed. If Root.Tasks() is no longer registered, or RegisterMemoryRoot now carries a kind, delete this test and say so in the record — do not just relax it", err)
	}
}

// ---------------------------------------------------------------------------
// The seam this activation does not cross.
// ---------------------------------------------------------------------------

// InScope NEVER TOUCHES THE DISK. Every case above runs against paths that do
// not exist, and this states it as a property rather than an accident: the
// symlink resolution belongs to internal/tools' Ctx.resolve (tools.go:122),
// which does it on the deepest existing ancestor before this function is
// reached. Doing it twice would put two answers where one belongs.
//
// ⚠ ITS COST, NAMED: hand InScope an unresolved path and a symlink pointing out
// of scope is admitted. That is the caller's resolution to perform, and the
// caller is where it is performed today.
func TestInScopeAnswersWithoutTouchingTheFilesystem(t *testing.T) {
	resetMemoryRoots(t)

	// A real directory, and a symlink inside the scope pointing outside it.
	// InScope must answer on the STRING — admitting the link's own path,
	// because resolving it is not this function's job.
	dir := t.TempDir()
	sc, err := NewScope([]string{dir}, []string{dir})
	if err != nil {
		t.Fatalf("scope: %v", err)
	}
	a, err := NewActor(ident.KindSubagent, ident.UUID{}, "sub1", RoleGeneric, sc)
	if err != nil {
		t.Fatalf("actor: %v", err)
	}

	if err := InScope(a, dir+"/link-to-etc/passwd", ModeRead); err != nil {
		t.Errorf("InScope refused a path under the scope root: %v — it must decide on the cleaned string, leaving symlink resolution to Ctx.resolve", err)
	}
}
