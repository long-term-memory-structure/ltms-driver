package memory

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func mkdirAllForTest(t *testing.T, p string) error {
	t.Helper()
	return os.MkdirAll(p, dirMode)
}

func writeFileForTest(t *testing.T, p, body string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(body), fileMode); err != nil {
		t.Fatal(err)
	}
}

// ---------------------------------------------------------------------------
// The write-once rule — a txt:// body is never rewritten. One write, then
// frozen.
// ---------------------------------------------------------------------------

// TestTranscriptWriteRefusesExistingPath is the write-once rule's unit arm.
//
// ⚠ IT ASSERTS THE FENCE THIS PACKAGE ACTUALLY HAS, WHICH IS NARROWER THAN
// THE WRITE-ONCE RULE'S WORDING. O_CREATE|O_EXCL fences the CREATION of the
// address: a second CreateTranscript for one session-day is an error. It does
// not fence writes through the handle the FIRST caller holds — that handle is
// how a live session appends its turns. The remaining half is the seal rule's,
// at live stage, in a package permitted to read the DAG. This test asserts the
// half that is real and the sub-test below asserts, as a fact rather than as a
// hope, that the other half is NOT covered here.
func TestTranscriptWriteRefusesExistingPath(t *testing.T) {
	r, _ := testRoot(t)
	when := time.Date(2026, 9, 1, 17, 54, 5, 0, time.UTC)
	const session = "s-20260901T175405.000Z"

	f, err := r.CreateTranscript(when, session)
	if err != nil {
		t.Fatalf("the first CreateTranscript failed: %v", err)
	}
	if _, err := f.WriteString(`{"role":"user","content":"hello"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	// The subject probe, asserted before the property: the file exists and is
	// non-empty. A refusal over a path that was never created would be green
	// over an empty population.
	p, err := r.TranscriptPath(when, session)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatalf("the transcript was not created: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("the transcript is empty, so the refusal below would be over nothing")
	}
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}

	// The second creation is an error, and the bytes are untouched.
	second, err := r.CreateTranscript(when, session)
	if !errors.Is(err, ErrExists) {
		t.Errorf("the second CreateTranscript = (%v, %v), want ErrExists", second, err)
		if second != nil {
			second.Close()
		}
	}
	if second != nil {
		t.Error("CreateTranscript returned an error AND a usable handle")
	}
	after, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Errorf("the refused write changed the body:\n before %q\n after  %q", before, after)
	}

	t.Run("the fence's honest limit, asserted rather than assumed", func(t *testing.T) {
		// A caller that still holds the first handle can write more. This is
		// not a defect — it is how a session appends its turns — and it is
		// asserted here so that nobody reads the write-once rule's wording as
		// covering it.
		g, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, fileMode)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := g.WriteString(`{"role":"assistant"}` + "\n"); err != nil {
			t.Fatal(err)
		}
		g.Close()
		grown, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if len(grown) <= len(after) {
			t.Fatal("the append did not land, so this test is not measuring what it says")
		}
		t.Logf("The write-once rule's O_EXCL fences re-CREATION only: an already-open handle appended %d more bytes. "+
			"The freeze against the first writer is the seal rule's live re-hash, and it is UNBUILT.",
			len(grown)-len(after))
	})
}

// TestWriteNodeRefusesOverwrite is the memory design's no-deletion rule as a
// mechanism: a memory node is superseded, never edited and never deleted.
func TestWriteNodeRefusesOverwrite(t *testing.T) {
	r, _ := testRoot(t)
	when := time.Date(2026, 9, 1, 17, 54, 5, 0, time.UTC)
	const session = "s-20260901T175405.000Z"

	p, err := r.WriteNode(when, session, 1, "a-handoff-is-an-edge-not-a-break", []byte("first\n"))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(p) != "0001-a-handoff-is-an-edge-not-a-break.md" {
		t.Errorf("WriteNode wrote %q", p)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "first\n" {
		t.Errorf("WriteNode wrote %q", body)
	}

	if _, err := r.WriteNode(when, session, 1, "a-handoff-is-an-edge-not-a-break", []byte("second\n")); !errors.Is(err, ErrExists) {
		t.Errorf("the second WriteNode = %v, want ErrExists", err)
	}
	again, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != "first\n" {
		t.Errorf("the refused write changed the body to %q", again)
	}

	// A DIFFERENT slug at the same ordinal is a different address and is
	// allowed — supersession authors a new node, it does not reuse a name.
	if _, err := r.WriteNode(when, session, 2, "superseding-the-first", []byte("third\n")); err != nil {
		t.Errorf("WriteNode refused a new address: %v", err)
	}
}

// TestWriteSitemapOverwritesAndIsTheOnlyOneThatDoes states the asymmetry as a
// test rather than as a comment: the two AUTHORED writers refuse a second
// write to one address, and the PROJECTION replaces itself, because a frozen
// index over a growing tree is the stale-index failure the design exists to
// prevent.
func TestWriteSitemapOverwritesAndIsTheOnlyOneThatDoes(t *testing.T) {
	r, _ := testRoot(t)
	when := time.Date(2026, 9, 1, 17, 54, 5, 0, time.UTC)
	const session = "s-20260901T175405.000Z"

	if _, err := r.WriteNode(when, session, 1, "one", []byte("a\n")); err != nil {
		t.Fatal(err)
	}
	sm, err := r.Project()
	if err != nil {
		t.Fatal(err)
	}
	if sm.Len() != 1 {
		t.Fatalf("the projection has %d entries, so the write below is over nothing", sm.Len())
	}
	p, err := r.WriteSitemap(sm)
	if err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}

	// A second node, a second projection, a second write to the SAME path.
	if _, err := r.WriteNode(when, session, 2, "two", []byte("bb\n")); err != nil {
		t.Fatal(err)
	}
	sm2, err := r.Project()
	if err != nil {
		t.Fatal(err)
	}
	if sm2.Len() != 2 {
		t.Fatalf("the second projection has %d entries, want 2", sm2.Len())
	}
	if _, err := r.WriteSitemap(sm2); err != nil {
		t.Fatalf("WriteSitemap refused to replace the projection: %v", err)
	}
	second, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) == string(second) {
		t.Error("the second WriteSitemap did not replace the index")
	}
	if info, err := os.Stat(p); err != nil {
		t.Fatal(err)
	} else if info.Mode().Perm() != fileMode {
		t.Errorf("the sitemap's mode is %v, want %v — CreateTemp's 0600 leaked through the rename", info.Mode().Perm(), fileMode)
	}
	// And no temporary file survived the rename.
	entries, err := os.ReadDir(r.Memory())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != sitemapName && !e.IsDir() {
			t.Errorf("a stray file survived WriteSitemap: %q", e.Name())
		}
	}
}
