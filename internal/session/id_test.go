package session

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
	"github.com/long-term-memory-structure/ltms-driver/internal/memory"
)

// ---------------------------------------------------------------------------
// newID — the two terms, and one test per QUESTION rather than per line.
//
// ⛔ THE SUBJECT IS AN ADDRESS. memory.CreateTranscript is O_CREATE|O_EXCL and
// the close ritual seals what it wrote, so the second window of a colliding
// pair cannot create its transcript and therefore cannot seal at all —
// silently, on a path the close records as transcript_sealed:false. Everything
// below is sized to that consequence and not to a taste for tidy strings.
// ---------------------------------------------------------------------------

// idCollisionGoroutines and idCollisionPerGoroutine are THE STATED POPULATION
// of the collision arm, written down once so the count and the assertion cannot
// drift apart. 8 × 2000 = 16,000 is the rig the defect was measured on: at that
// size a nanosecond-only id collided about 1,000 times with a largest class of
// 3 to 4, so this is a population the removed defect is known to fail against
// rather than one chosen for looking thorough.
const (
	idCollisionGoroutines   = 8
	idCollisionPerGoroutine = 2000
)

// TestNewIDMintsNoDuplicatesAcrossGoroutines is the contract's collision arm,
// and it is concurrent BECAUSE A SINGLE-THREADED LOOP PROVES NOTHING.
//
// ⛔ THE SINGLE-THREADED VERSION OF THIS TEST IS WORTHLESS AND IT WAS MEASURED,
// NOT ASSUMED: 1,000 back-to-back calls at nanosecond resolution give 1,000
// distinct strings with NO second term at all, so a sequential loop passes
// against the very format this change replaces. What breaks nanosecond
// resolution is PARALLELISM — two cores can read one CLOCK_REALTIME nanosecond,
// and no increase in resolution removes that. Hence goroutines, and hence a
// population large enough that the removed defect is known to fail on it.
func TestNewIDMintsNoDuplicatesAcrossGoroutines(t *testing.T) {
	want := idCollisionGoroutines * idCollisionPerGoroutine

	var mu sync.Mutex
	all := make([]string, 0, want)

	var wg sync.WaitGroup
	for g := 0; g < idCollisionGoroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Minted into a local slice and appended once, so the mutex is not
			// itself the thing serialising the mints — a lock around newID
			// would hide exactly the concurrency this test exists to apply.
			local := make([]string, 0, idCollisionPerGoroutine)
			for i := 0; i < idCollisionPerGoroutine; i++ {
				local = append(local, newID("s"))
			}
			mu.Lock()
			all = append(all, local...)
			mu.Unlock()
		}()
	}
	wg.Wait()

	if len(all) != want {
		t.Fatalf("minted %d ids, want %d — the population is the claim", len(all), want)
	}

	seen := make(map[string]int, want)
	for _, id := range all {
		seen[id]++
	}
	if len(seen) != want {
		// Name the worst class, because "there were collisions" and "889 ids
		// share one address" are different findings about the same run.
		worst, worstN := "", 0
		for id, n := range seen {
			if n > worstN {
				worst, worstN = id, n
			}
		}
		t.Errorf("%d distinct ids from %d mints across %d goroutines — %d collisions, "+
			"largest class %d (%q). A session id is an address: a collision means the "+
			"second window cannot create its transcript and cannot seal at all.",
			len(seen), want, idCollisionGoroutines, want-len(seen), worstN, worst)
	}
}

// TestIDsMintedInSequenceSortIntoMintOrder is the contract's ordering arm read
// literally: ids minted in sequence sort into mint order as strings, across the
// counter's rollover from 9 to 10.
//
// ⚠⚠ AND IT IS VACUOUS ON THE THING IT NAMES. MEASURED, BOTH WAYS. The counter
// only decides an ordering when two ids share a timestamp, and at nanosecond
// resolution a sequential mint never produces one — 100,000 back-to-back mints
// gave 100,000 distinct time terms, zero ties. So this assertion is decided
// ENTIRELY by the time term and passes just as green against an UNPADDED
// counter, which is the exact defect the ordering arm's "rollover from 9 to 10"
// is aimed at. It is kept because the black-box property is worth asserting and
// because a reader must not mistake it for coverage of the padding.
//
// ⟹ THE PADDING IS COVERED BY THE NEXT TEST, WHICH PINS THE TIMESTAMP.
func TestIDsMintedInSequenceSortIntoMintOrder(t *testing.T) {
	// 15 crosses the 9→10 boundary of a fresh counter; the package counter is
	// process-wide and may start anywhere, which is itself why this arm cannot
	// be trusted to exercise a rollover.
	const n = 15
	ids := make([]string, 0, n)
	for i := 0; i < n; i++ {
		ids = append(ids, newID("s"))
	}

	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	for i := range ids {
		if ids[i] != sorted[i] {
			t.Fatalf("position %d: minted %q, sorts to %q — lexical order is not mint order",
				i, ids[i], sorted[i])
		}
	}
}

// TestIDsSortIntoMintOrderWhenTheTIMESTAMPTIES is the ordering arm's property
// with the time term HELD CONSTANT, which is the only arrangement in which the
// sequence term is the deciding character.
//
// ★ THIS IS THE ARM THAT KILLS AN UNPADDED COUNTER. With t pinned, seq 2 and
// seq 10 differ in one field, and unpadded "…-2" sorts after "…-10". Verified
// against a hand-built unpadded mutant: this arm fails at position 1, and the
// black-box arm above stays green.
func TestIDsSortIntoMintOrderWhenTheTIMESTAMPTIES(t *testing.T) {
	pinned := time.Date(2026, 9, 2, 15, 4, 5, 123456789, time.UTC)

	// Every decimal-width boundary a counter can cross, not only 9→10: a
	// padding that is merely NARROW rather than absent breaks at its own
	// boundary and nowhere else, so one boundary is not a population.
	var seqs []uint64
	for _, edge := range []uint64{10, 100, 1000, 1_000_000, 10_000_000_000} {
		seqs = append(seqs, edge-2, edge-1, edge, edge+1)
	}
	sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })

	ids := make([]string, 0, len(seqs))
	for _, s := range seqs {
		ids = append(ids, formatID("s", pinned, s))
	}

	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	for i := range ids {
		if ids[i] != sorted[i] {
			t.Fatalf("seq %d at position %d: numeric order gives %q, lexical order gives %q — "+
				"within one timestamp the counter must sort as it counts",
				seqs[i], i, ids[i], sorted[i])
		}
	}
}

// TestFormatIDForcesUTCSoTheLiteralZIsTrue is the arm behind the .UTC() inside
// formatID, and the reason that .UTC() is not redundant decoration.
//
// ⛔ idTimeLayout's trailing "Z" IS A LITERAL, NOT A ZONE DIRECTIVE. Go reads a
// zone from "Z07"/"Z0700"/"Z07:00"; a bare final "Z" is copied through. So the
// layout handed a LOCAL time prints a local wall clock wearing a UTC marker —
// an id wrong about its zone and confident, which is worse than the unzoned id
// this change replaces. Remove formatID's .UTC() and this test goes red.
func TestFormatIDForcesUTCSoTheLiteralZIsTrue(t *testing.T) {
	// A fixed zone rather than a named one: a test must not depend on the
	// machine's tzdata to say what "not UTC" means.
	east := time.FixedZone("UTC+7", 7*60*60)
	// 2026-09-02 02:30:00 UTC+7 is 2026-09-01 19:30:00 UTC — a different DAY,
	// so a zone error is visible in the date segment and not only the hour.
	local := time.Date(2026, 9, 2, 2, 30, 0, 0, east)

	got := formatID("s", local, 1)
	want := "s-20260901T193000.000000000Z-" + strings.Repeat("0", idSeqWidth-1) + "1"
	if got != want {
		t.Errorf("formatID with a non-UTC time = %q, want %q — the trailing Z is a literal, "+
			"so an unconverted time yields an id that names the wrong instant AND claims UTC",
			got, want)
	}
}

// TestIDTimeTermKeepsItsTrailingZeros is the arm behind ".000000000" rather
// than ".999999999". A Go fraction beginning ".9" TRIMS trailing zeros, and a
// variable-width field destroys lexical ordering: ".5" would sort after ".25".
// Change the layout's fraction and this goes red.
func TestIDTimeTermKeepsItsTrailingZeros(t *testing.T) {
	for _, tc := range []struct {
		nanos int
		want  string
	}{
		{0, "20260902T150405.000000000Z"},
		{5, "20260902T150405.000000005Z"},
		{500_000_000, "20260902T150405.500000000Z"},
		{123456789, "20260902T150405.123456789Z"},
	} {
		at := time.Date(2026, 9, 2, 15, 4, 5, tc.nanos, time.UTC)
		id := formatID("s", at, 1)
		gotTime, _, ok := strings.Cut(strings.TrimPrefix(id, "s-"), "-")
		if !ok {
			t.Fatalf("id %q has no sequence term", id)
		}
		if gotTime != tc.want {
			t.Errorf("%d ns rendered %q, want %q — the fraction must be fixed width",
				tc.nanos, gotTime, tc.want)
		}
		if len(gotTime) != len(tc.want) {
			t.Errorf("%d ns rendered %d characters, want %d — a variable-width field "+
				"cannot carry a lexical order", tc.nanos, len(gotTime), len(tc.want))
		}
	}
}

// TestIDSeqWidthIsTheCounterTypesOwnWidth pins the padding to the TYPE rather
// than to a guess about how many ids a daemon mints. A narrower width does not
// remove the "-10 sorts before -2" failure, it moves the failure to its own
// boundary and leaves it reachable; a width the counter cannot exceed makes it
// unreachable, and that is the difference between a structural property and a
// probable one.
func TestIDSeqWidthIsTheCounterTypesOwnWidth(t *testing.T) {
	want := len(strconv.FormatUint(math.MaxUint64, 10))
	if idSeqWidth != want {
		t.Errorf("idSeqWidth = %d, want %d — the counter is a uint64 and the padding "+
			"must cover every value it can hold, or the ordering property holds only "+
			"until the boundary", idSeqWidth, want)
	}
	// And the width is actually SPENT: a padded id's sequence term is exactly
	// idSeqWidth characters. This is what "%0*d" is for and what a hard-coded
	// second copy of the number would let drift.
	id := formatID("s", time.Date(2026, 9, 2, 15, 4, 5, 0, time.UTC), 1)
	i := strings.LastIndex(id, "-")
	if i < 0 {
		t.Fatalf("id %q has no sequence term", id)
	}
	if got := len(id[i+1:]); got != idSeqWidth {
		t.Errorf("sequence term of %q is %d characters, want %d", id, got, idSeqWidth)
	}
}

// TestNewIDIsAnAddressableSegment is the seam check, and it is the half of the
// change that could break something outside this package.
//
// A session id is not a label: internal/memory renders it as ONE PATH SEGMENT
// (transcripts/<Y>/<M>/<D>/<session>.jsonl and memory/…/<session>.close/), and
// its only structural rule anywhere in the tree is checkSegment plus a
// mem://-only ban on a ".close" suffix. This asserts the new shape survives
// both doors and a round trip through the parser — measured here rather than
// assumed from the fact that it "looks like" a segment.
func TestNewIDIsAnAddressableSegment(t *testing.T) {
	authority, err := ident.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	day, err := memory.NewDay(2026, 9, 2)
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{
		newID("s"),
		newID("lin"),
		// subagent.go:45 derives a child id by appending ".subN" to its
		// parent's, so the derived shape is part of what this change ships.
		newID("s") + ".sub1",
	} {
		txt, err := memory.NewURITxt(authority, day, id, memory.LineSpan{})
		if err != nil {
			t.Fatalf("NewURITxt refused a minted id %q: %v", id, err)
		}
		back, err := memory.ParseURI(txt.String())
		if err != nil {
			t.Fatalf("ParseURI refused the rendering of %q: %v", txt.String(), err)
		}
		if back.Session != id {
			t.Errorf("txt:// round trip: session %q came back as %q", id, back.Session)
		}
		if back != txt {
			t.Errorf("txt:// round trip: %#v came back as %#v", txt, back)
		}

		mem, err := memory.NewURIMem(authority, day, id, 1, "a-node-under-this-session")
		if err != nil {
			t.Fatalf("NewURIMem refused a minted id %q: %v", id, err)
		}
		backMem, err := memory.ParseURI(mem.String())
		if err != nil {
			t.Fatalf("ParseURI refused the rendering of %q: %v", mem.String(), err)
		}
		if backMem.Session != id {
			t.Errorf("mem:// round trip: session %q came back as %q", id, backMem.Session)
		}
	}
}

// TestLineageAndSessionIDsShareOneCounter is the reason idSeq is a package
// variable and not a field on Engine. Both prefixes mint from one sequence, so
// an id is unique in this process even where two Engines exist (internal/
// server's fixture builds one beside the daemon's) — and the prefix keeps the
// two spaces sorted apart rather than interleaved.
func TestLineageAndSessionIDsShareOneCounter(t *testing.T) {
	seen := map[uint64]bool{}
	for i := 0; i < 32; i++ {
		var id string
		if i%2 == 0 {
			id = newID("s")
		} else {
			id = newID("lin")
		}
		j := strings.LastIndex(id, "-")
		if j < 0 {
			t.Fatalf("id %q has no sequence term", id)
		}
		n, err := strconv.ParseUint(id[j+1:], 10, 64)
		if err != nil {
			t.Fatalf("sequence term of %q is not a number: %v", id, err)
		}
		if seen[n] {
			t.Errorf("sequence %d was minted twice — the counter is not shared across prefixes", n)
		}
		seen[n] = true
	}
}
