package session

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/llm"
	"github.com/long-term-memory-structure/ltms-driver/internal/metrics"
	"github.com/long-term-memory-structure/ltms-driver/internal/tools"
)

// THE MECHANICAL HANDOFF TELLS ITS SUCCESSOR THE TRUTH.
//
// It is the document a window gets when its predecessor could not write one, so it carries only addresses and the
// last user turns. Two of its lines misled: it named a command the client does not have (`driver log --session <id>`;
// the client takes the session as a positional argument, and the flag form printed "null"), and its "Last user turns"
// came out empty, because it skipped every user message that starts with "[driver]" while runIteration PREPENDS the
// driver's injection to the user's own text, so every turn that carried an injection was dropped, the first turn of
// every window among them.

// handoffFailingProvider answers every turn and fails the handoff request, so the window falls back to the
// mechanical document.
type handoffFailingProvider struct{}

func (handoffFailingProvider) Name() string { return "anthropic" }
func (handoffFailingProvider) Complete(_ context.Context, req llm.Request) (*llm.Response, error) {
	if n := len(req.Messages); n > 0 && strings.HasPrefix(req.Messages[n-1].TextOf(), "[driver] This context window is full") {
		return nil, errors.New("handoffFailingProvider: the handoff request is refused, so the driver writes the document")
	}
	return &llm.Response{Blocks: []llm.Block{llm.Text("an answer")}, StopReason: llm.StopEnd,
		Usage: llm.Usage{InputTokens: 50, OutputTokens: 5}}, nil
}

func TestTheMechanicalHandoffCarriesTheUsersOwnTurnsAndARealCommand(t *testing.T) {
	f := newCloseFixture(t)
	rec, err := metrics.New(filepath.Join(f.root, "var", "metrics"))
	if err != nil {
		t.Fatal(err)
	}
	f.e.rec, f.e.reg, f.e.cfg.MaxToolSteps = rec, &tools.Registry{}, 8
	f.e.providers["anthropic"] = handoffFailingProvider{}
	ctx := context.Background()
	s, err := f.e.Start(ctx, testModel)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	// The case the review measured: one turn, which carries the window's first injection (its timestamp).
	if _, err := f.e.Send(ctx, "hello from G3"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	// An operator line queued for the next turn, which therefore carries it too.
	s.pendingInjections = append(s.pendingInjections, "an operator note")
	if _, err := f.e.Send(ctx, "second turn"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	carried := 0
	for _, m := range s.Messages {
		if m.Role == llm.RoleUser && strings.HasPrefix(m.TextOf(), "[driver]") {
			carried++
		}
	}
	if carried != 2 {
		t.Fatalf("%d of the window's 2 user turns carry the driver's injection, want 2: the case is not the one measured", carried)
	}

	info, err := f.e.Handoff(ctx, "manual")
	if err != nil {
		t.Fatalf("Handoff: %v", err)
	}
	if info.Authored {
		t.Fatal("the handoff came back authored, so the mechanical document was never written")
	}
	_, turns, ok := strings.Cut(info.Doc, "## Last user turns\n")
	if !ok {
		t.Fatalf("the mechanical document has no Last user turns section:\n%s", info.Doc)
	}
	if want := "- hello from G3\n- second turn\n"; turns != want {
		t.Errorf("Last user turns is %q, want %q: the user's own words, without the driver's lines\n%s", turns, want, info.Doc)
	}
	if strings.Contains(turns, "[driver]") || strings.Contains(turns, "an operator note") {
		t.Errorf("Last user turns carries the driver's injection:\n%s", turns)
	}
	if want := "driver log " + s.ID; !strings.Contains(info.Doc, want) || strings.Contains(info.Doc, "--session") {
		t.Errorf("the document does not tell the successor to run %q (the client takes the session as an argument):\n%s",
			want, info.Doc)
	}
}

// THE LAST THREE, NOT THE FIRST THREE. The mechanical document lists the last three user turns, oldest first. The test
// above has two turns, so it cannot tell the last three from the first three: keeping the first three survived it.
func TestTheMechanicalHandoffListsTheLastThreeTurnsOldestFirst(t *testing.T) {
	f := newCloseFixture(t)
	rec, err := metrics.New(filepath.Join(f.root, "var", "metrics"))
	if err != nil {
		t.Fatal(err)
	}
	f.e.rec, f.e.reg, f.e.cfg.MaxToolSteps = rec, &tools.Registry{}, 8
	f.e.providers["anthropic"] = handoffFailingProvider{}
	ctx := context.Background()
	if _, err := f.e.Start(ctx, testModel); err != nil {
		t.Fatalf("Start: %v", err)
	}
	for _, text := range []string{"turn one", "turn two", "turn three", "turn four"} {
		if _, err := f.e.Send(ctx, text); err != nil {
			t.Fatalf("Send(%q): %v", text, err)
		}
	}

	info, err := f.e.Handoff(ctx, "manual")
	if err != nil {
		t.Fatalf("Handoff: %v", err)
	}
	if info.Authored {
		t.Fatal("the handoff came back authored, so the mechanical document was never written")
	}
	_, turns, ok := strings.Cut(info.Doc, "## Last user turns\n")
	if !ok {
		t.Fatalf("the mechanical document has no Last user turns section:\n%s", info.Doc)
	}
	if want := "- turn two\n- turn three\n- turn four\n"; turns != want {
		t.Errorf("Last user turns after four turns is %q, want the last three, oldest first: %q\n%s", turns, want, info.Doc)
	}
}
