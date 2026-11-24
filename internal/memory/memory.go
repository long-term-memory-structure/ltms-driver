// Package memory is the ADDRESS of the driver's authored memory: the URI that
// names a memory node, a transcript or a DAG object; the on-disk namespace
// those URIs resolve into; and the writers that create a file at one of those
// addresses.
//
// Four properties are load-bearing rather than stylistic, and each one is a
// decision recorded elsewhere that this package is the implementation of:
//
//   - IT IS A LEAF OVER ident. It imports github.com/long-term-memory-structure/ltms-driver/internal/ident and the
//     standard library and NOTHING else of ours. Not perm, not dag, not
//     session, not config. `go list -deps github.com/long-term-memory-structure/ltms-driver/internal/memory` reaching
//     github.com/long-term-memory-structure/ltms-driver/internal/dag is a BUILD-LEVEL failure of the placement argument
//     (the memory design's argument and its import rule), not a style
//     complaint, so it is left as a build fact a reader can check with one
//     command rather than as a promise in a comment. ident is the one internal
//     import and it is here for one value: the install UUID that the authority
//     segment of every URI renders.
//
//   - THE SCHEME WORD IS THE DISCIPLINE. mem:// is authored and may be
//     SUPERSEDED, never overwritten. txt:// is an authored path over a FROZEN
//     body. dag:// is caused and immutable by construction. A reader learns
//     which of the three rules governs an address from its first three
//     characters, so no reader has to know a convention and no writer has to
//     remember one.
//
//   - RESOLUTION IS ARITHMETIC. Root.Resolve turns a URI into an absolute path
//     with string operations and NEVER touches the disk, so it cannot report
//     the presence of a file, and a foreign address fails identically whether
//     or not that install happens to be mounted here.
//
//   - THE SITEMAP IS A PROJECTION AND Project RETURNS IT. Project walks the
//     tree and returns a Sitemap; Render turns it into bytes. A function that
//     WROTE the index would have one caller and no reader; a function that
//     RETURNS it can be called twice — once to write and once to compare — and
//     the comparison is the only thing that makes the index a projection
//     rather than a second content-bearing store. Project never reads
//     sitemap.jsonl: there is no code path by which a stored index is an input.
//
// ⚠ THIS PACKAGE REGISTERS NOTHING. The design's boot step hands Memory(),
// Transcripts() and Tasks() to perm.RegisterMemoryRoot at daemon boot. Those
// three functions DO NOT EXIST — `go doc github.com/long-term-memory-structure/ltms-driver/internal/perm InScope` prints
// "no symbol", and perm's own package doc says the path-containment half is
// "NOT in this activation's build list". internal/perm is frozen. So this
// package builds the address, the layout and the writers, and a later
// integrator wires the boot. Nothing here calls a permission predicate and
// nothing here decides who may write (the memory design's refusal list).
//
// ⛔ WHAT THIS PACKAGE DELIBERATELY DOES NOT DO, each with its owner:
//
//   - NO LIFECYCLE TRIGGER. It says WHERE a consolidation writes and never
//     WHEN it runs. That is internal/session's, per the memory design's refusal
//     list.
//   - NO SELECTOR FOR WHAT IS WORTH REMEMBERING. No compaction, no
//     summarisation, no ranking of insights. Deciding what is worth keeping
//     belongs to the substrate's own judgement, and this package refuses it.
//   - NO SEARCH, EMBEDDING OR RETRIEVAL INDEX (the same list). Retrieval is
//     tree, grep, the path, and the sitemap projection.
//   - NO DELETION OR OVERWRITE OF A MEMORY NODE (the memory design). WriteNode
//     opens O_EXCL. A node is superseded by a new node that names it, never
//     edited.
//
// ⚠ AND ONE CLAIM THIS PACKAGE DOES NOT MAKE: memory/ is NOT the only durable
// prose store on this tree. workspace/notes.md is durable, authored, and
// written by a MODEL (internal/session/session.go's NotesPath,
// internal/tools/tools.go's note tool: "the notebook OUTLIVES this context
// window"). It is not folded in here: it folds by LIFECYCLE, not by location,
// and its lifecycle belongs to internal/session. The checkable statement is
// the one that survives the rotation — EXACTLY ONE PROSE STORE OUTLIVES A
// LINEAGE — and it is about DURATION, not about a count at an arbitrary
// instant, where the count is 2. No rule in this package is falsified by
// notes.md existing.
package memory

import "errors"

// The package's named errors. Every one of them is a PATH: a caller that gets
// one knows which door it came from and can branch on it with errors.Is. The
// convention, and the reason for it, are internal/ident's — "a test that
// asserts on an error's text is a test of the message, not of the behaviour."
var (
	// ErrScheme is ParseURI's refusal of anything that is not exactly "mem",
	// "txt" or "dag". An unknown scheme is an ERROR AND NEVER A DEFAULT: the
	// scheme word carries the mutability rule, so a URI that fell back to one
	// would be an address governed by a discipline nobody chose.
	//
	// ⚠ The spec spells the transcript scheme "txn" in its mark and
	// history-read sections and "txt" from its layout section onward,
	// correcting itself in that section's opening line. "txt" is the one
	// implemented; "txn" reads as "transaction" and is refused by this error
	// like any other unknown word.
	ErrScheme = errors.New("memory: unknown URI scheme")

	// ErrMalformedURI is the base of every other ParseURI refusal — a missing
	// "://", the wrong number of path segments for the scheme, a day that is
	// not four-two-two digits, an ordinal that is not four digits, a digest
	// that is not 64 lower-case hex, a line span that does not parse. Wrapped
	// with the offending input, so the sentinel is matchable and the message
	// is still diagnostic.
	ErrMalformedURI = errors.New("memory: malformed URI")

	// ErrNotASegment is a value offered as ONE path segment that is not one:
	// it is empty, it contains "/", "\", a NUL or any other control byte, or
	// it is "." or "..".
	//
	// ★ This is the half of the memory design's session-id rule that lives in
	// THIS package. The other half — that a session id is minted in UTC — is a
	// rule about internal/session's newID, which is not mine and is not
	// asserted here.
	//
	// ⚠ AND THE UTC PATTERN IS NOT APPLIED AS A PARSE RULE, deliberately.
	// That rule's regex is ^[a-z]+-[0-9]{8}T[0-9]{6}\.[0-9]{3}Z$ and it REJECTS
	// ids this tree mints today: internal/session/subagent.go builds "%s.sub%d"
	// off its parent's id, and the memory design's own layout renders a
	// "<session>.close" directory. A parser enforcing that pattern would refuse
	// to address files the tree already has. Segment-hood is the property that
	// is actually load-bearing for an ADDRESS, and it is the property checked.
	ErrNotASegment = errors.New("memory: value is not a single path segment")

	// ErrForeignAuthority is Root.Resolve on a URI whose authority is not this
	// install's. It DOES NOT GO AND LOOK: a foreign address fails identically
	// whether or not that install is on this disk, so the refusal carries no
	// information about the filesystem.
	ErrForeignAuthority = errors.New("memory: URI names a different install")

	// ErrUnsluggable is Slugify's refusal. It exists so there is NO FALLBACK:
	// a title that cannot become a slug returns this instead of a generated
	// stand-in, because a silent fallback is how two nodes get one name, and
	// the node whose name lost is the one nobody finds again.
	ErrUnsluggable = errors.New("memory: title cannot be made into a slug")

	// ErrOrdinal is an ordinal outside [1, 9999] — the range the four-digit
	// <NNNN> prefix can render. Zero is excluded because the render is
	// one-based and "0000" would sort before every node anyone wrote.
	ErrOrdinal = errors.New("memory: ordinal is out of range")

	// ErrDay is a calendar day outside the range the YYYY/MM/DD segments can
	// render and parse back: year 1000-9999, month 1-12, day 1-31.
	//
	// ⚠ The day check is SYNTACTIC — 2026/02/31 is a well-formed address.
	// Resolution is arithmetic on strings and never touches the disk, so this
	// package has no way to know whether a day exists in a calendar and no
	// business asserting it. DayOf, which is where a real date enters, cannot
	// produce an impossible one.
	ErrDay = errors.New("memory: day is out of range")

	// ErrTaskDateSegment is TaskDir's refusal, and it is the memory design's
	// no-date rule in one place: 15(e) puts subagent work on the NAME axis and
	// off the time axis, so no path under workspace/tasks/ may carry a
	// date-shaped segment.
	ErrTaskDateSegment = errors.New("memory: a task path may not carry a date segment")

	// ErrNotResolvableHere is Root.Resolve on a dag:// URI. See Resolve's own
	// comment: the DAG's object layout is internal/dag's, and a second
	// spelling of it inside a package forbidden to import dag is exactly the
	// "nothing may be authored twice" failure this package's placement exists
	// to prevent.
	ErrNotResolvableHere = errors.New("memory: this scheme does not resolve to a path in this package")

	// ErrExists is a writer refusing a path that is already there. It is the
	// mechanism of the memory design's write-once rule on the transcript side
	// and of its no-deletion rule on the memory-node side: both writers open
	// O_CREATE|O_EXCL, so the second creation of one address is an error rather
	// than a silent replacement.
	ErrExists = errors.New("memory: the address is already written")

	// ErrInstallRoot is NewRoot's refusal of a root it cannot address from —
	// an empty or relative path, or a zero install UUID. Every path this
	// package returns is absolute, so a relative root would produce addresses
	// whose meaning depends on the caller's working directory.
	ErrInstallRoot = errors.New("memory: the install root is not usable")
)
