// Package dag is the driver's append-only, content-addressed transcript store.
//
// Two artifacts, one write:
//
//   - the RAW DAG — every event as its own JSON object under objects/, plus an
//     ordered append-only index (log.jsonl) so a reader never has to walk the
//     graph to replay a session in order;
//   - the MERKLE property — each node's id is the SHA-256 of its own canonical
//     bytes (the node with its own name field left empty), and those bytes
//     name its parents. Change a node's fields and they no longer hash to its
//     name. `driver verify` (Verify below) checks two things over the nodes
//     log.jsonl lists: that each one's fields hash to the name the log gives
//     it, and that every parent they name is the name one of their files
//     carries in its own name field. That field is a copy the hash does not
//     cover, so a node can be rewritten under a new name, with its log line,
//     while its file keeps its OLD name there: its children still name the old
//     name, a listed file carries it, and verify passes, whether the node has
//     a child or not, with nothing downstream renamed. Verify reads only what
//     log.jsonl lists, so it cannot see a line removed from the log or a node
//     file the log does not list either: nothing outside the store anchors the
//     record.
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

	"github.com/long-term-memory-structure/ltms-driver/internal/owneronly"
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

	// TypeMemNode is the SEAL over one authored memory node: the mem:// address
	// the body was written at, the SHA-256 of the bytes at that address, the
	// addresses it supersedes, and its length. The memory design is the
	// authority for the payload shape, and its own acceptance probe
	// (`grep -cE '"type":"(mem_node|transcript)"' store/log.jsonl`) is the
	// authority for this string, so the spelling is not this package's to choose.
	//
	// ⛔ IT IS NOT AN INDEX. Nothing resolves a name through it. The memory
	// design: "it is not an index: nothing resolves a name through it, and [the
	// import rule] is what keeps that true". The body lives at an address
	// internal/memory computes; this node is a caused, immutable statement that
	// those bytes were sealed, and the only question it answers is "does what is
	// on disk still hash to this".
	//
	// ⚠ THE BODY IS NOT IN THE PAYLOAD AND MUST NOT BE. The memory design's
	// rule is "no transcript text in a memory node's body"; a seal that carried
	// the body would put the text in the DAG as well, in the one record that
	// can never be superseded. It carries a DIGEST, which is the whole of the
	// difference between a seal and a copy.
	TypeMemNode = "mem_node"

	// TypeTranscript is the same seal over a frozen txt:// transcript body. It is
	// a separate type rather than a scheme field inside TypeMemNode's payload for
	// the reason TypeAuthorityRefusal is not a TypeNote: an operator looking for
	// transcript seals offline should be able to filter log.jsonl on the type,
	// not substring-search a payload.
	//
	// ⚠ It is what closes the memory design's write-once rule.
	// internal/memory's O_EXCL fences the CREATION of a transcript address and
	// explicitly does NOT fence writes through the handle the first writer
	// already holds (internal/memory/write.go says so on CreateTranscript).
	// Re-hashing the frozen body against this seal is the other half, and it is
	// a read, not a lock.
	TypeTranscript = "transcript"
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
		if err := owneronly.MkdirAll(filepath.Join(dir, sub)); err != nil {
			return nil, err
		}
	}
	return &Store{dir: dir}, nil
}

func (s *Store) Dir() string { return s.dir }

func (s *Store) objectPath(hash string) string {
	return filepath.Join(s.dir, "objects", hash[:2], hash+".json")
}

// Append hashes, persists and indexes a node. It does NOT move any head.
// Writing the same node twice is a no-op on content (same bytes, same name) —
// content addressing makes the write idempotent.
//
// ⛔ APPEND DOES NOT DECLARE HEADSHIP, AND Node.Session IS AN ADDRESS COMPONENT
// ONLY. It answers "which session does this node belong to" and it answers
// nothing else: no headship, no advance, no pointer semantics. Append is handed
// bytes; it cannot know whether the work continued THROUGH the node it is
// writing, and only the party that continued the work knows that. So a writer
// can now say "this node belongs to session S" without also saying "this node
// is now S's head" — which is the one thing this function used to make
// impossible, and which one call site had already paid for in a comment
// (internal/session/authority.go, the refusal node).
//
// ⚠ ITS ERROR SURFACE IS NARROWER BY EXACTLY ONE FAILURE. Append reports:
// canonicalisation/marshal errors, the object mkdir and write, the index
// marshal, and the log.jsonl open and write. It no longer reports any failure
// of head tracking, because it no longer does any. A caller that got a non-nil
// error from Append used to be unable to tell "the node is not stored" from
// "the node is stored and the head did not move"; now every error it returns
// means the first.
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
	if err := owneronly.MkdirAll(filepath.Dir(p)); err != nil {
		return n, err
	}
	if err := owneronly.WriteFile(p, append(body, '\n')); err != nil {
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
	f, err := owneronly.OpenAppend(filepath.Join(s.dir, "log.jsonl"))
	if err != nil {
		return n, err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return n, err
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

// Head reads refs/<session>, and its contract changed when Append stopped
// writing that file. THIS IS WHAT IT NOW RETURNS, stated for both populations
// a single store can hold at once:
//
//   - a session written by THIS code — ("", nil). Nothing writes refs/ any
//     more, so the file never appears, and Head answers "this store does not
//     know this session's head" for every session in it. That answer is
//     accurate: under the ruling above, headship is ISSUED by the engine, and
//     no engine issues it to this store today.
//   - a session written by a PRE-CHANGE binary — the hash that binary wrote
//     last, FROZEN at the moment of the upgrade. Not stale in the sense of
//     wrong-then-right: it was that session's head when it was written, it will
//     never move again, and no later append will disturb it.
//
// ⚠ AND HEAD CANNOT TELL A CALLER WHICH POPULATION IT IS ANSWERING FROM.
// ("", nil) means "no writer exists" and "no such session" and "session opened
// but never appended to", identically. That is a real gap, left open on purpose
// with the trigger that would close it, rather than closed here by inventing a
// sentinel for a call site that does not exist: there are
// ZERO non-test callers of this method today, so a distinction added now would
// be a distinction nothing can consume. The trigger is the first one.
//
// The head an engine actually uses is its own in-memory Session.Head. That is
// the declaration, it has always been the thing production reads, and nothing
// in this repository has ever read the file this method reads.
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
	if err := owneronly.MkdirAll(filepath.Dir(p)); err != nil {
		return "", err
	}
	if _, err := os.Stat(p); err == nil {
		return hash, nil
	}
	return hash, owneronly.WriteFile(p, b)
}

// GetBlob reads the blob whose id is hash. The id comes from the MODEL (the read_blob tool), so it is held to what
// PutBlob writes, the 64 lowercase hex digits of the content's SHA-256, before any path is built from it: an id that
// held "../" walked out of the store and read any file the daemon's account could read.
func (s *Store) GetBlob(hash string) ([]byte, error) {
	if !isBlobID(hash) {
		return nil, fmt.Errorf("bad blob id %q: a blob id is the 64 lowercase hex digits of its SHA-256", hash)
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

// Verify reads every node log.jsonl lists and checks that its fields, encoded
// again with its own name left empty, hash to the name the log gives it, and
// that every parent those nodes name is the name one of their files carries
// (present is keyed on that copy, so a node with a child whose copy of its own
// name was changed leaves the child's edge dangling).
//
// ⚠ A PASS IS NOT A PROOF THAT THE LOG WAS ONLY APPENDED TO, and this comment
// used to say it was. Verify reads only what the log lists: a line removed from
// the log, a removed log and a node file the log does not list are not seen.
// And a node rewritten under a new name with its log line passes when its file
// keeps its OLD name in its own name field, whether it has a child or not: the
// hash does not cover that field, and present is keyed on it, so the child
// still finds the name it names. With the new name in that field the rewrite
// passes when the node has no child, or when every node after it is rewritten
// the same way. Holding each file's copy of its name, or the log, against the
// node files is not built.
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

// isBlobID: exactly the form PutBlob writes, hex.EncodeToString of a SHA-256.
func isBlobID(h string) bool {
	if len(h) != 64 {
		return false
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
