package perm

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// ⛔⛔ THIS FILE IS THE SIX CASES `RegisterMemoryRoot`'s SIGNATURE CANNOT STATE.
//
// `func RegisterMemoryRoot(p string, k RootKind)` returns nothing, and its
// stated contract is "called once, at daemon boot, before the first window
// opens". NEITHER "once" NOR "at boot" IS EXPRESSIBLE IN THAT SIGNATURE — so
// each is a decision taken in the body and pinned here. A decision with no test
// is a guess that the next reader will re-take differently.
//
// ⚠ THE SIGNATURE GREW ON 2026-09-02 (the root-kind decision; see rootkind.go)
// and the growth ADDED CASES rather than replacing them: ⑤ an invalid kind, and
// ⑥ the same path registered twice with two DIFFERENT kinds — which case ①'s "a
// set absorbs a repeat" does not cover, because that is not a repeat.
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
// CASE ① — the same path twice. The memory design's boot-registration rule: "a
// no-op or a panic, never a duplicate." DECIDED: no-op.
// ---------------------------------------------------------------------------

func TestRegisteringTheSamePathTwiceIsANoOp(t *testing.T) {
	resetMemoryRoots(t)

	RegisterMemoryRoot("/install/memory", RootExclusive)
	// POSITIVE CONTROL: the first registration must have LANDED, or the
	// "unchanged" assertion below is comparing two empty sets and would be
	// green over a registrar that does nothing at all.
	if got := MemoryRoots(); len(got) != 1 {
		t.Fatalf("the first registration did not land: MemoryRoots() = %v", got)
	}

	RegisterMemoryRoot("/install/memory", RootExclusive)

	want := []string{"/install/memory"}
	if got := MemoryRoots(); !reflect.DeepEqual(got, want) {
		t.Errorf("MemoryRoots() = %v, want %v — a second registration of the same path must never produce a duplicate (the memory design's boot-registration rule)", got, want)
	}
}

// ★ AND THE FORM OF "THE SAME PATH" THAT A NAIVE == WOULD MISS. "/a/b/" and
// "/a/b" name one directory. Without cleaning before the comparison they
// register as TWO boundaries over ONE place, and the boot-registration rule's
// own arm — the set equals {Memory, Transcripts, Tasks} and its length is 3 —
// reads 4 against an expectation of 3, which is the duplicate the no-op exists
// to absorb.
func TestTheDuplicateCheckIsOnTheCLEANEDPath(t *testing.T) {
	for _, spelling := range []string{
		"/install/memory/",
		"/install/memory/.",
		"/install/./memory",
		"/install/transcripts/../memory",
	} {
		resetMemoryRoots(t)
		RegisterMemoryRoot("/install/memory", RootExclusive)
		RegisterMemoryRoot(spelling, RootExclusive)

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
// InScope refuses every path that is not absolute. It is not a fence that is
// sometimes wrong; it is a fence that is wrong for every path, forever — the
// contract's "permission boundary pointed at nothing", exactly.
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
		msg := mustPanic(t, "RegisterMemoryRoot("+strconvQuote(bad)+")", func() { RegisterMemoryRoot(bad, RootExclusive) })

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
// the mkdir, in cmd/driverd — the other side of a seam this package does not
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

	RegisterMemoryRoot(missing, RootExclusive)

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
	RegisterMemoryRoot("/install/memory", RootExclusive)

	// The first permission question. This is the event that seals the set.
	if err := InScope(substrateActor(t), "/install/memory/2026/x.md", ModeWrite); err != nil {
		t.Fatalf("the sealing call itself failed: %v — the seal must be reached by an ordinary answer, not by an error path", err)
	}

	msg := mustPanic(t, "a registration after the first InScope", func() { RegisterMemoryRoot("/install/transcripts", RootExclusive) })
	if !strings.Contains(msg, ErrRootsSealed.Error()) {
		t.Errorf("the panic was %q; it must name %q", msg, ErrRootsSealed)
	}
	if got := MemoryRoots(); !reflect.DeepEqual(got, []string{"/install/memory"}) {
		t.Errorf("MemoryRoots() = %v — the late root must not have landed", got)
	}
}

// The other side of the same decision, and it is why the seal is on InScope and
// not on MemoryRoots: reading the set is not USING it as a boundary, and the
// memory design's boot-registration probe (`len(perm.MemoryRoots()) == 3`) is
// exactly such a reader. A seal that fired on reads would make the observer
// change the thing observed.
func TestReadingTheRootsDoesNotSealThem(t *testing.T) {
	resetMemoryRoots(t)

	RegisterMemoryRoot("/install/memory", RootExclusive)
	_ = MemoryRoots()
	_ = MemoryRoots()

	// POSITIVE CONTROL that the seal exists at all: this same sequence with an
	// InScope in the middle panics (asserted in the test above), so a green
	// here is a statement about MemoryRoots and not about a missing seal.
	RegisterMemoryRoot("/install/transcripts", RootExclusive)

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

	// The three the memory design registers at boot, in its own order — memory,
	// transcripts, tasks. Spelled as literals here BECAUSE internal/memory must
	// not be imported: the shape is what is under test, not the geography.
	want := []string{"/install/memory", "/install/transcripts", "/install/workspace/tasks"}
	kinds := []RootKind{RootExclusive, RootExclusive, RootDelegable}
	for i, p := range want {
		RegisterMemoryRoot(p, kinds[i])
	}
	if got := MemoryRoots(); !reflect.DeepEqual(got, want) {
		t.Errorf("MemoryRoots() = %v, want %v", got, want)
	}
}

// The registry hands out a COPY, for the reason Scope.Read does: a caller that
// could mutate the returned slice could move a boundary the registrar validated.
func TestMemoryRootsCannotBeWidenedThroughTheSliceItReturns(t *testing.T) {
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory", RootExclusive)

	got := MemoryRoots()
	got[0] = "/"

	if again := MemoryRoots(); !reflect.DeepEqual(again, []string{"/install/memory"}) {
		t.Errorf("MemoryRoots() = %v after a caller mutated a previous result — the registry handed out its own storage", again)
	}
}

// ★ THE SAME COPY DISCIPLINE ON THE INTERNAL SIDE, AND IT IS HERE BECAUSE A
// MUTANT SURVIVED WITHOUT IT. seal() is InScope's own read of the registry;
// making it return the registry's storage (`return in`) compiled and changed no
// verdict, because nothing in the package mutates what seal hands back —
// exactly the shape of the memory-roots change's mutant on filepath.Clean. The
// difference is that this one is cheap to fence rather than merely annotate:
// the property "the registry never hands out its own storage" is the same one
// MemoryRoots is tested for, and a rule enforced on one door and not the other
// is a rule nobody can rely on.
func TestSealHandsOutACopyOfTheRegistryToo(t *testing.T) {
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory", RootExclusive)

	got := seal()
	// POSITIVE CONTROL: seal must have RETURNED something, or the mutation
	// below is performed on an empty slice and proves nothing.
	if len(got) != 1 {
		t.Fatalf("seal() = %v, want one root", got)
	}
	got[0].path = "/"
	got[0].kind = RootDelegable

	if paths := MemoryRoots(); !reflect.DeepEqual(paths, []string{"/install/memory"}) {
		t.Errorf("MemoryRoots() = %v after a caller mutated seal's result — seal handed out the registry's own storage", paths)
	}
	if kind, ok := MemoryRootKind("/install/memory"); !ok || kind != RootExclusive {
		t.Errorf("MemoryRootKind = (%v, %v) after a caller mutated seal's result; want (RootExclusive, true)", kind, ok)
	}
}

// ⚠ AN EMPTY REGISTRY, PINNED AS A FACT RATHER THAN LEFT AS A SURPRISE.
// Until something calls RegisterMemoryRoot, the memory-write arm of InScope
// refuses NOTHING. In the daemon it is live: cmd/driverd's boot registers the
// three roots (prepareMemoryRoots), and
// TestBootRegistersTheThreeMemoryRootsWithTheirKinds asks InScope under each.
// This test resets the registry first, so it pins the empty case, and it did
// not change when the boot wiring landed.
func TestAnEmptyRegistryRefusesNothingUnderTheMemoryWriteRequirement(t *testing.T) {
	resetMemoryRoots(t)

	if got := MemoryRoots(); len(got) != 0 {
		t.Fatalf("MemoryRoots() = %v at reset; the fixture is wrong", got)
	}
	// A subagent writing at a path that WOULD be under a memory root, with no
	// root registered. The memory-write arm cannot fire; only the actor's own
	// Scope answers, and it refuses for a different reason with a different
	// error.
	err := InScope(subagentActor(t), "/install/memory/2026/x.md", ModeWrite)
	if errors.Is(err, ErrMemoryRootWrite) {
		t.Errorf("InScope refused with %v over an EMPTY root set — the memory-write arm must have nothing to fire on", err)
	}
	if !errors.Is(err, ErrNotInScope) {
		t.Errorf("InScope = %v, want ErrNotInScope — with no roots registered the actor's own Scope is the only fence left", err)
	}
}

// ---------------------------------------------------------------------------
// CASE ⑤ — an UNSET or OUT-OF-RANGE kind. DECIDED: panic. (The root-kind
// decision of 2026-09-02.)
// ---------------------------------------------------------------------------

// ⛔ THE ZERO RootKind IS A REFUSAL, AND THE REASON IS THAT THERE IS NO SAFE
// DIRECTION TO DEFAULT IN — which is a stronger reason than the house form.
//
// Defaulting to RootExclusive re-creates exactly the over-reach the root-kind
// decision exists to close: a subagent locked out of its own task directory, at
// the one call site that decision is about. Defaulting to RootDelegable opens
// memory/ and transcripts/ to every actor whose own Scope names a containing
// path. Two wrong answers is the condition under which a refusal is the only
// right one, and it is why ident.Kind's "zero value is INVALID; constructors
// reject it" is matched here rather than merely imitated.
func TestRegisteringWithAnInvalidRootKindPanics(t *testing.T) {
	for _, bad := range []RootKind{RootUnset, rootKindMax, rootKindMax + 7} {
		resetMemoryRoots(t)
		msg := mustPanic(t, "RegisterMemoryRoot(_, "+bad.String()+")", func() {
			RegisterMemoryRoot("/install/memory", bad)
		})

		if !strings.Contains(msg, ErrRootKindInvalid.Error()) {
			t.Errorf("the panic for %v was %q; it must name %q so the operator reads the RULE and not just the value", bad, msg, ErrRootKindInvalid)
		}
		// And nothing was accepted on the way past the refusal.
		if got := MemoryRoots(); len(got) != 0 {
			t.Errorf("after the refusal of kind %v, MemoryRoots() = %v — a refused root must not be half-registered", bad, got)
		}
	}

	// POSITIVE CONTROL: the SAME path with a VALID kind lands. Without it, the
	// loop above is equally explained by a registrar that accepts nothing.
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory", RootExclusive)
	if got := MemoryRoots(); len(got) != 1 {
		t.Fatalf("MemoryRoots() = %v with a valid kind — the refusals above are not about the kind", got)
	}
}

// ---------------------------------------------------------------------------
// CASE ⑥ — the same path, TWO DIFFERENT kinds. DECIDED: panic.
// ---------------------------------------------------------------------------

// ★★ THIS CASE DID NOT EXIST BEFORE THE SECOND PARAMETER, AND NO CONTRACT
// NAMED IT. Case ① rules that a duplicate is a no-op because "registration is a
// SET and a set absorbs a repeat". ("/a", RootExclusive) and ("/a",
// RootDelegable) are not a repeat: they are two different registrations
// colliding on one key, and exactly one of them is wrong.
//
// ⛔ ABSORBING THE SECOND SILENTLY IS THE FAILURE. It would make the surviving
// permission boundary a function of REGISTRATION ORDER — a boot that produces a
// plausible fence which is silently the wrong one, which is the same shape this
// file already refuses filepath.Abs for. The memory design's boot-registration
// rule permits "a no-op or a panic, never a duplicate", so the panic is inside
// its ruling; and that rule's own probe re-registers a path with the same kind,
// which is still the no-op.
func TestRegisteringOnePathWithTwoDifferentKindsPanics(t *testing.T) {
	for _, c := range []struct{ first, second RootKind }{
		{RootExclusive, RootDelegable},
		{RootDelegable, RootExclusive},
	} {
		resetMemoryRoots(t)
		RegisterMemoryRoot("/install/workspace/tasks", c.first)

		msg := mustPanic(t, "a second registration with a different kind", func() {
			RegisterMemoryRoot("/install/workspace/tasks", c.second)
		})
		if !strings.Contains(msg, ErrRootKindConflict.Error()) {
			t.Errorf("%v then %v: the panic was %q; it must name %q", c.first, c.second, msg, ErrRootKindConflict)
		}
		// The first registration stands, and the second did not land beside it.
		if got, ok := MemoryRootKind("/install/workspace/tasks"); !ok || got != c.first {
			t.Errorf("after the conflict, the root reads (%v, %v); the first registration must be untouched", got, ok)
		}
		if got := MemoryRoots(); len(got) != 1 {
			t.Errorf("after the conflict, MemoryRoots() = %v — the refused registration must not have appended", got)
		}
	}

	// ★ THE OTHER HALF OF THE RULE, AND THE POSITIVE CONTROL FOR ① UNDER THE
	// NEW SIGNATURE: the same path with the SAME kind is still the no-op, on
	// the CLEANED path. Without this arm the panic above would be equally
	// explained by a registrar that panics on every second registration, and
	// the memory design's boot-registration rule would then need a recover
	// around its own probe.
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory", RootExclusive)
	RegisterMemoryRoot("/install/memory/", RootExclusive)
	if got := MemoryRoots(); !reflect.DeepEqual(got, []string{"/install/memory"}) {
		t.Errorf("MemoryRoots() = %v; the same path with the same kind is still a no-op (the memory design's boot-registration rule)", got)
	}
}

// ---------------------------------------------------------------------------
// MemoryRoots keeps its []string, and MemoryRootKind is where the kind lives
// ---------------------------------------------------------------------------

// ⚠ THE TYPE OF MemoryRoots IS PINNED HERE AS A DECISION, not left to be read
// off the signature. The memory design's boot-registration probe is
// `len(perm.MemoryRoots()) == 3` and "the set equals {Root.Memory(),
// Root.Transcripts(), Root.Tasks()}" — three strings, in a frozen spec. The
// root-kind decision grew ONE signature and named it, and it was not this one.
// A caller that needs a kind asks MemoryRootKind.
func TestMemoryRootsStillReturnsPathsAndTheBootRegistrationProbeStillRuns(t *testing.T) {
	resetMemoryRoots(t)

	// The memory design's boot, as it must now be written.
	RegisterMemoryRoot("/install/memory", RootExclusive)
	RegisterMemoryRoot("/install/transcripts", RootExclusive)
	RegisterMemoryRoot("/install/workspace/tasks", RootDelegable)

	// The boot-registration probe, run verbatim against the grown registrar.
	want := []string{"/install/memory", "/install/transcripts", "/install/workspace/tasks"}
	if got := MemoryRoots(); !reflect.DeepEqual(got, want) {
		t.Errorf("MemoryRoots() = %v, want %v — the memory design's boot-registration rule compares three STRINGS and its probe must still run", got, want)
	}

	// The static type, asserted where a change to it fails at COMPILE time in
	// this package rather than in cmd/driverd, its caller.
	var fn func() []string = MemoryRoots
	if fn == nil {
		t.Fatal("unreachable; the assignment above is the assertion")
	}
}

// ★ WHERE A CALLER LEARNS A ROOT'S KIND, and why the second result is the point
// rather than a Go habit.
//
// The alternative shape — MemoryRootsOfKind(k) []string — returns an EMPTY
// SLICE both when no root carries that kind and when nothing is registered at
// all. A caller sweeping "every exclusive root refuses a subagent write" would
// then read green over an unbooted registry: this project's own named failure,
// and the reason the identity design's substrate-only rule already carries "the
// test MUST fail when len(MemoryRoots()) == 0". A (kind, ok) pair cannot be
// silently empty.
func TestMemoryRootKindAnswersPerRootAndSaysWhenItIsNotOne(t *testing.T) {
	resetMemoryRoots(t)
	RegisterMemoryRoot("/install/memory", RootExclusive)
	RegisterMemoryRoot("/install/workspace/tasks", RootDelegable)

	for _, c := range []struct {
		path     string
		wantKind RootKind
		wantOK   bool
		why      string
	}{
		{"/install/memory", RootExclusive, true, "a registered exclusive root"},
		{"/install/workspace/tasks", RootDelegable, true, "a registered delegable root"},
		{"/install/memory/", RootExclusive, true, "the same root, spelled with a trailing separator"},
		{"/install/./memory", RootExclusive, true, "the same root, uncleaned"},
		{"/install/memory/2026/x.md", RootUnset, false, "a path BENEATH a root is not a root — containment is InScope's question"},
		{"/install/transcripts", RootUnset, false, "never registered"},
		{"install/memory", RootUnset, false, "relative: it can be no root, since every root is absolute"},
		{"", RootUnset, false, "empty"},
	} {
		gotKind, gotOK := MemoryRootKind(c.path)
		if gotKind != c.wantKind || gotOK != c.wantOK {
			t.Errorf("MemoryRootKind(%q) = (%v, %v), want (%v, %v) — %s", c.path, gotKind, gotOK, c.wantKind, c.wantOK, c.why)
		}
	}

	// ⚠ AND IT DOES NOT SEAL, for the reason MemoryRoots does not: reading the
	// set is not USING it as a boundary. A seal here would make the check of
	// the identity design's substrate-only rule — which must ask each root's
	// kind — close registration by asking.
	RegisterMemoryRoot("/install/transcripts", RootExclusive)
	if got := MemoryRoots(); len(got) != 3 {
		t.Errorf("MemoryRoots() = %v after a MemoryRootKind read; asking a root's kind must not close registration", got)
	}
}

// ⚠ THE EMPTY REGISTRY, ON THE KIND AXIS TOO. A zero denominator is RED, and
// this pins that MemoryRootKind cannot be mistaken for an answer when there is
// no population to answer about.
func TestMemoryRootKindOverAnEmptyRegistry(t *testing.T) {
	resetMemoryRoots(t)
	if got := MemoryRoots(); len(got) != 0 {
		t.Fatalf("MemoryRoots() = %v at reset; the fixture is wrong", got)
	}
	if kind, ok := MemoryRootKind("/install/memory"); ok || kind != RootUnset {
		t.Errorf("MemoryRootKind over an empty registry = (%v, %v), want (RootUnset, false)", kind, ok)
	}
}

// strconvQuote keeps the panic-name message readable without pulling strconv in
// for one call.
func strconvQuote(s string) string { return `"` + s + `"` }
