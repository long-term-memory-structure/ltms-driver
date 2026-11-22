package server

// POST /api/inject ANSWERS WHAT HAPPENED.
//
// The engine queues an operator line only when it has text (strings.TrimSpace, session/hooks.go) and drops a blank
// one. The handler answered 200 {"queued": ""} for it all the same: a line reported queued that no turn would
// ever carry. It now refuses a blank line with a 400 and names a queued line as the engine queued it (trimmed).

import (
	"encoding/json"
	"net/http"
	"testing"
)

type injectAnswer struct {
	Error  string  `json:"error"`
	Queued *string `json:"queued"`
}

func postInject(t *testing.T, s *Server, text string) (int, injectAnswer, string) {
	t.Helper()
	b, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		t.Fatal(err)
	}
	resp, body := send(t, s, http.MethodPost, "/api/inject", daemonHost, false, "", "application/json", string(b))
	var a injectAnswer
	_ = json.Unmarshal([]byte(body), &a)
	return resp.StatusCode, a, body
}

func TestAnEmptyInjectionIsRefusedNotReportedQueued(t *testing.T) {
	s := newServer(t, &fakeIdentity{})
	for _, text := range []string{"", "   ", "\n\t"} {
		code, a, body := postInject(t, s, text)
		if code != http.StatusBadRequest || a.Error == "" || a.Queued != nil {
			t.Errorf("POST /api/inject with text %q: %d %q, want 400 with an error and nothing reported queued",
				text, code, body)
		}
	}
}

// A line with text is answered queued, as the engine queues it: trimmed.
func TestAnInjectionWithTextIsQueuedAsTheEngineQueuesIt(t *testing.T) {
	s := newServer(t, &fakeIdentity{})
	code, a, body := postInject(t, s, "  an operator line  ")
	if code != http.StatusOK || a.Queued == nil || *a.Queued != "an operator line" {
		t.Errorf("POST /api/inject with a line: %d %q, want 200 queued \"an operator line\"", code, body)
	}
}
