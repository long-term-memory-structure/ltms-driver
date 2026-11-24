package memory

import (
	"errors"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// ---------------------------------------------------------------------------
// The round-trip rule — ParseURI(u.String()) == u for every constructible u,
// and ParseURI refuses an unknown scheme.
// ---------------------------------------------------------------------------

// gen is the generator for the property test. It is SEEDED FROM A CONSTANT, so
// a failure is reproducible: a property test whose counter-example cannot be
// re-run has told you there is a bug and not which one.
const genSeed = 0x0a2c8

// randomURI produces a value from the constructors, never by filling the
// struct. That is the definition of "constructible" the round-trip rule
// quantifies over: a hand-built URI can carry a field its scheme has no place
// to render, and the round trip is not claimed for one — see
// TestURIHandBuiltMalformedDoesNotRoundTrip, which asserts the parser REPORTS
// such a value rather than accepting it.
func randomURI(t *testing.T, rng *rand.Rand) URI {
	t.Helper()
	var auth ident.UUID
	// Byte 0 is drawn from the full range including zero, so the all-zero
	// authority is in the population — ParseURI's parse is syntactic and the
	// round-trip rule must hold over it. See ParseURI's comment.
	for i := range auth {
		auth[i] = byte(rng.Intn(256))
	}
	if rng.Intn(64) == 0 {
		auth = ident.UUID{} // force the zero authority into the sample
	}
	day, err := NewDay(1000+rng.Intn(9000), 1+rng.Intn(12), 1+rng.Intn(31))
	if err != nil {
		t.Fatalf("generator produced an invalid day: %v", err)
	}
	session := randomSession(rng)

	switch Schemes()[rng.Intn(len(Schemes()))] {
	case SchemeMem:
		u, err := NewURIMem(auth, day, session, 1+rng.Intn(9999), randomSlug(rng))
		if err != nil {
			t.Fatalf("generator produced an invalid mem URI: %v", err)
		}
		return u
	case SchemeTxt:
		var span LineSpan
		if rng.Intn(2) == 0 {
			from := 1 + rng.Intn(100000)
			span = LineSpan{From: from, To: from + rng.Intn(500)}
		}
		u, err := NewURITxt(auth, day, session, span)
		if err != nil {
			t.Fatalf("generator produced an invalid txt URI: %v", err)
		}
		return u
	default:
		var d strings.Builder
		for i := 0; i < 64; i++ {
			d.WriteByte("0123456789abcdef"[rng.Intn(16)])
		}
		u, err := NewURIDag(auth, d.String())
		if err != nil {
			t.Fatalf("generator produced an invalid dag URI: %v", err)
		}
		return u
	}
}

func randomSession(rng *rand.Rand) string {
	// Three fixed shapes plus a fuzzed one. The first is the memory design's
	// own session-id format, the second is that format with the ".subN"
	// suffix subagent.go appends to its parent's id, and the third is the
	// no-Z format newID minted before the session-id change, which the memory
	// design's session-id regex rejects. All three must be addressable: the
	// first is the format the memory design requires, the second is how a
	// subagent's id is formed from its parent's, and the third is what a store
	// written by an older binary holds, and refusing to address a file a store
	// already holds is not a fence, it is a blind spot. What newID mints now
	// is tested in internal/session (TestNewIDIsAnAddressableSegment).
	switch rng.Intn(4) {
	case 0:
		return "s-20260901T175405.000Z"
	case 1:
		return "s-20260901T175405.000Z.sub1"
	case 2:
		return "w-20260901T175405.000"
	default:
		const alpha = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-_"
		n := 1 + rng.Intn(40)
		var b strings.Builder
		// The first byte is never '.', which checkSegment refuses.
		b.WriteByte(alpha[rng.Intn(len(alpha)-3)])
		for i := 1; i < n; i++ {
			b.WriteByte(alpha[rng.Intn(len(alpha))])
		}
		s := b.String()
		if strings.HasSuffix(s, closeSuffix) {
			s += "x"
		}
		return s
	}
}

func randomSlug(rng *rand.Rand) string {
	const alpha = "abcdefghijklmnopqrstuvwxyz0123456789-"
	n := 1 + rng.Intn(64)
	b := make([]byte, n)
	for i := range b {
		b[i] = alpha[rng.Intn(len(alpha))]
	}
	// Trim the hyphens checkSlug refuses at the ends.
	s := strings.Trim(string(b), "-")
	if s == "" {
		s = "a"
	}
	return s
}

// TestURIRoundTrips is the round-trip rule, as a property over generated
// values.
func TestURIRoundTrips(t *testing.T) {
	rng := rand.New(rand.NewSource(genSeed))
	const n = 5000

	// ⚠ The population is asserted before the property. A property test that
	// generated nothing would pass, and a green over an empty population has
	// measured nothing — the memory design's own subject-probe rule.
	seen := map[Scheme]int{}
	for i := 0; i < n; i++ {
		u := randomURI(t, rng)
		seen[u.Scheme]++
		s := u.String()
		got, err := ParseURI(s)
		if err != nil {
			t.Fatalf("ParseURI(%q) errored on a constructible URI (%+v): %v", s, u, err)
		}
		if got != u {
			t.Fatalf("round trip changed the value\n  built  %+v\n  text   %q\n  parsed %+v", u, s, got)
		}
		// And the text round-trips too, which catches a parser that
		// normalises two spellings onto one value.
		if again := got.String(); again != s {
			t.Fatalf("String is not stable: %q then %q", s, again)
		}
	}
	for _, sc := range Schemes() {
		if seen[sc] == 0 {
			t.Fatalf("the generator produced no %s URI in %d draws: the property was never tested for that scheme", sc, n)
		}
	}
	t.Logf("population: %d values — mem %d, txt %d, dag %d", n, seen[SchemeMem], seen[SchemeTxt], seen[SchemeDag])
}

// TestParseURIRefusesUnknownScheme asserts an ERROR, not a value. This is the
// half of the round-trip rule that a round-trip test cannot reach: a parser
// that defaulted an unknown scheme to mem would round-trip perfectly and would
// be wrong.
func TestParseURIRefusesUnknownScheme(t *testing.T) {
	id, err := ident.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		"txn://" + id.String() + "/2026/09/01/s-1", // the spec's own superseded spelling
		"MEM://" + id.String() + "/2026/09/01/s.close/0001-a",
		"http://" + id.String() + "/2026/09/01/s-1",
		"file://" + id.String() + "/2026/09/01/s-1",
		"://" + id.String() + "/2026/09/01/s-1",
		"9://" + id.String() + "/x",
		"mem" + id.String(), // no "://" at all
	} {
		got, err := ParseURI(s)
		if err == nil {
			t.Errorf("ParseURI(%q) returned a value %+v and no error", s, got)
			continue
		}
		if got != (URI{}) {
			t.Errorf("ParseURI(%q) returned an error AND a non-zero value %+v", s, got)
		}
		if !errors.Is(err, ErrScheme) && !errors.Is(err, ErrMalformedURI) {
			t.Errorf("ParseURI(%q) error is neither ErrScheme nor ErrMalformedURI: %v", s, err)
		}
	}
	// And the three that ARE the vocabulary parse.
	for _, w := range []string{"mem", "txt", "dag"} {
		if _, err := ParseScheme(w); err != nil {
			t.Errorf("ParseScheme(%q) refused a real scheme: %v", w, err)
		}
	}
}

// TestParseURIRefusesMalformed covers every refusal that is not the scheme.
func TestParseURIRefusesMalformed(t *testing.T) {
	id, err := ident.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	a := id.String()
	for _, c := range []struct{ name, uri string }{
		{"mem: too few segments", "mem://" + a + "/2026/09/01/s.close"},
		{"mem: too many segments", "mem://" + a + "/2026/09/01/s.close/0001-a/b"},
		{"mem: no .close on the directory", "mem://" + a + "/2026/09/01/s/0001-a"},
		{"mem: ordinal not four digits", "mem://" + a + "/2026/09/01/s.close/1-a"},
		{"mem: ordinal zero", "mem://" + a + "/2026/09/01/s.close/0000-a"},
		{"mem: empty slug", "mem://" + a + "/2026/09/01/s.close/0001-"},
		{"mem: upper-case slug", "mem://" + a + "/2026/09/01/s.close/0001-Aa"},
		{"mem: slug with a slash cannot even reach checkSlug", "mem://" + a + "/2026/09/01/s.close/0001-a/b"},
		{"mem: month 13", "mem://" + a + "/2026/13/01/s.close/0001-a"},
		{"mem: day 00", "mem://" + a + "/2026/09/00/s.close/0001-a"},
		{"mem: three-digit year", "mem://" + a + "/999/09/01/s.close/0001-a"},
		{"mem: unpadded month", "mem://" + a + "/2026/9/01/s.close/0001-a"},
		{"mem: session is a dot", "mem://" + a + "/2026/09/01/..close/0001-a"},
		{"txt: too many segments", "txt://" + a + "/2026/09/01/s/extra"},
		{"txt: too few segments", "txt://" + a + "/2026/09/01"},
		{"txt: empty session", "txt://" + a + "/2026/09/01/"},
		{"txt: span not L-form", "txt://" + a + "/2026/09/01/s#12-40"},
		{"txt: span reversed", "txt://" + a + "/2026/09/01/s#L40-L12"},
		{"txt: span from zero", "txt://" + a + "/2026/09/01/s#L0-L4"},
		{"txt: span with a leading zero", "txt://" + a + "/2026/09/01/s#L01-L4"},
		{"txt: span not numeric", "txt://" + a + "/2026/09/01/s#La-Lb"},
		{"dag: digest too short", "dag://" + a + "/" + strings.Repeat("a", 63)},
		{"dag: digest upper case", "dag://" + a + "/" + strings.Repeat("A", 64)},
		{"dag: extra segment", "dag://" + a + "/" + strings.Repeat("a", 64) + "/x"},
		{"authority not a UUID", "mem://not-a-uuid/2026/09/01/s.close/0001-a"},
		{"authority upper case", "mem://" + strings.ToUpper(a) + "/2026/09/01/s.close/0001-a"},
		{"no authority", "mem:///2026/09/01/s.close/0001-a"},
	} {
		if got, err := ParseURI(c.uri); err == nil {
			t.Errorf("%s: ParseURI(%q) accepted it and returned %+v", c.name, c.uri, got)
		}
	}
}

// TestURIHandBuiltMalformedDoesNotRoundTrip is the honest boundary of the
// round-trip rule, and it is the test that FOUND the defect String now carries
// a fence against.
//
// That rule quantifies over CONSTRUCTIBLE values. A URI assembled field by
// field can hold a fact its scheme has no place to render — a slug on a dag
// address, a line span on a mem address. Rendering such a value BY FIELD
// produced a perfectly valid address with the extra field silently dropped, and
// ParseURI accepted it: this test went red on exactly that, against the first
// implementation. String now renders an invalid URI as invalidURIText, so the
// malformation is reported rather than laundered into a plausible name.
func TestURIHandBuiltMalformedDoesNotRoundTrip(t *testing.T) {
	id, err := ident.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	day, err := NewDay(2026, 9, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		u    URI
	}{
		{"a mem address carrying a line span", URI{
			Scheme: SchemeMem, Authority: id, Day: day, Session: "s-1", Ordinal: 1, Slug: "a",
			Lines: LineSpan{From: 1, To: 2}}},
		{"a dag address carrying a slug", URI{
			Scheme: SchemeDag, Authority: id, Digest: strings.Repeat("a", 64), Slug: "a"}},
		{"a txt address carrying an ordinal", URI{
			Scheme: SchemeTxt, Authority: id, Day: day, Session: "s-1", Ordinal: 7}},
		{"a scheme nobody set", URI{Authority: id, Day: day, Session: "s-1"}},
	} {
		text := c.u.String()
		if text != invalidURIText {
			t.Errorf("%s: String rendered a malformed URI as %q — a plausible address for a value nobody can hold", c.name, text)
		}
		got, err := ParseURI(text)
		if err == nil {
			t.Errorf("%s: ParseURI accepted %q and returned %+v — the drop is silent", c.name, text, got)
		}
		// And validate refuses the same value at the constructor's door, so
		// no constructor can hand one out in the first place.
		if err := c.u.validate(); err == nil {
			t.Errorf("%s: validate accepted %+v", c.name, c.u)
		}
	}
}

// TestSchemeHasNoOrdering is internal/ident's Kind register applied here: the
// numeric values are table indices, so nothing in this package may compare two
// schemes with < or >. The fence is a source read, and prohibitions_test.go is
// where it lives; this test asserts the weaker fact the table can carry —
// String returns "" for every value outside the vocabulary, so a scheme
// invented by arithmetic renders as nothing rather than as a plausible word.
func TestSchemeHasNoOrdering(t *testing.T) {
	for _, s := range []Scheme{SchemeUnset, schemeMax, schemeMax + 1, Scheme(200)} {
		if got := s.String(); got != "" {
			t.Errorf("Scheme(%d).String() = %q, want \"\"", s, got)
		}
	}
	if len(Schemes()) != int(schemeMax)-1 {
		t.Errorf("Schemes() has %d entries, the table has %d real ones", len(Schemes()), int(schemeMax)-1)
	}
	for _, s := range Schemes() {
		if s.String() == "" {
			t.Errorf("Schemes() returned %d, which has no word", s)
		}
	}
}

// TestDayIsSubjectTimeAndComparable pins the two properties the round-trip rule
// depends on: a Day is comparable with == across construction routes, and DayOf
// takes the day in the value's OWN location rather than converting to UTC — the
// memory design's separation of subject time from authorship time.
func TestDayIsSubjectTimeAndComparable(t *testing.T) {
	built, err := NewDay(2026, 9, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := DayOf(time.Date(2026, 9, 1, 23, 59, 59, 0, time.UTC)); got != built {
		t.Errorf("DayOf(UTC) = %+v, want %+v", got, built)
	}
	// The same instant in a zone where it is still the 1st, and in one where
	// it is already the 2nd. DayOf reports what the CALLER's clock says,
	// which is the whole of the subject-time rule.
	east := time.FixedZone("east", 14*3600)
	if got := DayOf(time.Date(2026, 9, 2, 1, 0, 0, 0, east)); got != (Day{2026, 9, 2}) {
		t.Errorf("DayOf in +14 = %+v, want 2026/09/02", got)
	}
	// time.Time would have failed the == this whole type exists to permit.
	now := time.Now()
	if DayOf(now) != DayOf(now.Round(0)) {
		t.Error("DayOf is not stable across a monotonic-clock strip; the Day type has failed its one job")
	}
	for _, bad := range [][3]int{{999, 9, 1}, {10000, 9, 1}, {2026, 0, 1}, {2026, 13, 1}, {2026, 9, 0}, {2026, 9, 32}} {
		if _, err := NewDay(bad[0], bad[1], bad[2]); !errors.Is(err, ErrDay) {
			t.Errorf("NewDay%v = %v, want ErrDay", bad, err)
		}
	}
}

// TestSessionIDIsOneSegment is the half of the memory design's session-id rule
// that lives in this package. The other half — the UTC pattern — is
// internal/session's newID and is deliberately NOT asserted here; see
// ErrNotASegment's comment.
func TestSessionIDIsOneSegment(t *testing.T) {
	id, err := ident.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	day, _ := NewDay(2026, 9, 1)

	for _, bad := range []string{"", "a/b", `a\b`, "..", ".", ".hidden", "a\x00b", "a\nb"} {
		if _, err := NewURITxt(id, day, bad, LineSpan{}); !errors.Is(err, ErrNotASegment) {
			t.Errorf("NewURITxt session %q = %v, want ErrNotASegment", bad, err)
		}
	}
	// ⚠ The ".close" ban is a MEM-ONLY rule and the asymmetry is deliberate.
	// A mem node's parent directory is "<session>.close", so a session id that
	// already ended in ".close" would make that directory name ambiguous —
	// two different sessions could produce one directory. A transcript path
	// has no such suffix, and the close session the close-session requirement
	// names has a transcript of its own, so refusing it for txt:// would make a
	// real file unaddressable.
	if _, err := NewURIMem(id, day, "s-1"+closeSuffix, 1, "a"); !errors.Is(err, ErrNotASegment) {
		t.Errorf("NewURIMem session %q = %v, want ErrNotASegment", "s-1"+closeSuffix, err)
	}
	if _, err := NewURITxt(id, day, "s-1"+closeSuffix, LineSpan{}); err != nil {
		t.Errorf("NewURITxt refused the close session's own transcript: %v", err)
	}
	// ⚠ AND IDS OF THESE THREE SHAPES MUST BE ADDRESSABLE: the memory design's
	// own format, spawnSubagent's ".subN" suffix on it, and the no-Z format
	// newID minted before the session-id change, which a store written then
	// still holds. The memory design's session-id regex rejects the second and
	// the third. A parser that enforced it would refuse the id spawnSubagent
	// gives a subagent, and could not name the transcripts that a store written
	// before the session-id change holds under ids of the third shape. What
	// newID mints now is tested in internal/session
	// (TestNewIDIsAnAddressableSegment).
	for _, good := range []string{
		"s-20260901T175405.000Z",      // the memory design's format
		"s-20260901T175405.000Z.sub1", // spawnSubagent's suffix on that format
		"s-20260901T175405.000",       // newID's format before the session-id change, no Z
	} {
		if _, err := NewURITxt(id, day, good, LineSpan{}); err != nil {
			t.Errorf("NewURITxt refused a session id of a shape it must address: %q: %v", good, err)
		}
	}
}
