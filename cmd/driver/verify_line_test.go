package main

// WHAT A PASS SAYS. On a PASS `driver verify` printed that "the log was appended to, not rewritten". The check reads
// only the nodes log.jsonl lists: a log cut short passes, and so do a removed log, a node file the log does not list
// and a node rewritten under a new name together with its log line. So the PASS line may say what was checked and
// that this is not a proof that the log is complete or unchanged, and nothing more.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"driver/internal/dag"
)

func TestVerifyPassOverATruncatedLogClaimsOnlyWhatWasChecked(t *testing.T) {
	dir := t.TempDir()
	s, err := dag.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	parent := ""
	for i, kind := range []string{dag.TypeSessionStart, dag.TypeUser, dag.TypeAssistant} {
		var parents []string
		if parent != "" {
			parents = []string{parent}
		}
		n, err := s.Append(dag.Node{Type: kind, Parents: parents, Lineage: "lin-1", Session: "s-1", Seq: i})
		if err != nil {
			t.Fatal(err)
		}
		parent = n.Hash
	}

	// The log loses its last line, as a rewrite that cuts the record short would leave it.
	logPath := filepath.Join(dir, "log.jsonl")
	b, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(b), "\n")
	if len(lines) != 4 || lines[3] != "" {
		t.Fatalf("log.jsonl holds %d pieces, want 3 lines and the end: %q", len(lines), b)
	}
	if err := os.WriteFile(logPath, []byte(lines[0]+lines[1]), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := s.Verify()
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() || rep.Nodes != 2 {
		t.Fatalf("the store's own check did not pass over the cut log (%+v), so this test measures nothing", rep)
	}

	// The daemon answers that report as /api/verify does: 200 and the report.
	body, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	plantedDaemon(t, http.StatusOK, string(body))
	out, err := captureStdout(t, verify)
	if err != nil {
		t.Fatalf("driver verify returned %v over a passing report", err)
	}
	if !strings.Contains(out, "PASS") {
		t.Fatalf("driver verify did not print PASS over a passing report:\n%s", out)
	}
	for _, claim := range []string{"appended to", "not rewritten"} {
		if strings.Contains(out, claim) {
			t.Errorf("driver verify printed %q over a log whose last line was removed, which the check cannot see:\n%s", claim, out)
		}
	}
	if !strings.Contains(out, "does not show that the log is complete or unchanged") {
		t.Errorf("driver verify's PASS line does not say what the check leaves out:\n%s", out)
	}
}
