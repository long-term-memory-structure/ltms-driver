package main

// THE MEMORY SEAM TEST — two seams, both of which exist only here.
//
//	① REGISTRATION. The three memory roots, their KINDS, and the boot stat.
//	   The root-kind change: "a root registered with the WRONG kind is a silent,
//	   plausible, wide-open fence, and perm cannot detect it… Owner:
//	   cmd/driverd's registration site, beside the stat case ③ already names."
//	② THE SEAL. A memory node that exists on disk has a seal in the DAG, and a
//	   seal in the DAG names a body that exists. Neither half may be true alone.
//
// ⚠ THIS FILE DOES NOT DEFINE TestMain. cmd/driverd already has one, in
// seam_test.go, and a package may hold only one — so every fixture here is
// per-test and nothing is shared. That is a constraint on the shape, and it is
// written down because it is the reason the registration arms below are one
// long function instead of several short ones (see the next comment).

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
	"github.com/long-term-memory-structure/ltms-driver/internal/memory"
	"github.com/long-term-memory-structure/ltms-driver/internal/perm"
	"github.com/long-term-memory-structure/ltms-driver/internal/seal"
)

// ---------------------------------------------------------------------------
// ① REGISTRATION — one function, because perm's registry is process-global.
// ---------------------------------------------------------------------------

// TestBootRegistersTheThreeMemoryRootsWithTheirKinds is the memory design's
// boot-registration rule plus the two instruments the memory-roots change and
// the root-kind change said belong at this call site and nowhere else.
//
// ⚠⚠ IT IS ONE FUNCTION WITH ORDERED ARMS AND THAT IS FORCED, not chosen.
// perm's root registry is process-global, its reset helper (resetMemoryRoots)
// is UNEXPORTED and therefore unreachable from this package, and InScope SEALS
// the registry against any further registration. So a process gets exactly
// one registration sequence, the arms have to run in an order the language
// guarantees, and that order is: probe the set, probe the kinds, prove the stat
// can fail, and only then ask InScope anything.
//
// ⚠ AND EACH RUN OF IT IS A PROCESS OF ITS OWN. Run twice in one test binary
// (go test -count=2 or more), the second run registered its roots after the
// first run's InScope had sealed the registry, perm panicked, and the panic
// skipped TestMain, which removes the daemon binary the package builds: it was
// left in $TMPDIR. So the test runs this binary again for the arms, alone, with
// registrationArmsEnv set, and passes only if that process reports this test
// passed.
func TestBootRegistersTheThreeMemoryRootsWithTheirKinds(t *testing.T) {
	if os.Getenv(registrationArmsEnv) != "1" {
		runRegistrationArmsInAProcessOfTheirOwn(t)
		return
	}
	// ARM 0 — THE ZERO DENOMINATOR, before any global state is touched.
	// A loop over an empty registry passes while checking nothing; the identity
	// design's substrate-only rule carries the same guard in its own words
	// ("the test MUST fail when len(perm.MemoryRoots()) == 0").
	if err := checkMemoryRoots(nil); err == nil {
		t.Fatal("checkMemoryRoots(nil) returned nil — an empty registry is a memory-write fence over nothing, " +
			"and a check that passes over it has measured no root")
	}

	install := t.TempDir()
	id, err := ident.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	mr, err := memory.NewRoot(install, id)
	if err != nil {
		t.Fatal(err)
	}

	// ⚠ prepareMemoryRoots RETURNS NOTHING. A missing memory root is REPORTED
	// and not refused, because perm's RegisterMemoryRoot case ③ deliberately
	// accepts a nonexistent root — see the function's own comment. So the boot
	// stat is observed where it is spent: on the log.
	//
	// ★ AND THIS FIRST CALL IS THE REPORT'S NEGATIVE CONTROL. Over a root this
	// process owns, all three mkdirs succeed and the stat has nothing to say. A
	// report that fired here would fire on every boot, and a warning that always
	// fires is a warning nobody reads — so its SILENCE is asserted before its
	// speech is.
	quiet := captureLog(t, func() { prepareMemoryRoots(mr) })
	if quiet != "" {
		t.Fatalf("boot reported something over a root it could create:\n%s", quiet)
	}

	// ARM 1 — THE mkdir. RegisterMemoryRoot's case ③: "at daemon boot 'not yet
	// created' is the NORMAL case… nothing has mkdir'ed anything when NewRoot
	// returns." This is the line that changes that, and without it the stat in
	// ARM 3 would be measuring an install the daemon never prepared.
	for _, p := range mr.Roots() {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatalf("boot did not create the memory root %s: %v", p, err)
		}
		if !fi.IsDir() {
			t.Fatalf("boot created %s and it is not a directory", p)
		}
	}

	// ARM 2 — THE BOOT-REGISTRATION PROBE, run verbatim, PLUS THE ORDER.
	// "len(perm.MemoryRoots()) == 3 and the set equals {Root.Memory(),
	// Root.Transcripts(), Root.Tasks()}". DeepEqual against Root.Roots() answers
	// the count, the set and the order in one comparison — and the order is what
	// makes "fails if the list is reordered", which the memory-seam change's
	// contract asks of this test, true, because MemoryRoots returns
	// registration order and Roots() returns memory's own declared order.
	if got, want := perm.MemoryRoots(), mr.Roots(); !reflect.DeepEqual(got, want) {
		t.Fatalf("perm.MemoryRoots() = %q\nwant                    %q\n"+
			"— the memory design's boot-registration rule is three roots, in memory.Root.Roots()'s order; a reorder here means the "+
			"registration list and the address book disagree about which root is which", got, want)
	}

	// ARM 3 — THE KINDS, ASSERTED AT THE CALL SITE. The expectation is written
	// HERE and the value is read back out of perm, so the two are authored by
	// different hands: a flipped kind in memoryRootRegistrations changes what
	// perm answers and this arm goes red. An assertion written inside
	// memoryRootRegistrations against its own literals would be the function
	// agreeing with itself.
	for _, tc := range []struct {
		what string
		path string
		want perm.RootKind
	}{
		// memory/ and transcripts/ admit NO subordinate scope — nobody gets a
		// slice, so the memory-write requirement's "only the main UUID" is the
		// whole answer under them.
		{"memory", mr.Memory(), perm.RootExclusive},
		{"transcripts", mr.Transcripts(), perm.RootExclusive},
		// workspace/tasks/ IS a directory of slices and the task-folder
		// requirement grants a subagent exactly its own.
		{"tasks", mr.Tasks(), perm.RootDelegable},
	} {
		got, ok := perm.MemoryRootKind(tc.path)
		if !ok {
			t.Fatalf("%s root %s is not registered at all", tc.what, tc.path)
		}
		if got != tc.want {
			t.Errorf("%s root %s registered as %v, want %v — the root-kind change: a root registered with the wrong "+
				"kind is a silent, plausible, wide-open fence, and perm cannot detect it", tc.what, tc.path, got, tc.want)
		}
	}

	// ARM 4 — THE BOOT STAT CAN FAIL, AND THIS IS THE ARM THAT PROVES IT.
	//
	// ⛔ Seated over the list prepareMemoryRoots just mkdir'ed, the stat is a
	// tautology: MkdirAll makes Stat succeed for exactly those paths. It is
	// seated over perm.MemoryRoots() instead — the paths the FENCE holds — so
	// the two lists can disagree. Here the test registers a fourth root that
	// nobody created, which is what a typo'd root looks like from the daemon's
	// side, and the check must report it.
	//
	// ⚠ This registration is permanent for this binary. It is deliberately
	// disjoint from the three roots so that ARM 5 is unaffected, and it runs
	// AFTER arms 2 and 3 because it changes what MemoryRoots() returns.
	typo := filepath.Join(install, "memroy") // the transposition, spelled out
	perm.RegisterMemoryRoot(typo, perm.RootExclusive)

	// ⚠⚠ IT IS DRIVEN THROUGH prepareMemoryRoots AND NOT THROUGH
	// checkMemoryRoots DIRECTLY, and that is the difference between testing the
	// instrument and testing where it is SEATED. Called with the list boot just
	// mkdir'ed, the stat is a tautology and this arm stays green; called with
	// perm.MemoryRoots(), it sees the root the fence actually holds and reports
	// it. Only the second reaches the typo below.
	//
	// The second call is safe by perm's own case ①: the same three paths with
	// the same three kinds is a no-op, and the mkdirs are no-ops too.
	spoke := captureLog(t, func() { prepareMemoryRoots(mr) })
	if spoke == "" {
		t.Fatalf("boot said nothing about a registered root it never created (%s) — "+
			"RegisterMemoryRoot's case ③ says perm cannot tell a typo'd root from a not-yet-created one, and this "+
			"is the only place that can", typo)
	}
	if !strings.Contains(spoke, typo) {
		t.Errorf("the report does not name the offending root:\n%s\nwant it to name %s", spoke, typo)
	}

	// And the instrument itself, in isolation, on the population it must refuse.
	if err := checkMemoryRoots([]string{typo}); err == nil {
		t.Errorf("checkMemoryRoots accepted a path that is not on disk: %s", typo)
	}

	// ARM 5 — THE KINDS MEAN SOMETHING. Reading an enum back is a fact about a
	// variable; this asks InScope the question the kind exists to answer, with
	// ONE actor, ONE mode, and only the root differing. It is the root-kind
	// change's converted tripwire seen from the other side of the seam, against
	// the REAL paths this boot registered.
	//
	// ⚠ InScope SEALS the registry. Nothing may register after this line.
	taskDir, err := mr.TaskDir("t1")
	if err != nil {
		t.Fatal(err)
	}
	sc, err := perm.NewScope([]string{taskDir}, []string{taskDir})
	if err != nil {
		t.Fatal(err)
	}
	sub, err := perm.NewActor(ident.KindSubagent, id, "sub1", perm.RoleGeneric, sc)
	if err != nil {
		t.Fatal(err)
	}

	// tasks/ is DELEGABLE ⟹ rule ① is silent and rule ② admits the subagent's
	// own slice. If tasks/ were registered RootExclusive this is refused, which
	// is precisely the memory-roots change's shipped over-reach and the defect
	// the root-kind decision of 2026-09-02 closed.
	if err := perm.InScope(sub, filepath.Join(taskDir, "out.md"), perm.ModeWrite); err != nil {
		t.Errorf("a subagent's write to its own task directory was refused: %v\n"+
			"— the task-folder requirement permits it, and it is refused exactly when the tasks root is "+
			"registered RootExclusive instead of RootDelegable", err)
	}
	// memory/ and transcripts/ are EXCLUSIVE ⟹ rule ① fires. If either were
	// registered RootDelegable this write is ADMITTED and the memory root is
	// open to every actor whose Scope names it — silently.
	for _, p := range []struct {
		what string
		path string
	}{
		{"memory", filepath.Join(mr.Memory(), "2026", "09", "01", "s-1.close", "0001-x.md")},
		{"transcripts", filepath.Join(mr.Transcripts(), "2026", "09", "01", "s-1.md")},
	} {
		// The scope is widened to include the path, so that a refusal can only
		// come from rule ① — otherwise rule ② would refuse it and the arm would
		// pass without saying anything about the kind.
		wsc, err := perm.NewScope([]string{p.path}, []string{p.path})
		if err != nil {
			t.Fatal(err)
		}
		wide, err := perm.NewActor(ident.KindSubagent, id, "sub1", perm.RoleGeneric, wsc)
		if err != nil {
			t.Fatal(err)
		}
		if err := perm.InScope(wide, p.path, perm.ModeWrite); !errors.Is(err, perm.ErrMemoryRootWrite) {
			t.Errorf("InScope(subagent, %s, ModeWrite) = %v, want ErrMemoryRootWrite\n"+
				"— the %s root is registered RootDelegable instead of RootExclusive, which leaves it "+
				"wide open to any actor whose Scope names it, and nothing in perm can see that",
				p.path, err, p.what)
		}
	}
}

// registrationArmsEnv tells a run of this test binary that it is the process the
// registration arms run in (TestBootRegistersTheThreeMemoryRootsWithTheirKinds).
const registrationArmsEnv = "DRIVERD_TEST_REGISTRATION_ARMS"

// runRegistrationArmsInAProcessOfTheirOwn runs this test binary again with
// registrationArmsEnv set and only the registration test selected, so the arms
// register into a registry no earlier run sealed. It fails with that process's
// output unless the process exits 0 and reports the test as passed: a selection
// that matched no test also exits 0.
func runRegistrationArmsInAProcessOfTheirOwn(t *testing.T) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("the path of this test binary, to run the registration arms in a process of their own: %v", err)
	}
	const name = "TestBootRegistersTheThreeMemoryRootsWithTheirKinds"
	cmd := exec.Command(self, "-test.run=^"+name+"$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), registrationArmsEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the registration arms failed in their own process (%v):\n%s", err, out)
	}
	if !strings.Contains(string(out), "--- PASS: "+name+" ") {
		t.Fatalf("the registration arms' process exited 0 without reporting %s as passed:\n%s", name, out)
	}
}

// ---------------------------------------------------------------------------
// ② THE SEAL — both directions of the invariant.
// ---------------------------------------------------------------------------

const (
	seamDaySession = "s-20260901T175405.000Z"
	seamLineage    = "lin-20260901T175400.000Z"
)

func seamDay() time.Time { return time.Date(2026, 9, 1, 17, 54, 5, 0, time.UTC) }

// sealTree is a fresh install root with a memory address book and a DAG store
// over it. Each arm below gets its own, so that a broken arm cannot leave state
// that makes the next one pass or fail for the wrong reason.
func sealTree(t *testing.T) (memory.Root, *dag.Store) {
	t.Helper()
	install := t.TempDir()
	id, err := ident.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	mr, err := memory.NewRoot(install, id)
	if err != nil {
		t.Fatal(err)
	}
	store, err := dag.Open(filepath.Join(install, "store"))
	if err != nil {
		t.Fatal(err)
	}
	return mr, store
}

// sealOneNode writes and seals one memory node and returns its address.
func sealOneNode(t *testing.T, mr memory.Root, store *dag.Store, ord int, slug, body string) memory.URI {
	t.Helper()
	u, n, err := seal.Node(mr, store, seal.NodeWrite{
		Envelope: dag.Node{Lineage: seamLineage, Session: seamDaySession, Seq: ord},
		Day:      seamDay(),
		Session:  seamDaySession,
		Ordinal:  ord,
		Slug:     slug,
		Body:     []byte(body),
	})
	if err != nil {
		t.Fatalf("seal.Node: %v", err)
	}
	if n.Type != dag.TypeMemNode {
		t.Fatalf("seal node type = %q, want %q", n.Type, dag.TypeMemNode)
	}
	return u
}

// TestTheSealIsWrittenInTheShapeTheMemoryDesignSpecifies pins the two constants and the
// payload against the FROZEN spec rather than against my own code.
//
// ★ THE STRINGS ARE NOT MINE TO CHOOSE. The memory design's own acceptance
// probes are `grep -c '"type":"transcript"' store/log.jsonl` (the write-once
// rule's probe) and `grep -cE '"type":"(mem_node|transcript)"' store/log.jsonl`
// (the seal rule's probe), so a different spelling makes two frozen probes read
// 0 for ever. The payload shape is the memory design's: {"uri", "sha256",
// "supersedes", "bytes"}.
func TestTheSealIsWrittenInTheShapeTheMemoryDesignSpecifies(t *testing.T) {
	mr, store := sealTree(t)

	body := "# the seam invariant\n"
	u, n, err := seal.Node(mr, store, seal.NodeWrite{
		Envelope: dag.Node{Lineage: seamLineage, Session: seamDaySession, Seq: 1},
		Day:      seamDay(), Session: seamDaySession, Ordinal: 1, Slug: "the-seam-invariant",
		Body: []byte(body),
	})
	if err != nil {
		t.Fatal(err)
	}

	if n.Type != "mem_node" {
		t.Errorf("node type = %q, want %q — the memory design's seal-rule probe greps for it literally", n.Type, "mem_node")
	}

	var got map[string]any
	if err := json.Unmarshal(n.Payload, &got); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if got["uri"] != u.String() {
		t.Errorf("payload uri = %v, want %s", got["uri"], u)
	}
	if got["sha256"] != seal.Digest([]byte(body)) {
		t.Errorf("payload sha256 = %v, want %s", got["sha256"], seal.Digest([]byte(body)))
	}
	if got["bytes"] != float64(len(body)) {
		t.Errorf("payload bytes = %v, want %d", got["bytes"], len(body))
	}
	// ⚠ supersedes is absent when there is nothing superseded, and a reader must
	// survive both shapes — the RefusalSession precedent, applied at the point
	// the two shapes are created.
	if _, present := got["supersedes"]; present {
		t.Errorf("payload carries a supersedes key over an empty list: %v", got)
	}

	// ★ AND THE supersedes LIST IS CARRIED, which is the mechanism of the
	// memory design's no-deletion rule and not decoration: "a node is
	// SUPERSEDED: the writer authors a NEW node whose front matter names this
	// one, and the supersession is itself in the append-only log." A seal that
	// silently dropped the list would leave the replacement recorded and the
	// thing it replaced unrecorded — which is the deletion that rule forbids,
	// arrived at by omission.
	//
	// ⚠ THIS ARM EXISTS BECAUSE A MUTANT SURVIVED WITHOUT IT (Supersedes
	// hard-wired to nil, suite green).
	_, sup, err := seal.Node(mr, store, seal.NodeWrite{
		Envelope: dag.Node{Lineage: seamLineage, Session: seamDaySession, Seq: 2},
		Day:      seamDay(), Session: seamDaySession, Ordinal: 2, Slug: "superseding-the-first",
		Body: []byte("# two\n"), Supersedes: []memory.URI{u},
	})
	if err != nil {
		t.Fatal(err)
	}
	var supGot map[string]any
	if err := json.Unmarshal(sup.Payload, &supGot); err != nil {
		t.Fatal(err)
	}
	list, ok := supGot["supersedes"].([]any)
	if !ok || len(list) != 1 || list[0] != u.String() {
		t.Errorf("payload supersedes = %v, want [%s] — under the memory design's no-deletion rule, supersession is the record that a "+
			"decision was replaced, and it is the only record of it", supGot["supersedes"], u)
	}

	// And the transcript half, with the other constant.
	f, err := mr.CreateTranscript(seamDay(), seamDaySession)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("turn one\nturn two\n")); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	_, tn, err := seal.Transcript(mr, store, dag.Node{Lineage: seamLineage, Session: seamDaySession, Seq: 2}, seamDay(), seamDaySession)
	if err != nil {
		t.Fatal(err)
	}
	if tn.Type != "transcript" {
		t.Errorf("node type = %q, want %q — the memory design's write-once-rule probe greps for it literally", tn.Type, "transcript")
	}
}

// TestTheSealSeamHoldsInBothDirections is the gate this wiring had to pass: red
// against a deliberately broken seam, in both directions, then green.
//
// ⛔ EVERY GREEN ARM ASSERTS ITS OWN DENOMINATOR FIRST. seal.Verify over an
// empty store returns OK() — truthfully, and about nothing. The last arm pins
// that vacuity as a known property rather than leaving it to be discovered by
// something reading OK() alone.
func TestTheSealSeamHoldsInBothDirections(t *testing.T) {
	t.Run("a sealed tree verifies, and the population is not empty", func(t *testing.T) {
		mr, store := sealTree(t)
		sealOneNode(t, mr, store, 1, "one", "one\n")
		sealOneNode(t, mr, store, 2, "two", "two\n")

		f, err := mr.CreateTranscript(seamDay(), seamDaySession)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte("a transcript body\n")); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if _, _, err := seal.Transcript(mr, store, dag.Node{Lineage: seamLineage, Session: seamDaySession, Seq: 3}, seamDay(), seamDaySession); err != nil {
			t.Fatal(err)
		}

		rep, err := seal.Verify(mr, store)
		if err != nil {
			t.Fatal(err)
		}
		if rep.Empty() {
			t.Fatal("the report is empty — a green verdict over no seals and no bodies has measured nothing")
		}
		if rep.Seals != 3 || rep.Bodies != 3 {
			t.Fatalf("seals=%d bodies=%d, want 3 and 3 — %s", rep.Seals, rep.Bodies, rep)
		}
		if !rep.OK() {
			t.Fatalf("a tree written entirely through seal.Node/seal.Transcript does not verify: %+v", rep)
		}
	})

	// ⓪ DIRECTION B — A BODY WITH NO SEAL.
	t.Run("a body written with no seal is reported", func(t *testing.T) {
		mr, store := sealTree(t)
		sealOneNode(t, mr, store, 1, "sealed", "sealed\n")

		// The control: before the unsealed write, the tree verifies.
		if rep, err := seal.Verify(mr, store); err != nil || !rep.OK() || rep.Empty() {
			t.Fatalf("control: %+v %v — the arm below cannot attribute a failure without it", rep, err)
		}

		// internal/memory's writer, called DIRECTLY — which is what a caller
		// that bypasses seal.Node does, and what seal.Node itself becomes if the
		// Append is deleted from it.
		orphan, err := mr.WriteNode(seamDay(), seamDaySession, 2, "unsealed", []byte("unsealed\n"))
		if err != nil {
			t.Fatal(err)
		}

		rep, err := seal.Verify(mr, store)
		if err != nil {
			t.Fatal(err)
		}
		if rep.OK() {
			t.Fatalf("a body with no seal verified: %+v — half the invariant is true alone", rep)
		}
		if !reflect.DeepEqual(rep.Unsealed, []string{orphan}) {
			t.Errorf("Unsealed = %q, want exactly [%s]", rep.Unsealed, orphan)
		}
		if len(rep.Missing) != 0 {
			t.Errorf("Missing = %q, want empty — this arm breaks direction B only", rep.Missing)
		}
	})

	// ⓪ DIRECTION A — A SEAL NAMING NO BODY.
	t.Run("a seal naming no body is reported", func(t *testing.T) {
		mr, store := sealTree(t)
		sealOneNode(t, mr, store, 1, "sealed", "sealed\n")
		if rep, err := seal.Verify(mr, store); err != nil || !rep.OK() || rep.Empty() {
			t.Fatalf("control: %+v %v", rep, err)
		}

		// A well-formed seal over an address nothing ever wrote — which is what
		// seal.Node becomes if the body write is dropped from it.
		ghost, err := mr.URINode(seamDay(), seamDaySession, 9, "never-written")
		if err != nil {
			t.Fatal(err)
		}
		payload, err := json.Marshal(seal.Payload{URI: ghost.String(), SHA256: seal.Digest(nil), Bytes: 0})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Append(dag.Node{
			Type: dag.TypeMemNode, Lineage: seamLineage, Session: seamDaySession, Seq: 9, Payload: payload,
		}); err != nil {
			t.Fatal(err)
		}

		rep, err := seal.Verify(mr, store)
		if err != nil {
			t.Fatal(err)
		}
		if rep.OK() {
			t.Fatalf("a seal naming no body verified: %+v — half the invariant is true alone", rep)
		}
		if len(rep.Missing) != 1 || !strings.Contains(rep.Missing[0], ghost.String()) {
			t.Errorf("Missing = %q, want one entry naming %s", rep.Missing, ghost)
		}
		if len(rep.Unsealed) != 0 {
			t.Errorf("Unsealed = %q, want empty — this arm breaks direction A only", rep.Unsealed)
		}
	})

	// The digest half of the memory design's seal rule: the seal is a statement
	// about BYTES, and a body edited under it is neither missing nor unsealed.
	t.Run("a body edited under its seal is reported", func(t *testing.T) {
		mr, store := sealTree(t)
		u := sealOneNode(t, mr, store, 1, "sealed", "sealed\n")
		p, err := mr.Resolve(u)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("edited\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		rep, err := seal.Verify(mr, store)
		if err != nil {
			t.Fatal(err)
		}
		if rep.OK() || len(rep.Mismatched) != 1 {
			t.Fatalf("an edited body verified or was miscounted: %+v", rep)
		}
	})

	// The other half of the memory design's write-once rule: O_EXCL fences the
	// CREATION of a transcript address and does not fence the first writer's
	// own handle. An unsealed transcript is the state that produces.
	t.Run("a transcript with no seal is reported", func(t *testing.T) {
		mr, store := sealTree(t)
		sealOneNode(t, mr, store, 1, "sealed", "sealed\n")
		f, err := mr.CreateTranscript(seamDay(), seamDaySession)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte("never sealed\n")); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		rep, err := seal.Verify(mr, store)
		if err != nil {
			t.Fatal(err)
		}
		if rep.OK() || len(rep.Unsealed) != 1 {
			t.Fatalf("an unsealed transcript verified or was miscounted: %+v", rep)
		}
	})

	// ⚠ THE VACUOUS GREEN, PINNED. This is not a passing property; it is a
	// LIMIT, written as a test so that nobody rediscovers it as a surprise.
	t.Run("an empty store is green over nothing, and Empty says so", func(t *testing.T) {
		mr, store := sealTree(t)
		rep, err := seal.Verify(mr, store)
		if err != nil {
			t.Fatal(err)
		}
		if !rep.OK() {
			t.Fatalf("an empty tree does not satisfy the invariant vacuously: %+v", rep)
		}
		if !rep.Empty() {
			t.Fatalf("seals=%d bodies=%d over a fresh install — Empty must be the caller's guard", rep.Seals, rep.Bodies)
		}
	})

	// The envelope is not the seal's to invent, and it is not the caller's to
	// pre-fill with a type.
	t.Run("a caller cannot choose the seal's own type", func(t *testing.T) {
		mr, store := sealTree(t)
		_, _, err := seal.Node(mr, store, seal.NodeWrite{
			Envelope: dag.Node{Type: dag.TypeNote, Lineage: seamLineage},
			Day:      seamDay(), Session: seamDaySession, Ordinal: 1, Slug: "x", Body: []byte("x"),
		})
		if !errors.Is(err, seal.ErrEnvelopeNotEmpty) {
			t.Fatalf("seal.Node accepted a pre-filled Type: %v — a body sealed under a type Verify does "+
				"not scan is a body outside the population, which is a body with no seal wearing one", err)
		}
		// And nothing was written: the check is before the body write.
		if rep, err := seal.Verify(mr, store); err != nil || !rep.Empty() {
			t.Fatalf("the refusal left something behind: %+v %v", rep, err)
		}
	})
}

// captureLog runs fn with the standard logger redirected, and returns what it
// wrote. The boot stat REPORTS rather than refuses (perm's case ③), so the log
// is where its verdict lives and the log is therefore where it is measured.
func captureLog(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	prevW, prevF := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() {
		log.SetOutput(prevW)
		log.SetFlags(prevF)
	}()
	fn()
	return buf.String()
}
