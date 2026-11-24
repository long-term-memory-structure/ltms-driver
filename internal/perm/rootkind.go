package perm

// RootKind is the property of a memory root that decides whether the
// memory-write requirement's rule applies to it, and it is a STRUCTURAL fact
// rather than a policy: WHETHER AUTHORITY BENEATH THE ROOT MAY BE DELEGATED TO
// A NARROWER ACTOR.
//
// ★ WHY THIS TYPE EXISTS AT ALL — the root-kind decision of 2026-09-02, which
// supersedes the identity design's frozen spec at one signature.
//
// The memory-roots change shipped a KNOWN OVER-REACH and could not repair it.
// The memory design registers three roots — Root.Memory(), Root.Transcripts()
// and Root.Tasks() — and RegisterMemoryRoot took ONE STRING AND NO KIND, so
// once the three paths were through that door this package could not tell a
// substrate-only root from the task root. InScope's rule ① therefore refused a
// write that the memory design's own writer-class table permits. The
// alternative (registering two roots instead of three) was available and was
// not taken. The decision: the signature grows.
//
// ★ THE DISTINCTION, AND IT IS GEOMETRY BEFORE IT IS PERMISSION:
//
//   - memory/ and transcripts/ admit NO SUBORDINATE SCOPE. Nobody gets a slice.
//     There is no narrower actor for authority beneath them to be delegated TO,
//     so the memory-write requirement's "only the main UUID" is the whole
//     answer under them.
//   - workspace/tasks/ IS A DIRECTORY OF SLICES — one per task — and the
//     task-folder requirement grants a subagent exactly its own: "to
//     make/delete files and subfolder only within the a designated task
//     specific folder."
//
// ⟹ the property is whether authority beneath the root may be delegated, and
// THE POLICY FOLLOWS FROM IT rather than being written beside it. That is why
// the constants are not named for the policy. RootSubstrateOnly and
// RootSubagentWritable were both considered and REJECTED: each names today's
// verdict, so each becomes a lie the day the writer-class table gains a row,
// while the geometry it was derived from is unchanged. A constant that can be
// made false by a table it does not appear in is the wrong constant.
//
// ⛔ IT IS NOT A bool, AND THAT IS THE DECISION'S OWN PROHIBITION. A boolean at a
// permission boundary is a parameter whose meaning lives in the reader's memory
// of which way round it goes — RegisterMemoryRoot(p, true) is unreadable at the
// call site and unreviewable in a diff.
//
// ⛔ NO ORDERING IS DEFINED ON RootKind, for the reason none is defined on Kind,
// Role, Grade, Capability or Mode. RootDelegable is not "more" than
// RootExclusive; they are two cells. The numeric values are indices into a
// population, never operands of < or >. The one ordered comparison this package
// makes against them is the bounds check in RegisterMemoryRoot, which is a
// comparison against the WIDTH and not against a member.
type RootKind uint8

const (
	// RootUnset is the zero value and it is INVALID; RegisterMemoryRoot
	// rejects it. This is ident.Kind's house form
	// ("KindUnset Kind = iota // zero value is INVALID; constructors reject
	// it") and Mode's, Role's and Grade's, and it is load-bearing HERE in a
	// way it is not for the others: the zero value of a kind parameter is what
	// a caller supplies by forgetting, and a RootKind that defaulted to
	// RootExclusive would silently re-create the memory-roots change's
	// over-reach at the one call site the root-kind decision exists to correct
	// — with a boot that starts, a fence that looks populated, and a subagent
	// locked out of its own task directory.
	//
	// ⚠ Defaulting the OTHER way is worse still: an unset kind read as
	// RootDelegable opens memory/ and transcripts/ to every writer whose own
	// Scope names them. Neither default is safe, which is exactly why the zero
	// value is a refusal rather than a choice between two wrong answers.
	RootUnset RootKind = iota

	// RootExclusive is a root that admits no subordinate scope: memory/ and
	// transcripts/. InScope's rule ① fires under these and only these.
	RootExclusive

	// RootDelegable is a root that IS a directory of slices, one per narrower
	// actor: workspace/tasks/. Rule ① does not fire under it, and rule ② — the
	// actor's own Scope — decides, correctly, because a subagent bounded to its
	// own task directory names a containing path and passes ② on its merits.
	//
	// ⚠ IT IS NOT A GRANT. A delegable root grants nobody anything; it removes
	// a blanket refusal and leaves the actor's own Scope as the only fence, and
	// an actor whose Scope does not name the path is refused exactly as before.
	RootDelegable

	// rootKindMax is the population's width, UNEXPORTED for the reason
	// roleMax, gradeMax, capMax and modeMax are: an exported bound invites
	// arithmetic on enum values, and no ordering is defined on this type.
	//
	// ⚠ IT IS rootKindMax AND NOT rootMax, which is the shorter name the Cap*
	// constants' capMax would suggest. "rootMax" reads as "the maximum number
	// of roots" — a quantity this package genuinely has (len(memRoots)) — and a
	// sentinel whose name can be read as a different real quantity is the wrong
	// name. The prefix on the MEMBERS is Root because that is what a call site
	// reads (perm.RootExclusive); the prefix on the WIDTH is the type.
	rootKindMax
)

// String is diagnostic only, for the reason Mode.String is.
//
// ⛔ NOTHING REACHABLE FROM InScope MAY NAME IT. Not for a reason about this
// type: TestInScopeDoesNotConsultTheGrantTable indexes the package's functions
// and methods BY NAME, last declaration winning, so an InScope closure that
// spells `.String()` is walked into whichever String method won that map — and
// Capability.String names every Cap* constant, which the fence reads as the
// grant axis leaking into the path question. InScope formats a RootKind with
// %v, which names nothing. Recorded here because the trap is invisible at the
// call site and the fence's message would not explain it.
func (k RootKind) String() string {
	switch k {
	case RootUnset:
		return "RootUnset"
	case RootExclusive:
		return "RootExclusive"
	case RootDelegable:
		return "RootDelegable"
	}
	return "RootKind(?)"
}

// valid reports whether k is a member of the population other than the invalid
// zero. It is unexported: a caller asking "is this kind legal" is asking
// RegisterMemoryRoot, which is the door that refuses.
func (k RootKind) valid() bool { return k != RootUnset && k < rootKindMax }
