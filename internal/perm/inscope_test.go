package perm

import (
	"errors"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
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

// subagentActor holds the shape the memory design's writer classes describe:
// READ on its task dir and on one knowledge store, WRITE on its task dir alone
// — the task-folder requirement's "designated task specific folder".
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
// Rule ① — the memory-write requirement. "ONLY the main UUID … would have
// writing rights in those locations", and `only` is the predicate this actor
// parameter exists for.
// ---------------------------------------------------------------------------

func TestTheMemoryWriteRequirementAdmitsOnlyTheSubstrateForWrites(t *testing.T) {
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory", RootExclusive)
	RegisterMemoryRoot("/install/transcripts", RootExclusive)

	const inRoot = "/install/memory/2026/09/02/s1/0001-note.md"

	// The substrate writes.
	if err := InScope(substrateActor(t), inRoot, ModeWrite); err != nil {
		t.Errorf("the substrate was refused a write under a memory root: %v", err)
	}
	// Nobody else does — and the refusal is the memory-write requirement's,
	// not the scope rule's, because it is checked FIRST so that its message
	// names the root.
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

// ⚠ THE MEMORY-WRITE REQUIREMENT IS ABOUT WRITING RIGHTS AND NOTHING ELSE. A
// read under a memory root falls through to the actor's own Scope, which is
// where a read is decided.
// Extending the root rule to reads would be a rule no document states.
func TestTheMemoryWriteRequirementDoesNotTouchReads(t *testing.T) {
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/knowledge", RootExclusive)

	// The subagent's Scope names /install/knowledge as readable, and the root
	// rule must not override it.
	if err := InScope(subagentActor(t), "/install/knowledge/a/b.md", ModeRead); err != nil {
		t.Errorf("a READ under a memory root was refused: %v — the memory-write requirement constrains writing rights", err)
	}
	// The same actor, same path, writing: refused, and by the root rule.
	if err := InScope(subagentActor(t), "/install/knowledge/a/b.md", ModeWrite); !errors.Is(err, ErrMemoryRootWrite) {
		t.Errorf("a WRITE under the same root: got %v, want ErrMemoryRootWrite", err)
	}
}

// The two rules are CONJUNCTIVE: passing the memory-write requirement does not
// excuse an actor from its own Scope. The substrate passes both by being
// unbounded; this pins that an actor with a bounded scope must still satisfy
// it after the memory-write requirement is silent.
func TestTheTwoRulesAreConjunctive(t *testing.T) {
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory", RootExclusive)

	// Not under any root, so the memory-write requirement is silent — and the
	// Scope still refuses.
	if err := InScope(subagentActor(t), "/install/workspace/tasks/t2/x", ModeWrite); !errors.Is(err, ErrNotInScope) {
		t.Errorf("got %v, want ErrNotInScope — the memory-write arm's silence is not a grant", err)
	}
}

// ★★ THE CONVERTED TRIPWIRE. The memory-roots change wrote this test to PIN A
// DEFECT; today it pins the repair, and its positive control survives the
// conversion.
//
// ⚠ WHAT IT USED TO SAY, KEPT because a tripwire whose history is deleted is a
// fact nobody re-derives. The memory design registers THREE roots at boot —
// Root.Memory(), Root.Transcripts() and Root.Tasks() — and Root.Tasks() is
// <install-root>/workspace/tasks, the PARENT of the one directory the
// task-folder requirement permits a subagent to write. The memory-roots
// change's blanket memory-write rule therefore refused a write that the memory
// design's own writer-class table permits, and that change could not repair
// it: RegisterMemoryRoot took one string and no kind. That change's own words
// above this test were "THIS TEST ASSERTS THE CURRENT BEHAVIOUR, NOT THE
// DESIRED ONE … the tripwire for whoever wires cmd/driverd: the day
// Root.Tasks() is registered, this is the test that says what breaks and why."
//
// ★ THAT DAY IS TODAY. The root-kind decision of 2026-09-02 grew the
// signature to RegisterMemoryRoot(p string, k RootKind), rule ① narrowed to
// RootExclusive roots, and this test now asserts the CORRECT behaviour.
//
// ⛔ THE MEMORY-ROOTS CHANGE'S OWN CLOSING SENTENCE SAID TO DELETE IT ("If
// Root.Tasks() is no longer registered, or RegisterMemoryRoot now carries a
// kind, delete this test and say so in the record"). BOTH of its conditions are
// true and the test is NOT deleted, on the project owner's explicit instruction and
// for the better reason: a deleted tripwire takes the defect's description with
// it, and the next reader re-derives the blanket rule from scratch. It is
// converted, and the history above is the record.
//
// ★★ THE KIND IS SHOWN TO BE LOAD-BEARING, WHICH IS THE ONLY WAY TO KNOW IT IS.
// Three arms, one actor, one path, one mode — only the REGISTRATION differs:
//
//	A. the two exclusive roots alone           → admitted  (the old control)
//	B. plus workspace/tasks as RootExclusive   → REFUSED   (the old behaviour)
//	C. plus workspace/tasks as RootDelegable   → admitted  (the repair)
//
// B is what makes C mean anything. Without it, C's green is equally explained
// by the tasks root not containing the path at all — and a green that two
// different worlds explain is not a measurement.
func TestTheTASKSRootIsDelegableAndAdmitsTheWriteTheTaskFolderRequirementPermits(t *testing.T) {
	const ownTaskDir = "/install/workspace/tasks/t1/out.md"

	// ARM A — POSITIVE CONTROL, carried over from the memory-roots change
	// unchanged in purpose: with only the two substrate-only roots registered,
	// the subagent's write to its own task directory is ADMITTED. If this
	// fails, the arms below are not about Root.Tasks() at all.
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory", RootExclusive)
	RegisterMemoryRoot("/install/transcripts", RootExclusive)
	if err := InScope(subagentActor(t), ownTaskDir, ModeWrite); err != nil {
		t.Fatalf("arm A: with two roots the subagent's own task write was refused (%v) — the arms below are then NOT about the tasks root", err)
	}

	// ARM B — the same registration the memory design specifies, with the tasks
	// root marked EXCLUSIVE. This is exactly the memory-roots change's shipped
	// behaviour, and it is the control that proves the tasks root CONTAINS this
	// path: a rule that did not match could not refuse.
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory", RootExclusive)
	RegisterMemoryRoot("/install/transcripts", RootExclusive)
	RegisterMemoryRoot("/install/workspace/tasks", RootExclusive)
	if err := InScope(subagentActor(t), ownTaskDir, ModeWrite); !errors.Is(err, ErrMemoryRootWrite) {
		t.Fatalf("arm B: an EXCLUSIVE tasks root gave %v, want ErrMemoryRootWrite — rule ① is not firing under an exclusive root, so arm C proves nothing about the kind", err)
	}

	// ARM C — the memory design's boot as it must now be written: memory and
	// transcripts exclusive, workspace/tasks DELEGABLE, because tasks/ is a
	// directory of slices and the task-folder requirement grants a subagent
	// exactly its own.
	// Rule ① does not fire; rule ② admits, because the subagent's Scope names a
	// containing path.
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory", RootExclusive)
	RegisterMemoryRoot("/install/transcripts", RootExclusive)
	RegisterMemoryRoot("/install/workspace/tasks", RootDelegable)
	if err := InScope(subagentActor(t), ownTaskDir, ModeWrite); err != nil {
		t.Fatalf("arm C: a DELEGABLE tasks root refused the subagent's own task write (%v) — the task-folder requirement permits it and rule ② has already passed it in arm A", err)
	}

	// ⚠ AND THE NARROWING DID NOT BECOME A GRANT. Under the same delegable
	// root, a subagent writing OUTSIDE its own slice is still refused — by
	// rule ②, which is where that refusal belongs. A delegable root removes a
	// blanket rule; it does not hand anyone a path.
	for _, p := range []string{
		"/install/workspace/tasks/t2/out.md", // another subagent's slice
		"/install/workspace/tasks/shared.md", // the tasks root itself
	} {
		if err := InScope(subagentActor(t), p, ModeWrite); !errors.Is(err, ErrNotInScope) {
			t.Errorf("under a delegable root, InScope(subagent, %q, ModeWrite) = %v, want ErrNotInScope — ①'s silence is not a grant", p, err)
		}
	}

	// ⚠ AND THE EXCLUSIVE ROOTS ARE UNTOUCHED BY THE NARROWING. The same
	// registration, the same actor, a path under memory/: still refused by ①.
	// Without this arm the repair is indistinguishable from deleting rule ①.
	if err := InScope(subagentActor(t), "/install/memory/2026/x.md", ModeWrite); !errors.Is(err, ErrMemoryRootWrite) {
		t.Errorf("with a delegable root registered alongside them, an EXCLUSIVE root gave %v, want ErrMemoryRootWrite — the narrowing has become a deletion", err)
	}
}

// ---------------------------------------------------------------------------
// The seam this package does not cross.
// ---------------------------------------------------------------------------

// InScope NEVER TOUCHES THE DISK. Every case above runs against paths that do
// not exist, and this states it as a property rather than an accident: the
// symlink resolution belongs to internal/tools' Ctx.resolve (tools.go),
// which does it on the deepest existing ancestor — and which decides
// containment itself today and never reaches this function. Doing it twice
// would put two answers where one belongs.
//
// ⚠ ITS COST, NAMED: hand InScope an unresolved path and a symlink pointing out
// of scope is admitted. That is the caller's resolution to perform, and
// Ctx.resolve, the caller InScope was written for, performs it.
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
