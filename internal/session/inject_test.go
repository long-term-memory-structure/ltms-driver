package session

// Inject QUEUES A LINE WITH TEXT AND REFUSES A BLANK ONE, and says which it did (POST /api/inject answers from it).

import (
	"context"
	"errors"
	"testing"
)

func TestInjectQueuesTheTrimmedLineAndRefusesABlankOne(t *testing.T) {
	f := newCloseFixture(t)
	s, err := f.e.Start(context.Background(), testModel)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	for _, blank := range []string{"", "  ", "\n\t"} {
		if line, err := f.e.Inject(blank); !errors.Is(err, ErrNothingToInject) || line != "" {
			t.Errorf("Inject(%q) = %q, %v; want \"\", ErrNothingToInject", blank, line, err)
		}
	}
	if len(s.pendingInjections) != 0 {
		t.Fatalf("a blank line was queued: %q", s.pendingInjections)
	}
	line, err := f.e.Inject("  an operator line  ")
	if err != nil || line != "an operator line" {
		t.Errorf("Inject = %q, %v; want \"an operator line\", nil", line, err)
	}
	if len(s.pendingInjections) != 1 || s.pendingInjections[0] != "an operator line" {
		t.Errorf("queued %q, want exactly the trimmed line", s.pendingInjections)
	}
}
