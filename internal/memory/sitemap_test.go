package memory

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// The projection rule — sitemap.jsonl is a PROJECTION: its bytes equal
// Project().Render().
// ---------------------------------------------------------------------------

// TestSitemapIsRegenerable is the projection rule's unit half. The live half is
// `driver memory verify` arm 1, which is not this package's and is UNBUILT.
func TestSitemapIsRegenerable(t *testing.T) {
	r, _ := testRoot(t)
	when := time.Date(2026, 9, 1, 17, 54, 5, 0, time.UTC)
	other := time.Date(2026, 8, 31, 9, 0, 0, 0, time.UTC)

	for _, n := range []struct {
		day     time.Time
		session string
		ord     int
		slug    string
		body    string
	}{
		{when, "s-20260901T175405.000Z", 1, "a-handoff-is-an-edge-not-a-break", "one\n"},
		{when, "s-20260901T175405.000Z", 2, "the-index-must-be-a-projection", "two two\n"},
		{when, "s-20260901T182233.000Z", 1, "subagents-are-not-on-the-time-axis", "three\n"},
		{other, "s-20260831T090000.000Z", 1, "an-earlier-day", "four\n"},
	} {
		if _, err := r.WriteNode(n.day, n.session, n.ord, n.slug, []byte(n.body)); err != nil {
			t.Fatal(err)
		}
	}

	sm, err := r.Project()
	if err != nil {
		t.Fatal(err)
	}
	// ⚠ THE SUBJECT PROBE FIRST. The projection rule's own column says it: "a
	// green over an empty tree is the failure this column exists for."
	if sm.Len() != 4 {
		t.Fatalf("the projection has %d entries, want 4 — everything below would be green over nothing", sm.Len())
	}

	// Determinism: two projections of one tree render identically.
	sm2, err := r.Project()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sm.Render(), sm2.Render()) {
		t.Fatal("two projections of one tree rendered different bytes; the projection rule would fail over a tree nobody touched")
	}

	// The order is by ADDRESS, not by readdir.
	lines := strings.Split(strings.TrimSuffix(string(sm.Render()), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("Render produced %d lines for 4 entries", len(lines))
	}
	prev := ""
	for _, ln := range lines {
		var e Entry
		if err := json.Unmarshal([]byte(ln), &e); err != nil {
			t.Fatalf("a rendered line does not parse back: %q: %v", ln, err)
		}
		if e.URI.String() <= prev {
			t.Errorf("the render is not sorted by address: %q after %q", e.URI, prev)
		}
		prev = e.URI.String()
		// Every entry resolves, and the file it names is there and is that
		// many bytes. This is what makes Bytes able to fail.
		p, err := r.Resolve(e.URI)
		if err != nil {
			t.Fatalf("a projected entry does not resolve: %v", err)
		}
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("a projected entry names no file: %v", err)
		}
		if info.Size() != e.Bytes {
			t.Errorf("%s: entry says %d bytes, the file is %d", e.URI, e.Bytes, info.Size())
		}
	}

	// Write it, then Matches must agree.
	if _, err := r.WriteSitemap(sm); err != nil {
		t.Fatal(err)
	}
	ok, want, got, err := r.Matches()
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatalf("Matches disagreed with the file just written\n want %q\n got  %q", want, got)
	}

	// ★ AND THE THREE WAYS IT MUST FAIL, each run rather than argued.
	t.Run("a node added after the write", func(t *testing.T) {
		if _, err := r.WriteNode(when, "s-20260901T175405.000Z", 3, "written-after-the-index", []byte("five\n")); err != nil {
			t.Fatal(err)
		}
		if ok, _, _, err := r.Matches(); err != nil {
			t.Fatal(err)
		} else if ok {
			t.Error("Matches read green over a node the index does not carry")
		}
		// Re-project and re-write and it agrees again.
		sm, err := r.Project()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.WriteSitemap(sm); err != nil {
			t.Fatal(err)
		}
		if ok, _, _, err := r.Matches(); err != nil || !ok {
			t.Errorf("Matches = (%v, %v) after a re-projection", ok, err)
		}
	})

	t.Run("the index edited by hand", func(t *testing.T) {
		b, err := os.ReadFile(r.SitemapPath())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(r.SitemapPath(), append(b, []byte(`{"uri":"x","bytes":0}`+"\n")...), fileMode); err != nil {
			t.Fatal(err)
		}
		if ok, _, _, err := r.Matches(); err != nil {
			t.Fatal(err)
		} else if ok {
			t.Error("Matches read green over a hand-edited index")
		}
	})

	t.Run("the index missing entirely over a non-empty tree", func(t *testing.T) {
		if err := os.Remove(r.SitemapPath()); err != nil {
			t.Fatal(err)
		}
		if ok, _, _, err := r.Matches(); err != nil {
			t.Fatalf("Matches errored on a missing index rather than reporting a mismatch: %v", err)
		} else if ok {
			t.Error("Matches read GREEN over a missing index and a non-empty tree — the empty-population failure")
		}
	})
}

// TestProjectNeverReadsTheStoredIndex is the property that makes the sitemap a
// projection rather than a second store: there is no code path by which the
// stored file is an input.
//
// The instrument is a POISONED index — a syntactically valid sitemap naming
// nodes that do not exist. If Project read it, those names would appear in the
// projection. They do not.
func TestProjectNeverReadsTheStoredIndex(t *testing.T) {
	r, id := testRoot(t)
	when := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	if _, err := r.WriteNode(when, "s-1", 1, "real", []byte("real\n")); err != nil {
		t.Fatal(err)
	}
	day, err := NewDay(2026, 9, 1)
	if err != nil {
		t.Fatal(err)
	}
	ghost, err := NewURIMem(id, day, "s-1", 9999, "a-node-that-does-not-exist")
	if err != nil {
		t.Fatal(err)
	}
	poison, err := json.Marshal(Entry{URI: ghost, Bytes: 4242})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(r.Memory(), dirMode); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.SitemapPath(), append(poison, '\n'), fileMode); err != nil {
		t.Fatal(err)
	}

	sm, err := r.Project()
	if err != nil {
		t.Fatal(err)
	}
	if sm.Len() != 1 {
		t.Fatalf("the projection has %d entries, want 1 — the poisoned index leaked in", sm.Len())
	}
	if got := sm.Entries()[0].URI; got == ghost {
		t.Fatal("Project returned the ghost entry: it read the stored index")
	}
	if strings.Contains(string(sm.Render()), "a-node-that-does-not-exist") {
		t.Fatal("the render carries a name that only the stored index knew")
	}
	// And sitemap.jsonl itself is not projected as if it were a node.
	for _, e := range sm.Entries() {
		if strings.Contains(e.URI.String(), sitemapName) {
			t.Errorf("the sitemap projected itself: %s", e.URI)
		}
	}
}

// TestProjectOverAnAbsentRootIsEmptyAndNotAnError pins the first-run case: an
// install that has written no memory node yet is normal.
func TestProjectOverAnAbsentRootIsEmptyAndNotAnError(t *testing.T) {
	r, _ := testRoot(t)
	if _, err := os.Stat(r.Memory()); !os.IsNotExist(err) {
		t.Fatalf("the memory root already exists, so this test measures nothing: %v", err)
	}
	sm, err := r.Project()
	if err != nil {
		t.Fatalf("Project over an absent root errored: %v", err)
	}
	if sm.Len() != 0 {
		t.Errorf("Project over an absent root returned %d entries", sm.Len())
	}
	if len(sm.Render()) != 0 {
		t.Errorf("Render of an empty projection is %q, want empty", sm.Render())
	}
	// ⚠ And Matches over an EMPTY tree with no index reads TRUE, which is
	// correct and is exactly why the projection rule's subject probe exists: a
	// caller must assert the population before reading this green as evidence.
	ok, _, _, err := r.Matches()
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Error("Matches over an empty tree and no index should agree")
	}
	t.Log("Matches() == true over an EMPTY tree. This green measures nothing; " +
		"Sitemap.Len() is the population check a caller must run first.")
}

// TestEntryCarriesTheAddressOnceRoundTrips is the content-once rule as a test:
// day, session, ordinal and slug are recoverable from the URI, so the wire
// form carries them exactly once and cannot disagree with itself.
func TestEntryCarriesTheAddressOnceRoundTrips(t *testing.T) {
	_, id := testRoot(t)
	day, err := NewDay(2026, 9, 1)
	if err != nil {
		t.Fatal(err)
	}
	u, err := NewURIMem(id, day, "s-20260901T175405.000Z", 7, "content-once-pointers-many")
	if err != nil {
		t.Fatal(err)
	}
	in := Entry{URI: u, Bytes: 4242}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out Entry
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Errorf("Entry round trip: %+v -> %s -> %+v", in, b, out)
	}
	// Exactly two keys on the wire. A third naming something the URI already
	// carries would be a second content-bearing instance of one fact.
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) != 2 {
		t.Errorf("the wire form has %d keys (%v), want exactly uri and bytes", len(raw), raw)
	}
	for _, k := range []string{"uri", "bytes"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("the wire form has no %q key: %v", k, raw)
		}
	}
	// A malformed address on the wire is an error, not a row nobody can
	// resolve.
	if err := json.Unmarshal([]byte(`{"uri":"nope","bytes":1}`), &out); err == nil {
		t.Error("Entry accepted a malformed address")
	}
}

// TestTheSitemapCannotBecomeANode replaces a guard a mutant proved dead.
//
// Project skips sitemap.jsonl because it does not end in ".md", not because
// anything checks its name — a redundant name check stood in the walk until a
// mutant deleted it and the suite stayed green. The property that actually
// has to hold is that the projection's own file can never be mistaken for a
// node, and this is it: renaming sitemap.jsonl to anything ending in .md
// fails here, at compile-adjacent cost, instead of silently adding the index
// to the index.
func TestTheSitemapCannotBecomeANode(t *testing.T) {
	if strings.HasSuffix(sitemapName, nodeExt) {
		t.Fatalf("sitemapName is %q, which ends in %q — the projection would project itself", sitemapName, nodeExt)
	}
	if sitemapName == "" || !strings.Contains(sitemapName, ".") {
		t.Fatalf("sitemapName is %q, which is not a file name", sitemapName)
	}
}

// TestTheProjectionIsOrderedByAddressNotByWalk makes the sort observable.
//
// ⚠ IT EXISTS BECAUSE A MUTANT SHOWED IT WAS NOT. Deleting Project's sort left
// the suite green: filepath.WalkDir already visits lexically, and over an
// ordinary fixture the two orders coincide. They do NOT coincide when one leaf
// name is a prefix of another, because the path carries a ".md" the address
// does not:
//
//	path order:  0001-the-rule-and-more.md  <  0001-the-rule.md   ('-' 0x2d < '.' 0x2e)
//	URI  order:  0001-the-rule              <  0001-the-rule-and-more  (prefix first)
//
// So this fixture is the one where "ordered by ADDRESS" is a claim that can
// fail, and the sort is now load-bearing rather than decorative.
func TestTheProjectionIsOrderedByAddressNotByWalk(t *testing.T) {
	r, _ := testRoot(t)
	when := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	const session = "s-20260901T175405.000Z"

	for _, slug := range []string{"the-rule", "the-rule-and-more"} {
		if _, err := r.WriteNode(when, session, 1, slug, []byte(slug+"\n")); err != nil {
			t.Fatal(err)
		}
	}
	sm, err := r.Project()
	if err != nil {
		t.Fatal(err)
	}
	if sm.Len() != 2 {
		t.Fatalf("the fixture projected %d nodes, want 2", sm.Len())
	}

	// The premise, asserted rather than assumed: the two orders really do
	// disagree over this fixture. If they ever stopped disagreeing, this test
	// would be measuring nothing and would say so.
	dir := filepath.Join(r.Memory(), "2026", "09", "01", session+".close")
	names, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 {
		t.Fatalf("the fixture directory holds %d files, want 2", len(names))
	}
	if names[0].Name() != "0001-the-rule-and-more.md" {
		t.Fatalf("readdir order is %q first; this test's premise (that walk order differs from address order) no longer holds",
			names[0].Name())
	}

	got := sm.Entries()
	if !strings.HasSuffix(got[0].URI.String(), "0001-the-rule") {
		t.Errorf("the projection is in WALK order, not ADDRESS order: first entry is %s", got[0].URI)
	}
	if !strings.HasSuffix(got[1].URI.String(), "0001-the-rule-and-more") {
		t.Errorf("second entry is %s", got[1].URI)
	}
}

// TestProjectRefusesAnUnaddressableFile is the direction the walk must not
// swallow: a .md file under memory/ that no URI can name is an ERROR, because
// silently skipping it would make the projection quietly incomplete and the
// projection rule would still read green.
func TestProjectRefusesAnUnaddressableFile(t *testing.T) {
	r, _ := testRoot(t)
	when := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	if _, err := r.WriteNode(when, "s-1", 1, "real", []byte("real\n")); err != nil {
		t.Fatal(err)
	}
	stray := filepath.Join(r.Memory(), "2026", "09", "01", "s-1.close", "not-a-node.md")
	writeFileForTest(t, stray, "x")
	if _, err := r.Project(); err == nil {
		t.Error("Project accepted a .md file under memory/ that no URI can name")
	}
}
