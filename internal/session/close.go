package session

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
	"github.com/long-term-memory-structure/ltms-driver/internal/memory"
	"github.com/long-term-memory-structure/ltms-driver/internal/seal"
)

// Close ends the current window cleanly. It is the session-end hook: the last
// thing that runs before the process exits.
//
// It does NOT ask for a handoff. A handoff is written when a window fills, which
// is a statement about the work; a shutdown is a statement about the process,
// and asking a healthy window to write a farewell every time the daemon
// restarts would fill the record with documents nobody needed. Use
// `driver handoff` first if the window should hand off before stopping.
func (e *Engine) Close(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cur == nil || e.cur.Closed {
		return nil
	}
	s := e.cur
	if err := e.endWindow(s, "shutdown", false); err != nil {
		return err
	}
	e.publish(EvSessionEnd, "daemon shutting down — window sealed without a handoff", nil)

	if e.cfg.GitAutoCommit {
		if out, err := e.gitSnapshot(ctx, fmt.Sprintf("driver: seal %s (window #%d, %d iters)", s.ID, s.Ordinal, s.Iter)); err != nil {
			e.publish(EvError, "git snapshot failed: "+err.Error()+" "+out, nil)
		}
	}
	e.refreshSnap()
	return nil
}

// ---------------------------------------------------------------------------
// THE CLOSE RITUAL — one funnel, three callers.
// ---------------------------------------------------------------------------

// endWindow is what it MEANS for a window to end, and it is the ONE writer of
// dag.TypeSessionEnd in this package.
//
// ★ ONE FUNNEL, THREE CALLERS, AND THE THIRD IS WHY IT EXISTS.
//
//	Engine.Close      the daemon is stopping                  reason "shutdown"
//	handoffLocked     the window filled or was handed off     reason <the handoff's>
//	Engine.Start      a new lineage opened over a live window reason "lineage_end"
//
// The first two each wrote their own session_end; the third wrote nothing at
// all, and a window abandoned by Start left a session_start in an append-only
// log with no matching session_end for ever. Two writers of one record can
// disagree about what a session end IS; three paths and two writers means one
// path has no record. Both are answered by making the write unconditional on
// reaching the close and seating it once.
//
// ⛔ IT IS NOT A PHASE MACHINE AND MUST NOT BECOME ONE. There is no phase field,
// no state enum and no transition table: the guard is Session.Closed, which
// already existed and which every caller already tested. `reason` is a STRING
// in a payload — a fact about why, not a state anything branches on.
//
// ⚠ THE ORDER OF THE TWO WRITES IS THE DESIGN. The transcript is frozen and
// sealed FIRST, so that session_end is the last node on the window's chain (its
// parent is the seal, the seal's parent is the window's previous head) and so
// that its payload can carry what the seal actually did. A session_end appended
// first would be a terminal with work after it.
//
// ⚠ AND A FAILED SEAL DOES NOT PREVENT THE END. See freezeTranscript: the seam
// is reported into the record and into the event stream, and the window still
// ends. A window that cannot be ended because a hash could not be appended is a
// worse state than a window whose transcript is unsealed AND SAID TO BE.
func (e *Engine) endWindow(s *Session, reason string, handoffWritten bool) error {
	uri, sealErr := e.freezeTranscript(s)

	end := map[string]any{
		"reason": reason, "iters": s.Iter, "messages": len(s.Messages),
		"peak_pressure": s.Peak, "duration_sec": int(time.Since(s.StartedAt).Seconds()),
		"handoff_written":   handoffWritten,
		"transcript":        uri.String(),
		"transcript_sealed": sealErr == nil,
	}
	if sealErr != nil {
		end["transcript_error"] = sealErr.Error()
	}
	payload, _ := json.Marshal(end)
	if err := e.appendNodeTo(s, dag.TypeSessionEnd, payload); err != nil {
		return err
	}
	s.Closed = true
	s.EndedAt = time.Now()
	return nil
}

// freezeTranscript writes this window's raw transcript at its txt:// address and
// appends the seal that names it. It is `internal/seal`'s FIRST PRODUCTION CALL
// SITE: until it existed, the whole package was reachable only from a _test.go
// and the seam invariant it enforces was a claim about an empty set.
//
// ★ WHY THE TRANSCRIPT AND NOT A MEMORY NODE, stated because the two are the
// package's two doors and only one of them belongs here.
//
//	seal.Transcript — the memory design's transcript step: "transcripts/
//	written at session close ([the close design's] WHEN, my WHERE)". The close
//	design's on-disk render: "transcripts/ ← [the memory design's] geography,
//	SEALED AT CLOSE". The body is the window's own message list; it existed
//	already, it was lost at close until this function froze it, and freezing
//	it invents nothing.
//
//	seal.Node — a memory node is a CONSOLIDATION, and consolidation is a
//	judgement about what was worth remembering. That judgement is the
//	substrate's own, internal/memory refuses it, and the close design's
//	close loop authors it by ASKING THE MODEL — which is the close-phase
//	machinery the close-writes change was forbidden to build. ⟹ this ritual writes NO
//	memory node, and none is manufactured in order to have something to seal.
//
// ⚠ BODY FIRST, THEN SEAL, and the window between them is named rather than
// hidden — seal.Node's own ruling, applied to the half of the seam that is on
// this side of the wall: CreateTranscript is O_EXCL and is the operation that
// actually refuses (an address collision), so the common failure costs nothing
// at all.
//
// ⛔ AND AN UNSEALED BODY IS NOT DELETED. The memory design's no-deletion rule —
// superseded, never removed — and seal.ErrBodyWrittenWithoutSeal's own words:
// removing it to tidy up removes the record that a write was attempted, after
// which the next close writes it again at the same address and CreateTranscript
// refuses. The body stays, this function returns the error, endWindow records
// transcript_sealed:false in the append-only log, and seal.Verify finds the
// orphan from the other direction as an Unsealed body. A defect that is on disk
// and named is a defect a verifier can close; a deleted body is not.
func (e *Engine) freezeTranscript(s *Session) (memory.URI, error) {
	// The day segment of the address is the day the SESSION began, taken once
	// and passed to both halves. Two calls to time.Now() straddling midnight
	// would put the body under one date and its seal under the next, which is
	// exactly the half-state the invariant forbids — and it would be reachable
	// about once a year, which is worse than reachable often.
	//
	// ⛔ AND THE CLOCK memory.DayOf DEMANDS OF ITS CALLER IS ALREADY CHOSEN:
	// DayOf "takes the calendar day of t IN ITS OWN LOCATION … the caller
	// decides which clock names the subject day" (memory.DayOf's doc comment).
	// Session.StartedAt IS THAT DECISION, made at the mint (session.go, the
	// field's own comment) so that this line and every later one inherit it
	// rather than each re-deciding. ⟹ NO CONVERSION HERE. A .UTC() added on
	// this line would be a no-op today and would be indistinguishable, to a
	// reader, from the seating that leaves the struct free to hand the next
	// call site a local time — which is the defect this pair of comments
	// exists to have removed. If StartedAt ever stops being UTC, the fix is at
	// the mint; TestSessionStartedAtIsMintedInUTC is what goes red.
	day := s.StartedAt

	f, err := e.mem.CreateTranscript(day, s.ID)
	if err != nil {
		return memory.URI{}, fmt.Errorf("freeze transcript for %s: %w", s.ID, err)
	}
	w := bufio.NewWriter(f)
	var writeErr error
	for _, m := range s.Messages {
		// One JSON object per turn — the memory design's file format for
		// transcripts/…/<session>.jsonl, chosen there because append order is
		// the data shape and line numbers are what make #L12-L40 an address.
		line, mErr := json.Marshal(m)
		if mErr != nil {
			writeErr = mErr
			break
		}
		if _, wErr := w.Write(append(line, '\n')); wErr != nil {
			writeErr = wErr
			break
		}
	}
	if writeErr == nil {
		writeErr = w.Flush()
	}
	if cErr := f.Close(); writeErr == nil {
		writeErr = cErr
	}
	if writeErr != nil {
		// The address is taken; the bytes are short or absent. The body is left
		// where it is for the no-deletion rule's reason, and the seal is NOT
		// appended over bytes this function knows are wrong.
		return memory.URI{}, fmt.Errorf("freeze transcript for %s: %w", s.ID, writeErr)
	}

	// The envelope carries the seal node's ADDRESS IN THE GRAPH and nothing
	// else: seal.Node/Transcript refuse a pre-filled Type or Payload
	// (ErrEnvelopeNotEmpty) because those two are the seal's. Parents, Lineage,
	// Session and Seq are ours — the Append/refs separation's ruling that only
	// the party that continued the work knows where in the graph a node
	// belongs.
	env := dag.Node{
		Parents: []string{s.Head}, Lineage: s.Lineage, Session: s.ID, Seq: s.Seq,
	}
	u, n, err := seal.Transcript(e.mem, e.store, env, day, s.ID)
	if err != nil {
		e.publish(EvError, fmt.Sprintf(
			"the window's transcript was written and its seal was NOT appended — %v", err),
			map[string]any{"session": s.ID, "uri": u.String()})
		return u, err
	}
	// The head move is the engine's own act. dag.Append stopped declaring
	// headship in the Append/refs separation, so a node that belongs to this
	// session does not become its head until the party that continued the work
	// says so.
	s.Head = n.Hash
	s.Seq++
	return u, nil
}

// ---------------------------------------------------------------------------
// THE SECOND WITNESS.
// ---------------------------------------------------------------------------

// gitSnapshot commits the store, so the append-only DAG gets a second,
// independent witness: the hash chain proves the log was not rewritten, and git
// timestamps when each piece of it appeared. Neither alone is enough; together
// they are cheap.
//
// ⚠⚠ ITS PATHSPECS ARE DERIVED FROM cfg AND ARE NOT WRITTEN DOWN HERE. They
// were the literals "store" and "workspace", relative to cfg.Root, and the
// mutable-half change moved both under the mutable half — after which
// `git add -A store workspace` was
//
//	fatal: pathspec 'store' did not match any files      (rc 128)
//
// on every install, the error was swallowed into an EvError event by the caller,
// and the second witness stopped without anything failing. ⛔ The fix is not a
// third spelling of the layout: config.StoreDir and config.Workspace are where
// those two paths are decided, and this function asks them.
func (e *Engine) gitSnapshot(ctx context.Context, msg string) (string, error) {
	root := e.cfg.Root
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		return "", nil // not a repo: nothing to do, and not an error
	}
	specs, err := e.snapshotPathspecs()
	if err != nil {
		return "", err
	}
	run := func(args ...string) (string, error) {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, "git", append([]string{"-C", root}, args...)...)
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	if out, err := run(append([]string{"add", "-A"}, specs...)...); err != nil {
		return out, err
	}
	out, err := run("commit", "-m", msg)
	if err != nil && strings.Contains(out, "nothing to commit") {
		return out, nil
	}
	return out, err
}

// ErrOutsideSnapshot is a configured runtime write path that the git witness
// cannot reach, because it is not inside the directory the repository is in.
var ErrOutsideSnapshot = errors.New("session: a configured write path is outside the git root, so the second witness cannot see it")

// snapshotPathspecs turns the two configured write paths into pathspecs for
// `git -C <cfg.Root>`.
//
// ⚠⚠ THE ABSOLUTE CASE IS REAL AND IS REFUSED BY NAME RATHER THAN HANDED TO
// GIT. config.abs() makes a RELATIVE store_dir or workspace root-relative, but
// an operator may write an absolute path in driver.json and it may point
// anywhere. Measured:
//
//	git -C <root> add -A <root>/var/store   rc 0     — an absolute path inside is fine
//	git -C <root> add -A /elsewhere         rc 128   — "'/elsewhere' is outside repository at '<root>'"
//
// and because `add` is the first git call, that rc 128 returns before `commit`
// ever runs: the whole snapshot stops, including the half that WAS inside. So
// the case is decided here, where the reason can be stated, instead of arriving
// as a message about pathspecs when the fault is a line in driver.json.
//
// ★ filepath.Rel AND NOT strings.HasPrefix, for cmd/driverd's own reason:
// "<root>/var-old/store" carries "<root>/var" as a string prefix and is not
// inside it.
//
// ⛔ THE PATHS ARE RELATIVE IN THE COMMAND, not absolute, so the pathspec a
// reader sees in a failure is the one they will find in driver.json.
func (e *Engine) snapshotPathspecs() ([]string, error) {
	root := e.cfg.Root
	seen := map[string]bool{}
	var specs, outside []string
	for _, p := range []struct{ seat, path string }{
		{"driver.json store_dir", e.cfg.StoreDir},
		{"driver.json workspace", e.cfg.Workspace},
	} {
		if p.path == "" {
			continue
		}
		rel, err := filepath.Rel(root, p.path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			outside = append(outside, fmt.Sprintf("%s = %s", p.seat, p.path))
			continue
		}
		if !seen[rel] {
			seen[rel] = true
			specs = append(specs, rel)
		}
	}
	sort.Strings(specs)
	if len(outside) > 0 {
		return nil, fmt.Errorf("%w: %s (git root %s)", ErrOutsideSnapshot, strings.Join(outside, "; "), root)
	}
	// ⚠ A ZERO DENOMINATOR IS AN ERROR, NOT A PASS. `git add -A` with no
	// pathspec stages the WHOLE repository, so an empty list here would not be
	// a no-op — it would silently widen the witness from two configured
	// directories to everything, which is the opposite of what an empty
	// configuration should produce.
	if len(specs) == 0 {
		return nil, fmt.Errorf("%w: store_dir and workspace are both empty, and `git add -A` "+
			"with no pathspec would stage the whole of %s", ErrOutsideSnapshot, root)
	}
	return specs, nil
}
