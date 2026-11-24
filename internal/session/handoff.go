package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
	"github.com/long-term-memory-structure/ltms-driver/internal/llm"
	"github.com/long-term-memory-structure/ltms-driver/internal/metrics"
	"github.com/long-term-memory-structure/ltms-driver/internal/owneronly"
)

type HandoffInfo struct {
	Reason      string `json:"reason"`
	FromSession string `json:"from_session"`
	ToSession   string `json:"to_session"`
	Node        string `json:"node"`
	Authored    bool   `json:"authored"` // false = the model could not write it and the driver did
	Clipped     bool   `json:"clipped"`  // the handoff request had to drop history to fit
	Tokens      int    `json:"tokens"`
	Path        string `json:"path"`
	Doc         string `json:"doc"`
	Ordinal     int    `json:"ordinal"`
}

// handoffPrompt is the single most load-bearing string in this program.
//
// It is what makes a handoff different from a compaction. A compaction asks a
// machine to shorten a transcript; this asks the agent, while it still holds the
// window, to decide what its successor will need — and to write it as pointers
// rather than payload, because payload is what filled the window in the first
// place.
const handoffPrompt = `[driver] This context window is full. THIS IS YOUR LAST TURN IN IT.

Your next message would arrive in a fresh window that contains none of this
conversation. Write the handoff document now. It is the only thing that crosses.

Rules:
- Write TO your successor, in the second person. This is not a report to the user.
- POINTERS, NOT PAYLOAD. Name the file, the path, the note. Do not paste content
  that is already on disk — your successor can read, it cannot guess.
- Say what is DONE, what is IN FLIGHT with the exact next action, and what you
  already tried that did not work, so it is not tried twice.
- Include any constraint the user gave that is not written down anywhere else.
- Do not summarize the dialogue. Carry the WORK.
- Dense and short. You have %d tokens.

Use exactly these headings:
## Goal
## State
## Next action
## Do not repeat
## Files and notes`

// Handoff forces a window transition from outside (operator command).
func (e *Engine) Handoff(ctx context.Context, reason string) (*HandoffInfo, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cur == nil || e.cur.Closed {
		return nil, fmt.Errorf("no active session")
	}
	if reason == "" {
		reason = "manual"
	}
	return e.handoffLocked(ctx, reason)
}

func (e *Engine) handoff(ctx context.Context, reason string) error {
	_, err := e.handoffLocked(ctx, reason)
	return err
}

// handoffLocked closes the current window and opens its successor.
// Called with the engine lock held.
func (e *Engine) handoffLocked(ctx context.Context, reason string) (*HandoffInfo, error) {
	s := e.cur
	e.publish(EvHandoffStart, "window "+s.ID+" is closing — asking it to write the handoff", map[string]any{
		"reason": reason, "budget": s.budget(),
	})

	doc, authored, clipped, err := e.requestHandoffDoc(ctx, s)
	if err != nil {
		return nil, err
	}

	info := &HandoffInfo{
		Reason: reason, FromSession: s.ID, Authored: authored, Clipped: clipped,
		Doc: doc, Tokens: EstimateTokens(doc), Ordinal: s.Ordinal,
	}

	// The handoff node: the last node of the closing window and the parent of
	// the first node of the next one. This edge is what makes a lineage one
	// connected graph rather than a pile of unrelated sessions.
	payload, _ := json.Marshal(map[string]any{
		"reason": reason, "authored": authored, "clipped": clipped,
		"doc": doc, "budget": s.budget(), "iters": s.Iter,
	})
	if err := e.appendNode(dag.TypeHandoff, payload); err != nil {
		return nil, err
	}
	handoffNode := s.Head
	info.Node = handoffNode

	if p, err := e.writeHandoffFile(s, doc, info); err == nil {
		info.Path = p
	}

	// ⛔ THE session_end IS NOT WRITTEN HERE ANY MORE. endWindow (close.go) is
	// the one writer of dag.TypeSessionEnd and the one place the window's
	// transcript is frozen and sealed, and it is reached by all three close
	// paths. This site used to hold the second of two hand-rolled copies of
	// that payload, and the two could disagree about what a session end is —
	// they already did: only one of them carried handoff_written.
	if err := e.endWindow(s, reason, true); err != nil {
		return nil, err
	}
	e.publish(EvSessionEnd, fmt.Sprintf("window #%d closed after %d iterations", s.Ordinal, s.Iter), map[string]any{
		"peak_pressure": s.Peak, "handoff_tokens": info.Tokens, "authored": authored,
	})

	e.handoffs++
	next, err := e.openWindow(ctx, s.ModelKey, doc, handoffNode, "handoff:"+reason)
	if err != nil {
		return nil, err
	}
	info.ToSession = next.ID
	e.publish(EvHandoffDone, fmt.Sprintf("handoff %s → %s (%d tokens carried)", info.FromSession, info.ToSession, info.Tokens), info)
	e.refreshSnap()
	return info, nil
}

// requestHandoffDoc asks the dying window for its own handoff.
//
// Tools are withheld: this turn has one job. If even this request will not fit,
// the history is clipped to its tail and retried — a clipped authored handoff is
// still authored. Only if that fails too does the driver write one itself, and
// that document says so in its first line, because a machine-written handoff
// claiming to be authored would be the worst artifact this program could emit.
func (e *Engine) requestHandoffDoc(ctx context.Context, s *Session) (doc string, authored, clipped bool, err error) {
	provider, info, err := e.provider(s.ModelKey)
	if err != nil {
		return "", false, false, err
	}
	prompt := fmt.Sprintf(handoffPrompt, e.cfg.HandoffMaxTokens)
	ask := llm.Message{Role: llm.RoleUser, Blocks: []llm.Block{llm.Text(prompt)}}

	attempt := func(msgs []llm.Message) (*llm.Response, error) {
		return provider.Complete(ctx, llm.Request{
			Model:     info.WireID,
			System:    s.System,
			Messages:  append(append([]llm.Message(nil), msgs...), ask),
			MaxTokens: e.cfg.HandoffMaxTokens,
		})
	}

	resp, err := attempt(s.Messages)
	if err != nil && errors.Is(err, llm.ErrContextOverflow) {
		clipped = true
		tail := s.Messages
		if len(tail) > 6 {
			tail = tail[len(tail)-6:]
		}
		e.publish(EvThreshold, "handoff request overflowed — retrying with the tail of the window", nil)
		resp, err = attempt(tail)
	}
	if err != nil {
		e.publish(EvError, "the window could not author its handoff: "+err.Error(), nil)
		return e.mechanicalHandoff(s, err), false, clipped, nil
	}

	e.account(s, resp, info, metrics.KindHandoff, 0)
	text := strings.TrimSpace(resp.Text())
	if text == "" {
		return e.mechanicalHandoff(s, fmt.Errorf("empty response")), false, clipped, nil
	}
	return text, true, clipped, nil
}

// mechanicalHandoff is the fallback, and it is labelled as one. It carries
// addresses only — the last few user turns and where the durable state lives —
// because anything it tried to summarize would be a summary nobody authored.
func (e *Engine) mechanicalHandoff(s *Session, cause error) string {
	var b strings.Builder
	b.WriteString("## NOT AUTHORED — written by the driver, not by the previous window\n")
	fmt.Fprintf(&b, "The window could not write its own handoff (%v). Everything below is mechanical:\n"+
		"addresses only, no judgement about what matters. Treat it as a starting point, not a briefing.\n\n", cause)
	b.WriteString("## State\n")
	fmt.Fprintf(&b, "- window #%d ran %d iterations, %d messages, peak pressure %.0f%%\n",
		s.Ordinal, s.Iter, len(s.Messages), s.Peak*100)
	// The client takes the session as an argument: `driver log <session>`. A flag form here printed "null".
	fmt.Fprintf(&b, "- full transcript: session %s in the DAG (driver log %s)\n", s.ID, s.ID)
	b.WriteString("\n## Files and notes\n")
	b.WriteString("- notes.md in your workspace — the durable notebook, read it first\n")

	b.WriteString("\n## Last user turns\n")
	turns, err := e.lastUserTurns(s, 3)
	if err != nil {
		fmt.Fprintf(&b, "- (they could not be read from the DAG: %v)\n", err)
	}
	for _, t := range turns {
		fmt.Fprintf(&b, "- %s\n", t)
	}
	return b.String()
}

// lastUserTurns is the last n turns the user sent in window s, oldest first, in the user's own words: the "text" of
// the window's user nodes in the DAG, where runIteration records it apart from the injection.
//
// ⛔ NOT s.Messages. There the driver's injection is PREPENDED to the user's text (injected + a blank line + text),
// so the filter that used to stand here — skip a message that starts with "[driver]" — dropped every turn that
// carried an injection, the first turn of every window among them, and the section came out empty. Splitting the
// message at its first blank line would not be exact either: an operator's injected line may contain one, and a
// user's own text may itself start with "[driver]".
func (e *Engine) lastUserTurns(s *Session, n int) ([]string, error) {
	nodes, err := e.store.Walk(s.ID)
	if err != nil {
		return nil, err
	}
	var turns []string
	for _, nd := range nodes {
		if nd.Type != dag.TypeUser {
			continue
		}
		var p struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(nd.Payload, &p); err != nil {
			return turns, fmt.Errorf("user node %s: %w", nd.Hash, err)
		}
		t := strings.TrimSpace(p.Text)
		if t == "" {
			continue
		}
		if len(t) > 300 {
			t = t[:300] + "…"
		}
		turns = append(turns, strings.ReplaceAll(t, "\n", " "))
	}
	if len(turns) > n {
		turns = turns[len(turns)-n:]
	}
	return turns, nil
}

// writeHandoffFile puts the document where both a human and the next window can
// read it: the store keeps the canonical copy, the workspace keeps a readable
// one the successor can open with read_file.
func (e *Engine) writeHandoffFile(s *Session, doc string, info *HandoffInfo) (string, error) {
	dir := filepath.Join(e.cfg.StoreDir, "sessions", s.ID)
	if err := owneronly.MkdirAll(dir); err != nil {
		return "", err
	}
	header := fmt.Sprintf("<!-- lineage %s · window #%d (%s) · reason %s · authored=%v · %s -->\n\n",
		s.Lineage, s.Ordinal, s.ID, info.Reason, info.Authored, time.Now().Format(time.RFC3339))
	path := filepath.Join(dir, "handoff.md")
	if err := owneronly.WriteFile(path, []byte(header+doc+"\n")); err != nil {
		return "", err
	}
	wdir := filepath.Join(e.cfg.Workspace, "handoffs")
	if err := owneronly.MkdirAll(wdir); err == nil {
		_ = owneronly.WriteFile(filepath.Join(wdir, fmt.Sprintf("window-%02d.md", s.Ordinal)), []byte(header+doc+"\n"))
	}
	return path, nil
}
