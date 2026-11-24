package memory

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// testRoot builds a Root over a temp dir. It returns the install id too,
// because every URI a test builds has to carry it.
func testRoot(t *testing.T) (Root, ident.UUID) {
	t.Helper()
	id, err := ident.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRoot(t.TempDir(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r, id
}

func TestNewRootRefusesWhatItCannotAddressFrom(t *testing.T) {
	id, err := ident.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		root string
		id   ident.UUID
	}{
		{"empty root", "", id},
		{"relative root", "install", id},
		{"dot-relative root", "./install", id},
		{"zero install id", "/tmp/install", ident.UUID{}},
	} {
		if got, err := NewRoot(c.root, c.id); !errors.Is(err, ErrInstallRoot) {
			t.Errorf("%s: NewRoot = (%+v, %v), want ErrInstallRoot", c.name, got, err)
		}
	}
	// And the door that opens.
	r, err := NewRoot("/srv/driver//", id)
	if err != nil {
		t.Fatalf("NewRoot refused a usable root: %v", err)
	}
	if r.Install() != "/srv/driver" {
		t.Errorf("NewRoot did not clean the root: %q", r.Install())
	}
}

// TestTheThreeRootsAreTheLayout pins the three strings a later integrator will
// hand to perm.RegisterMemoryRoot — which is the whole of this package's part
// in the memory design's boot step, since that function does not exist and
// internal/perm is frozen.
func TestTheThreeRootsAreTheLayout(t *testing.T) {
	r, _ := testRoot(t)
	in := r.Install()
	want := []string{
		filepath.Join(in, "memory"),
		filepath.Join(in, "transcripts"),
		filepath.Join(in, "workspace", "tasks"),
	}
	got := r.Roots()
	if len(got) != 3 {
		t.Fatalf("Roots() returned %d entries, want 3", len(got))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Roots()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if r.Memory() != want[0] || r.Transcripts() != want[1] || r.Tasks() != want[2] {
		t.Error("Roots() and the three accessors disagree — two spellings of one layout")
	}
	if r.SitemapPath() != filepath.Join(want[0], "sitemap.jsonl") {
		t.Errorf("SitemapPath = %q", r.SitemapPath())
	}
	// Every one is absolute and every one is inside the install root: a
	// registrable root that escaped it would be a scope nobody bounded.
	for _, p := range got {
		if !filepath.IsAbs(p) {
			t.Errorf("%q is not absolute", p)
		}
		if !strings.HasPrefix(p, in+string(filepath.Separator)) {
			t.Errorf("%q is outside the install root %q", p, in)
		}
	}
}

// TestResolveIsArithmeticAndRefusesForeignAndDag covers Resolve's three
// behaviours: it maps mem and txt onto paths, it refuses a foreign authority
// WITHOUT looking at the disk, and it refuses dag:// as a matter of layout
// ownership rather than of capability.
func TestResolveIsArithmeticAndRefusesForeignAndDag(t *testing.T) {
	r, id := testRoot(t)
	day, err := NewDay(2026, 9, 1)
	if err != nil {
		t.Fatal(err)
	}

	mem, err := NewURIMem(id, day, "s-20260901T175405.000Z", 2, "the-index-must-be-a-projection")
	if err != nil {
		t.Fatal(err)
	}
	gotMem, err := r.Resolve(mem)
	if err != nil {
		t.Fatal(err)
	}
	wantMem := filepath.Join(r.Memory(), "2026", "09", "01",
		"s-20260901T175405.000Z.close", "0002-the-index-must-be-a-projection.md")
	if gotMem != wantMem {
		t.Errorf("Resolve(mem)\n got  %q\n want %q", gotMem, wantMem)
	}

	txt, err := NewURITxt(id, day, "s-20260901T175405.000Z", LineSpan{From: 12, To: 40})
	if err != nil {
		t.Fatal(err)
	}
	gotTxt, err := r.Resolve(txt)
	if err != nil {
		t.Fatal(err)
	}
	wantTxt := filepath.Join(r.Transcripts(), "2026", "09", "01", "s-20260901T175405.000Z.jsonl")
	if gotTxt != wantTxt {
		t.Errorf("Resolve(txt)\n got  %q\n want %q", gotTxt, wantTxt)
	}
	// The span names a range inside the file, not a different file.
	bare, err := NewURITxt(id, day, "s-20260901T175405.000Z", LineSpan{})
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := r.Resolve(bare); p != gotTxt {
		t.Errorf("the line span changed the resolved path: %q vs %q", p, gotTxt)
	}

	// A foreign authority. ⚠ The subject probe first: the path this URI would
	// resolve to must NOT exist, so that a refusal cannot be confused with a
	// resolution that happened to fail.
	other, err := ident.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := NewURIMem(other, day, "s-1", 1, "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Resolve(foreign); !errors.Is(err, ErrForeignAuthority) {
		t.Errorf("Resolve(foreign) = %v, want ErrForeignAuthority", err)
	}
	// And it refuses IDENTICALLY when the same address is created on disk —
	// which is what "it never touches the disk" means as an observable.
	onDisk := filepath.Join(r.Memory(), "2026", "09", "01", "s-1.close")
	if err := mkdirAllForTest(t, onDisk); err != nil {
		t.Fatal(err)
	}
	writeFileForTest(t, filepath.Join(onDisk, "0001-a.md"), "x")
	if _, err := r.Resolve(foreign); !errors.Is(err, ErrForeignAuthority) {
		t.Errorf("Resolve(foreign) changed its answer once the file existed: %v", err)
	}

	// dag:// — a decision, not an omission. See Resolve's comment.
	d, err := NewURIDag(id, strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Resolve(d); !errors.Is(err, ErrNotResolvableHere) {
		t.Errorf("Resolve(dag) = %v, want ErrNotResolvableHere", err)
	}
}

// TestNodePathAndResolveCannotDrift is the write-side / read-side agreement:
// the path the writer computes IS the path the reader resolves for the URI the
// writer's arguments describe.
func TestNodePathAndResolveCannotDrift(t *testing.T) {
	r, _ := testRoot(t)
	when := time.Date(2026, 9, 1, 17, 54, 5, 0, time.UTC)

	p, err := r.NodePath(when, "s-20260901T175405.000Z", 1, "a-handoff-is-an-edge-not-a-break")
	if err != nil {
		t.Fatal(err)
	}
	u, err := r.URINode(when, "s-20260901T175405.000Z", 1, "a-handoff-is-an-edge-not-a-break")
	if err != nil {
		t.Fatal(err)
	}
	viaURI, err := r.Resolve(u)
	if err != nil {
		t.Fatal(err)
	}
	if p != viaURI {
		t.Errorf("NodePath and Resolve disagree:\n %q\n %q", p, viaURI)
	}

	tp, err := r.TranscriptPath(when, "s-20260901T175405.000Z")
	if err != nil {
		t.Fatal(err)
	}
	tu, err := r.URITranscript(when, "s-20260901T175405.000Z", LineSpan{})
	if err != nil {
		t.Fatal(err)
	}
	if via, _ := r.Resolve(tu); tp != via {
		t.Errorf("TranscriptPath and Resolve disagree:\n %q\n %q", tp, via)
	}

	// And the refusals arrive through the constructors rather than producing
	// a path nobody can address.
	if _, err := r.NodePath(when, "s/1", 1, "a"); !errors.Is(err, ErrNotASegment) {
		t.Errorf("NodePath with a separator in the session = %v, want ErrNotASegment", err)
	}
	if _, err := r.NodePath(when, "s-1", 0, "a"); !errors.Is(err, ErrOrdinal) {
		t.Errorf("NodePath ordinal 0 = %v, want ErrOrdinal", err)
	}
	if _, err := r.NodePath(when, "s-1", 10000, "a"); !errors.Is(err, ErrOrdinal) {
		t.Errorf("NodePath ordinal 10000 = %v, want ErrOrdinal", err)
	}
	if _, err := r.NodePath(when, "s-1", 1, "Not A Slug"); !errors.Is(err, ErrMalformedURI) {
		t.Errorf("NodePath with an unslugged title = %v, want ErrMalformedURI", err)
	}
}

// ---------------------------------------------------------------------------
// The no-date rule — no path under workspace/tasks/ carries a date-shaped
// segment (15(e)).
// ---------------------------------------------------------------------------

// TestTaskDirRefusesADateSegment is the no-date rule's unit arm, and it runs
// the four cases that rule names by hand.
//
// ⚠ THE FOURTH CASE IS THE ONE THE NO-DATE RULE'S OWN INTEGRATION GREP MISSES.
// That grep is
//
//	/(19|20)[0-9]{2}(-?[0-9]{2}){0,2}(/|$)
//
// and against "s-20260901T175405.000Z" it finds "2026", "09", "01" and then
// requires "/" or end-of-string, where the string has "T". Backtracking to two
// groups or one does not help: the next byte is a digit either way. So the
// integration arm reads GREEN over a directory the unit arm refuses. Stated
// here; the constructor here refuses all four.
func TestTaskDirRefusesADateSegment(t *testing.T) {
	r, _ := testRoot(t)
	for _, bad := range []string{
		"2026",
		"2026-09",
		"20260901",
		"s-20260901T175405.000Z",
		// and the shapes a nested path could smuggle it in as
		"notes-2026",
		"2026_backup",
		"1999",
	} {
		if got, err := r.TaskDir(bad); !errors.Is(err, ErrTaskDateSegment) {
			t.Errorf("TaskDir(%q) = (%q, %v), want ErrTaskDateSegment", bad, got, err)
		}
		// And nested, which is where a date segment actually appears.
		if got, err := r.TaskDir("memory-addressing-spec", bad, "out"); !errors.Is(err, ErrTaskDateSegment) {
			t.Errorf("TaskDir(…, %q, …) = (%q, %v), want ErrTaskDateSegment", bad, got, err)
		}
	}

	// The names that are the point of 15(e): a NAME, and no date anywhere.
	for _, good := range [][]string{
		{"memory-addressing-spec"},
		{"memory-addressing-spec", "out"},
		{"append-refs-separation", "out", "findings"},
	} {
		p, err := r.TaskDir(good...)
		if err != nil {
			t.Fatalf("TaskDir(%v) refused a dateless name: %v", good, err)
		}
		want := filepath.Join(append([]string{r.Tasks()}, good...)...)
		if p != want {
			t.Errorf("TaskDir(%v) = %q, want %q", good, p, want)
		}
	}

	// A separator in a name is a second segment smuggled through one
	// argument, and it is refused as a segment before the date check runs.
	if _, err := r.TaskDir("a/2026"); !errors.Is(err, ErrNotASegment) {
		t.Errorf("TaskDir with a separator = %v, want ErrNotASegment", err)
	}
	if _, err := r.TaskDir(); !errors.Is(err, ErrNotASegment) {
		t.Errorf("TaskDir() with no name = %v, want ErrNotASegment", err)
	}
}

// TestSlugifyHasNoFallback pins the property the comment claims: every refusal
// is an error, never a generated stand-in, and the function is deterministic.
func TestSlugifyHasNoFallback(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"A handoff is an EDGE, not a break", "a-handoff-is-an-edge-not-a-break"},
		{"The index must be a projection.", "the-index-must-be-a-projection"},
		{"  leading and trailing  ", "leading-and-trailing"},
		{"already-a-slug", "already-a-slug"},
		{"digits 123 and 456", "digits-123-and-456"},
		{"punctuation!!!everywhere???", "punctuation-everywhere"},
		{"unicode סליחה mixed with ascii", "unicode-mixed-with-ascii"},
		{"a", "a"},
	} {
		got, err := Slugify(c.in)
		if err != nil {
			t.Errorf("Slugify(%q) errored: %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("Slugify(%q) = %q, want %q", c.in, got, c.want)
		}
		if err := checkSlug(got); err != nil {
			t.Errorf("Slugify(%q) produced %q which ParseURI would refuse: %v", c.in, got, err)
		}
		// Deterministic: the same title, twice, is the same slug.
		if again, _ := Slugify(c.in); again != got {
			t.Errorf("Slugify(%q) is not deterministic: %q then %q", c.in, got, again)
		}
	}

	for _, c := range []struct{ name, in string }{
		{"empty", ""},
		{"punctuation only", "!!! ??? ..."},
		{"non-ASCII only", "אמת ויציב"},
		{"too long", strings.Repeat("word-", 20)},
	} {
		if got, err := Slugify(c.in); !errors.Is(err, ErrUnsluggable) {
			t.Errorf("%s: Slugify(%q) = (%q, %v), want ErrUnsluggable", c.name, c.in, got, err)
		}
	}

	// ★ THE TRUNCATION CASE, STATED AS THE PROPERTY IT PROTECTS. Two titles
	// that agree for 64 characters and diverge afterwards must not become one
	// slug. Both are refused, which is the only answer that keeps the names
	// distinct.
	a := strings.Repeat("a", 60) + " tail one"
	b := strings.Repeat("a", 60) + " tail two"
	sa, errA := Slugify(a)
	sb, errB := Slugify(b)
	if errA == nil && errB == nil && sa == sb {
		t.Errorf("two distinct titles slugified to one name %q — a silent rename", sa)
	}
	if !errors.Is(errA, ErrUnsluggable) || !errors.Is(errB, ErrUnsluggable) {
		t.Errorf("the over-long titles were not refused: %v / %v", errA, errB)
	}
}
