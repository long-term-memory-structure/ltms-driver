package dag

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func chain(t *testing.T, s *Store) []Node {
	t.Helper()
	var nodes []Node
	parent := ""
	for i, kind := range []string{TypeSessionStart, TypeUser, TypeAssistant, TypeHandoff} {
		var parents []string
		if parent != "" {
			parents = []string{parent}
		}
		payload, _ := json.Marshal(map[string]any{"i": i})
		n, err := s.Append(Node{
			Type: kind, Parents: parents, Lineage: "lin-1", Session: "s-1", Seq: i, Payload: payload,
		})
		if err != nil {
			t.Fatalf("append %s: %v", kind, err)
		}
		parent = n.Hash
		nodes = append(nodes, n)
	}
	return nodes
}

func TestAppendVerifyAndHeads(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	nodes := chain(t, s)

	head, err := s.Head("s-1")
	if err != nil {
		t.Fatal(err)
	}
	if head != nodes[len(nodes)-1].Hash {
		t.Fatalf("head = %s, want %s", head, nodes[len(nodes)-1].Hash)
	}

	rep, err := s.Verify()
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() {
		t.Fatalf("fresh store failed verification: %+v", rep)
	}
	if rep.Nodes != len(nodes) {
		t.Fatalf("verified %d nodes, appended %d", rep.Nodes, len(nodes))
	}

	walked, err := s.Walk("s-1")
	if err != nil {
		t.Fatal(err)
	}
	for i := range walked {
		if walked[i].Hash != nodes[i].Hash {
			t.Fatalf("walk order broken at %d", i)
		}
	}
}

// The merkle property is the point of the store: an edit is detectable, an
// append is not an edit. Without this test the hashing is decoration.
func TestVerifyCatchesRewrittenHistory(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	nodes := chain(t, s)

	victim := nodes[1] // the user turn
	path := s.objectPath(victim.Hash)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(raw), `"i":1`, `"i":99`, 1)
	if tampered == string(raw) {
		t.Fatal("payload not found — the test cannot tamper with anything")
	}
	if err := os.WriteFile(path, []byte(tampered), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := s.Verify()
	if err != nil {
		t.Fatal(err)
	}
	if rep.OK() {
		t.Fatal("verification passed over a rewritten node — the hash chain is not load-bearing")
	}
	if len(rep.HashMismatch) != 1 || rep.HashMismatch[0] != victim.Hash {
		t.Fatalf("wrong node reported: %+v", rep.HashMismatch)
	}
}

func TestBlobsAreContentAddressedAndIdempotent(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(strings.Repeat("tool output ", 500))
	id1, err := s.PutBlob(payload)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := s.PutBlob(payload)
	if err != nil {
		t.Fatal(err)
	}
	if id1 != id2 {
		t.Fatal("same bytes produced two addresses")
	}
	got, err := s.GetBlob(id1)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatal("blob round trip lost content")
	}
}

// A handoff is an edge, not a break: the successor's first node must resolve to
// the predecessor's handoff node, or a lineage is not one graph.
func TestHandoffEdgeLinksSessions(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first := chain(t, s)
	handoff := first[len(first)-1]

	next, err := s.Append(Node{
		Type: TypeSessionStart, Parents: []string{handoff.Hash},
		Lineage: "lin-1", Session: "s-2", Seq: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := s.Verify()
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() {
		t.Fatalf("cross-session edge did not resolve: %+v", rep)
	}
	if rep.Sessions != 2 || rep.Lineages != 1 {
		t.Fatalf("got %d sessions in %d lineages, want 2 in 1", rep.Sessions, rep.Lineages)
	}
	if next.Parents[0] != handoff.Hash {
		t.Fatal("successor does not name its predecessor")
	}
}
