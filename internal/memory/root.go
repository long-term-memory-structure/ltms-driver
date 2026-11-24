package memory

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// The three root directory names, relative to the install root, written down
// once each. The render in the memory design's on-disk layout is the authority
// for all three.
//
// ⚠ tasks/ is under workspace/, not beside it. That is the task-folder
// requirement's "designated task specific folder" and it is inside the sandbox
// root the file tools already operate in — a task directory outside it would
// be a place a subagent is told to work and is not permitted to.
const (
	memoryDirName      = "memory"
	transcriptsDirName = "transcripts"
	workspaceDirName   = "workspace"
	tasksDirName       = "tasks"

	// sitemapName is the projection's file name, at the top of memory/.
	sitemapName = "sitemap.jsonl"
)

// Root is the three resolved roots — memory, transcripts and tasks — for ONE
// install root, together with the install id that every address this Root
// produces or accepts must carry.
//
// The fields are unexported and there is ONE door. A Root assembled field by
// field could carry a relative install path or a zero id, and every address it
// then produced would be well-formed text naming nothing.
//
// ⚠ NOTHING HERE IS REGISTERED. Memory(), Transcripts() and Tasks() are the
// three strings the memory design's boot step hands to perm.RegisterMemoryRoot.
// cmd/driverd's boot makes that call (prepareMemoryRoots, over
// memoryRootRegistrations), so producing the strings is the whole of this
// package's part.
type Root struct {
	install string
	id      ident.UUID
}

// NewRoot is the only door. It refuses a relative or empty install root and a
// zero install id, and it does NOT touch the disk: a Root is an address book,
// and a constructor that stat'ed would make every caller's error handling
// depend on whether a directory happened to exist yet.
func NewRoot(installRoot string, id ident.UUID) (Root, error) {
	if installRoot == "" {
		return Root{}, fmt.Errorf("%w: empty install root", ErrInstallRoot)
	}
	if !filepath.IsAbs(installRoot) {
		return Root{}, fmt.Errorf("%w: %q is relative; every address this package returns is absolute", ErrInstallRoot, installRoot)
	}
	if id.IsZero() {
		return Root{}, fmt.Errorf("%w: the install id is the zero UUID, which names nobody", ErrInstallRoot)
	}
	return Root{install: filepath.Clean(installRoot), id: id}, nil
}

// InstallID is the id every URI this Root accepts must carry in its authority
// segment. Exported because Resolve's refusal is otherwise unexplainable to a
// caller holding a foreign address.
func (r Root) InstallID() ident.UUID { return r.id }

// Install is the install root itself. It is here so that a caller composing a
// path this package does not own — cmd/driverd's store or workspace — is not
// forced to keep a second copy of the root string.
func (r Root) Install() string { return r.install }

// Memory is <install-root>/memory — the memory requirement's wiki blog, and
// the time-series requirements' time series.
func (r Root) Memory() string { return filepath.Join(r.install, memoryDirName) }

// Transcripts is <install-root>/transcripts — the one-deposit requirement's
// one raw deposit, kept in a different root from memory/ by the
// separate-transcripts requirement, and reachable only by a txt:// URI.
func (r Root) Transcripts() string { return filepath.Join(r.install, transcriptsDirName) }

// Tasks is <install-root>/workspace/tasks — the task-folder requirement, and
// the no-time-axis requirement's NAME axis with no time axis anywhere beneath
// it. TaskDir is what enforces the second half.
func (r Root) Tasks() string { return filepath.Join(r.install, workspaceDirName, tasksDirName) }

// SitemapPath is memory/sitemap.jsonl — the projection's address.
func (r Root) SitemapPath() string { return filepath.Join(r.Memory(), sitemapName) }

// Roots returns the three registrable roots in a fixed order.
//
// ⚠ IT REGISTERS NOTHING. It was written for the integrator that calls
// perm.RegisterMemoryRoot, as the SET; the list that integrator registers,
// memoryRootRegistrations in cmd/driverd, spells the three method names itself
// after all, because it pairs each root with its RootKind, and Roots() is the
// set cmd/driverd's tests hold perm.MemoryRoots() against. The order is
// memory, transcripts, tasks and it is stable, so a test asserting the set
// does not also have to assert an ordering nobody chose.
func (r Root) Roots() []string { return []string{r.Memory(), r.Transcripts(), r.Tasks()} }

// Resolve turns a URI into an absolute path on THIS install, or refuses.
//
// ⛔ IT NEVER TOUCHES THE DISK. Resolution is arithmetic on strings, so it
// cannot report the presence of a file, and a foreign authority fails
// identically whether or not that install is mounted here — the refusal
// carries no information about the filesystem.
//
// ⛔ AND IT REFUSES dag://, WITH ErrNotResolvableHere. That is a decision and
// not an omission. A dag:// URI resolves to store/objects/<h[:2]>/<h>.json or
// store/blobs/<h[:2]>/<h>, and that layout is internal/dag's — written down in
// dag.objectPath and nowhere else. Spelling it a second time HERE, in the one
// package that is forbidden by the import rule to import dag, would put a copy
// of dag's layout on the far side of a wall built precisely so the two cannot
// drift into agreement-by-luck. A caller holding a dag:// citation resolves it
// through the store, which is the party that caused the name.
func (r Root) Resolve(u URI) (string, error) {
	if err := u.validate(); err != nil {
		return "", err
	}
	if u.Authority != r.id {
		return "", fmt.Errorf("%w: %s names install %s, this is %s",
			ErrForeignAuthority, u.Scheme, u.Authority, r.id)
	}
	switch u.Scheme {
	case SchemeMem:
		return filepath.Join(r.Memory(), u.Day.String(),
			u.Session+closeSuffix, fmt.Sprintf("%04d-%s%s", u.Ordinal, u.Slug, nodeExt)), nil
	case SchemeTxt:
		// The line span is DROPPED, and that is correct: a span names a range
		// inside the file, not a different file. A caller that needs the lines
		// has them on the URI it already holds.
		return filepath.Join(r.Transcripts(), u.Day.String(), u.Session+transcriptExt), nil
	default:
		return "", fmt.Errorf("%w: %s", ErrNotResolvableHere, u.Scheme)
	}
}

// NodePath is the WRITE-side address constructor for a memory node — the only
// place a memory node's path is spelled. It goes through the URI rather than
// joining segments, so the write side and the read side cannot drift: a path
// this function returns is by construction a path Resolve produces for the URI
// this function's arguments describe. URINode returns that URI.
func (r Root) NodePath(day time.Time, session string, ord int, slug string) (string, error) {
	u, err := r.URINode(day, session, ord, slug)
	if err != nil {
		return "", err
	}
	return r.Resolve(u)
}

// URINode is NodePath's address half, for a caller that needs the citation
// rather than the file — a seal, a [[wikilink]], a supersedes list.
func (r Root) URINode(day time.Time, session string, ord int, slug string) (URI, error) {
	return NewURIMem(r.id, DayOf(day), session, ord, slug)
}

// TranscriptPath is NodePath's counterpart for transcripts/.
func (r Root) TranscriptPath(day time.Time, session string) (string, error) {
	u, err := r.URITranscript(day, session, LineSpan{})
	if err != nil {
		return "", err
	}
	return r.Resolve(u)
}

// URITranscript is the transcript address, with an optional line span. It is
// the value a memory node CITES: the deliberate absence in the memory design's
// file formats is that a node carries this URI and never a copy of the lines it
// names.
func (r Root) URITranscript(day time.Time, session string, lines LineSpan) (URI, error) {
	return NewURITxt(r.id, DayOf(day), session, lines)
}

// TaskDir is <install-root>/workspace/tasks/<name...>, and it is where the
// memory design's no-date rule lives.
//
// ⛔ NO ELEMENT OF name MAY BE DATE-SHAPED. The no-time-axis requirement puts
// subagent work on the NAME axis and deliberately off the time axis; a date
// segment under tasks/ is that axis leaking back in one directory at a time.
// The refusal is at the CONSTRUCTOR, which is the only stage at which it is
// cheap: by the time a grep over the tree can see the segment, the directory
// exists and something has written into it.
//
// ⚠ AND THE CONSTRUCTOR IS STRICTER THAN THE NO-DATE RULE'S OWN INTEGRATION
// GREP, on purpose. That grep is /(19|20)[0-9]{2}(-?[0-9]{2}){0,2}(/|$), and it
// does NOT match "s-20260901T175405.000Z" — which is the fourth case that
// rule's unit arm explicitly names — because the date is followed by "T" rather
// than by "/" or end-of-string. isDateShaped below matches a date-shaped RUN
// anywhere in a segment, so all four of that rule's named cases are refused.
// The discrepancy is stated here rather than fixed silently.
func (r Root) TaskDir(name ...string) (string, error) {
	if len(name) == 0 {
		return "", fmt.Errorf("%w: empty task name", ErrNotASegment)
	}
	for _, seg := range name {
		if err := checkSegment(seg); err != nil {
			return "", err
		}
		if isDateShaped(seg) {
			return "", fmt.Errorf("%w: %q", ErrTaskDateSegment, seg)
		}
	}
	return filepath.Join(append([]string{r.Tasks()}, name...)...), nil
}

// isDateShaped reports whether a path segment carries a date-shaped run of
// digits: a four-digit year beginning 19 or 20, optionally followed by one or
// two two-digit groups with optional hyphens. It looks ANYWHERE in the segment
// rather than only at its ends — see TaskDir's comment for the case that
// distinguishes the two.
//
// ⚠ It is a SYNTACTIC predicate over digits and it is honest about its reach:
// it cannot tell "2026-09-01" from a version number that happens to look like
// one, and it will refuse "release-2024". That direction is the safe one here
// — the no-date rule's failure mode is a date segment that got through, and a
// task named for a year can be renamed, while a time axis that leaked back in
// cannot be found by any instrument in this package.
func isDateShaped(seg string) bool {
	for i := 0; i+4 <= len(seg); i++ {
		if !(seg[i] == '1' && seg[i+1] == '9' || seg[i] == '2' && seg[i+1] == '0') {
			continue
		}
		if !isDigits(seg[i+2 : i+4]) {
			continue
		}
		return true
	}
	return false
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

// Slugify turns a title into the [a-z0-9-]{1,64} leaf a memory node is named
// by. It is TOTAL and DETERMINISTIC over its input: the same title always
// gives the same slug, and no clock, counter or random source is reachable
// from here.
//
// ⛔ THERE IS NO FALLBACK. A title that cannot become a slug returns
// ErrUnsluggable — not a generated stand-in, not a truncation, not a hash.
// A silent fallback is how two nodes get one name, and the node whose name
// lost is the one nobody finds again.
//
// ⚠ TRUNCATION IS A FALLBACK AND IS REFUSED. Two titles that agree for 64
// characters and diverge afterwards would truncate to ONE slug, so a title
// whose slug exceeds 64 bytes is an error the caller must answer by writing a
// shorter title. That is a cost, it is paid by the writer, and it is paid once.
//
// What it does do, and each of these is a normalisation rather than a guess:
// ASCII upper case folds to lower; any run of bytes that is not [a-z0-9] —
// spaces, punctuation, and every non-ASCII byte — collapses to a single
// hyphen; leading and trailing hyphens are trimmed.
func Slugify(title string) (string, error) {
	var b strings.Builder
	b.Grow(len(title))
	pendingHyphen := false
	for i := 0; i < len(title); i++ {
		c := title[i]
		switch {
		case c >= 'A' && c <= 'Z':
			c += 'a' - 'A'
			fallthrough
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			if pendingHyphen && b.Len() > 0 {
				b.WriteByte('-')
			}
			pendingHyphen = false
			b.WriteByte(c)
		default:
			pendingHyphen = true
		}
	}
	slug := b.String()
	if slug == "" {
		return "", fmt.Errorf("%w: %q has no [a-z0-9] byte in it", ErrUnsluggable, title)
	}
	// ★ THE LENGTH BOUND IS NOT RESTATED HERE, and that is a correction. The
	// first implementation carried its own `len(slug) > maxSlug` check beside
	// checkSlug's — TWO copies of one width, which is the defect internal/perm
	// names in its own package doc ("a width written down twice can disagree
	// with itself; a width derived cannot"). It was found by a mutant: the
	// duplicate check was disabled and the suite stayed GREEN, because
	// checkSlug refused the same value one line later. One bound now, in
	// checkSlug, and this call is the only place Slugify consults it.
	//
	// The result goes through the same acceptor a parsed slug does, so this
	// function cannot produce a value ParseURI would refuse — and the wrap
	// carries the reason a caller needs, which is that TRUNCATION IS A SILENT
	// RENAME and is therefore not offered.
	if err := checkSlug(slug); err != nil {
		return "", fmt.Errorf("%w: %q produced %q, which is not a usable leaf name "+
			"(shortening it here would be a silent rename): %w", ErrUnsluggable, title, slug, err)
	}
	return slug, nil
}
