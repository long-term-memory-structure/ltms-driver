package perm

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
)

// The memory-root registry: A2's INPUT to this package. A2 decides WHERE the
// memory lives; this package decides WHO MAY WRITE THERE. The seam was written
// into capability.go:21 before either side of it existed — "WHERE the memory
// lives is A2's; the predicate is ours" — and this file is our half of it.
//
// ⚠ IT IS PROCESS-GLOBAL STATE IN A PACKAGE THAT OTHERWISE HAS NONE, and that
// is a consequence of the signature rather than a choice: RegisterMemoryRoot
// takes a path and returns nothing, so there is no handle for it to live on.
// The mutex is therefore not optional — `go test -race` is an acceptance item
// and the daemon registers on one goroutine and reads on many.
var (
	rootsMu sync.RWMutex

	// memRoots holds the CLEANED, absolute roots in registration order.
	memRoots []string

	// rootsSealed records that the set has been USED — see seal below.
	rootsSealed bool
)

// The registrar's named refusals. They are panic values rather than errors for
// one reason and it is the signature: `func RegisterMemoryRoot(p string)` has
// no error return, so a refusal has exactly one form available.
//
// ⚠ THAT IS NOT A COMPLAINT ABOUT THE SIGNATURE. The call site is cmd/driverd
// at daemon boot, before the first window opens, on the main goroutine. A
// permission boundary that is malformed at boot SHOULD stop the daemon: it will
// otherwise run with a fence that matches nothing, and a fence that matches
// nothing is indistinguishable, from inside, from a fence that is being
// honoured.
var (
	// ErrRootNotAbsolute is the relative-path (and empty-path) refusal.
	//
	// ★ A relative root can never match. InScope is handed absolute,
	// symlink-resolved paths by internal/tools' Ctx.resolve, and a relative
	// root compared against an absolute path is not "sometimes wrong" — it is
	// never right, for every path, forever. It is a permission boundary
	// pointed at nothing.
	//
	// ⛔ filepath.Abs was CONSIDERED AND REJECTED as the repair. It resolves
	// against the calling PROCESS's working directory, which is not a fact
	// about the install root, and it would turn a malformed root into a
	// PLAUSIBLE absolute one that is silently wrong. A plausible wrong value
	// is precisely the shape nothing fires on.
	ErrRootNotAbsolute = errors.New("perm: a memory root must be an absolute path")

	// ErrRootsSealed is the late-registration refusal. See seal.
	ErrRootsSealed = errors.New("perm: a memory root was registered after the first permission question was answered")
)

// RegisterMemoryRoot adds one memory root. **A2 calls it exactly three times,
// at daemon boot, before the first window opens** — with Root.Memory(),
// Root.Transcripts() and Root.Tasks().
//
// ⚠⚠ NEITHER "ONCE" NOR "AT BOOT" IS EXPRESSIBLE IN THIS SIGNATURE, and the
// four cases below are what that costs. Each is a decision, not a discovery.
//
// ① A SECOND REGISTRATION OF THE SAME PATH IS A NO-OP. A2's I3 permits a no-op
// or a panic and requires only "never a duplicate". No-op, for three reasons:
// registration is a SET and a set absorbs a repeat; a panic would turn a
// harmless re-entrant boot into a daemon that will not start; and — the
// deciding one — a no-op leaves the duplicate case OBSERVABLE, so I3's own
// arm (`len(MemoryRoots()) == 3` and the set equals the three roots) still
// runs, where a panic would force I3 to wrap its own probe in a recover.
//
// ★ The path is filepath.Clean'ed BEFORE the comparison, so "/a/b/" and "/a/b"
// are one root and not two. Without that, two registrations of one directory
// produce two boundaries over it and I3's count reads 4 against an expectation
// of 3 — a duplicate that the no-op was supposed to have absorbed.
//
// ② A RELATIVE OR EMPTY PATH PANICS. See ErrRootNotAbsolute.
//
// ③ A PATH THAT DOES NOT EXIST IS ACCEPTED, AND NOTHING HERE STATS IT. At
// daemon boot "not yet created" is the NORMAL case: memory.Root's three
// accessors are pure filepath.Join, and nothing has mkdir'ed anything when
// NewRoot returns. And a boundary conditioned on the disk is a boundary that
// OPENS when the directory is removed — which is why A2 requires its own
// resolver to "never touch the disk … so it cannot report the presence of a
// file", and the same reasoning binds a fence harder than it binds an address.
//
// ⚠ THE CONSEQUENCE, STATED RATHER THAN LEFT TO BE DISCOVERED: this package
// cannot tell a typo'd root from a not-yet-created one, and NOTHING IN THIS
// PACKAGE CAN. The instrument that can is a stat at boot, beside the mkdir, in
// cmd/driverd. Named here; not built here, because it is on the other side of
// a seam.
//
// ④ A REGISTRATION AFTER THE SET HAS BEEN USED PANICS. See seal.
//
// ⑤ TWO DIFFERENT PATHS ARE TWO ROOTS, in registration order. ⚠ Nested roots
// ("/a" and "/a/b") are accepted: the rule is identical for both, so nesting
// cannot change a verdict — but len(MemoryRoots()) then overcounts distinct
// territory, which is a fact about the count and not about the fence.
func RegisterMemoryRoot(p string) {
	clean, ok := canonicalRoot(p)
	if !ok {
		panic(fmt.Sprintf("%v: %q — a relative root matches no path InScope will ever be handed, so it fences nothing. Register memory.Root's own accessors, which are absolute.", ErrRootNotAbsolute, p))
	}

	rootsMu.Lock()
	defer rootsMu.Unlock()

	if rootsSealed {
		panic(fmt.Sprintf("%v: %q arrived after InScope had already answered against %d root(s). RegisterMemoryRoot is called at daemon boot, before the first window opens; a root added later leaves every earlier answer unprotected and unrecoverable.", ErrRootsSealed, clean, len(memRoots)))
	}

	for _, existing := range memRoots {
		if existing == clean {
			return // ① the no-op. A set absorbs a repeat.
		}
	}
	memRoots = append(memRoots, clean)
}

// MemoryRoots returns the registered roots, cleaned and absolute, in
// registration order.
//
// ⚠ IT RETURNS A COPY, for the reason Scope.Read does: a caller that could
// mutate the returned slice could move a permission boundary that a registrar
// already validated.
//
// ⚠⚠ AND IT DELIBERATELY DOES NOT SEAL. Sealing on a read would make the
// observer change the thing observed — and A2's I3 probe, `len(
// perm.MemoryRoots()) == 3`, is exactly such an observer. Reading the set is
// not using it as a boundary. InScope is.
//
// ⚠ AN EMPTY RESULT IS THE STATE OF THIS TREE TODAY, and it is why A1's own I5
// says "the test MUST fail when len(perm.MemoryRoots()) == 0": a loop over an
// empty set passes while checking nothing. This function reports the emptiness
// faithfully and does not disguise it; the guard against reading green over it
// belongs to the caller, where the population is known.
func MemoryRoots() []string {
	rootsMu.RLock()
	defer rootsMu.RUnlock()
	return clone(memRoots)
}

// seal marks the root set as USED and returns a copy of it. InScope calls it;
// nothing else does.
//
// ★ THIS IS WHERE "BEFORE THE FIRST WINDOW OPENS" IS RE-ANCHORED ON AN EVENT
// THIS PACKAGE CAN ACTUALLY OBSERVE. perm cannot see a window — it has no
// session, no daemon and no clock. It CAN see the first moment its own root set
// becomes load-bearing, which is the first InScope call, and it refuses a
// registration after that.
//
// ⚠ REACH, stated rather than left to be found: the first InScope call is
// STRICTLY LATER than the first window opening, so a registration in the gap
// between them still succeeds. This guard UNDER-FIRES against its stated
// predicate, by exactly that interval, and the interval is not measurable from
// inside this package. An integrator who wants the tighter boundary can close
// the gap by calling InScope once at the end of boot — which is advice and not
// a mechanism, and there is deliberately no fourth exported function here to
// seal it with.
func seal() []string {
	rootsMu.RLock()
	if rootsSealed {
		out := clone(memRoots)
		rootsMu.RUnlock()
		return out
	}
	rootsMu.RUnlock()

	rootsMu.Lock()
	defer rootsMu.Unlock()
	rootsSealed = true
	return clone(memRoots)
}

// canonicalRoot is the registrar's whole validation, and it is deliberately
// only two rules — non-empty and absolute — because those are the two that can
// be decided from the string alone. Everything else about a root is a fact
// about a filesystem this package must not read.
func canonicalRoot(p string) (string, bool) {
	if p == "" {
		return "", false
	}
	if !filepath.IsAbs(p) {
		return "", false
	}
	return filepath.Clean(p), true
}
