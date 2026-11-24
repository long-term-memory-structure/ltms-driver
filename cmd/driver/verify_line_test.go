package main

// WHAT A PASS SAYS. On a PASS `driver verify` printed that "the log was appended to, not rewritten". The check reads
// only the nodes log.jsonl lists: a log cut short passes, and so do a removed log, a node file the log does not list
// and a node rewritten under a new name together with its log line. So the PASS line may say what was checked and
// that this is not a proof that the log is complete or unchanged, and nothing more. Nor may it say that "every parent
// they name is one of them": a node with a child, rewritten under a new name with its log line while its file keeps
// its old name in its own name field, passes with its child naming a name the log no longer lists.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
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

// passLineWant is the PASS line's second line, whole: what was checked and what that does not show. It is pinned whole
// so that a claim added in other words fails here too.
const passLineWant = "every node the log lists hashes to the name the log gives it, and every parent they name is the " +
	"name one of their files carries; this does not show that the log is complete or unchanged"

func TestVerifyPassOverARewrittenNodeClaimsOnlyWhatWasChecked(t *testing.T) {
	dir := t.TempDir()
	s, err := dag.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	var nodes []dag.Node
	parent := ""
	for i, kind := range []string{dag.TypeSessionStart, dag.TypeUser, dag.TypeAssistant} {
		var parents []string
		if parent != "" {
			parents = []string{parent}
		}
		n, err := s.Append(dag.Node{Type: kind, Parents: parents, Lineage: "lin-1", Session: "s-1", Seq: i,
			Payload: json.RawMessage(`{"text":"turn"}`)})
		if err != nil {
			t.Fatal(err)
		}
		nodes = append(nodes, n)
		parent = n.Hash
	}

	// The user turn, which has a child, is rewritten under the name its new fields hash to, its log line with it, while
	// its file keeps the old name in its own name field; the old file is removed and nothing downstream is renamed.
	victim := nodes[1]
	forged := victim
	forged.Payload = json.RawMessage(`{"text":"REWRITTEN"}`)
	forged.Hash = ""
	b, err := json.Marshal(forged)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	newName := hex.EncodeToString(sum[:])
	forged.Hash = victim.Hash
	body, err := json.Marshal(forged)
	if err != nil {
		t.Fatal(err)
	}
	obj := func(h string) string { return filepath.Join(dir, "objects", h[:2], h+".json") }
	if err := os.MkdirAll(filepath.Dir(obj(newName)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(obj(newName), append(body, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(obj(victim.Hash)); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "log.jsonl")
	lb, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, []byte(strings.Replace(string(lb), victim.Hash, newName, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := s.Verify()
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() || rep.Nodes != 3 {
		t.Fatalf("the store's own check did not pass the rewrite (%+v), so this test measures nothing", rep)
	}
	listed, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(listed), victim.Hash) || nodes[2].Parents[0] != victim.Hash {
		t.Fatal("the child does not name a name the log no longer lists, so this store cannot tell the claims apart")
	}

	body2, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	plantedDaemon(t, http.StatusOK, string(body2))
	out, err := captureStdout(t, verify)
	if err != nil {
		t.Fatalf("driver verify returned %v over a passing report", err)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "PASS") {
		t.Fatalf("driver verify printed %d lines over a passing report, want the PASS line and what it checked:\n%s", len(lines), out)
	}
	if lines[1] != dim+passLineWant+off {
		t.Errorf("driver verify's second line over a passing report is\n  %q\nwant\n  %q", lines[1], dim+passLineWant+off)
	}
	if strings.Contains(out, "is one of them") {
		t.Errorf("driver verify printed that every parent is one of the nodes the log lists, over a store whose rewritten "+
			"node's child names a name the log no longer lists:\n%s", out)
	}
}
