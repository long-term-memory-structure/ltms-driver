package memory

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// ---------------------------------------------------------------------------
// The memory design's on-disk layout / the legible-layout requirement — THE
// RENDER, ACTUALLY RUN.
// ---------------------------------------------------------------------------
//
// The layout section is the section whose whole claim is that its output is
// mechanically checkable, and a review of the memory design measured that the
// output was a HAND-DRAWING: the command it names is
//
//	/usr/bin/tree -L 4 --noreport <install-root>/memory <install-root>/transcripts
//
// and the picture beneath it is rooted at <install-root>, listing identity/,
// run/, store/ and workspace/ — none of which that two-argument form takes or
// would print. And the <NNNN>-<slug>.md leaves sit at level FIVE below
// <install-root>/memory, so -L 4 stops at the s-….close/ directory and never
// prints a single memory node's name.
//
// ⟹ TWO CORRECTIONS, and they are different in kind:
//
//  1. THE DEPTH. Counting from <install-root>/memory: 1 = 2026, 2 = 09,
//     3 = 01, 4 = s-….close, 5 = the node. The command needs -L 5. This is
//     arithmetic and it is not arguable.
//
//  2. THE ROOT. The two-argument command prints two trees, each rooted at the
//     directory it was given. It CANNOT produce the drawn picture. There are
//     two honest repairs and they answer different questions, so BOTH are run
//     below rather than one being picked:
//     — RENDER A, the corrected two-argument command, which is what the
//     memory design actually names for its layout and which shows the two NEW
//     roots; and
//     — RENDER B, one argument at <install-root> and -L 6, which is the
//     picture the layout section drew, and which needs the deeper limit because
//     every path gains the memory/ segment.
//
// The fixture is built by the package's own constructors — no path under
// memory/, transcripts/ or workspace/tasks/ is spelled as a literal here — so
// what tree prints is what this code produces, not what a comment claims.
func TestTheLayoutRenders(t *testing.T) {
	const treeBin = "/usr/bin/tree"
	if _, err := os.Stat(treeBin); err != nil {
		t.Skipf("%s is not installed: %v", treeBin, err)
	}

	root := t.TempDir()
	id, err := ident.ParseUUID("6f1c9a20-3b4d-4e5f-8091-a2b3c4d5e6f7")
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRoot(root, id)
	if err != nil {
		t.Fatal(err)
	}

	day := time.Date(2026, 9, 1, 17, 54, 5, 0, time.UTC)
	const s1 = "s-20260901T175405.000Z"
	const s2 = "s-20260901T182233.000Z"

	for _, s := range []string{s1, s2} {
		f, err := r.CreateTranscript(day, s)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(`{"role":"user","content":"…"}` + "\n"); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for i, slug := range []string{
		"a-handoff-is-an-edge-not-a-break",
		"the-index-must-be-a-projection",
		"subagents-are-not-on-the-time-axis",
	} {
		if _, err := r.WriteNode(day, s1, i+1, slug, []byte("---\nsupersedes: []\n---\n\nbody\n")); err != nil {
			t.Fatal(err)
		}
	}
	sm, err := r.Project()
	if err != nil {
		t.Fatal(err)
	}
	if sm.Len() != 3 {
		t.Fatalf("the fixture projected %d nodes, want 3 — the render below would be of the wrong tree", sm.Len())
	}
	if _, err := r.WriteSitemap(sm); err != nil {
		t.Fatal(err)
	}
	td, err := r.TaskDir("memory-addressing-spec", "out")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(td, dirMode); err != nil {
		t.Fatal(err)
	}
	writeFileForTest(t, filepath.Join(td, "spec.md"), "spec\n")

	// The neighbours the layout section draws that this package does not own.
	// They are fixture scaffolding, created as plain directories, and they are
	// NOT a claim about those roots' layout — identity/ and run/ are the
	// identity design's, store/ is internal/dag's, workspace/handoffs/ is
	// internal/session's.
	for _, p := range []string{
		"identity", "run", "store/objects/0a", "store/objects/f1",
		"store/blobs/7c", "store/refs", "store/sessions/" + s1, "workspace/handoffs",
	} {
		if err := os.MkdirAll(filepath.Join(root, p), dirMode); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []struct{ p, b string }{
		{"identity/install.json", "{}\n"},
		{"run/lease.json", "{}\n"},
		{"store/log.jsonl", "{}\n"},
		{"store/objects/0a/0a3f91c2d7.json", "{}\n"},
		{"store/objects/f1/f19cb84e20.json", "{}\n"},
		{"store/blobs/7c/7c02e1aa9b", "x\n"},
		{"store/sessions/" + s1 + "/handoff.md", "h\n"},
		{"workspace/handoffs/window-03.md", "w\n"},
		// ⚠ AND THE PROSE STORE THAT ALREADY EXISTS. It is in the fixture
		// deliberately: the memory design says no prose store exists today and
		// that is false, and a render that quietly omitted notes.md would be
		// this package agreeing with the false sentence. It sits in workspace/,
		// its lifecycle is internal/session's, and nothing here manages it.
		{"workspace/notes.md", "the notebook OUTLIVES this context window\n"},
	} {
		writeFileForTest(t, filepath.Join(root, f.p), f.b)
	}

	run := func(label string, args ...string) string {
		out, err := exec.Command(treeBin, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", label, err, out)
		}
		// The temp dir's own path is replaced so the render is stable and
		// reads as the specification's <install-root>.
		s := strings.ReplaceAll(string(out), root, "<install-root>")
		t.Logf("\n$ %s %s\n%s", treeBin, strings.Join(args, " "), s)
		return s
	}

	// ⛔ THE COMMAND AS THE LAYOUT SECTION WRITES IT, run first so the defect is
	// on the record rather than described.
	broken := run("THE LAYOUT SECTION AS WRITTEN (-L 4)",
		"-L", "4", "--noreport", r.Memory(), r.Transcripts())
	if strings.Contains(broken, "0001-a-handoff-is-an-edge-not-a-break.md") {
		t.Error("the -L 4 render DID print a memory node; the depth defect is not what was measured")
	}
	if !strings.Contains(broken, s1+".close") {
		t.Error("the -L 4 render did not even reach the s-….close directory")
	}

	// ⭐ RENDER A — the corrected two-argument command. This is the one the
	// memory design names for its layout, with the depth fixed.
	a := run("RENDER A — CORRECTED (-L 5)",
		"-L", "5", "--noreport", r.Memory(), r.Transcripts())
	for _, want := range []string{
		"sitemap.jsonl",
		"2026", "09", "01",
		s1 + ".close",
		"0001-a-handoff-is-an-edge-not-a-break.md",
		"0002-the-index-must-be-a-projection.md",
		"0003-subagents-are-not-on-the-time-axis.md",
		s1 + ".jsonl",
		s2 + ".jsonl",
	} {
		if !strings.Contains(a, want) {
			t.Errorf("RENDER A does not contain %q", want)
		}
	}
	// And it prints NEITHER of the roots the layout section's drawing showed,
	// which is the half of the defect that a depth change cannot fix.
	for _, absent := range []string{"identity", "install.json", "lease.json", "log.jsonl", "handoffs"} {
		if strings.Contains(a, absent) {
			t.Errorf("RENDER A contains %q, which the two-argument form cannot print", absent)
		}
	}

	// ⭐ RENDER B — the picture the layout section actually drew: one argument,
	// the install root, and -L 6 because every path gained the memory/ segment.
	b := run("RENDER B — THE DRAWN PICTURE (-L 6, one argument)", "-L", "6", "--noreport", root)
	for _, want := range []string{
		"identity", "install.json", "run", "lease.json",
		"store", "log.jsonl", "objects", "blobs", "refs", "sessions",
		"transcripts", "memory", "sitemap.jsonl",
		"0003-subagents-are-not-on-the-time-axis.md",
		"workspace", "handoffs", "window-03.md", "tasks", "memory-addressing-spec",
		"notes.md",
	} {
		if !strings.Contains(b, want) {
			t.Errorf("RENDER B does not contain %q", want)
		}
	}

	// ★ The no-time-axis requirement — the task subtree carries a NAME and no
	// date anywhere. Checked on the render itself, because that is the artifact
	// the clause is about.
	for _, line := range strings.Split(b, "\n") {
		if !strings.Contains(line, "tasks") && !strings.Contains(line, "memory-addressing-spec") {
			continue
		}
		if strings.Contains(line, "2026") || strings.Contains(line, "20260901") {
			t.Errorf("a date reached the task subtree: %q", line)
		}
	}
}
