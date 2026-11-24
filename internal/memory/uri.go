package memory

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// Scheme is the first word of a URI, and it is the RULE the address is
// governed by rather than a transport.
//
// ⛔ NO ORDERING IS DEFINED ON Scheme. The numeric values are table indices and
// are never compared with < or >. There is no "more mutable than": the three
// disciplines are different kinds, not degrees, and a comparison here would be
// a ranking nobody wrote. The register is internal/ident's Kind, and the
// reasoning transfers unchanged.
type Scheme uint8

const (
	// SchemeUnset is the zero value and it is INVALID. Constructors and the
	// parser reject it; String renders it as the empty string so a URI that
	// escaped with one cannot be mistaken for a well-formed address.
	SchemeUnset Scheme = iota

	// SchemeMem names a memory node. AUTHORED, and it may be SUPERSEDED —
	// never overwritten and never deleted (the memory design): a node removed
	// to remove its content also removes the record that a decision was made.
	SchemeMem

	// SchemeTxt names a transcript. The PATH is authored; the BODY is FROZEN.
	// It is never edited, ever, which is what makes "#L12-L40" an address
	// rather than a guess about a file that may have moved under it.
	SchemeTxt

	// SchemeDag names a DAG object or blob by its content hash. CAUSED, and
	// immutable by construction: the name IS the content, so there is nothing
	// for a discipline to enforce.
	SchemeDag

	// schemeMax is the table width. It is UNEXPORTED for internal/ident's
	// reason: it is the size of a table this package authors, not a bound any
	// caller should read or iterate to.
	schemeMax
)

// schemeWord is the wire spelling of each scheme, indexed by the constant.
// Written as a table rather than as a switch so that the parser and the
// renderer read the SAME four strings — two spellings of one vocabulary is how
// a writer and a reader come to disagree about an address.
var schemeWord = [schemeMax]string{
	SchemeUnset: "",
	SchemeMem:   "mem",
	SchemeTxt:   "txt",
	SchemeDag:   "dag",
}

// String is the scheme word, or "" for SchemeUnset and for any value outside
// the table. It does NOT render an unknown scheme as a number: a URI carrying
// one must be unparseable, and "9://x" would parse.
func (s Scheme) String() string {
	if s <= SchemeUnset || s >= schemeMax {
		return ""
	}
	return schemeWord[s]
}

// ParseScheme reads exactly one of "mem", "txt", "dag" and NOTHING ELSE.
// Upper case, trailing "://" and the spec's superseded "txn" spelling are all
// refused with ErrScheme — the scheme word carries the mutability rule, so a
// widened parse is a second door into a discipline.
func ParseScheme(s string) (Scheme, error) {
	for i := SchemeMem; i < schemeMax; i++ {
		if schemeWord[i] == s {
			return i, nil
		}
	}
	return SchemeUnset, fmt.Errorf("%w: %q", ErrScheme, s)
}

// Schemes returns the three real schemes, derived from the table width. A
// population is derived here, never authored at a call site — internal/perm's
// ruling, and the reason is that a width written down twice can disagree with
// itself.
func Schemes() []Scheme {
	out := make([]Scheme, 0, schemeMax-1)
	for i := SchemeMem; i < schemeMax; i++ {
		out = append(out, i)
	}
	return out
}

// Day is the SUBJECT-TIME day segment of an address: the day of the session
// being written about, never the day the writing happened. The memory design's
// day-segment section is the whole of the reasoning — the authorship day lives
// in the seal, which is caused, and the two are deliberately not derivable from
// each other, so a consolidation that ran three days late is visible as exactly
// that.
//
// ★ IT IS THREE INTS AND NOT A time.Time, AND THE ROUND-TRIP RULE IS WHY. That
// rule is ParseURI(u.String()) == u, an equality over the whole struct.
// time.Time is comparable with == and compares WRONG for this purpose: it
// carries a monotonic reading and a *Location, so a value from time.Now() never
// equals the parsed value even when both name the same calendar day. A URI with
// a time.Time field could not satisfy the round-trip rule even with a perfectly
// correct parser. The constructors still take a time.Time, because that is what
// a caller has; DayOf is the door where it narrows.
type Day struct {
	Year  int
	Month int
	Dom   int // day of month
}

// DayOf takes the calendar day of t IN ITS OWN LOCATION. It does not convert
// to UTC: the caller decides which clock names the subject day, and a silent
// conversion here would move a node between two directories depending on the
// hour it was written — the authorship-time leak the memory design's
// day-segment section separates out.
func DayOf(t time.Time) Day {
	y, m, d := t.Date()
	return Day{Year: y, Month: int(m), Dom: d}
}

// NewDay validates a day against what the three path segments can render and
// parse back. The check is SYNTACTIC — see ErrDay.
func NewDay(year, month, dom int) (Day, error) {
	d := Day{Year: year, Month: month, Dom: dom}
	if err := d.validate(); err != nil {
		return Day{}, err
	}
	return d, nil
}

func (d Day) validate() error {
	switch {
	case d.Year < 1000 || d.Year > 9999:
		return fmt.Errorf("%w: year %d is not four digits", ErrDay, d.Year)
	case d.Month < 1 || d.Month > 12:
		return fmt.Errorf("%w: month %d", ErrDay, d.Month)
	case d.Dom < 1 || d.Dom > 31:
		return fmt.Errorf("%w: day %d", ErrDay, d.Dom)
	}
	return nil
}

// IsZero reports the one invalid value, matching internal/ident's discipline
// that a zero value names "nobody said" and never "the usual one".
func (d Day) IsZero() bool { return d == Day{} }

// String is the three path segments, "YYYY/MM/DD", zero-padded. It is the
// address form, so it is also what a reader sees in a tree listing.
func (d Day) String() string { return fmt.Sprintf("%04d/%02d/%02d", d.Year, d.Month, d.Dom) }

// LineSpan is an inclusive, ONE-BASED line range in a frozen transcript body.
// The zero value means "no span" — the whole file — which is why From is one-
// based: a zero From would be indistinguishable from an absent span.
type LineSpan struct {
	From int
	To   int
}

// IsZero reports the absent span.
func (l LineSpan) IsZero() bool { return l == LineSpan{} }

func (l LineSpan) validate() error {
	if l.IsZero() {
		return nil
	}
	if l.From < 1 || l.To < l.From {
		return fmt.Errorf("%w: line span L%d-L%d", ErrMalformedURI, l.From, l.To)
	}
	return nil
}

// String is the fragment form, "#L12-L40", or "" for the absent span.
func (l LineSpan) String() string {
	if l.IsZero() {
		return ""
	}
	return fmt.Sprintf("#L%d-L%d", l.From, l.To)
}

// closeSuffix is the directory-name suffix the memory design's URI section
// gives a memory node's parent: "<session-id>.close". It is written down ONCE,
// here, because the renderer and the parser must strip and add the same string,
// and because NewURIMem refuses a session id that already ends in it — an id
// ending in ".close" would make the directory name ambiguous, and an ambiguous
// segment is not an address.
const closeSuffix = ".close"

// transcriptExt and nodeExt are the leaf extensions of the two authored file
// kinds. They are NOT part of the URI — a URI names the node, the filesystem
// names the file — so they live beside the resolver and not inside the parse.
const (
	transcriptExt = ".jsonl"
	nodeExt       = ".md"
)

// URI is a parsed address. Every field is comparable, so a URI is comparable
// with ==, which is what makes the round-trip rule a property over the whole
// value rather than a field-by-field comparison somebody has to keep in step
// with the struct.
//
// Which fields are populated is decided ENTIRELY by Scheme:
//
//	mem://<install>/<YYYY>/<MM>/<DD>/<session>.close/<NNNN>-<slug>
//	  Authority, Day, Session, Ordinal, Slug
//	txt://<install>/<YYYY>/<MM>/<DD>/<session>[#L<from>-L<to>]
//	  Authority, Day, Session, Lines
//	dag://<install>/<sha256>
//	  Authority, Digest
//
// Every field not listed for a scheme is the zero value, and ParseURI refuses
// text that would fill one — so a URI cannot carry a fact its scheme has no
// place to render, which is the state in which String and ParseURI disagree.
type URI struct {
	Scheme    Scheme
	Authority ident.UUID
	Day       Day
	Session   string
	Ordinal   int
	Slug      string
	Digest    string
	Lines     LineSpan
}

// NewURIMem builds a memory-node address and is the only door to one that
// validates. The session id is checked for segment-hood, never against the
// session-id rule's UTC pattern — see ErrNotASegment.
func NewURIMem(authority ident.UUID, day Day, session string, ord int, slug string) (URI, error) {
	u := URI{Scheme: SchemeMem, Authority: authority, Day: day, Session: session, Ordinal: ord, Slug: slug}
	if err := u.validate(); err != nil {
		return URI{}, err
	}
	return u, nil
}

// NewURITxt builds a transcript address. Pass the zero LineSpan for the whole
// file.
func NewURITxt(authority ident.UUID, day Day, session string, lines LineSpan) (URI, error) {
	u := URI{Scheme: SchemeTxt, Authority: authority, Day: day, Session: session, Lines: lines}
	if err := u.validate(); err != nil {
		return URI{}, err
	}
	return u, nil
}

// NewURIDag builds a citation of a DAG object or blob by its content hash.
//
// ⚠ It does not resolve here — see Root.Resolve — and this package never
// computes a digest. A dag:// URI is something a caller was HANDED by the
// store; minting one here would be this package authoring a name whose whole
// meaning is that it was caused elsewhere.
func NewURIDag(authority ident.UUID, digest string) (URI, error) {
	u := URI{Scheme: SchemeDag, Authority: authority, Digest: digest}
	if err := u.validate(); err != nil {
		return URI{}, err
	}
	return u, nil
}

// validate is the ONE place a URI's well-formedness is decided. The
// constructors call it, and ParseURI calls it on the value it has assembled —
// so a parsed URI and a constructed URI are held to exactly one grammar, and
// the round-trip rule cannot be satisfied by a parser that is laxer than the
// constructor.
func (u URI) validate() error {
	if u.Scheme <= SchemeUnset || u.Scheme >= schemeMax {
		return fmt.Errorf("%w: %d", ErrScheme, u.Scheme)
	}
	// The fields each scheme has NO place for must be zero. Checked as an
	// exhaustive statement per scheme rather than as "the ones I remembered",
	// because a field added to the struct with no case here is a fact the
	// renderer would drop and the round trip would report.
	switch u.Scheme {
	case SchemeMem:
		if err := u.Day.validate(); err != nil {
			return err
		}
		if err := checkSegment(u.Session); err != nil {
			return err
		}
		if strings.HasSuffix(u.Session, closeSuffix) {
			return fmt.Errorf("%w: session id already ends in %q, which makes the directory name ambiguous: %q",
				ErrNotASegment, closeSuffix, u.Session)
		}
		if u.Ordinal < 1 || u.Ordinal > 9999 {
			return fmt.Errorf("%w: %d, want 1..9999", ErrOrdinal, u.Ordinal)
		}
		if err := checkSlug(u.Slug); err != nil {
			return err
		}
		if u.Digest != "" || !u.Lines.IsZero() {
			return fmt.Errorf("%w: a mem:// address has no digest and no line span", ErrMalformedURI)
		}
	case SchemeTxt:
		if err := u.Day.validate(); err != nil {
			return err
		}
		if err := checkSegment(u.Session); err != nil {
			return err
		}
		if err := u.Lines.validate(); err != nil {
			return err
		}
		if u.Ordinal != 0 || u.Slug != "" || u.Digest != "" {
			return fmt.Errorf("%w: a txt:// address has no ordinal, slug or digest", ErrMalformedURI)
		}
	case SchemeDag:
		if err := checkDigest(u.Digest); err != nil {
			return err
		}
		if !u.Day.IsZero() || u.Session != "" || u.Ordinal != 0 || u.Slug != "" || !u.Lines.IsZero() {
			return fmt.Errorf("%w: a dag:// address is a digest and nothing else", ErrMalformedURI)
		}
	}
	return nil
}

// invalidURIText is what String renders for a URI that is not well-formed. It
// carries no "://" so ParseURI refuses it, and it is not a plausible address,
// which is the whole point — see String.
const invalidURIText = "memory.URI(invalid)"

// String renders the canonical text form.
//
// ⚠ It has no error return, which is deliberate and is the reason validate
// exists: a URI that came out of a constructor or out of ParseURI is already
// well-formed, and a String that could fail would put an error path in every
// log line and every seal.
//
// ★ A MALFORMED URI RENDERS AS invalidURIText AND NOT AS ITS FIELDS. This was
// measured rather than assumed: a hand-built URI{Scheme: SchemeMem, …, Lines:
// {1,2}} rendered by field would produce a PERFECTLY VALID mem:// address with
// the line span silently dropped, and ParseURI would accept it. A name that is
// confidently wrong is worse than no name — internal/ident published exactly
// this ruling about the stale pid, "every comparison against it succeeds and
// is wrong" — so the invalid value renders as something no parser accepts and
// no reader mistakes for an address.
func (u URI) String() string {
	if err := u.validate(); err != nil {
		return invalidURIText
	}
	var b strings.Builder
	b.WriteString(u.Scheme.String())
	b.WriteString("://")
	b.WriteString(u.Authority.String())
	switch u.Scheme {
	case SchemeMem:
		b.WriteByte('/')
		b.WriteString(u.Day.String())
		b.WriteByte('/')
		b.WriteString(u.Session)
		b.WriteString(closeSuffix)
		b.WriteByte('/')
		fmt.Fprintf(&b, "%04d-%s", u.Ordinal, u.Slug)
	case SchemeTxt:
		b.WriteByte('/')
		b.WriteString(u.Day.String())
		b.WriteByte('/')
		b.WriteString(u.Session)
		b.WriteString(u.Lines.String())
	case SchemeDag:
		b.WriteByte('/')
		b.WriteString(u.Digest)
	}
	return b.String()
}

// ParseURI reads the canonical form and NOTHING ELSE.
//
// It refuses an unknown scheme with ErrScheme — an ERROR and never a value,
// because a URI whose discipline was defaulted is an address governed by a
// rule nobody chose.
//
// ⚠ THE AUTHORITY PARSE IS SYNTACTIC, and this follows ident.ParseUUID's own
// published ruling verbatim: "the all-zero text parses to UUID{} and returns
// no error; UUID{} is rejected by IsZero at the sites that care, not here, so
// that the codec pair round-trips over every value of the type." Rejecting the
// zero authority here would make the round-trip rule FALSE for a value the type
// admits. Root.Resolve and NewRoot are the sites that care.
func ParseURI(s string) (URI, error) {
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok {
		return URI{}, fmt.Errorf("%w: no \"://\": %q", ErrMalformedURI, s)
	}
	sc, err := ParseScheme(scheme)
	if err != nil {
		return URI{}, err
	}

	// The line-span fragment is cut FIRST and only for txt://, so a "#" in any
	// other position is an ordinary byte that segment and slug checks refuse
	// rather than a fragment the parser silently accepted.
	var lines LineSpan
	if sc == SchemeTxt {
		if body, frag, hasFrag := strings.Cut(rest, "#"); hasFrag {
			rest = body
			if lines, err = parseLineSpan(frag); err != nil {
				return URI{}, err
			}
		}
	}

	seg := strings.Split(rest, "/")
	u := URI{Scheme: sc, Lines: lines}
	if len(seg) == 0 || seg[0] == "" {
		return URI{}, fmt.Errorf("%w: no authority: %q", ErrMalformedURI, s)
	}
	if u.Authority, err = ident.ParseUUID(seg[0]); err != nil {
		return URI{}, fmt.Errorf("%w: authority: %w", ErrMalformedURI, err)
	}

	switch sc {
	case SchemeMem:
		// <install>/YYYY/MM/DD/<session>.close/<NNNN>-<slug>
		if len(seg) != 6 {
			return URI{}, fmt.Errorf("%w: a mem:// address has 6 segments, got %d: %q", ErrMalformedURI, len(seg), s)
		}
		if u.Day, err = parseDay(seg[1], seg[2], seg[3]); err != nil {
			return URI{}, err
		}
		dir := seg[4]
		if !strings.HasSuffix(dir, closeSuffix) {
			return URI{}, fmt.Errorf("%w: the session directory must end in %q, got %q", ErrMalformedURI, closeSuffix, dir)
		}
		u.Session = strings.TrimSuffix(dir, closeSuffix)
		if u.Ordinal, u.Slug, err = parseLeaf(seg[5]); err != nil {
			return URI{}, err
		}
	case SchemeTxt:
		// <install>/YYYY/MM/DD/<session>
		if len(seg) != 5 {
			return URI{}, fmt.Errorf("%w: a txt:// address has 5 segments, got %d: %q", ErrMalformedURI, len(seg), s)
		}
		if u.Day, err = parseDay(seg[1], seg[2], seg[3]); err != nil {
			return URI{}, err
		}
		u.Session = seg[4]
	case SchemeDag:
		// <install>/<sha256>
		if len(seg) != 2 {
			return URI{}, fmt.Errorf("%w: a dag:// address has 2 segments, got %d: %q", ErrMalformedURI, len(seg), s)
		}
		u.Digest = seg[1]
	}

	// The assembled value goes through the SAME validator the constructors
	// use. This is what makes ParseURI(u.String()) == u a property of one
	// grammar rather than an agreement between two.
	if err := u.validate(); err != nil {
		return URI{}, err
	}
	return u, nil
}

// parseDay reads the three segments as exactly four, two and two digits. The
// widths are checked rather than left to strconv, because strconv.Atoi accepts
// "9", "+9" and " 9", none of which the renderer can produce — and a parser
// laxer than its renderer is how a round trip passes over values the writer
// can never write.
func parseDay(y, m, d string) (Day, error) {
	yy, err1 := fixedDigits(y, 4)
	mm, err2 := fixedDigits(m, 2)
	dd, err3 := fixedDigits(d, 2)
	for _, err := range []error{err1, err2, err3} {
		if err != nil {
			return Day{}, fmt.Errorf("%w: day segments %q/%q/%q: %w", ErrMalformedURI, y, m, d, err)
		}
	}
	day := Day{Year: yy, Month: mm, Dom: dd}
	if err := day.validate(); err != nil {
		return Day{}, err
	}
	return day, nil
}

// parseLeaf reads "<NNNN>-<slug>" — four digits, a hyphen, and the slug.
//
// ⚠ The cut is at the FIRST hyphen and the ordinal width is fixed, so a slug
// that itself contains hyphens (every multi-word slug does) is not split.
func parseLeaf(leaf string) (int, string, error) {
	if len(leaf) < 6 || leaf[4] != '-' {
		return 0, "", fmt.Errorf("%w: leaf must be <NNNN>-<slug>, got %q", ErrMalformedURI, leaf)
	}
	ord, err := fixedDigits(leaf[:4], 4)
	if err != nil {
		return 0, "", fmt.Errorf("%w: leaf ordinal: %w", ErrMalformedURI, err)
	}
	return ord, leaf[5:], nil
}

// parseLineSpan reads "L<from>-L<to>". A fragment that is present and does not
// parse is an ERROR, never a dropped span: silently discarding it would turn a
// citation of forty lines into a citation of a whole transcript.
func parseLineSpan(frag string) (LineSpan, error) {
	bad := func() (LineSpan, error) {
		return LineSpan{}, fmt.Errorf("%w: line span must be L<from>-L<to>, got %q", ErrMalformedURI, frag)
	}
	from, to, ok := strings.Cut(frag, "-")
	if !ok || !strings.HasPrefix(from, "L") || !strings.HasPrefix(to, "L") {
		return bad()
	}
	f, err1 := strconv.Atoi(from[1:])
	t, err2 := strconv.Atoi(to[1:])
	if err1 != nil || err2 != nil {
		return bad()
	}
	// Reject the leading-zero and sign spellings Atoi accepts but String can
	// never emit, for parseDay's reason.
	if from[1:] != strconv.Itoa(f) || to[1:] != strconv.Itoa(t) {
		return bad()
	}
	span := LineSpan{From: f, To: t}
	if err := span.validate(); err != nil {
		return LineSpan{}, err
	}
	return span, nil
}

// fixedDigits reads exactly n ASCII digits. Written out rather than delegated
// to strconv for the reason in parseDay's comment.
func fixedDigits(s string, n int) (int, error) {
	if len(s) != n {
		return 0, fmt.Errorf("want %d digits, got %q", n, s)
	}
	v := 0
	for i := 0; i < n; i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("%q is not a digit in %q", string(c), s)
		}
		v = v*10 + int(c-'0')
	}
	return v, nil
}

// checkSegment is the single-path-segment predicate, and it is the memory
// design's session-id rule's segment half. It is used for the session id and
// for every task-path element.
func checkSegment(s string) error {
	switch {
	case s == "":
		return fmt.Errorf("%w: empty", ErrNotASegment)
	case s == "." || s == "..":
		return fmt.Errorf("%w: %q traverses", ErrNotASegment, s)
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '/' || c == '\\' || c < 0x20 || c == 0x7f {
			return fmt.Errorf("%w: %q contains %q", ErrNotASegment, s, string(c))
		}
	}
	// ".." anywhere as a component is impossible once "/" is refused, but a
	// leading ".." followed by more text is still a name a shell will resolve
	// oddly, so a segment may not START with a dot either. That also keeps a
	// memory node out of the class of files tree and ls hide by default —
	// the legible-layout requirement asks for a namespace that is LEGIBLE, and
	// an invisible file is not.
	if s[0] == '.' {
		return fmt.Errorf("%w: %q starts with a dot", ErrNotASegment, s)
	}
	return nil
}

// maxSlug is the leaf name's width, and it is written down EXACTLY ONCE. Both
// Slugify and the parser reach it through checkSlug, because a width written
// down twice can disagree with itself — internal/perm's ruling, and a mutant
// proved this package had committed it: a duplicate bound in Slugify was
// disabled and the suite stayed green.
const maxSlug = 64

// checkSlug holds the leaf name to [a-z0-9-]{1,maxSlug}, the shape the memory
// design's URI section names. It is separate from Slugify: Slugify PRODUCES a
// slug from prose, this ACCEPTS one, and the two are separate so that a slug
// arriving from a parsed URI is held to the same shape as one this package
// generated.
func checkSlug(s string) error {
	if len(s) < 1 || len(s) > maxSlug {
		return fmt.Errorf("%w: slug %q is %d bytes, want 1..%d", ErrMalformedURI, s, len(s), maxSlug)
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-'
		if !ok {
			return fmt.Errorf("%w: slug %q contains %q, want [a-z0-9-]", ErrMalformedURI, s, string(c))
		}
	}
	if s[0] == '-' || s[len(s)-1] == '-' {
		return fmt.Errorf("%w: slug %q has a leading or trailing hyphen", ErrMalformedURI, s)
	}
	return nil
}

// checkDigest holds a dag:// name to 64 lower-case hex characters — the text
// form of a SHA-256, which is what internal/dag names its objects and blobs by.
// Upper case is refused for ident.ParseUUID's reason: a second spelling of an
// identifier that is compared with == is not a convenience.
func checkDigest(s string) error {
	if len(s) != 64 {
		return fmt.Errorf("%w: digest %q is %d characters, want 64", ErrMalformedURI, s, len(s))
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
		if !ok {
			return fmt.Errorf("%w: digest %q contains %q, want lower-case hex", ErrMalformedURI, s, string(c))
		}
	}
	return nil
}
