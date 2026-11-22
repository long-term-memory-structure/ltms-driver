package main

// MAIN TURNS A COMMAND'S ERROR INTO EXIT STATUS 1.
//
// Every command returns its error to main, and main is what a shell, a script or a person reads: its exit status.
// The tests beside this one call the commands and read their errors, and none ran main, so main could exit 0 on an
// error with every one of them green. This test runs main in a child process (this test binary, run again with
// DRIVER_TEST_MAIN_ARGS set) against a daemon planted with one answer, and reads the child's exit status.

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestMainExitsOneWhenACommandFailsAndZeroWhenItDoesNot(t *testing.T) {
	if args := os.Getenv("DRIVER_TEST_MAIN_ARGS"); args != "" {
		// The child: main with the planted daemon's address (DRIVER_ADDR, read when the package starts).
		os.Args = append([]string{"driver"}, strings.Fields(args)...)
		main()
		return
	}
	const clean = `{"nodes":3,"blobs":0,"sessions":1,"lineages":1,"hash_mismatch":[],"missing_object":[],"dangling_edge":[]}`
	for _, c := range []struct {
		name   string
		code   int
		body   string
		args   string
		want   int
		stderr string
	}{
		{"status answered 500", http.StatusInternalServerError, `{"error":"planted: the daemon failed"}`, "status", 1, "planted: the daemon failed"},
		{"verify over a failing report (409)", http.StatusConflict,
			`{"nodes":3,"blobs":0,"sessions":1,"lineages":1,"hash_mismatch":["planted-node"],"missing_object":[],"dangling_edge":[]}`,
			"verify", 1, "verify FAILED"},
		{"verify over a clean report (200)", http.StatusOK, clean, "verify", 0, ""},
		{"an unknown command", http.StatusOK, clean, "no-such-command", 2, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(c.code)
				_, _ = io.WriteString(w, c.body)
			}))
			defer srv.Close()
			cmd := exec.Command(os.Args[0], "-test.run=^TestMainExitsOneWhenACommandFailsAndZeroWhenItDoesNot$")
			cmd.Env = append(os.Environ(), "DRIVER_TEST_MAIN_ARGS="+c.args, "DRIVER_ADDR="+srv.URL)
			var stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = io.Discard, &stderr
			err := cmd.Run()
			got := 0
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				got = ee.ExitCode()
			} else if err != nil {
				t.Fatalf("running main in a child process: %v", err)
			}
			if got != c.want {
				t.Errorf("driver %s against a daemon answering %d exited %d, want %d\n%s", c.args, c.code, got, c.want, stderr.String())
			}
			if c.stderr != "" && !strings.Contains(stderr.String(), c.stderr) {
				t.Errorf("driver %s printed no %q on stderr:\n%s", c.args, c.stderr, stderr.String())
			}
		})
	}
}
