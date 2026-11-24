package dag

import (
	"encoding/json"
	"os"
	"path/filepath"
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

// ⚠ RENAMED FROM TestAppendVerifyAndHeads, AND THE "…AndHeads" ARM IS GONE
// RATHER THAN WEAKENED. That arm asserted `Head("s-1") == the last appended
// hash` — i.e. it was the acceptance test of Append's refs/<session> side
// effect, the exact behaviour the fork/tip ruling deletes. A test whose name
// still said Heads over a body that no longer tests heads would be a stale
// claim of a kind this project has found before, so the name moved with the
// body. What the deleted arm used to assert is now asserted in the OPPOSITE
// direction, by TestAppendDoesNotDeclareHeadship below.
func TestAppendVerifyAndWalkOrder(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	nodes := chain(t, s)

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

// ─────────────────────────────────────────────────────────────────────────────
// THE SEAM, FROM dag's SIDE. Node.Session is an ADDRESS COMPONENT ONLY.
//
// ⛔ THIS TEST EXISTS TO GO RED WHEN THE SEAM IS BROKEN, AND THE BREAK IT IS
// AIMED AT IS ONE THAT LOOKS LIKE A REPAIR: putting the refs/<session> write
// back into Append because Head returns "". Restore those five lines and the
// first arm fails on the exact hash the write would have stored.
//
// Its two arms are aimed at the two halves of the invariant and neither can
// stand in for the other:
//
//	arm ① — SAYING "I belong to S" does not MOVE anything. Append writes no
//	        pointer, so Head sees nothing to answer with.
//	arm ② — and the address is still CARRIED: the node keeps the session id it
//	        was handed, in the object and in the index, so Walk(S) finds it.
//	        Without ②, deleting the Session field entirely would pass ①.
func TestAppendDoesNotDeclareHeadship(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	nodes := chain(t, s)
	last := nodes[len(nodes)-1]

	// ① Four nodes appended, every one of them carrying Session "s-1", and no
	// head was declared by any of them. Append is handed bytes; it cannot know
	// whether the work continued through the node it is writing.
	head, err := s.Head("s-1")
	if err != nil {
		t.Fatalf("Head returned an error over a store that simply has no head: %v", err)
	}
	if head != "" {
		t.Errorf("Head(\"s-1\") = %q, want \"\". Append declared headship as a side effect of "+
			"Node.Session being set — the address component moved a pointer. (It would be %q "+
			"if the refs/<session> write were back in Append.)", head, last.Hash)
	}
	if _, err := os.Stat(filepath.Join(dir, "refs", "s-1")); !os.IsNotExist(err) {
		t.Errorf("refs/s-1 exists (stat err = %v); Append wrote a pointer for a node it was only "+
			"told the address of", err)
	}

	// ② The address is CARRIED, in both places it has to be: the object and the
	// index. Walk reads the index and then the object, so one call covers both.
	walked, err := s.Walk("s-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(walked) != len(nodes) {
		t.Fatalf("Walk(\"s-1\") returned %d nodes, want %d — the session id stopped being an "+
			"address when it stopped being a pointer", len(walked), len(nodes))
	}
	for i := range walked {
		if walked[i].Session != "s-1" {
			t.Errorf("node %d carries Session %q, want \"s-1\"", i, walked[i].Session)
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

// VERIFY CHECKS EVERY PARENT AGAINST THE NAME EACH NODE FILE CARRIES. A node file holds a copy of its own name, the
// hash field, which is not part of the hashed bytes. Verify records each node it read under that copy and checks
// every parent against those, so a node with a child whose copy was changed leaves the child's edge dangling, while
// its fields still hash to its name. Keyed on the name the log gives each node instead, the same store passed.
func TestVerifyChecksParentsAgainstTheNameEachFileCarries(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	nodes := chain(t, s)
	victim, child := nodes[1], nodes[2] // the user turn, and the assistant turn that names it as its parent
	if len(child.Parents) != 1 || child.Parents[0] != victim.Hash {
		t.Fatalf("the chain's third node does not name the second as its parent: %v", child.Parents)
	}
	path := s.objectPath(victim.Hash)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	other := strings.Repeat("ab", 32)
	changed := strings.Replace(string(raw), `"hash":"`+victim.Hash+`"`, `"hash":"`+other+`"`, 1)
	if changed == string(raw) {
		t.Fatal("the node file's copy of its own name was not found: the test cannot change it")
	}
	if err := os.WriteFile(path, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := s.Verify()
	if err != nil {
		t.Fatal(err)
	}
	if rep.OK() {
		t.Fatalf("verify passed while the file of a node with a child carries another name (%s): the parent check is "+
			"not keyed on the name each file carries: %+v", other, rep)
	}
	want := child.Hash + " -> " + victim.Hash
	if len(rep.DanglingEdge) != 1 || rep.DanglingEdge[0] != want {
		t.Errorf("dangling edges %v, want exactly [%s]", rep.DanglingEdge, want)
	}
	if len(rep.HashMismatch) != 0 || len(rep.MissingObj) != 0 {
		t.Errorf("the node's fields still hash to its name and its file parses, but verify reports a mismatch %v or a "+
			"missing object %v", rep.HashMismatch, rep.MissingObj)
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
