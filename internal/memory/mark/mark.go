// Package mark is the transcript CITATION: a line span in one frozen
// transcript, derived by reading that transcript and never stored.
//
// ⛔ THERE IS NO Add, NO STORE AND NO FILE. The memory design rejected
// marks.jsonl as an artifact and accepted marks as a derivation, for one
// reason: a stored mark is an authored index over an immutable body, which is
// the fresh-index-over-stale-body shape, and this time over the file the
// close-session requirement calls ground truth.
//
//	A mark that cannot be re-derived from the transcript does not exist.
//
// Scan is the whole of the package's behaviour, and re-running it is the only
// way to obtain a Mark.
//
// ---------------------------------------------------------------------------
// ★ THE NO-TRANSCRIPT-TEXT RULE, AND IT IS DOWNGRADED HERE RATHER THAN ASSERTED
// ---------------------------------------------------------------------------
//
// The memory design's no-transcript-text rule reads: "no transcript text can
// reach a memory node's body — structurally, not by review", and the spec calls
// it mechanical twice ("[the rule] forbids it mechanically", "[the rule] checks
// this mechanically"). Its check constrains a TYPE in this package. Its claim
// is about the BYTES OF A FILE under memory/**. There is no path between the
// two, so no state of the world falsifies the invariant while its test passes —
// which is not a strong invariant, it is an unfalsifiable one.
//
// ⟹ IT IS SPLIT, and only the half that can fail is claimed:
//
//   - THE MARK HALF — KEPT, NARROWED, AND REALLY CHECKED. Nothing in this
//     package can carry transcript text. Mark's field set is exactly {URI,
//     From, To}; URI's own string fields are address components and nothing
//     else; and Scan's return value, walked to every string it transitively
//     contains, never holds a byte that came out of the reader. All three are
//     asserted by reflection over the live types and values in mark_test.go, so
//     ADDING a Text field, or capturing a line into any existing one, turns the
//     suite RED. That is a falsifier, and it is the falsifier the rule's
//     original check did not have.
//
//   - THE memory/ HALF — NOT CLAIMED HERE. "No transcript text reaches a memory
//     node's body" is a property of the bytes under memory/**, and neither this
//     package nor internal/memory can enforce it: memory.Root.WriteNode takes
//     the body from its caller and writes it unexamined, and a caller that
//     pastes forty transcript lines into that argument has violated the rule
//     without touching a line of either package. Enforcing it needs a check
//     that reads a node body AND the transcript it cites — the same two-file
//     shape as the seal rule's verify arm, at LIVE stage, in a package
//     permitted to read the DAG. ⟹ the memory/ half's owner is
//     `driver memory verify`, and it is UNBUILT. It is recorded as unbuilt
//     rather than left standing as a compile-stage claim.
//
// What survives, stated so that a reader can check it rather than trust it:
// BETWEEN THESE TWO PACKAGES THERE IS NO DATA PATH FROM TRANSCRIPT BYTES TO A
// MEMORY NODE BODY. memory exposes an address (TranscriptPath), a creator
// (CreateTranscript) and NO reader of transcript content; mark reads a
// transcript and returns integers and an address. The only body-bearing input
// to memory/** is WriteNode's own argument, which comes from the caller.
package mark

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/long-term-memory-structure/ltms-driver/internal/memory"
)

// ErrNotATranscript is Scan's refusal of a reader whose lines are not the
// one-JSON-object-per-turn shape the memory design's file formats give a
// transcript. It is an error rather than a skipped line because a line Scan
// could not read is a line whose marks are silently absent, and an absent mark
// is indistinguishable from an insight nobody had.
var ErrNotATranscript = errors.New("mark: not a transcript line")

// ErrNotATranscriptURI is Scan's refusal of a URI that is not a txt:// address
// of a whole file. A mark is a span INSIDE a transcript, so its subject must
// be a transcript, and it must not arrive already carrying a span — see
// Mark.URI.
var ErrNotATranscriptURI = errors.New("mark: the subject is not a whole-transcript txt:// URI")

// Mark is a line span in ONE sealed transcript.
//
// ⚠ URI IS THE BARE TRANSCRIPT ADDRESS AND ITS Lines FIELD IS ALWAYS ZERO.
// memory.URI can carry a line span of its own, so a Mark could spell the same
// span in two places — and the test is not "is it duplicated" but "can these
// two disagree". They can. So the span lives in From/To, the address lives in
// URI, and Cite is what JOINS them, deriving the citation instead of storing
// it. TestMarkURICarriesNoSpan is the fence, and it fires on every Mark Scan
// returns.
//
// From and To are ONE-BASED and INCLUSIVE, matching the "#L12-L40" fragment
// and matching what an editor shows. They are line numbers in the transcript
// as written, which is why the memory design's "line numbers are stable" is
// load-bearing: the body is frozen, so a number recorded today addresses the
// same line later.
type Mark struct {
	URI      memory.URI
	From, To int
}

// Cite is the citable address: the transcript URI with this Mark's span
// attached. It is DERIVED on every call and stored nowhere.
func (m Mark) Cite() (memory.URI, error) {
	return memory.NewURITxt(m.URI.Authority, m.URI.Day, m.URI.Session,
		memory.LineSpan{From: m.From, To: m.To})
}

// markKey is the key a transcript turn carries to mark itself. It is a key in
// the turn's own JSON object rather than a token in its prose, so a mark is a
// fact about the turn, authored by whoever wrote the turn, and not a string
// that a model could produce by talking about marking.
const markKey = "mark"

// turn is the only shape Scan reads out of a transcript line, and it is the
// whole of it: one boolean. Every other key in the object — role, content,
// tool results, the prose itself — is left in the decoder and never enters a
// Go value this package holds. That is the no-transcript-text rule's mark half
// at the level of the data structure rather than at the level of anyone's care.
type turn struct {
	Mark bool `json:"mark"`
}

// Scan derives the marks in one transcript.
//
// ⚠ THE SIGNATURE TAKES THE SUBJECT URI, AND THE MEMORY DESIGN'S DOES NOT. It
// gives `Scan(transcript io.Reader) ([]Mark, error)` while the type it returns
// carries `URI memory.URI` — so the specified signature can only ever produce
// Marks whose URI is the zero value, and a zero URI is refused by ParseURI and
// by memory.Root.Resolve alike. Every value it could return would be
// inadmissible. The subject is therefore a parameter: a departure from the
// specified signature, made on purpose and said here rather than silently.
//
// The rule, and it is the whole rule: a transcript is one JSON object per line
// (the memory design's file formats); a line whose object carries "mark": true
// is marked; a MAXIMAL RUN of consecutive marked lines is ONE Mark spanning it.
// Runs collapse because an insight that spans four turns is one insight, and
// four adjacent citations of one thought are four names for it.
//
// Line numbers are one-based and count EVERY line, marked or not, so a Mark's
// span addresses the transcript as a file — which is what makes it survive
// being handed to anything that does not have this package.
//
// ⛔ IT RETURNS SPANS, NEVER TEXT. No line's content reaches a returned value:
// the decoder holds one bool per line and the bytes are dropped with the
// scanner's buffer.
func Scan(subject memory.URI, transcript io.Reader) ([]Mark, error) {
	if subject.Scheme != memory.SchemeTxt {
		return nil, fmt.Errorf("%w: scheme is %q", ErrNotATranscriptURI, subject.Scheme)
	}
	if !subject.Lines.IsZero() {
		return nil, fmt.Errorf("%w: it already carries %s", ErrNotATranscriptURI, subject.Lines)
	}
	// The subject goes through the package's own grammar before anything is
	// attributed to it, so a Mark can never name an address that ParseURI
	// would refuse.
	if _, err := memory.ParseURI(subject.String()); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotATranscriptURI, err)
	}

	var marks []Mark
	var open *Mark

	sc := bufio.NewScanner(transcript)
	// A transcript turn can be long — a tool result, a pasted file — and
	// bufio's 64 KiB default would return a token-too-long error on a line
	// that is perfectly valid. The limit is raised to 8 MiB and the error is
	// still returned above it rather than the line being split, because a
	// split line would be counted as two and every subsequent line number
	// would be wrong.
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)

	line := 0
	for sc.Scan() {
		line++
		b := sc.Bytes()
		if len(b) == 0 {
			// A blank line is not a turn. It closes any open run, because a
			// run of marked TURNS is not continuous across a gap.
			marks, open = closeRun(marks, open)
			continue
		}
		var t turn
		if err := json.Unmarshal(b, &t); err != nil {
			return nil, fmt.Errorf("%w: line %d: %w", ErrNotATranscript, line, err)
		}
		if !t.Mark {
			marks, open = closeRun(marks, open)
			continue
		}
		if open == nil {
			open = &Mark{URI: subject, From: line, To: line}
			continue
		}
		open.To = line
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	marks, _ = closeRun(marks, open)
	return marks, nil
}

// closeRun ends the open run, if there is one.
func closeRun(marks []Mark, open *Mark) ([]Mark, *Mark) {
	if open == nil {
		return marks, nil
	}
	return append(marks, *open), nil
}

// MarkKey is the JSON key a turn carries to mark itself. It is exported so a
// WRITER of transcripts spells it from here rather than from a literal of its
// own — two spellings of one key is a mark nobody can find.
func MarkKey() string { return markKey }
