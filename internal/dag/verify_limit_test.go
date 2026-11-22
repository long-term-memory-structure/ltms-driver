package dag

// WHAT A REWRITE NEEDS TO PASS VERIFY, measured. A node file carries a copy of its own name (the hash field), which is
// not part of the hashed fields, and Verify keys the parent check on that copy. So a node rewritten under a new name,
// with its log line rewritten to match, passes when its file keeps its OLD name in that field: its children still name
// the old name and a listed file carries it. It passes whether the node has a child or not, with no node downstream
// renamed. With the new name in that field it passes only when nothing names the old one: a node without a child.
//
// ⚠ THIS PINS A LIMIT, NOT A PROMISE. The CHANGELOG's known limits and the README state these cases. A verify that
// holds each file's copy of its name, or the log, against the node files makes the passing cases fail, and then this
// test changes together with those documents.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rewriteUnderNewName rewrites nodes[i]'s payload, writes it under the name its new fields hash to with fileName in its
// own name field, removes the old file when removeOld is set, and points the node's log line at the new name. It
// returns the new name.
func rewriteUnderNewName(t *testing.T, s *Store, nodes []Node, i int, fileName func(newName string) string, removeOld bool) string {
	t.Helper()
	victim := nodes[i]
	n := victim
	n.Payload = json.RawMessage(`{"text":"REWRITTEN"}`)
	n.Hash = ""
	b, err := json.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	newName := hex.EncodeToString(sum[:])
	n.Hash = fileName(newName)
	body, err := json.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	p := s.objectPath(newName)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(body, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if removeOld {
		if err := os.Remove(s.objectPath(victim.Hash)); err != nil {
			t.Fatal(err)
		}
	}
	logPath := filepath.Join(s.Dir(), "log.jsonl")
	lb, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if c := strings.Count(string(lb), victim.Hash); c != 1 {
		t.Fatalf("the log names the rewritten node %d times, want 1", c)
	}
	if err := os.WriteFile(logPath, []byte(strings.Replace(string(lb), victim.Hash, newName, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	return newName
}

func TestVerifyPassesARewriteWhoseFileKeepsItsOldName(t *testing.T) {
	keepOld := func(old string) func(string) string { return func(string) string { return old } }
	carryNew := func(newName string) string { return newName }
	cases := []struct {
		name      string
		node      int  // 1 has a child (node 2 names it); 3 has none
		keepOld   bool // the rewritten file keeps the old name in its own name field
		removeOld bool
		wantOK    bool
	}{
		{"a node with a child, its file keeping its old name, the old file removed", 1, true, true, true},
		{"a node with a child, its file keeping its old name, the old file kept", 1, true, false, true},
		{"a node without a child, its file keeping its old name", 3, true, true, true},
		{"a node without a child, its file carrying its new name", 3, false, true, true},
		{"a node with a child, its file carrying its new name, the child left as it was", 1, false, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			nodes := chain(t, s)
			name := carryNew
			if tc.keepOld {
				name = keepOld(nodes[tc.node].Hash)
			}
			newName := rewriteUnderNewName(t, s, nodes, tc.node, name, tc.removeOld)
			rep, err := s.Verify()
			if err != nil {
				t.Fatal(err)
			}
			if rep.OK() != tc.wantOK || rep.Nodes != len(nodes) {
				t.Fatalf("verify OK=%v over %d nodes, want OK=%v over %d: %+v", rep.OK(), rep.Nodes, tc.wantOK, len(nodes), rep)
			}
			if !tc.wantOK {
				want := nodes[tc.node+1].Hash + " -> " + nodes[tc.node].Hash
				if len(rep.DanglingEdge) != 1 || rep.DanglingEdge[0] != want {
					t.Errorf("dangling edges %v, want exactly [%s]", rep.DanglingEdge, want)
				}
				return
			}
			walked, err := s.Walk("")
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(walked[tc.node].Payload), "REWRITTEN") {
				t.Errorf("the walk does not show the rewritten node: %s", walked[tc.node].Payload)
			}
			if tc.node+1 < len(nodes) {
				// No node downstream was renamed: the child still names the old name, which the log no longer lists.
				ents, err := s.index()
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range ents {
					if e.Hash == nodes[tc.node].Hash {
						t.Fatalf("the log still lists the old name %s", nodes[tc.node].Hash)
					}
				}
				if walked[tc.node+1].Parents[0] != nodes[tc.node].Hash || walked[tc.node].Hash != nodes[tc.node].Hash || newName == nodes[tc.node].Hash {
					t.Errorf("the child names %s and the rewritten file carries %s, want both the old name %s (new name %s)",
						walked[tc.node+1].Parents[0], walked[tc.node].Hash, nodes[tc.node].Hash, newName)
				}
			}
		})
	}
}
