package perm

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"driver/internal/ident"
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

	// ErrMemoryRootWrite is clause 14(e)'s refusal: "ONLY the main UUID of the
	// cognizant substrate would have writing rights in those locations."
	//
	// ★ THIS IS THE ONE ERROR IN THIS PACKAGE THAT EXISTS BECAUSE OF A WORD.
	// "only" is a predicate, and a predicate needs an actor to quantify over —
	// which is why InScope takes one and why a two-argument InScope(path,
	// mode) has nowhere for this rule to live.
	ErrMemoryRootWrite = errors.New("perm: only the substrate may write under a memory root")

	// ErrNotInScope is the actor's own Scope refusing the path.
	ErrNotInScope = errors.New("perm: path is not in this actor's scope")
)

// InScope answers WHERE: is this actor allowed HERE.
//
// ⛔⛔ IT IS DELIBERATELY A DIFFERENT FUNCTION FROM Can, AND IT MUST NOT
// CONSULT THE GRANT TABLE. This is the specification, not a style note, and it
// is A1 v3's own sentence above this signature:
//
//	"I0 constrains Can and says nothing about InScope, and that separation is
//	 the reason I0 is stateable."
//
// I0 is "a grant decision cannot read the request", and it is enforced BY THE
// TYPE SYSTEM: Can's whole domain is tuples of closed enumerations, so it has
// nothing else it COULD read. InScope takes a string — it reads the request by
// construction. If InScope answered out of `grants`, then a function that reads
// the request would be answering from the grant table, and I0 would have to be
// downgraded from a property of a type to a claim about which cells are
// reachable from a request. That is not checkable, and A1's central invariant
// stops being stateable.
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
//   - THE SEAM: internal/tools' `Ctx.resolve` (tools.go:122, anchor "resolve
//     contains a path inside the workspace") is this function's eventual
//     caller, and TODAY IT DOES ITS OWN CONTAINMENT without consulting perm —
//     against c.Workspace, with symlinks resolved on the deepest existing
//     ancestor first. Moving that decision here is I5's work, a seam and not a
//     package. ⛔ Not this activation's, and Ctx.resolve is untouched.
//   - Because the caller resolves symlinks, doing it again here would put two
//     answers where one belongs, and the second could disagree with the first.
//   - ⚠ THE HONEST CONSEQUENCE: hand InScope an unresolved path and a symlink
//     pointing out of scope is admitted. The resolution is the caller's, and
//     today the caller is Ctx.resolve.
//
// The two rules are CONJUNCTIVE and both must pass:
//
//	① clause 14(e) — a WRITE under a registered memory root requires
//	   KindSubstrate. Checked first, so that its refusal is the one reported:
//	   it names the root, which is the fact an integrator needs.
//	② the actor's own Scope — unbounded admits (the substrate; the OS ACL is
//	   its fence), NoScope refuses everything (the operator holds no in-process
//	   reach), and a bounded scope must NAME a containing path, in the list for
//	   this Mode.
//
// ⚠⚠ ①'s KNOWN OVER-REACH, and it is the finding of this activation rather
// than an oversight: A2 registers THREE roots — Root.Memory(),
// Root.Transcripts() and Root.Tasks() — and Root.Tasks() is
// <install-root>/workspace/tasks, which is the parent of the ONE directory
// clause 12(b) permits a subagent to write. So ① refuses a write that A2's own
// writer-class table permits. It cannot be repaired here: RegisterMemoryRoot
// takes one string and no kind, so once the three paths are through that door
// this package cannot tell the substrate-only roots from the task root — the
// distinction is erased by a frozen signature. The over-firing direction was
// taken deliberately: the refusal is loud, at the boundary, and names the root,
// whereas under-firing is a subagent writing under memory/ with nothing
// observing it. See out/NOTES.md §4 and STATUS.md.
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
	// ⚠ MEASURED NON-LOAD-BEARING, and recorded rather than implied: mutant
	// M11 removed this Clean, COMPILED, and changed no verdict — filepath.Rel
	// cleans its own arguments, so containment is already decided on the
	// canonical form. It is kept because `target` is what the refusals below
	// print, and a fence that names an uncleaned path in its message tells the
	// reader a different path from the one it judged. It is a message
	// guarantee, not a containment one, and it is not counted as a fence.
	target := filepath.Clean(path)

	// ① clause 14(e). seal() is what makes "registered at boot" enforceable:
	// the first answer this package gives closes the set.
	for _, root := range seal() {
		if !contains(root, target) {
			continue
		}
		if m == ModeWrite && a.Kind() != ident.KindSubstrate {
			return fmt.Errorf("%w: %v may not write %q, which is under the memory root %q", ErrMemoryRootWrite, a.Kind(), target, root)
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
// This is the same instrument internal/tools' Ctx.resolve already uses at
// tools.go:152, deliberately — one containment question answered two ways is
// two answers that can disagree.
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
