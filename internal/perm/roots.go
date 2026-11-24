package perm

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
)

// The memory-root registry: the memory design's INPUT to this package. The
// memory design decides WHERE the memory lives; this package decides WHO MAY
// WRITE THERE. The seam was written into CapMemoryWrite's comment before either
// side of it existed — "WHERE the memory lives is the memory design's; the
// predicate is ours" — and this file is our half of it.
//
// ⚠ IT IS PROCESS-GLOBAL STATE IN A PACKAGE THAT OTHERWISE HAS NONE, and that
// is a consequence of the signature rather than a choice: RegisterMemoryRoot
// takes its arguments and returns nothing, so there is no handle for it to live
// on. The mutex is therefore not optional — `go test -race` is an acceptance
// item and the daemon registers on one goroutine and reads on many.

// memRoot is one registered root: the cleaned absolute path, and the RootKind
// that decides whether InScope's rule ① fires under it.
//
// ★ THE KIND IS STORED BESIDE THE PATH AND NOT DERIVED FROM IT. Deriving it —
// "a root whose base name is tasks is delegable" — would make a permission
// boundary a function of a string the memory design chooses, decided in a
// package that must not know the memory design's geography. The registrar
// states the kind; this package never guesses it. That is the same rule as ③
// below: perm does not read facts it was not handed.
type memRoot struct {
	path string
	kind RootKind
}

var (
	rootsMu sync.RWMutex

	// memRoots holds the CLEANED, absolute roots with their kinds, in
	// registration order.
	memRoots []memRoot

	// rootsSealed records that the set has been USED — see seal below.
	rootsSealed bool
)

// The registrar's named refusals. They are panic values rather than errors for
// one reason and it is the signature: `func RegisterMemoryRoot(p string, k
// RootKind)` has no error return, so a refusal has exactly one form available.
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
	// ★ A relative root can never match. InScope answers only for an
	// absolute path — it refuses a relative one — and the caller it was
	// written for, internal/tools' Ctx.resolve, produces absolute,
	// symlink-resolved paths; a relative root compared against an absolute
	// path is not "sometimes wrong" — it is never right, for every path,
	// forever. It is a permission boundary pointed at nothing.
	//
	// ⛔ filepath.Abs was CONSIDERED AND REJECTED as the repair. It resolves
	// against the calling PROCESS's working directory, which is not a fact
	// about the install root, and it would turn a malformed root into a
	// PLAUSIBLE absolute one that is silently wrong. A plausible wrong value
	// is precisely the shape nothing fires on.
	ErrRootNotAbsolute = errors.New("perm: a memory root must be an absolute path")

	// ErrRootKindInvalid is the zero-value (and out-of-range) refusal on the
	// kind axis, and it is the axis the root-kind decision of 2026-09-02 added.
	//
	// ★ RootUnset IS REFUSED RATHER THAN DEFAULTED, and there is no safe
	// direction to default in. Defaulting to RootExclusive re-creates the
	// memory-roots change's over-reach — the subagent locked out of its own
	// task directory — at the one call site that decision exists to correct.
	// Defaulting to RootDelegable opens memory/ and transcripts/ to every
	// writer whose own Scope names them. Two wrong answers is the condition
	// under which a refusal is the only right one.
	ErrRootKindInvalid = errors.New("perm: a memory root must be registered with a valid RootKind")

	// ErrRootKindConflict is the same path registered twice with two DIFFERENT
	// kinds. See ⑥.
	ErrRootKindConflict = errors.New("perm: one memory root was registered with two different kinds")

	// ErrRootsSealed is the late-registration refusal. See seal.
	ErrRootsSealed = errors.New("perm: a memory root was registered after the first permission question was answered")
)

// RegisterMemoryRoot adds one memory root and the KIND that decides whether
// InScope's rule ① fires under it. **The memory design calls it exactly three
// times, at daemon boot, before the first window opens** — Root.Memory() and
// Root.Transcripts() as RootExclusive, Root.Tasks() as RootDelegable.
//
// ★ THE SECOND PARAMETER IS THE ROOT-KIND DECISION OF 2026-09-02, and it
// supersedes the identity design's frozen spec at this signature. The
// memory-roots change took one string and no kind, so the three registered
// paths were indistinguishable once through this door and rule ① over-fired on
// the task root. See RootKind, and InScope's own doc comment, which records
// what the defect was.
//
// ⚠⚠ NEITHER "ONCE" NOR "AT BOOT" IS EXPRESSIBLE IN THIS SIGNATURE, and the
// cases below are what that costs. Each is a decision, not a discovery.
//
// ① A SECOND REGISTRATION OF THE SAME PATH WITH THE SAME KIND IS A NO-OP. The
// memory design's boot-registration rule permits a no-op or a panic and
// requires only "never a duplicate". No-op, for three reasons: registration is
// a SET and a set absorbs a repeat; a panic would turn a harmless re-entrant
// boot into a daemon that will not start; and — the deciding one — a no-op
// leaves the duplicate case OBSERVABLE, so that rule's own arm
// (`len(MemoryRoots()) == 3` and the set equals the three roots) still runs,
// where a panic would force that rule to wrap its own probe in a recover.
//
// ★ The path is filepath.Clean'ed BEFORE the comparison, so "/a/b/" and "/a/b"
// are one root and not two. Without that, two registrations of one directory
// produce two boundaries over it and that rule's count reads 4 against an
// expectation of 3 — a duplicate that the no-op was supposed to have absorbed.
//
// ② A RELATIVE OR EMPTY PATH PANICS. See ErrRootNotAbsolute.
//
// ③ A PATH THAT DOES NOT EXIST IS ACCEPTED, AND NOTHING HERE STATS IT. At
// daemon boot "not yet created" is the NORMAL case: memory.Root's three
// accessors are pure filepath.Join, and nothing has mkdir'ed anything when
// NewRoot returns. And a boundary conditioned on the disk is a boundary that
// OPENS when the directory is removed — which is why the memory design requires
// its own resolver to "never touch the disk … so it cannot report the presence
// of a file", and the same reasoning binds a fence harder than it binds an
// address.
//
// ⚠ THE CONSEQUENCE, STATED RATHER THAN LEFT TO BE DISCOVERED: this package
// cannot tell a typo'd root from a not-yet-created one, and NOTHING IN THIS
// PACKAGE CAN. The instrument that can is a stat at boot, beside the mkdir, in
// cmd/driverd. Named here; not built here, because it is on the other side of
// a seam.
//
// ④ A REGISTRATION AFTER THE SET HAS BEEN USED PANICS. See seal.
//
// ⑤ AN UNSET OR OUT-OF-RANGE KIND PANICS. See ErrRootKindInvalid. It is
// checked AFTER the path so that a call which is wrong on both axes reports the
// path first — the path is the fact an operator can act on, and the kind
// refusal's message names the path anyway.
//
// ⑥ ★ THE SAME PATH WITH A DIFFERENT KIND PANICS, AND THIS CASE IS NEW WITH
// THE SECOND PARAMETER — the decision created it and no contract named it. ① says
// a set absorbs a repeat; ("/a", RootExclusive) and ("/a", RootDelegable) are
// not a repeat. They are two different registrations colliding on one key, and
// exactly one of them is wrong. Absorbing the second silently would make the
// surviving verdict depend on REGISTRATION ORDER, which is the "plausible value
// that is silently wrong" this file already refuses filepath.Abs for. The
// refusal is loud, at boot, and names both kinds.
//
// ⑦ TWO DIFFERENT PATHS ARE TWO ROOTS, in registration order. ⚠ Nested roots
// ("/a" and "/a/b") are accepted — but they are no longer harmless the way the
// memory-roots change recorded them. That change could say "the rule is
// identical for both, so nesting cannot change a verdict"; that sentence WAS
// TRUE ONLY WHILE EVERY ROOT HAD THE SAME RULE. A RootDelegable root nested
// inside a RootExclusive one is refused by the outer root's ① regardless,
// because ① scans every root and the exclusive one still matches — the inner
// kind does not shadow the outer. That is the fail-closed direction and it is
// not a bug, but it is now a fact about the geometry that the registrar must
// know, so it is written here rather than discovered at a boundary.
func RegisterMemoryRoot(p string, k RootKind) {
	clean, ok := canonicalRoot(p)
	if !ok {
		panic(fmt.Sprintf("%v: %q — a relative root matches no path InScope will ever be handed, so it fences nothing. Register memory.Root's own accessors, which are absolute.", ErrRootNotAbsolute, p))
	}
	if !k.valid() {
		panic(fmt.Sprintf("%v: %q was registered with %v. A memory root's kind decides whether the rule that only the substrate writes there fires under it, and there is no safe default: RootExclusive would lock a subagent out of its own task directory, RootDelegable would open memory/ to every actor whose Scope names it. Pass RootExclusive for memory/ and transcripts/, RootDelegable for workspace/tasks/.", ErrRootKindInvalid, clean, k))
	}

	rootsMu.Lock()
	defer rootsMu.Unlock()

	if rootsSealed {
		panic(fmt.Sprintf("%v: %q arrived after InScope had already answered against %d root(s). RegisterMemoryRoot is called at daemon boot, before the first window opens; a root added later leaves every earlier answer unprotected and unrecoverable.", ErrRootsSealed, clean, len(memRoots)))
	}

	for _, existing := range memRoots {
		if existing.path != clean {
			continue
		}
		if existing.kind != k {
			panic(fmt.Sprintf("%v: %q is already registered as %v and was registered again as %v. A set absorbs a repeat; it does not absorb a contradiction, and silently keeping the first would make the surviving permission boundary depend on registration order.", ErrRootKindConflict, clean, existing.kind, k))
		}
		return // ① the no-op. A set absorbs a repeat.
	}
	memRoots = append(memRoots, memRoot{path: clean, kind: k})
}

// MemoryRoots returns the registered roots' PATHS, cleaned and absolute, in
// registration order.
//
// ★★ IT KEEPS ITS []string TYPE, AND THAT IS A DECISION TAKEN AGAINST THE
// ALTERNATIVE RATHER THAN BY INERTIA. The root-kind decision grew ONE signature
// and named it: RegisterMemoryRoot. The memory design's boot-registration
// probe is `len(perm.MemoryRoots()) == 3` and "the set equals {Root.Memory(),
// Root.Transcripts(), Root.Tasks()}" — three strings, compared as strings, in a
// spec that is frozen. Returning []memRoot or []RootKind pairs would break a
// stated probe for a fact its caller does not ask about, and force every
// path-only consumer (the boot-registration rule's set equality, the
// substrate-only rule's non-emptiness arm) to project.
//
// ⟹ WHERE A CALLER LEARNS A ROOT'S KIND, SINCE THIS FUNCTION NO LONGER TELLS
// THE WHOLE TRUTH: MemoryRootKind, below. The question is real and has a named
// asker — the identity design's substrate-only rule is *"only the substrate
// writes under the memory roots"*, and after that decision THAT SENTENCE IS
// FALSE FOR A DELEGABLE ROOT. A check of that rule written as a loop over
// MemoryRoots() asserting a blanket refusal would go RED against correct code,
// exactly as the identity design's own gradeMax digit once did. Its check must
// loop over the roots and ask each one's kind.
//
// ⚠ IT RETURNS A COPY, for the reason Scope.Read does: a caller that could
// mutate the returned slice could move a permission boundary that a registrar
// already validated. It is a copy of the paths only, so there is no aliasing of
// the kinds either.
//
// ⚠⚠ AND IT DELIBERATELY DOES NOT SEAL. Sealing on a read would make the
// observer change the thing observed — and the memory design's
// boot-registration probe is exactly such an observer. Reading the set is not
// using it as a boundary. InScope is.
//
// ⚠ AN EMPTY RESULT IS WHAT A PROCESS SEES UNTIL SOMETHING REGISTERS A ROOT — in
// the daemon, cmd/driverd's boot registers three (prepareMemoryRoots) — and it
// is why the identity design's substrate-only rule says "the test MUST fail
// when len(perm.MemoryRoots()) == 0": a loop over an empty set passes while
// checking nothing. This function reports the emptiness faithfully and does
// not disguise it; the guard against reading green over it belongs to the
// caller, where the population is known.
func MemoryRoots() []string {
	rootsMu.RLock()
	defer rootsMu.RUnlock()
	return rootPaths(memRoots)
}

// MemoryRootKind reports the kind a path was registered with, and whether it is
// a registered root at all.
//
// ★ THE SECOND RESULT IS THE WHOLE POINT AND IS NOT A GO IDIOM PAID FOR BY
// HABIT. The alternative shape — MemoryRootsOfKind(k) []string — returns an
// EMPTY SLICE both when no root carries that kind and when nothing is
// registered at all, so a caller sweeping "every exclusive root refuses a
// subagent write" reads green over an unbooted registry. That is this project's
// own named failure — an empty population reading green — and it is the reason
// the identity design's substrate-only rule already carries "the test MUST fail
// when len(MemoryRoots()) == 0". A (kind, ok) pair cannot be silently empty:
// `ok` answers a different question from the kind, and a caller must handle it
// to compile usefully.
//
// ⚠ IT ANSWERS ABOUT THE ROOT ITSELF, NEVER ABOUT A PATH BENEATH ONE. The
// argument is Clean'ed, for the reason the registrar cleans, so "/a/b/" finds
// "/a/b" — but "/a/b/c" is not a root and gets (RootUnset, false). The
// containment question is InScope's, it needs an Actor and a Mode, and
// answering it here in a second place would put two answers where one belongs.
//
// ⚠ IT DOES NOT SEAL, for the reason MemoryRoots does not.
func MemoryRootKind(p string) (RootKind, bool) {
	clean, ok := canonicalRoot(p)
	if !ok {
		return RootUnset, false
	}

	rootsMu.RLock()
	defer rootsMu.RUnlock()

	for _, r := range memRoots {
		if r.path == clean {
			return r.kind, true
		}
	}
	return RootUnset, false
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
// a mechanism, and there is deliberately no further exported function here to
// seal it with.
func seal() []memRoot {
	rootsMu.RLock()
	if rootsSealed {
		out := cloneRoots(memRoots)
		rootsMu.RUnlock()
		return out
	}
	rootsMu.RUnlock()

	rootsMu.Lock()
	defer rootsMu.Unlock()
	rootsSealed = true
	return cloneRoots(memRoots)
}

// canonicalRoot is the registrar's whole PATH validation, and it is deliberately
// only two rules — non-empty and absolute — because those are the two that can
// be decided from the string alone. Everything else about a root is a fact
// about a filesystem this package must not read. The kind axis is validated
// separately, by RootKind.valid, because it is a fact about a value and not
// about a path.
func canonicalRoot(p string) (string, bool) {
	if p == "" {
		return "", false
	}
	if !filepath.IsAbs(p) {
		return "", false
	}
	return filepath.Clean(p), true
}

// cloneRoots copies the registry, returning nil for an empty one so that a
// cloned set compares equal to the registrar's own output under
// reflect.DeepEqual — the reason clone does it for a path list.
func cloneRoots(in []memRoot) []memRoot {
	if len(in) == 0 {
		return nil
	}
	out := make([]memRoot, len(in))
	copy(out, in)
	return out
}

// rootPaths projects the registry onto its paths, which is what MemoryRoots
// returns and what the memory design's boot-registration rule compares. It is a
// separate function rather than a loop inside MemoryRoots so that the
// projection happens in one place: a second copy of it could disagree with the
// first about whether an empty registry is nil or an empty slice.
func rootPaths(in []memRoot) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	for i, r := range in {
		out[i] = r.path
	}
	return out
}
