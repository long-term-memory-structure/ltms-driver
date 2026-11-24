package session

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/config"
	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
	"github.com/long-term-memory-structure/ltms-driver/internal/llm"
	"github.com/long-term-memory-structure/ltms-driver/internal/memory"
	"github.com/long-term-memory-structure/ltms-driver/internal/seal"
)

// ---------------------------------------------------------------------------
// THE SEAM UNDER TEST — the memory seam's invariant, given a production writer
// for the first time.
//
//	A memory node that exists on disk has a seal in the DAG, and a seal in the
//	DAG names a body that exists. NEITHER HALF MAY BE TRUE ALONE.
//
// ⛔⛔ AND THE ONE THING THIS FILE MUST NOT DO IS PROVE `internal/seal`. That
// package was proved in both directions by the memory-seam change and its arms
// live in cmd/driverd/memory_seam_test.go. Everything here is about the WIRING:
// that the close ritual reaches the seal at all, that the address it seals is
// the address it wrote, that the seal lands on the closing window's own chain,
// and that no path out of a window skips it. A test that called seal.Transcript
// itself would be the memory-seam change's test in a second location.
//
// ⚠ THE DENOMINATOR IS ASSERTED BEFORE THE VERDICT, EVERY TIME. seal.Report.OK()
// over a store with no seals and no bodies is green over nothing — the package's
// own comment says so and exports Seals/Bodies/Empty so that no caller can avoid
// it. TestVerifyIsGreenOverNothingBeforeAnyCloseRuns is the negative control
// that makes the counts in the arms below mean something.
// ---------------------------------------------------------------------------

// closeFixture is an Engine with a REAL dag.Store and a REAL memory.Root on a
// temp install root, built by struct literal the way authority_test.go's
// authorityEngine and frame_test.go already do.
//
// ⚠ IT MIRRORS THE PRODUCTION LAYOUT rather than flattening it: the memory root
// is built on <root>/var, which is what cmd/driverd does with
// ident.MutableDir(cfg.Root), and store_dir/workspace are under the same var/.
// A fixture with store_dir == root would make the gitSnapshot arms below pass
// over a pathspec ("." — the whole repository) that no install ever produces.
type closeFixture struct {
	e     *Engine
	id    *fakeIdentity
	store *dag.Store
	mem   memory.Root
	root  string
}

func newCloseFixture(t *testing.T) *closeFixture {
	t.Helper()
	root := t.TempDir()
	mutable := filepath.Join(root, "var")

	uid, err := ident.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	mr, err := memory.NewRoot(mutable, uid)
	if err != nil {
		t.Fatalf("memory.NewRoot: %v", err)
	}

	cfg := &config.Config{
		Root:             root,
		StoreDir:         filepath.Join(mutable, "store"),
		Workspace:        filepath.Join(mutable, "workspace"),
		Model:            testModel,
		HandoffMaxTokens: 1200,
		Thresholds:       config.Thresholds{Notice: 0.6, Warn: 0.8, Handoff: 0.9},
	}
	if err := os.MkdirAll(cfg.Workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := dag.Open(cfg.StoreDir)
	if err != nil {
		t.Fatal(err)
	}
	id := &fakeIdentity{}
	id.setInForce(validLease(t0))

	e := &Engine{
		cfg: cfg, id: id, mem: mr, store: store, Bus: NewBus(),
		base:            "TEST FRAME",
		lineage:         "lin-close-test",
		providers:       map[string]llm.Provider{"anthropic": stubProvider{}},
		spendByProvider: map[string]float64{},
		now:             func() time.Time { return t0 },
	}
	return &closeFixture{e: e, id: id, store: store, mem: mr, root: root}
}

// openWindowWithTurns opens a window and puts messages in it, so the transcript
// the close freezes has bytes in it and a digest that is not sha256("").
func (f *closeFixture) openWindowWithTurns(t *testing.T, n int) *Session {
	t.Helper()
	s, err := f.e.Start(context.Background(), testModel)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	for i := 0; i < n; i++ {
		s.Messages = append(s.Messages,
			llm.Message{Role: llm.RoleUser, Blocks: []llm.Block{llm.Text("turn")}},
			llm.Message{Role: llm.RoleAssistant, Blocks: []llm.Block{llm.Text("answer")}})
	}
	s.Iter = n
	return s
}

// nodesOfType is the store probe, by type. countByType (authority_test.go)
// answers "how many of each"; this one answers "which ones", which is what an
// assertion about a node's parent, session and payload needs.
func nodesOfType(t *testing.T, s *dag.Store, kind string) []dag.Node {
	t.Helper()
	all, err := s.Walk("")
	if err != nil {
		t.Fatal(err)
	}
	var out []dag.Node
	for _, n := range all {
		if n.Type == kind {
			out = append(out, n)
		}
	}
	return out
}

func sealPayload(t *testing.T, n dag.Node) seal.Payload {
	t.Helper()
	var p seal.Payload
	if err := json.Unmarshal(n.Payload, &p); err != nil {
		t.Fatalf("seal payload on %s: %v", n.Hash, err)
	}
	return p
}

// ---------------------------------------------------------------------------
// THE NEGATIVE CONTROL — asserted first, because every count below depends on it.
// ---------------------------------------------------------------------------

// A store on which no window has closed satisfies ⓪ VACUOUSLY, and that is the
// state the close-writes change exists to leave behind. Asserting it here is what
// stops the arms below from being green for the same reason the tree was green
// before the wiring existed.
func TestVerifyIsGreenOverNothingBeforeAnyCloseRuns(t *testing.T) {
	f := newCloseFixture(t)
	f.openWindowWithTurns(t, 2) // a window is OPEN; nothing has closed

	rep, err := seal.Verify(f.mem, f.store)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !rep.Empty() {
		t.Fatalf("something was already sealed before any close ran: %s", rep)
	}
	if !rep.OK() {
		t.Fatalf("an empty store is not OK: %s", rep)
	}
	// ⟹ OK() is TRUE here and means nothing. Every OK() below is read only
	// after Seals and Bodies have been read.
}

// ---------------------------------------------------------------------------
// THE GATE THE CLOSE-WRITES CHANGE HAD TO PASS (red against a deliberately
// broken seam, then green), over the close ritual's own output.
// ---------------------------------------------------------------------------

func TestTheCloseRitualSealsTheTranscriptItWrites(t *testing.T) {
	f := newCloseFixture(t)
	s := f.openWindowWithTurns(t, 3)
	headBeforeClose := s.Head

	if err := f.e.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	t.Run("the population is not empty, and only then is it green", func(t *testing.T) {
		rep, err := seal.Verify(f.mem, f.store)
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if rep.Empty() {
			t.Fatalf("the close ran and sealed NOTHING — %s", rep)
		}
		if rep.Seals != 1 || rep.Bodies != 1 {
			t.Fatalf("seals=%d bodies=%d, want 1 and 1 — %s", rep.Seals, rep.Bodies, rep)
		}
		if !rep.OK() {
			t.Fatalf("the invariant does not hold over the close's own output: %s", rep)
		}
	})

	t.Run("the seal names the address the body was written at", func(t *testing.T) {
		seals := nodesOfType(t, f.store, dag.TypeTranscript)
		if len(seals) != 1 {
			t.Fatalf("the close appended %d transcript seals, want 1", len(seals))
		}
		p := sealPayload(t, seals[0])
		u, err := memory.ParseURI(p.URI)
		if err != nil {
			t.Fatalf("the seal's uri does not parse: %v", err)
		}
		path, err := f.mem.Resolve(u)
		if err != nil {
			t.Fatalf("the seal's uri does not resolve on this install: %v", err)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("the seal names a body that is not there: %v", err)
		}
		// ⭐ THE DIGEST IS RECOMPUTED FROM THE DISK, not read back off the
		// payload. A seal whose sha256 field was copied from anywhere but the
		// bytes would pass a field comparison and fail this.
		if got := seal.Digest(body); got != p.SHA256 {
			t.Errorf("sha256 on disk %s, seal says %s", got, p.SHA256)
		}
		if len(body) != p.Bytes {
			t.Errorf("%d bytes on disk, seal says %d", len(body), p.Bytes)
		}
	})

	t.Run("the body is this window's turns, one JSON object per line", func(t *testing.T) {
		path, err := f.mem.TranscriptPath(s.StartedAt, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("no transcript at the address the ritual should have written: %v", err)
		}
		lines := strings.Split(strings.TrimRight(string(body), "\n"), "\n")
		if len(lines) != len(s.Messages) {
			t.Fatalf("%d lines for %d messages", len(lines), len(s.Messages))
		}
		for i, line := range lines {
			var m llm.Message
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				t.Fatalf("line %d is not one JSON object: %v", i+1, err)
			}
			if m.Role != s.Messages[i].Role {
				t.Errorf("line %d role %q, want %q", i+1, m.Role, s.Messages[i].Role)
			}
		}
	})

	t.Run("the seal is on the CLOSING WINDOW's chain, and session_end follows it", func(t *testing.T) {
		// This is the half no seal test can make: seal.Transcript is handed an
		// envelope and appends it. WHICH envelope — whose lineage, whose
		// session, whose parent — is the caller's, and the caller is the close
		// ritual. The Append/refs separation's ruling is exactly that the graph
		// position is the engine's to state.
		seals := nodesOfType(t, f.store, dag.TypeTranscript)
		if len(seals) != 1 {
			t.Fatalf("%d transcript seals, want 1", len(seals))
		}
		sn := seals[0]
		if sn.Session != s.ID {
			t.Errorf("the seal belongs to session %q, want the closing window %q", sn.Session, s.ID)
		}
		if sn.Lineage != s.Lineage {
			t.Errorf("the seal's lineage is %q, want %q", sn.Lineage, s.Lineage)
		}
		if len(sn.Parents) != 1 || sn.Parents[0] != headBeforeClose {
			t.Errorf("the seal's parents are %v, want the window's head at close, [%s]",
				sn.Parents, headBeforeClose)
		}
		ends := nodesOfType(t, f.store, dag.TypeSessionEnd)
		if len(ends) != 1 {
			t.Fatalf("%d session_end nodes, want 1", len(ends))
		}
		if len(ends[0].Parents) != 1 || ends[0].Parents[0] != sn.Hash {
			t.Errorf("session_end's parent is %v, want the seal %s — the terminal must be LAST "+
				"on the chain, or the window's record ends before its own transcript is sealed",
				ends[0].Parents, sn.Hash)
		}
	})

	t.Run("the session_end says what the seal did", func(t *testing.T) {
		ends := nodesOfType(t, f.store, dag.TypeSessionEnd)
		if len(ends) != 1 {
			t.Fatalf("%d session_end nodes, want 1", len(ends))
		}
		var got map[string]any
		if err := json.Unmarshal(ends[0].Payload, &got); err != nil {
			t.Fatal(err)
		}
		if got["transcript_sealed"] != true {
			t.Errorf("session_end says transcript_sealed=%v", got["transcript_sealed"])
		}
		if uri, _ := got["transcript"].(string); !strings.HasPrefix(uri, "txt://") {
			t.Errorf("session_end carries transcript=%q, want a txt:// address", uri)
		}
		if got["reason"] != "shutdown" {
			t.Errorf("reason=%v, want shutdown", got["reason"])
		}
	})

	// ---- both directions, over the ritual's OWN population --------------
	//
	// ⚠ These two arms damage the tree the close produced, one half each, and
	// assert that Verify names the damage. They are the detector run over a
	// REAL population rather than a manufactured one — which is the only thing
	// this file can add to the memory-seam change's proof of the detector
	// itself. The arms that go RED when the RITUAL breaks are two mutants a
	// mutation run measured.
	t.Run("direction A — remove the body and the seal is left naming nothing", func(t *testing.T) {
		path, err := f.mem.TranscriptPath(s.StartedAt, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := os.WriteFile(path, saved, 0o644); err != nil {
				t.Fatal(err)
			}
		}()
		rep, err := seal.Verify(f.mem, f.store)
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if len(rep.Missing) != 1 {
			t.Fatalf("missing=%d, want 1 — %s", len(rep.Missing), rep)
		}
		if rep.OK() {
			t.Fatal("a seal naming no body read OK")
		}
	})

	t.Run("direction B — a body beside it with no seal is reported", func(t *testing.T) {
		orphan := filepath.Join(f.mem.Transcripts(), "2026", "09", "02", "s-orphan.jsonl")
		if err := os.MkdirAll(filepath.Dir(orphan), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(orphan, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(orphan)

		rep, err := seal.Verify(f.mem, f.store)
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if len(rep.Unsealed) != 1 {
			t.Fatalf("unsealed=%d, want 1 — %s", len(rep.Unsealed), rep)
		}
		if rep.OK() {
			t.Fatal("a body with no seal read OK")
		}
	})
}

// The memory design's no-deletion rule, at the one place this package can
// breach it: the address is taken and the seal cannot be appended. The body
// MUST survive, because a body removed to tidy up removes the record that a
// write was attempted — after which the next close writes it again and
// CreateTranscript refuses.
func TestAnUnsealableTranscriptIsLeftOnDiskAndSaidToBeUnsealed(t *testing.T) {
	f := newCloseFixture(t)
	s := f.openWindowWithTurns(t, 1)

	// The body's address is taken FIRST, by something that is not this close.
	// CreateTranscript is O_EXCL, so the ritual's own create is what refuses —
	// the failure seal.Node's comment calls "the common one", moved to the
	// transcript half.
	path, err := f.mem.TranscriptPath(s.StartedAt, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	squatter := []byte("{\"squatter\":true}\n")
	if err := os.WriteFile(path, squatter, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := f.e.Close(context.Background()); err != nil {
		t.Fatalf("Close returned an error; a failed seal must not stop the window ending: %v", err)
	}

	if !s.Closed {
		t.Error("the window did not end because its transcript could not be sealed")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(squatter) {
		t.Errorf("the body at the taken address was touched: %q, %v", got, err)
	}
	ends := nodesOfType(t, f.store, dag.TypeSessionEnd)
	if len(ends) != 1 {
		t.Fatalf("%d session_end nodes, want 1 — the end must be written even when the seal is not", len(ends))
	}
	var got map[string]any
	if err := json.Unmarshal(ends[0].Payload, &got); err != nil {
		t.Fatal(err)
	}
	if got["transcript_sealed"] != false {
		t.Errorf("transcript_sealed=%v, want false — an unsealed close that says it sealed is "+
			"worse than the unsealed close", got["transcript_sealed"])
	}
	if _, ok := got["transcript_error"].(string); !ok {
		t.Error("the session_end carries no transcript_error, so the append-only record does not " +
			"say WHY the seal is absent")
	}
	if n := len(nodesOfType(t, f.store, dag.TypeTranscript)); n != 0 {
		t.Errorf("%d transcript seals appended over bytes this close did not write, want 0", n)
	}
}

// THE OTHER HALF OF THE NO-DELETION RULE, and it is the half the test above
// CANNOT reach.
//
// ⚠ FOUND BY A SURVIVING MUTANT, not by reading. That mutant — "delete the body
// when the seal cannot be appended" — survived the first matrix, because the
// arm above fails at CreateTranscript (the address is taken) and so never
// enters the branch after seal.Transcript at all. Testing the refusal is not
// testing the path the refusal is written on.
//
// Here the body is written SUCCESSFULLY and the DAG append is what fails, which
// is the exact state ErrBodyWrittenWithoutSeal is named for. The store is broken
// root-proof: log.jsonl is replaced by a DIRECTORY, so dag.Append's
// os.OpenFile(..., O_WRONLY) fails with EISDIR for every uid. No chmod, so the
// arm has a population whoever runs it.
func TestASealThatCannotBeAppendedLeavesTheBodyWhereItIs(t *testing.T) {
	f := newCloseFixture(t)
	s := f.openWindowWithTurns(t, 2)

	logPath := filepath.Join(f.e.cfg.StoreDir, "log.jsonl")
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("the fixture store has no log.jsonl to break: %v", err)
	}
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(logPath, 0o755); err != nil {
		t.Fatal(err)
	}

	err := f.e.Close(context.Background())
	if err == nil {
		t.Fatal("Close succeeded over a store that cannot be appended to")
	}

	path, pErr := f.mem.TranscriptPath(s.StartedAt, s.ID)
	if pErr != nil {
		t.Fatal(pErr)
	}
	body, rErr := os.ReadFile(path)
	if rErr != nil {
		t.Fatalf("THE BODY WAS REMOVED when its seal could not be appended: %v\n"+
			"The memory design's no-deletion rule: a memory node is superseded, never removed. Deleting it removes the "+
			"record that a write was attempted, and the next close writes it again at the "+
			"same address, where O_EXCL refuses.", rErr)
	}
	if len(body) == 0 {
		t.Error("the body survived but is empty")
	}
	if s.Closed {
		t.Error("the window was marked closed although its session_end could not be appended")
	}
}

// ---------------------------------------------------------------------------
// session_end ON EVERY CLOSE PATH.
// ---------------------------------------------------------------------------

// THE ARM THAT FAILS IF A PATH STOPS WRITING ONE. Each sub-test drives one real
// exit from a window and asserts EXACTLY ONE session_end carrying THAT window's
// session id. A count over the whole store would be satisfied by one path
// writing twice while another wrote none, which is the state the tree was in:
// Start abandoned a live window and nothing recorded its end.
//
// ⛔ THE THIRD ROW IS THE ONE THAT WAS RED BEFORE THE CLOSE-WRITES CHANGE.
func TestEveryPathOutOfAWindowWritesExactlyOneSessionEnd(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reason string
		exit   func(t *testing.T, f *closeFixture)
	}{
		{
			name: "shutdown — Engine.Close", reason: "shutdown",
			exit: func(t *testing.T, f *closeFixture) {
				if err := f.e.Close(context.Background()); err != nil {
					t.Fatalf("Close: %v", err)
				}
			},
		},
		{
			name: "handoff — Engine.Handoff", reason: "manual",
			exit: func(t *testing.T, f *closeFixture) {
				if _, err := f.e.Handoff(context.Background(), "manual"); err != nil {
					t.Fatalf("Handoff: %v", err)
				}
			},
		},
		{
			// A new lineage opened over a live window. internal/server's
			// POST /api/lineage is the live caller.
			name: "lineage_end — Engine.Start over a live window", reason: "lineage_end",
			exit: func(t *testing.T, f *closeFixture) {
				if _, err := f.e.Start(context.Background(), testModel); err != nil {
					t.Fatalf("Start: %v", err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCloseFixture(t)
			s := f.openWindowWithTurns(t, 2)

			tc.exit(t, f)

			var mine []dag.Node
			for _, n := range nodesOfType(t, f.store, dag.TypeSessionEnd) {
				if n.Session == s.ID {
					mine = append(mine, n)
				}
			}
			if len(mine) != 1 {
				t.Fatalf("%d session_end nodes for window %s, want exactly 1", len(mine), s.ID)
			}
			var got map[string]any
			if err := json.Unmarshal(mine[0].Payload, &got); err != nil {
				t.Fatal(err)
			}
			if got["reason"] != tc.reason {
				t.Errorf("reason=%v, want %q", got["reason"], tc.reason)
			}
			if !s.Closed {
				t.Error("the window was not marked closed")
			}
			// And the seal fired on this path too: one funnel means one
			// population, not three that can drift.
			if n := len(nodesOfType(t, f.store, dag.TypeTranscript)); n != 1 {
				t.Errorf("%d transcript seals on this path, want 1", n)
			}
		})
	}
}

// The successor of a handoff must be a DIFFERENT, OPEN window — otherwise the
// arm above would also pass over a handoff that ended the lineage, and the
// "exactly one session_end" property would be measured on a path nobody takes.
//
// ⚠⚠ THE SUCCESSOR IS IDENTIFIED BY ORDINAL AND BY POINTER, NOT BY ID. When
// this test was written, newID (session.go) was
// time.Now().Format("20060102T150405.000") — MILLISECOND resolution and
// nothing else — so two windows opened inside one millisecond carried THE SAME
// session id. Measured then: 1000 back-to-back calls produced 1 distinct id.
// It was reachable on the fast handoff path (a provider that refuses instantly
// falls straight through mechanicalHandoff into openWindow), and it mattered,
// because a session id is an ADDRESS: the close ritual writes
// transcripts/<Y>/<M>/<D>/<session>.jsonl with O_EXCL, so the second window of
// a colliding pair could not seal its transcript at all. It was not repaired
// here. The session-id change repaired it afterwards: newID is now nanosecond
// UTC plus a process-lifetime counter (formatID), and
// TestNewIDMintsNoDuplicatesAcrossGoroutines is its arm. The ordinal and the
// pointer stay because they do not depend on the id. A taken address is still
// covered, by TestAnUnsealableTranscriptIsLeftOnDiskAndSaidToBeUnsealed: it is
// reported, never overwritten and never silently skipped.
func TestAHandoffEndsOneWindowAndOpensTheNext(t *testing.T) {
	f := newCloseFixture(t)
	first := f.openWindowWithTurns(t, 2)

	if _, err := f.e.Handoff(context.Background(), "manual"); err != nil {
		t.Fatalf("Handoff: %v", err)
	}
	next := f.e.cur
	if next == nil || next == first {
		t.Fatalf("no successor window opened: %#v", next)
	}
	if next.Ordinal != first.Ordinal+1 {
		t.Errorf("successor ordinal %d, want %d", next.Ordinal, first.Ordinal+1)
	}
	if next.Closed {
		t.Error("the successor opened closed")
	}
	if !first.Closed {
		t.Error("the predecessor was not closed by the handoff")
	}
	if n := len(nodesOfType(t, f.store, dag.TypeSessionEnd)); n != 1 {
		t.Errorf("%d session_end nodes after one handoff, want 1", n)
	}
}

// ---------------------------------------------------------------------------
// gitSnapshot, in a scratch repository the test builds.
// ---------------------------------------------------------------------------

// ⛔ THE SCRATCH REPO IS UNDER t.TempDir() AND IS NOT THIS REPOSITORY. Every git
// command below runs with -C <that temp root>.
func gitRepo(t *testing.T, root string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git is not on PATH, so gitSnapshot cannot be exercised: %v", err)
	}
	for _, args := range [][]string{
		{"init", "-q", "."},
		{"config", "user.email", "close-test@example.invalid"},
		{"config", "user.name", "close-test"},
	} {
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func git(t *testing.T, root string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// ⭐⭐ THE ASSERTION IS WHAT THE COMMIT CONTAINS, NOT WHAT `git add` RETURNED.
//
// `git add -A <path>` EXITS 0 over a directory that exists and holds nothing
// stageable — measured: `mkdir var/empty; git add -A var/empty` → rc 0, and
// `git diff --cached --name-only` prints nothing. So "the new pathspecs succeed"
// is a claim an empty directory satisfies, and it is not the property. The
// property is that the store and the workspace are IN the commit, which is what
// "a second, independent witness" means.
func TestGitSnapshotCommitsTheStoreAndTheWorkspaceConfigNames(t *testing.T) {
	f := newCloseFixture(t)
	f.e.cfg.GitAutoCommit = true
	gitRepo(t, f.root)

	// content in both configured trees
	if err := os.MkdirAll(f.e.cfg.StoreDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.e.cfg.StoreDir, "log.jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.e.cfg.Workspace, "notes.md"), []byte("desk\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("the pathspecs the mutable-half change broke still fail, so the regression is real", func(t *testing.T) {
		out, err := git(t, f.root, "add", "-A", "store", "workspace")
		if err == nil {
			t.Fatalf("`git add -A store workspace` succeeded on a var/-based layout: %q", out)
		}
		if !strings.Contains(out, "did not match any files") {
			t.Errorf("unexpected failure mode: %q", out)
		}
		if _, err := git(t, f.root, "reset", "-q"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("the derived pathspecs put both trees in the commit", func(t *testing.T) {
		out, err := f.e.gitSnapshot(context.Background(), "close-test snapshot")
		if err != nil {
			t.Fatalf("gitSnapshot: %v\n%s", err, out)
		}
		files, gErr := git(t, f.root, "show", "--name-only", "--pretty=format:", "HEAD")
		if gErr != nil {
			t.Fatalf("no commit was made: %v\n%s", gErr, files)
		}
		for _, want := range []string{"var/store/log.jsonl", "var/workspace/notes.md"} {
			if !strings.Contains(files, want) {
				t.Errorf("%s is not in the commit; the second witness saw:\n%s", want, files)
			}
		}
	})

	t.Run("a second close with nothing new is not an error", func(t *testing.T) {
		if out, err := f.e.gitSnapshot(context.Background(), "close-test snapshot 2"); err != nil {
			t.Errorf("an empty snapshot is an error: %v\n%s", err, out)
		}
	})
}

// The first place the close-writes contract's premise does not hold, measured
// rather than assumed: config.abs() makes a RELATIVE store_dir root-relative,
// but an operator may write an ABSOLUTE one, and it may point outside the
// install root entirely.
//
//	git -C <root> add -A /elsewhere  →  rc 128, "'/elsewhere' is outside repository"
//
// and because `add` is the FIRST git call, that failure returns before `commit`
// ever runs — the whole witness stops, including the half that was inside. So
// the case is decided before git sees it, and named.
func TestGitSnapshotAndAbsoluteConfiguredPaths(t *testing.T) {
	t.Run("absolute and inside the root — witnessed", func(t *testing.T) {
		f := newCloseFixture(t)
		gitRepo(t, f.root)
		// already absolute in the fixture; assert the derivation is relative
		specs, err := f.e.snapshotPathspecs()
		if err != nil {
			t.Fatalf("snapshotPathspecs: %v", err)
		}
		want := []string{"var/store", "var/workspace"}
		if len(specs) != len(want) {
			t.Fatalf("pathspecs %v, want %v", specs, want)
		}
		for i := range want {
			if specs[i] != want[i] {
				t.Fatalf("pathspecs %v, want %v", specs, want)
			}
		}
		for _, s := range specs {
			if filepath.IsAbs(s) {
				t.Errorf("pathspec %q is absolute; a failure message should name what driver.json says", s)
			}
		}
	})

	t.Run("absolute and OUTSIDE the root — refused by name, with no commit", func(t *testing.T) {
		f := newCloseFixture(t)
		gitRepo(t, f.root)
		f.e.cfg.StoreDir = filepath.Join(t.TempDir(), "store")

		if _, err := f.e.snapshotPathspecs(); !errors.Is(err, ErrOutsideSnapshot) {
			t.Fatalf("snapshotPathspecs = %v, want ErrOutsideSnapshot", err)
		}
		out, err := f.e.gitSnapshot(context.Background(), "must not commit")
		if !errors.Is(err, ErrOutsideSnapshot) {
			t.Fatalf("gitSnapshot = %v, want ErrOutsideSnapshot\n%s", err, out)
		}
		if !strings.Contains(err.Error(), "store_dir") {
			t.Errorf("the refusal does not name the key an operator must edit: %v", err)
		}
		if _, gErr := git(t, f.root, "rev-parse", "HEAD"); gErr == nil {
			t.Error("a commit was made despite the refusal")
		}
	})

	t.Run("a sibling that only shares a string prefix is outside", func(t *testing.T) {
		// filepath.Rel and not strings.HasPrefix — cmd/driverd's own ruling.
		f := newCloseFixture(t)
		f.e.cfg.Root = filepath.Join(f.root, "var")
		f.e.cfg.StoreDir = filepath.Join(f.root, "var-old", "store")
		if _, err := f.e.snapshotPathspecs(); !errors.Is(err, ErrOutsideSnapshot) {
			t.Fatalf("var-old was admitted as inside var: %v", err)
		}
	})

	t.Run("no pathspec at all is an error, not a silent whole-repo add", func(t *testing.T) {
		f := newCloseFixture(t)
		f.e.cfg.StoreDir = ""
		f.e.cfg.Workspace = ""
		if _, err := f.e.snapshotPathspecs(); err == nil {
			t.Fatal("an empty configuration produced no error, and `git add -A` with no " +
				"pathspec stages the WHOLE repository")
		}
	})
}

// The live install has no .git, so this is the branch that runs there.
func TestGitSnapshotIsANoOpWhereThereIsNoRepository(t *testing.T) {
	f := newCloseFixture(t)
	out, err := f.e.gitSnapshot(context.Background(), "no repo here")
	if err != nil || out != "" {
		t.Errorf("gitSnapshot on a non-repo = (%q, %v), want (\"\", nil)", out, err)
	}
	if _, err := os.Stat(filepath.Join(f.root, ".git")); !os.IsNotExist(err) {
		t.Errorf("the fixture root has a .git: %v", err)
	}
}

// ---------------------------------------------------------------------------
// THE CONSTRUCTOR — the zero Root is an error, for the reason the nil Identity is.
// ---------------------------------------------------------------------------

func TestNewRefusesAnEngineThatCannotAddressItsOwnMemory(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{Root: root, Workspace: filepath.Join(root, "workspace")}
	store, err := dag.Open(filepath.Join(root, "store"))
	if err != nil {
		t.Fatal(err)
	}
	uid, err := ident.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	good, err := memory.NewRoot(filepath.Join(root, "var"), uid)
	if err != nil {
		t.Fatal(err)
	}
	id := &fakeIdentity{}

	t.Run("a zero memory.Root is refused", func(t *testing.T) {
		e, err := New(cfg, id, memory.Root{}, store, nil)
		if err == nil {
			t.Fatalf("New accepted memory.Root{} and returned %#v", e)
		}
		if !strings.Contains(err.Error(), "memory.Root") {
			t.Errorf("the refusal does not name what is missing: %v", err)
		}
	})

	t.Run("a nil Identity is still refused", func(t *testing.T) {
		// The control: without it, the arm above is green over a constructor
		// that refuses everything.
		if _, err := New(cfg, nil, good, store, nil); err == nil {
			t.Fatal("New accepted a nil Identity")
		}
	})

	t.Run("both present — accepted, and the Root is held", func(t *testing.T) {
		e, err := New(cfg, id, good, store, nil)
		if err != nil {
			t.Fatalf("New refused a well-formed engine: %v", err)
		}
		if e.mem.Install() != good.Install() || e.mem.InstallID() != good.InstallID() {
			t.Error("the engine did not keep the Root it was handed")
		}
	})
}
