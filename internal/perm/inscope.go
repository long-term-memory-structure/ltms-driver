package perm

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// InScope's named refusals. Each is a PATH, for the reason the six in perm.go
// are: a caller that gets one knows which door it came from and can branch on
// it with errors.Is, and a test that asserts on an error's text is a test of
// the message.
//
// ⚠ THEY ARE DECLARED HERE AND NOT IN perm.go's BLOCK, which says of itself
// "All six come out of the two validating constructors … Can and MayUse cannot
// fail: they are total." That sentence stays true only if these four are kept
// out of it. InScope is a third kind of function — it is not a constructor and
// it is not total — and folding its errors into a block that describes
// constructors would make the block's own claim false.
var (
	// ErrInvalidMode is ModeUnset, or a Mode outside the enumeration. The zero
	// value names "nobody said", exactly as it does for Kind and Role, and a
	// path question with no read/write axis is not answerable in either
	// direction.
	ErrInvalidMode = errors.New("perm: invalid mode")

	// ErrPathNotAbsolute refuses a relative path.
	//
	// ★ Containment of a relative path is a question about the caller's
	// working directory, and this package cannot see one. Answering it would
	// mean resolving against THIS process's cwd, which is not a fact about the
	// actor, the workspace or the install root — a plausible answer to a
	// different question.
	ErrPathNotAbsolute = errors.New("perm: a path question needs an absolute path")

	// ErrMemoryRootWrite is the memory-write requirement's refusal: "ONLY the
	// main UUID of the cognizant substrate would have writing rights in those
	// locations."
	//
	// ★ THIS IS THE ONE ERROR IN THIS PACKAGE THAT EXISTS BECAUSE OF A WORD.
	// "only" is a predicate, and a predicate needs an actor to quantify over —
	// which is why InScope takes one and why a two-argument InScope(path,
	// mode) has nowhere for this rule to live.
	//
	// ⚠ IT IS RAISED UNDER RootExclusive ROOTS ONLY, since the root-kind decision
	// of 2026-09-02. Under a RootDelegable root the refusal an actor meets is
	// ErrNotInScope, from its own Scope, or none at all — see InScope's doc
	// comment. The message says "exclusive memory root" so that a reader of the
	// error can tell which of the two it hit without reading this package.
	//
	// ⚠ MEASURED NON-LOAD-BEARING, and recorded rather than implied, exactly as
	// the memory-roots change recorded filepath.Clean: a mutant removed the
	// word "exclusive" from this sentence and from the format string below,
	// COMPILED, and no test changed. Nothing here asserts on message text on
	// purpose — "a test that asserts on an error's text is a test of the
	// message" — so this wording is a courtesy to a human reader and is NOT
	// counted as a fence.
	ErrMemoryRootWrite = errors.New("perm: only the substrate may write under an exclusive memory root")

	// ErrNotInScope is the actor's own Scope refusing the path.
	ErrNotInScope = errors.New("perm: path is not in this actor's scope")
)

// InScope answers WHERE: is this actor allowed HERE.
//
// ⛔⛔ IT IS DELIBERATELY A DIFFERENT FUNCTION FROM Can, AND IT MUST NOT
// CONSULT THE GRANT TABLE. This is the specification, not a style note, and it
// is the identity design's own sentence above this signature:
//
//	"[the no-read rule] constrains Can and says nothing about InScope, and
//	 that separation is the reason [the no-read rule] is stateable."
//
// The no-read rule is "a grant decision cannot read the request", and it is
// enforced BY THE TYPE SYSTEM: Can's whole domain is tuples of closed
// enumerations, so it has nothing else it COULD read. InScope takes a string —
// it reads the request by construction. If InScope answered out of `grants`,
// then a function that reads the request would be answering from the grant
// table, and the no-read rule would have to be downgraded from a property of a
// type to a claim about which cells are reachable from a request. That is not
// checkable, and the identity design's central invariant stops being stateable.
//
// ⟹ Can answers WHETHER, InScope answers WHERE, and the two are kept disjoint:
// nothing reachable from this function names Can, MayUse, grants, mayUse or any
// Cap* constant. TestInScopeDoesNotConsultTheGrantTable fences it structurally
// (an AST walk over the whole in-package call closure, counter-checked against
// a planted violation) and TestZeroingTheGrantTablesDoesNotChangeInScope fences
// it behaviourally (both arrays zeroed, every answer unchanged, with the
// zeroing's own effect asserted so the arm cannot compare two identical
// worlds). Two instruments, because one instrument is one witness.
//
// ⚠⚠ IT NEVER TOUCHES THE DISK. It is arithmetic on strings, and that is a
// requirement rather than an economy:
//
//   - THE SEAM: internal/tools' `Ctx.resolve` (tools.go, anchor "resolve
//     contains a path inside the workspace") is the caller this function was
//     written for, and TODAY IT DOES ITS OWN CONTAINMENT without consulting
//     perm — against c.Workspace, with symlinks resolved on the deepest
//     existing ancestor first. Moving that decision here is a seam's work and
//     not a package's, and it is still open: the memory-seam change, which
//     wired the roots at boot, left it, and nothing outside the tests calls
//     InScope. ⛔ Not the memory-roots change's, which wrote this function,
//     and Ctx.resolve is untouched.
//   - Because the caller resolves symlinks, doing it again here would put two
//     answers where one belongs, and the second could disagree with the first.
//   - ⚠ THE HONEST CONSEQUENCE: hand InScope an unresolved path and a symlink
//     pointing out of scope is admitted. The resolution is the caller's, and
//     Ctx.resolve, the caller this function was written for, does it.
//
// The two rules are CONJUNCTIVE and both must pass:
//
//	① the memory-write requirement — a WRITE under a registered EXCLUSIVE
//	   memory root requires KindSubstrate. Checked first, so that its refusal
//	   is the one reported: it names the root, which is the fact its caller
//	   needs.
//	② the actor's own Scope — unbounded admits (the substrate; the OS ACL is
//	   its fence), NoScope refuses everything (the operator holds no in-process
//	   reach), and a bounded scope must NAME a containing path, in the list for
//	   this Mode.
//
// ⚠⚠ ①'s FORMER OVER-REACH, AND THE DECISION THAT CLOSED IT. This paragraph is
// REWRITTEN AND NOT REMOVED, because a comment that silently loses a defect it
// used to name is how the defect returns.
//
// ★ WHAT IT WAS. The memory-roots change shipped ① as a BLANKET rule over every
// registered root and documented it as a known over-reach. The memory design
// registers THREE roots — Root.Memory(), Root.Transcripts() and Root.Tasks() —
// and Root.Tasks() is <install-root>/workspace/tasks, the parent of the ONE
// directory the task-folder requirement permits a subagent to write ("to
// make/delete files and subfolder only within the a designated task specific
// folder"). So ① refused a write that the memory design's own writer-class
// table permits. The memory-roots change could not repair it:
// RegisterMemoryRoot took ONE STRING AND NO KIND, so once the three paths were
// through that door this package could not tell the substrate-only roots from
// the task root. The over-firing direction was chosen deliberately — a loud
// refusal at the boundary that names the root, rather than a subagent writing
// under memory/ with nothing observing it — and pinned with a tripwire test.
//
// ★ WHAT CLOSED IT. The root-kind decision of 2026-09-02, superseding the
// identity design's frozen spec at that one signature:
// RegisterMemoryRoot(p string, k RootKind). The distinction is STRUCTURAL and
// the policy follows from it — memory/ and transcripts/ admit no subordinate
// scope, workspace/tasks/ IS a directory of slices — so the parameter names
// whether authority beneath the root may be delegated, not who may write.
//
// ★ AND THE REPAIR IS A NARROWING, NOT A NEW MECHANISM. ① now fires under
// RootExclusive roots ONLY. Under a RootDelegable root it does not fire at all,
// and rule ② — the actor's own Scope — already does the work correctly, because
// a subagent bounded to its own task directory NAMES A CONTAINING PATH and
// passes ② on its own merits. No rule was added, ② was not touched, and a
// delegable root grants nobody anything: it removes a blanket refusal and
// leaves the actor's own Scope as the only fence.
//
// ⚠⚠ THE RESIDUAL, WHICH IS NEW AND IS NOT AN OVER-REACH BUT ITS MIRROR. The
// over-reach was a defect this package could see; what replaces it is a defect
// this package CANNOT see. ①'s correctness now depends on the registrar passing
// the right kind, and registering memory/ as RootDelegable would silently open
// it to every actor whose own Scope names a containing path — a fence that
// looks populated, a boot that starts, and nothing firing. There is NO
// instrument for it here: perm must not learn the memory design's geography
// (see memRoot's own comment), so it cannot tell which root is which except by
// being told. The instrument belongs beside the registration in cmd/driverd,
// with the stat that case ③ already names, and the memory-seam change built it
// there: TestBootRegistersTheThreeMemoryRootsWithTheirKinds asks InScope the
// question each kind exists to answer. Named here; not built here.
//
// ⚠ AND ONE STATEMENT UPSTREAM IS NOW FALSE: the identity design's
// substrate-only rule reads "only the substrate writes under the memory roots".
// After that decision it is false for a delegable root, and a check of that
// rule written as a blanket sweep over MemoryRoots() would go RED against
// correct code. Its check must ask MemoryRootKind per root.
func InScope(a Actor, path string, m Mode) error {
	if m == ModeUnset || m >= modeMax {
		return fmt.Errorf("%w: %v", ErrInvalidMode, m)
	}
	if path == "" {
		return fmt.Errorf("%w: the path is empty", ErrPathNotAbsolute)
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%w: %q — containment of a relative path is a question about a working directory this package cannot see", ErrPathNotAbsolute, path)
	}
	// ⚠ MEASURED NON-LOAD-BEARING, and recorded rather than implied: a mutant
	// removed this Clean, COMPILED, and changed no verdict — filepath.Rel
	// cleans its own arguments, so containment is already decided on the
	// canonical form. It is kept because `target` is what the refusals below
	// print, and a fence that names an uncleaned path in its message tells the
	// reader a different path from the one it judged. It is a message
	// guarantee, not a containment one, and it is not counted as a fence.
	target := filepath.Clean(path)

	// ① the memory-write requirement. seal() is what makes "registered at
	// boot" enforceable: the first answer this package gives closes the set.
	for _, root := range seal() {
		// ★ THE NARROWING, AND IT IS THE WHOLE OF THE ROOT-KIND DECISION OF
		// 2026-09-02 IN THIS FUNCTION: one condition, no new branch of policy,
		// rule ② untouched. Under a delegable root ① is silent and the actor's
		// own Scope decides.
		//
		// ⚠ FAIL DIRECTION, NAMED. This is written as the decision states it —
		// "InScope's rule ① narrows to EXCLUSIVE roots only" — which means a
		// RootKind this line does not recognise is treated as delegable, the
		// WIDER answer. It is safe today because there are exactly two live
		// kinds and RegisterMemoryRoot refuses the third value (RootUnset), so
		// no unrecognised kind can reach here. A THIRD MEMBER ADDED TO RootKind
		// IS A DECISION AT THIS LINE, not a new constant: rootkind.go says so,
		// and TestRootKindPopulationIsCoveredByName goes red until whoever
		// adds it has read this.
		if root.kind != RootExclusive {
			continue
		}
		if !contains(root.path, target) {
			continue
		}
		if m == ModeWrite && a.Kind() != ident.KindSubstrate {
			return fmt.Errorf("%w: %v may not write %q, which is under the exclusive memory root %q", ErrMemoryRootWrite, a.Kind(), target, root.path)
		}
	}

	// ② the actor's own Scope. The three shapes are total and disjoint, and
	// each pairs with exactly one Kind — NewActor already enforced that, so
	// this switch cannot meet a fourth shape.
	sc := a.Scope()
	switch {
	case sc.Unbounded():
		// The substrate. Its reach is bounded by its principal, not by a path
		// list inside a process that grants that principal a shell.
		return nil
	case sc.isNone():
		// The operator. Its authority is exercised on the filesystem, outside
		// this process; in-process it reaches nothing, and that is a position
		// rather than an oversight — the same one that makes every operator
		// cell in both grant arrays false.
		return fmt.Errorf("%w: %v holds NoScope() — no in-process reach at all", ErrNotInScope, a.Kind())
	}

	reach := sc.Read()
	if m == ModeWrite {
		reach = sc.Write()
	}
	for _, allowed := range reach {
		if contains(allowed, target) {
			return nil
		}
	}
	return fmt.Errorf("%w: %q is under none of this actor's %v paths", ErrNotInScope, target, m)
}

// contains reports whether target is root or lies beneath it.
//
// ⚠ IT IS filepath.Rel AND NOT strings.HasPrefix, and the difference is a real
// escape rather than a nicety: HasPrefix admits "/a/bc" as contained in "/a/b".
// This is the same instrument internal/tools' Ctx.resolve already uses for its
// own containment check, deliberately — one containment question answered two
// ways is two answers that can disagree.
//
// ⚠ Both arguments are expected CLEAN and ABSOLUTE. InScope cleans the target
// and refuses a relative one; RegisterMemoryRoot cleans the root and refuses a
// relative one. Rel returns an error for a mixed pair, and an error here is
// NOT containment.
func contains(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}
