package main

// THE CLIENT FAILS WHEN THE DAEMON SAYS IT FAILED.
//
// A command that prints a result and exits 0 is read as a success by whoever ran it: a shell `&&`, a script, a
// person. So every command that reads the daemon must turn an answer outside 2xx into an error (and main into a
// non-zero exit), carrying the daemon's own words. `driver verify` printed FAIL and exited 0 against a store that
// failed its check (/api/verify answers 409), and on a 500 it printed PASS: the client read the body and never the
// status.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// plantedDaemon answers every request with one status and one body, and points the client at it.
func plantedDaemon(t *testing.T, code int, body string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	prev := addr
	addr = srv.URL
	t.Cleanup(func() { addr = prev })
}

// captureStdout runs f with os.Stdout sent to a pipe and returns what f printed there.
func captureStdout(t *testing.T, f func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	prev := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	ferr := f()
	os.Stdout = prev
	_ = w.Close()
	return <-done, ferr
}

// readCommands is every command that reads the daemon, by the name the operator types. chat reads an empty stdin, so
// it leaves its REPL at once.
func readCommands(t *testing.T) map[string]func() error {
	return map[string]func() error{
		"status":     status,
		"model":      func() error { return model(nil) },
		"models":     func() error { return getPretty("/api/models") },
		"log":        func() error { return getPretty("/api/log") },
		"sessions":   func() error { return getPretty("/api/sessions") },
		"transcript": func() error { return getPretty("/api/transcript") },
		"verify":     verify,
		"cost":       cost,
		"watch":      func() error { return watch(nil) },
		"chat": func() error {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			_ = w.Close()
			prev := os.Stdin
			os.Stdin = r
			defer func() { os.Stdin = prev; _ = r.Close() }()
			return chat()
		},
	}
}

func TestEveryReadCommandFailsOnAnAnswerOutside2xx(t *testing.T) {
	for _, a := range []struct {
		code int
		body string
	}{
		{http.StatusInternalServerError, `{"error":"planted: the daemon failed"}`},
		// The guard's own refusal of a Host it does not answer to is this shape: JSON, 421.
		{http.StatusMisdirectedRequest, `{"error":"planted: the Host is not this daemon's address"}`},
	} {
		for name, run := range readCommands(t) {
			t.Run(name+"/"+http.StatusText(a.code), func(t *testing.T) {
				plantedDaemon(t, a.code, a.body)
				out, err := captureStdout(t, run)
				if err == nil {
					t.Fatalf("driver %s returned no error on HTTP %d, so it exits 0; it printed:\n%s", name, a.code, out)
				}
				if !strings.Contains(err.Error(), "planted") {
					t.Errorf("driver %s's error %q does not carry the daemon's own words", name, err)
				}
				if strings.Contains(out, "PASS") {
					t.Errorf("driver %s printed PASS on HTTP %d:\n%s", name, a.code, out)
				}
			})
		}
	}
}

func TestVerifyExitsNonZeroWhenTheStoreFailsItsCheck(t *testing.T) {
	plantedDaemon(t, http.StatusConflict,
		`{"nodes":3,"blobs":0,"sessions":1,"lineages":1,"hash_mismatch":["planted-node"],"missing_object":[],"dangling_edge":[]}`)
	out, err := captureStdout(t, verify)
	if err == nil {
		t.Errorf("driver verify returned no error on a 409 that reports a hash mismatch, so it exits 0")
	}
	if !strings.Contains(out, "FAIL") || !strings.Contains(out, "planted-node") {
		t.Errorf("driver verify did not print the FAIL and the node it names:\n%s", out)
	}
}

// A store that fails its check is a FAIL even when an answer says 200: the report decides, and the status too.
func TestVerifyFailsOnAFailingReportWhateverTheStatus(t *testing.T) {
	plantedDaemon(t, http.StatusOK,
		`{"nodes":3,"blobs":0,"sessions":1,"lineages":1,"hash_mismatch":[],"missing_object":["planted-object"],"dangling_edge":["planted-edge"]}`)
	out, err := captureStdout(t, verify)
	if err == nil {
		t.Errorf("driver verify returned no error over a report with a missing object and a dangling edge:\n%s", out)
	}
}

// A 409 over a report with no failure in it is a disagreement between the status and the report, not a PASS: the
// status decides too.
func TestVerifyFailsOnAConflictOverACleanReport(t *testing.T) {
	plantedDaemon(t, http.StatusConflict,
		`{"nodes":3,"blobs":0,"sessions":1,"lineages":1,"hash_mismatch":[],"missing_object":[],"dangling_edge":[]}`)
	out, err := captureStdout(t, verify)
	if err == nil {
		t.Errorf("driver verify returned no error on a 409 over a clean report, so it exits 0:\n%s", out)
	}
	if strings.Contains(out, "PASS") {
		t.Errorf("driver verify printed PASS on a 409:\n%s", out)
	}
}

// The control: the PASS path still exits 0.
func TestVerifyPassesACleanStore(t *testing.T) {
	plantedDaemon(t, http.StatusOK,
		`{"nodes":3,"blobs":1,"sessions":1,"lineages":1,"hash_mismatch":[],"missing_object":[],"dangling_edge":[]}`)
	out, err := captureStdout(t, verify)
	if err != nil {
		t.Errorf("driver verify returned %v over a clean report", err)
	}
	if !strings.Contains(out, "PASS") {
		t.Errorf("driver verify did not print PASS over a clean report:\n%s", out)
	}
}

// The commands that POST were already right (post read the status), and this arm keeps them so: it is the inventory's
// other half, measured rather than read.
func TestEveryWriteCommandFailsOnAnAnswerOutside2xx(t *testing.T) {
	for _, code := range []int{http.StatusInternalServerError, http.StatusMisdirectedRequest} {
		for name, run := range map[string]func() error{
			"send":    func() error { return send("planted turn") },
			"handoff": func() error { return handoff("") },
			"model X": func() error { return model([]string{"deepseek:deepseek-chat"}) },
			"inject":  func() error { return inject("planted line") },
			"balance": balance,
		} {
			t.Run(name+"/"+http.StatusText(code), func(t *testing.T) {
				plantedDaemon(t, code, `{"error":"planted: refused"}`)
				out, err := captureStdout(t, run)
				if err == nil || !strings.Contains(err.Error(), "planted") {
					t.Errorf("driver %s on HTTP %d: error %v; printed:\n%s", name, code, err, out)
				}
			})
		}
	}
}
