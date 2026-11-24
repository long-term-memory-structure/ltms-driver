package session

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
	"github.com/long-term-memory-structure/ltms-driver/internal/memory"
)

// ---------------------------------------------------------------------------
// THE DAY SEGMENT OF AN ADDRESS.
//
//	txt://<authority>/<YYYY>/<MM>/<DD>/<session>.jsonl
//	                  \__________/    \_________/
//	                  memory.DayOf    formatID, UTC by construction
//	                  (Session.StartedAt)
//
// ⛔ THE PROPERTY: THE TWO HALVES OF ONE ADDRESS ARE NAMED BY ONE CLOCK, at
// every instant — including one where the local zone and UTC disagree about the
// date. Before this change StartedAt was minted from the LOCAL clock while the
// id beside it was minted from UTC, so 2026-09-02T21:30Z produced
// txt://…/2026/09/03/s-20260902T213000.000000000Z-… — two different days in one
// address, for every window opened after 21:00 UTC, in this host's own zone.
//
// ⚠⚠ THE ZONE AND THE HOUR ARE BOTH PART OF THE INSTRUMENT HERE, AND EACH ARM
// BELOW SAYS WHICH OF THEM IT DEPENDS ON. This host is Asia/Jerusalem (+3), so
// local and UTC agree about the date for 21 hours a day: an arm that waits for
// them to disagree is green for 21 hours out of 24 against the very defect it
// is aimed at. That is why the deciding arm is the first one and asserts on the
// LOCATION of the minted value, which needs no chosen instant and no chosen
// zone — see the measurement in TestSessionStartedAtIsMintedInUTC's comment.
//
// ⛔ AND memory.DayOf IS NOT THE SUBJECT. It "takes the calendar day of t IN ITS
// OWN LOCATION … the caller decides which clock names the subject day"
// (its doc comment), and TestDayIsSubjectTimeAndComparable in
// internal/memory/uri_test.go asserts that on purpose. DayOf is correct; what
// was missing is a caller that had decided. These arms are about the decision,
// not about DayOf.
// ---------------------------------------------------------------------------

// TestSessionStartedAtIsMintedInUTC IS THE ARM THAT DECIDES, and it decides at
// every hour and in every zone.
//
// ★ WHY THE ASSERTION IS ON Location() AND NOT ON THE DATE. A test cannot
// choose the instant at which a real StartedAt is minted: it comes from the
// package-level time.Now() in openWindow and NOT from the engine's injectable
// e.now, which is scoped to the lease decision alone and says so in its own
// comment. So there is no seam through which "an instant where the zone
// matters" can be driven into the production mint. The zone of the minted value
// is the property itself, and it is observable directly.
//
// ★★ AND Location() == time.UTC SEPARATES EVEN ON A UTC HOST — measured, not
// assumed. It is a POINTER comparison against time.utcLoc. time.Now() carries
// &localLoc, and Go initialises localLoc under TZ=UTC by setting its NAME to
// "UTC" without making it utcLoc:
//
//	$ TZ=UTC go run .
//	time.Now()        Location()=UTC  ==time.UTC? false  hasMonotonic=true
//	time.Now().UTC()  Location()=UTC  ==time.UTC? true   hasMonotonic=false
//
// ⟹ the weaker spellings of this check — the zone NAME, or a zero UTC offset —
// are the ones that go green over the unfixed line on a UTC host. This one does
// not. The negative control below is what keeps that true if the runtime ever
// changes underneath it.
func TestSessionStartedAtIsMintedInUTC(t *testing.T) {
	// THE NEGATIVE CONTROL, ASSERTED BEFORE THE VERDICT. The whole arm rests on
	// the instrument being able to tell the unfixed value apart from the fixed
	// one ON THIS HOST. If a runtime ever makes time.Now()'s location identical
	// to time.UTC, the verdict below becomes green over the defect — silently.
	// This fails loudly instead.
	if time.Now().Location() == time.UTC {
		t.Fatal("time.Now().Location() is already time.UTC on this host, so the verdict below " +
			"cannot separate a UTC mint from a local one — this arm is VACUOUS here and the " +
			"property needs a different instrument, not a green tick")
	}

	f := newCloseFixture(t)
	s, err := f.e.Start(context.Background(), testModel)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	if got := s.StartedAt.Location(); got != time.UTC {
		t.Fatalf("a window opened through the production path carries StartedAt in %v (%q), "+
			"want time.UTC — this field is the DAY SEGMENT of the window's transcript address "+
			"and the id beside it is UTC, so a local mint names two days in one address",
			got, got.String())
	}
}

// TestTranscriptDaySegmentAndIDTimeTermNameTheSameDay states the property on a
// REAL ADDRESS, produced by the whole close ritual rather than by a helper.
//
// ⚠ IT IS NOT THE DECIDING ARM AND ITS VACUITY IS WRITTEN DOWN HERE RATHER THAN
// LEFT TO BE DISCOVERED. Against a mint reverted to time.Now() this comparison
// goes red only while the local zone and UTC disagree about the date — three
// hours a day in Asia/Jerusalem (local 00:00–02:59 = UTC 21:00–23:59) and never
// on a UTC host. It is here because it is the only arm that reads the two
// halves of one address off the disk and compares them, which is the sentence
// the contract's property is written in; TestSessionStartedAtIsMintedInUTC is
// what actually kills the mutant.
//
// ★ THE VACUITY IS REMOVABLE FROM OUTSIDE, AND HERE IS THE INSTRUMENT. The
// mint reads time.Local, which a test cannot change but an OPERATOR can, so
// the hour dependency comes off with an environment variable rather than with
// a wait:
//
//	TZ=Pacific/Kiritimati go test ./internal/session/   # +14: bites UTC 10:00–23:59
//	TZ=Pacific/Niue       go test ./internal/session/   # −11: bites UTC 00:00–10:59
//
// The two windows overlap and cover all 24 hours, so ONE of them always makes
// this arm decide. Measured against the reverted mint at 13:04 UTC, where the
// unqualified run was green:
//
//	$ TZ=Pacific/Kiritimati go test -run …NameTheSameDay ./internal/session/
//	the address names day 2026/09/03 and the id beside it names 2026/09/02 —
//	txt://…/2026/09/03/s-20260902T130400.698254828Z-00000000000000000004
//
// ⟹ the contract's defect, reproduced on disk at an hour at which the
// unaided arm could not see it.
//
// ⊕ The id's own time term is re-parsed with idTimeLayout rather than
// re-derived from StartedAt, so the two sides of the comparison come from two
// different places: one off the seal's URI on disk, one out of the id string.
func TestTranscriptDaySegmentAndIDTimeTermNameTheSameDay(t *testing.T) {
	f := newCloseFixture(t)
	s := f.openWindowWithTurns(t, 2)
	if err := f.e.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	seals := nodesOfType(t, f.store, dag.TypeTranscript)
	if len(seals) != 1 {
		t.Fatalf("%d transcript seals after one close, want 1", len(seals))
	}
	u, err := memory.ParseURI(sealPayload(t, seals[0]).URI)
	if err != nil {
		t.Fatalf("the seal's uri does not parse: %v", err)
	}
	if u.Session != s.ID {
		t.Fatalf("the seal names session %q, want the window's own %q", u.Session, s.ID)
	}

	// The id is "<prefix>-<time term>-<seq>": three fields, and the middle one
	// is the time term. Split on "-" rather than by offset so a prefix or a
	// width change is a failure to parse rather than a wrong answer.
	parts := strings.Split(u.Session, "-")
	if len(parts) != 3 {
		t.Fatalf("session id %q does not split into three terms on '-'", u.Session)
	}
	idTime, err := time.Parse(idTimeLayout, parts[1])
	if err != nil {
		t.Fatalf("the id's time term %q does not parse with idTimeLayout: %v", parts[1], err)
	}

	if got, want := u.Day, memory.DayOf(idTime); got != want {
		t.Errorf("the address names day %s and the id beside it names %s — %s\n"+
			"one address, two days. The day segment comes from Session.StartedAt and the id "+
			"from time.Now().UTC(); they must be one clock.",
			got, want, u.String())
	}

	// And the address is real: the body is under that day and nowhere else.
	path, err := f.mem.Resolve(u)
	if err != nil {
		t.Fatalf("the seal's uri does not resolve on this install: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("nothing at the address the ritual sealed: %v", err)
	}
}

// TestFreezeTranscriptTakesTheDayFromStartedAtWithoutRezoning is the ADDRESS
// SITE's own arm, and it is hour-independent because it CHOOSES the instant.
//
// ★ THE SEATING IS AT THE MINT, SO THIS IS THE HALF THE MINT'S ARM CANNOT SEE.
// close.go's freezeTranscript takes s.StartedAt unconverted, on the strength of
// the field's invariant. A conversion added there — s.StartedAt.Local(), .In(z)
// — would move the body between two directories by the hour it was written,
// which is precisely the authorship-time leak the memory design's day-segment
// section separates out and which memory.DayOf's comment refuses to do on the
// caller's behalf. Nothing in TestSessionStartedAtIsMintedInUTC goes red for
// that; this does.
//
// ⚠ ON A HOST WHOSE LOCAL ZONE IS UTC, a .Local() mutant is not a mutation of
// behaviour at all and there is nothing here to kill. The positive control
// below asserts what this arm CAN separate — that the chosen instant is one
// where the zone decides the date — rather than leaving the reader to assume it.
func TestFreezeTranscriptTakesTheDayFromStartedAtWithoutRezoning(t *testing.T) {
	// 2026-09-02T21:30Z — the contract's own instant. In UTC it is the 2nd; in
	// this host's zone (+3) and in the +14 control below it is the 3rd.
	inst := time.Date(2026, 9, 2, 21, 30, 0, 0, time.UTC)

	// POSITIVE CONTROL, before the verdict: a fixed zone rather than a named
	// one, so the arm does not depend on this machine's tzdata to say what
	// "a zone that moves the date" means.
	east := time.FixedZone("east", 14*3600)
	if memory.DayOf(inst.In(east)) == memory.DayOf(inst) {
		t.Fatalf("the chosen instant %s names the same day in UTC and in +14, so this arm "+
			"cannot see a re-zoning at all", inst)
	}

	f := newCloseFixture(t)
	s := f.openWindowWithTurns(t, 1)
	// A UTC StartedAt at a chosen instant: exactly the shape production mints,
	// at an hour production cannot be asked for.
	s.StartedAt = inst

	u, err := f.e.freezeTranscript(s)
	if err != nil {
		t.Fatalf("freezeTranscript: %v", err)
	}

	if want := (memory.Day{Year: 2026, Month: 9, Dom: 2}); u.Day != want {
		t.Errorf("freezeTranscript addressed the transcript under %s, want %s — the day segment "+
			"must be the day of the value the caller handed in, re-zoned by nobody", u.Day, want)
	}
	if got, want := u.Day, memory.DayOf(s.StartedAt); got != want {
		t.Errorf("day segment %s is not DayOf(StartedAt) %s", got, want)
	}

	path, err := f.mem.Resolve(u)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if !strings.Contains(path, "2026/09/02") {
		t.Errorf("the body was written at %q, which is not under 2026/09/02", path)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("nothing at the address freezeTranscript returned: %v", err)
	}
}

// TestUTCMintCostsTheMonotonicReading PINS WHAT THE FIX COSTS, because the cost
// is real, is invisible to the obvious arm, and is otherwise discoverable only
// by a clock step in production.
//
// ⛔ time.Time.UTC() DOES TWO THINGS: it sets the location AND it strips the
// monotonic reading — setLoc calls stripMono() unconditionally. So the two
// readers of StartedAt that measure an ELAPSED INTERVAL,
//
//	close.go   "duration_sec": int(time.Since(s.StartedAt).Seconds())
//	session.go st.UptimeSec  = int(time.Since(s.StartedAt).Seconds())
//
// now subtract WALL clocks where they used to subtract monotonic ones. Measured
// on this host:
//
//	time.Now()        hasMonotonic=true    time.Since -> monotonic path
//	time.Now().UTC()  hasMonotonic=false   time.Since -> Now().Sub(t), wall path
//
// ⚠ AN ARM THAT ONLY COMPARES THE TWO NUMBERS CANNOT SEE THIS. In a quiescent
// process they agree to microseconds (measured: 120.233489ms monotonic vs
// 120.29884ms wall, and int(.Seconds()) identical); they separate only under a
// wall-clock adjustment, which a unit test may not create. So this arm asserts
// the MECHANISM, which is observable — t == t.Round(0) is true iff t carries no
// monotonic reading — and asserts the INTERVAL separately, over the production
// line, at a size a clock cannot plausibly move.
//
// ★ IT IS ACCEPTED ON THIS PACKAGE'S OWN WRITTEN RULING, not waved through:
// Engine.now's comment classes the non-decision clocks as "RECORDS —
// timestamps, ids, elapsed measurements — and a record is not falsified by
// being taken from the wall clock". And it is not avoidable at this seating: no
// UTC-located time.Time can carry a monotonic reading, and a second field
// holding the local one is the two-spellings defect with extra steps.
func TestUTCMintCostsTheMonotonicReading(t *testing.T) {
	t.Run("the minted StartedAt carries no monotonic reading", func(t *testing.T) {
		// NEGATIVE CONTROL: this host's time.Now() must carry one, or the
		// verdict below is green for a reason that has nothing to do with .UTC().
		if n := time.Now(); n == n.Round(0) {
			t.Fatal("time.Now() carries no monotonic reading on this host, so the verdict " +
				"below cannot attribute its absence to .UTC() — this arm is VACUOUS here")
		}

		f := newCloseFixture(t)
		s, err := f.e.Start(context.Background(), testModel)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		if s.StartedAt != s.StartedAt.Round(0) {
			t.Errorf("StartedAt still carries a monotonic reading (%v) — which cannot happen "+
				"for a UTC-located time.Time, so the mint is not the one this file describes",
				s.StartedAt)
		}
	})

	t.Run("duration_sec still measures the interval over a wall-clock StartedAt", func(t *testing.T) {
		// The contract's duration arm, driven through the PRODUCTION line rather
		// than a re-implementation of it: the number that lands in the
		// append-only log.
		const back = 90 * time.Second

		f := newCloseFixture(t)
		s := f.openWindowWithTurns(t, 1)
		if s.StartedAt != s.StartedAt.Round(0) {
			t.Fatalf("this subtest exists to measure an interval over a MONO-LESS StartedAt "+
				"and this one has a monotonic reading: %v", s.StartedAt)
		}
		s.StartedAt = s.StartedAt.Add(-back)

		if err := f.e.Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
		ends := nodesOfType(t, f.store, dag.TypeSessionEnd)
		if len(ends) != 1 {
			t.Fatalf("%d session_end nodes, want 1", len(ends))
		}
		var got map[string]any
		if err := json.Unmarshal(ends[0].Payload, &got); err != nil {
			t.Fatal(err)
		}
		secs, ok := got["duration_sec"].(float64)
		if !ok {
			t.Fatalf("session_end carries duration_sec=%v (%T), want a number", got["duration_sec"], got["duration_sec"])
		}
		// One second of slack for the test's own runtime, and no more: a wall
		// subtraction that had silently become a zero, a negative, or a
		// zone-sized offset would be outside this band by hours.
		if want := int(back.Seconds()); int(secs) < want || int(secs) > want+1 {
			t.Errorf("duration_sec = %v for a window opened %v ago, want %d or %d — "+
				"time.Since over a StartedAt with no monotonic reading is not measuring the interval",
				secs, back, want, want+1)
		}
	})
}
