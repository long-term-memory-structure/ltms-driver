// Package dag is the driver's append-only, content-addressed transcript store.
//
// Two artifacts, one write:
//
//   - the RAW DAG — every event as its own JSON object under objects/, plus an
//     ordered append-only index (log.jsonl) so a reader never has to walk the
//     graph to replay a session in order;
//   - the MERKLE property — each node's id is the SHA-256 of its own canonical
//     bytes, and those bytes name its parents. Change any node and every node
//     downstream of it changes id, so `driver verify` can tell rewriting from
//     appending. That is the whole point: a transcript that can be appended to
//     but not quietly edited.
//
// A handoff is an EDGE, not a break: the successor session's first node names
// the predecessor's handoff node as its parent, so one lineage is one connected
// graph across any number of context windows.
package dag

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Node types.
const (
	TypeSessionStart = "session_start"
	TypeUser         = "user"
	TypeAssistant    = "assistant"
	TypeToolResult   = "tool_result"
	TypeHandoff      = "handoff"
	TypeModelSwitch  = "model_switch"
	TypeSessionEnd   = "session_end"
	TypeHookFired    = "hook_fired"
	TypeSubagent     = "subagent"
	TypeNote         = "note"

	// TypeAuthorityRefusal is a window boundary that DID NOT OPEN because the
	// authority's lease was not live. It is a lifecycle event of its own kind
	// rather than a TypeNote: TypeNote is the generic bucket, and a refusal an
	// operator has to find offline should not require a substring search
	// through notes. Written by internal/session at the boundary; see
	// internal/session/authority.go.
	TypeAuthorityRefusal = "authority_refusal"
)

type Node struct {
	// Hash is derived, never part of the hashed bytes.
	Hash string `json:"hash"`

	Type    string          `json:"type"`
	Parents []string        `json:"parents"`
	Lineage string          `json:"lineage"`
	Session string          `json:"session"`
	Seq     int             `json:"seq"`
	TS      string          `json:"ts"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// canonical is the exact byte sequence that gets hashed: the node with its own
// hash field cleared. Field order is the struct's declaration order, and Go's
// encoder sorts map keys, so the encoding is stable across runs and machines.
func (n Node) canonical() ([]byte, error) {
	n.Hash = ""
	return json.Marshal(n)
}

func (n Node) computeHash() (string, error) {
	b, err := n.canonical()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

type Store struct {
	dir string
	mu  sync.Mutex
}

func Open(dir string) (*Store, error) {
	for _, sub := range []string{"objects", "blobs", "refs"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return nil, err
		}
	}
	return &Store{dir: dir}, nil
}

func (s *Store) Dir() string { return s.dir }

func (s *Store) objectPath(hash string) string {
	return filepath.Join(s.dir, "objects", hash[:2], hash+".json")
}

// Append hashes, persists and indexes a node, and moves the session head.
// Writing the same node twice is a no-op on content (same bytes, same name) —
// content addressing makes the write idempotent.
func (s *Store) Append(n Node) (Node, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if n.TS == "" {
		n.TS = time.Now().Format(time.RFC3339Nano)
	}
	if n.Parents == nil {
		n.Parents = []string{}
	}
	hash, err := n.computeHash()
	if err != nil {
		return n, err
	}
	n.Hash = hash

	body, err := json.Marshal(n)
	if err != nil {
		return n, err
	}
	p := s.objectPath(hash)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return n, err
	}
	if err := os.WriteFile(p, append(body, '\n'), 0o644); err != nil {
		return n, err
	}

	// The ordered index: hash, kind and address only — no payload, so it stays
	// cheap to scan and can never disagree with the object it points at.
	idx := struct {
		Hash    string `json:"hash"`
		Type    string `json:"type"`
		Lineage string `json:"lineage"`
		Session string `json:"session"`
		Seq     int    `json:"seq"`
		TS      string `json:"ts"`
	}{n.Hash, n.Type, n.Lineage, n.Session, n.Seq, n.TS}
	line, err := json.Marshal(idx)
	if err != nil {
		return n, err
	}
	f, err := os.OpenFile(filepath.Join(s.dir, "log.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return n, err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return n, err
	}

	if n.Session != "" {
		if err := os.WriteFile(filepath.Join(s.dir, "refs", n.Session), []byte(n.Hash+"\n"), 0o644); err != nil {
			return n, err
		}
	}
	return n, nil
}

func (s *Store) Get(hash string) (Node, error) {
	var n Node
	b, err := os.ReadFile(s.objectPath(hash))
	if err != nil {
		return n, err
	}
	return n, json.Unmarshal(b, &n)
}

func (s *Store) Head(session string) (string, error) {
	b, err := os.ReadFile(filepath.Join(s.dir, "refs", session))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

type indexEntry struct {
	Hash    string `json:"hash"`
	Type    string `json:"type"`
	Lineage string `json:"lineage"`
	Session string `json:"session"`
	Seq     int    `json:"seq"`
	TS      string `json:"ts"`
}

func (s *Store) index() ([]indexEntry, error) {
	b, err := os.ReadFile(filepath.Join(s.dir, "log.jsonl"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []indexEntry
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var e indexEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			return nil, fmt.Errorf("log.jsonl: %w", err)
		}
		out = append(out, e)
	}
	return out, nil
}

// Walk returns a session's nodes in append order. Pass "" for every node.
func (s *Store) Walk(session string) ([]Node, error) {
	entries, err := s.index()
	if err != nil {
		return nil, err
	}
	var out []Node
	for _, e := range entries {
		if session != "" && e.Session != session {
			continue
		}
		n, err := s.Get(e.Hash)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

// Sessions lists session ids in first-seen order, with their lineage.
func (s *Store) Sessions() ([]indexEntry, error) {
	entries, err := s.index()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []indexEntry
	for _, e := range entries {
		if e.Session == "" || seen[e.Session] {
			continue
		}
		seen[e.Session] = true
		out = append(out, e)
	}
	return out, nil
}

// PutBlob content-addresses an arbitrary byte string. Used for tool output too
// large to inline: the transcript carries the head plus the blob's address, and
// the agent can read the rest by hash. Address, don't inline.
func (s *Store) PutBlob(b []byte) (string, error) {
	sum := sha256.Sum256(b)
	hash := hex.EncodeToString(sum[:])
	p := filepath.Join(s.dir, "blobs", hash[:2], hash)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	if _, err := os.Stat(p); err == nil {
		return hash, nil
	}
	return hash, os.WriteFile(p, b, 0o644)
}

func (s *Store) GetBlob(hash string) ([]byte, error) {
	if len(hash) < 2 {
		return nil, fmt.Errorf("bad blob id %q", hash)
	}
	return os.ReadFile(filepath.Join(s.dir, "blobs", hash[:2], hash))
}

type VerifyReport struct {
	Nodes        int      `json:"nodes"`
	Blobs        int      `json:"blobs"`
	HashMismatch []string `json:"hash_mismatch"`
	MissingObj   []string `json:"missing_object"`
	DanglingEdge []string `json:"dangling_edge"`
	Sessions     int      `json:"sessions"`
	Lineages     int      `json:"lineages"`
}

func (r VerifyReport) OK() bool {
	return len(r.HashMismatch) == 0 && len(r.MissingObj) == 0 && len(r.DanglingEdge) == 0
}

// Verify recomputes every node's hash from its own bytes and checks that every
// parent edge resolves. A pass proves the log was appended to, not rewritten.
func (s *Store) Verify() (VerifyReport, error) {
	var r VerifyReport
	entries, err := s.index()
	if err != nil {
		return r, err
	}
	present := map[string]bool{}
	sessions := map[string]bool{}
	lineages := map[string]bool{}

	for _, e := range entries {
		n, err := s.Get(e.Hash)
		if err != nil {
			r.MissingObj = append(r.MissingObj, e.Hash)
			continue
		}
		r.Nodes++
		present[n.Hash] = true
		sessions[n.Session] = true
		lineages[n.Lineage] = true
		got, err := n.computeHash()
		if err != nil {
			return r, err
		}
		if got != e.Hash {
			r.HashMismatch = append(r.HashMismatch, e.Hash)
		}
	}
	for _, e := range entries {
		n, err := s.Get(e.Hash)
		if err != nil {
			continue
		}
		for _, p := range n.Parents {
			if !present[p] {
				r.DanglingEdge = append(r.DanglingEdge, n.Hash+" -> "+p)
			}
		}
	}
	r.Sessions = len(sessions)
	r.Lineages = len(lineages)

	blobDir := filepath.Join(s.dir, "blobs")
	_ = filepath.Walk(blobDir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
			r.Blobs++
		}
		return nil
	})
	sort.Strings(r.HashMismatch)
	sort.Strings(r.DanglingEdge)
	return r, nil
}
