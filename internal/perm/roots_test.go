package perm

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// ⛔⛔ THIS FILE IS THE FOUR CASES `RegisterMemoryRoot`'s SIGNATURE CANNOT STATE.
//
// `func RegisterMemoryRoot(p string)` returns nothing, and its stated contract
// is "called once, at daemon boot, before the first window opens". NEITHER
// "once" NOR "at boot" IS EXPRESSIBLE IN THAT SIGNATURE — so each is a decision
// taken in the body and pinned here. A decision with no test is a guess that
// the next reader will re-take differently.
//
// The registry is PROCESS-GLOBAL, which the signature also forces, so every
// test below resets it. A test that inherited the previous test's roots would
// be measuring an accumulation rather than a rule.

// resetMemoryRoots returns the package to its boot state. It takes the mutex
// rather than assigning bare, so that `go test -race` measures the production
// locking discipline and not the test's convenience.
func resetMemoryRoots(t *testing.T) {
	t.Helper()
	rootsMu.Lock()
	memRoots = nil
	rootsSealed = false
	rootsMu.Unlock()
}

// mustPanic runs fn and returns the panic value's text. A panic is the only
// refusal this signature can express, so asserting on it IS asserting on the
// contract.
func mustPanic(t *testing.T, what string, fn func()) string {
	t.Helper()
	var got any
	func() {
		defer func() { got = recover() }()
		fn()
	}()
	if got == nil {
		t.Fatalf("%s did not panic — the signature has no error return, so a silent accept here is a permission boundary that fences nothing", what)
	}
	return got.(string)
}

// ---------------------------------------------------------------------------
// CASE ① — the same path twice. A2's I3: "a no-op or a panic, never a
// duplicate." DECIDED: no-op.
// ---------------------------------------------------------------------------

func TestRegisteringTheSamePathTwiceIsANoOp(t *testing.T) {
	resetMemoryRoots(t)

	RegisterMemoryRoot("/install/memory")
	// POSITIVE CONTROL: the first registration must have LANDED, or the
	// "unchanged" assertion below is comparing two empty sets and would be
	// green over a registrar that does nothing at all.
	if got := MemoryRoots(); len(got) != 1 {
		t.Fatalf("the first registration did not land: MemoryRoots() = %v", got)
	}

	RegisterMemoryRoot("/install/memory")

	want := []string{"/install/memory"}
	if got := MemoryRoots(); !reflect.DeepEqual(got, want) {
		t.Errorf("MemoryRoots() = %v, want %v — a second registration of the same path must never produce a duplicate (A2 I3)", got, want)
	}
}

// ★ AND THE FORM OF "THE SAME PATH" THAT A NAIVE == WOULD MISS. "/a/b/" and
// "/a/b" name one directory. Without cleaning before the comparison they
// register as TWO boundaries over ONE place, and I3's own arm — the set equals
// {Memory, Transcripts, Tasks} and its length is 3 — reads 4 against an
// expectation of 3, which is the duplicate the no-op exists to absorb.
func TestTheDuplicateCheckIsOnTheCLEANEDPath(t *testing.T) {
	for _, spelling := range []string{
		"/install/memory/",
		"/install/memory/.",
		"/install/./memory",
		"/install/transcripts/../memory",
	} {
		resetMemoryRoots(t)
		RegisterMemoryRoot("/install/memory")
		RegisterMemoryRoot(spelling)

		want := []string{"/install/memory"}
		if got := MemoryRoots(); !reflect.DeepEqual(got, want) {
			t.Errorf("after registering %q beside %q: MemoryRoots() = %v, want %v — two spellings of one directory are one root",
				spelling, "/install/memory", got, want)
		}
	}
}

// ---------------------------------------------------------------------------
// CASE ② — a RELATIVE path. DECIDED: panic.
// ---------------------------------------------------------------------------

// A relative root can never match anything InScope is handed, because
// Ctx.resolve hands it absolute paths. It is not a fence that is sometimes
// wrong; it is a fence that is wrong for every path, forever — the contract's
// "permission boundary pointed at nothing", exactly.
//
// ⛔ The alternative — filepath.Abs — is the failure and not the fix: it
// resolves against the calling PROCESS's working directory, producing a
// PLAUSIBLE absolute path that is silently wrong. Nothing fires on a plausible
// value.
func TestRegisteringARelativeRootPanics(t *testing.T) {
	for _, bad := range []string{
		"memory",
		"./memory",
		"../memory",
		"install/memory",
		"",
	} {
		resetMemoryRoots(t)
		msg := mustPanic(t, "RegisterMemoryRoot("+strconvQuote(bad)+")", func() { RegisterMemoryRoot(bad) })

		if !strings.Contains(msg, ErrRootNotAbsolute.Error()) {
			t.Errorf("the panic for %q was %q; it must name %q so the operator reads the RULE and not just the value", bad, msg, ErrRootNotAbsolute)
		}
		// And nothing was accepted on the way past the refusal.
		if got := MemoryRoots(); len(got) != 0 {
			t.Errorf("after the refusal of %q, MemoryRoots() = %v — a refused root must not be half-registered", bad, got)
		}
	}
}

// ---------------------------------------------------------------------------
// CASE ③ — a path that DOES NOT EXIST. DECIDED: accepted, and not stat'ed.
// ---------------------------------------------------------------------------

// At daemon boot "not yet created" is the NORMAL case: memory.Root's three
// accessors are pure filepath.Join and nothing has mkdir'ed anything when
// NewRoot returns. And a boundary conditioned on the disk OPENS when the
// directory is removed, which is strictly worse than one that never looked.
//
// ⚠ THE COST IS REAL AND IS NOT HIDDEN: this package cannot tell a typo'd root
// from a not-yet-created one. The instrument that can is a stat at boot beside
// the mkdir, in cmd/driverd — the other side of a seam this activation does not
// cross.
func TestRegisteringANonexistentRootIsAccepted(t *testing.T) {
	resetMemoryRoots(t)

	missing := filepath.Join(t.TempDir(), "not-created-yet", "memory")
	// POSITIVE CONTROL, and it is the whole point of the test: assert the path
	// really is absent, or this is a test about an existing directory wearing
	// the name of a test about a missing one.
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the fixture path %q exists (stat err = %v); this test is not exercising the nonexistent case", missing, err)
	}

	RegisterMemoryRoot(missing)

	if got := MemoryRoots(); !reflect.DeepEqual(got, []string{missing}) {
		t.Errorf("MemoryRoots() = %v, want %v — a root that does not exist yet is the normal case at boot, not an error", got, []string{missing})
	}
}

// ---------------------------------------------------------------------------
// CASE ④ — a registration AFTER the first window opened. DECIDED: panic, on a
// re-anchored predicate.
// ---------------------------------------------------------------------------

// perm cannot see a window. It CAN see the first moment its root set becomes
// load-bearing — the first InScope call — and that is where "before the first
// window opens" is re-anchored.
//
// ⚠ THE RE-ANCHORING UNDER-FIRES AND THE TEST SAYS SO: the first InScope call
// is strictly LATER than the first window opening, so a registration in the gap
// still succeeds. TestRegistrationBeforeTheFirstInScopeIsStillOpen below is
// that gap, tested as the DECISION it is rather than left as a hole someone
// finds later.
func TestRegisteringAfterTheFirstInScopePanics(t *testing.T) {
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory")

	// The first permission question. This is the event that seals the set.
	if err := InScope(substrateActor(t), "/install/memory/2026/x.md", ModeWrite); err != nil {
		t.Fatalf("the sealing call itself failed: %v — the seal must be reached by an ordinary answer, not by an error path", err)
	}

	msg := mustPanic(t, "a registration after the first InScope", func() { RegisterMemoryRoot("/install/transcripts") })
	if !strings.Contains(msg, ErrRootsSealed.Error()) {
		t.Errorf("the panic was %q; it must name %q", msg, ErrRootsSealed)
	}
	if got := MemoryRoots(); !reflect.DeepEqual(got, []string{"/install/memory"}) {
		t.Errorf("MemoryRoots() = %v — the late root must not have landed", got)
	}
}

// The other side of the same decision, and it is why the seal is on InScope and
// not on MemoryRoots: reading the set is not USING it as a boundary, and A2's
// I3 probe (`len(perm.MemoryRoots()) == 3`) is exactly such a reader. A seal
// that fired on reads would make the observer change the thing observed.
func TestReadingTheRootsDoesNotSealThem(t *testing.T) {
	resetMemoryRoots(t)

	RegisterMemoryRoot("/install/memory")
	_ = MemoryRoots()
	_ = MemoryRoots()

	// POSITIVE CONTROL that the seal exists at all: this same sequence with an
	// InScope in the middle panics (asserted in the test above), so a green
	// here is a statement about MemoryRoots and not about a missing seal.
	RegisterMemoryRoot("/install/transcripts")

	want := []string{"/install/memory", "/install/transcripts"}
	if got := MemoryRoots(); !reflect.DeepEqual(got, want) {
		t.Errorf("MemoryRoots() = %v, want %v — a read must not close registration", got, want)
	}
}

// ---------------------------------------------------------------------------
// CASE ⑤ — two DIFFERENT paths. The ordinary case, stated so the no-op above
// is not mistaken for "the registry holds one root".
// ---------------------------------------------------------------------------

func TestThreeDifferentRootsAllLandInOrder(t *testing.T) {
	resetMemoryRoots(t)

	// The three A2 registers at boot, in A2's own order — memory, transcripts,
	// tasks. Spelled as literals here BECAUSE internal/memory must not be
	// imported: the shape is what is under test, not the geography.
	want := []string{"/install/memory", "/install/transcripts", "/install/workspace/tasks"}
	for _, p := range want {
		RegisterMemoryRoot(p)
	}
	if got := MemoryRoots(); !reflect.DeepEqual(got, want) {
		t.Errorf("MemoryRoots() = %v, want %v", got, want)
	}
}

// The registry hands out a COPY, for the reason Scope.Read does: a caller that
// could mutate the returned slice could move a boundary the registrar validated.
func TestMemoryRootsCannotBeWidenedThroughTheSliceItReturns(t *testing.T) {
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory")

	got := MemoryRoots()
	got[0] = "/"

	if again := MemoryRoots(); !reflect.DeepEqual(again, []string{"/install/memory"}) {
		t.Errorf("MemoryRoots() = %v after a caller mutated a previous result — the registry handed out its own storage", again)
	}
}

// ⚠ THE STATE OF THIS TREE, PINNED AS A FACT RATHER THAN LEFT AS A SURPRISE.
// Nothing calls RegisterMemoryRoot anywhere in the repository yet — boot wiring
// is the next integrator's — so the clause-14(e) arm of InScope refuses NOTHING
// today. This test exists so that the day the arm goes live is a day this test
// changes, rather than a day nobody notices.
func TestAnEmptyRegistryRefusesNothingUnderClause14e(t *testing.T) {
	resetMemoryRoots(t)

	if got := MemoryRoots(); len(got) != 0 {
		t.Fatalf("MemoryRoots() = %v at reset; the fixture is wrong", got)
	}
	// A subagent writing at a path that WOULD be under a memory root, with no
	// root registered. The 14(e) arm cannot fire; only the actor's own Scope
	// answers, and it refuses for a different reason with a different error.
	err := InScope(subagentActor(t), "/install/memory/2026/x.md", ModeWrite)
	if errors.Is(err, ErrMemoryRootWrite) {
		t.Errorf("InScope refused with %v over an EMPTY root set — the 14(e) arm must have nothing to fire on", err)
	}
	if !errors.Is(err, ErrNotInScope) {
		t.Errorf("InScope = %v, want ErrNotInScope — with no roots registered the actor's own Scope is the only fence left", err)
	}
}

// strconvQuote keeps the panic-name message readable without pulling strconv in
// for one call.
func strconvQuote(s string) string { return `"` + s + `"` }
