// Package seal is the SEAM between the authored memory tree and the caused DAG,
// and it exists to make exactly one sentence true:
//
//	A memory node that exists on disk has a seal in the DAG, and a seal in the
//	DAG names a body that exists. NEITHER HALF MAY BE TRUE ALONE.
//
// ★ WHY IT IS ITS OWN PACKAGE, and each alternative is ruled out by a document
// rather than by taste:
//
//   - NOT internal/memory. The memory design's import rule makes
//     `internal/memory -> internal/dag` a BUILD error, and a seal must name
//     dag.TypeMemNode and call dag.Store.Append. The wall is there so that
//     memory/'s layout and the DAG's layout cannot drift into
//     agreement-by-luck; putting the seal on memory's side would breach it in
//     the one direction it was built to stop.
//   - NOT internal/dag. dag must not learn the memory design's geography — it
//     has no URI type, no install id and no notion of a memory root, and giving
//     it one would make the store's layout a function of the address book's.
//   - NOT cmd/driverd. The writer is internal/session's close ritual and the
//     reader is meant to be a `driver memory verify` command in cmd/driver,
//     which is not built. A package main cannot be imported by either, so a
//     seal seated there is a seal exactly one binary can ever use.
//
// ⟹ a LEAF OVER BOTH. This package imports internal/memory and internal/dag;
// neither imports it. That is the only placement under which the import rule
// stays true in both directions, and it is checkable in one command:
//
//	go list -deps github.com/long-term-memory-structure/ltms-driver/internal/memory | grep -c '^github.com/long-term-memory-structure/ltms-driver/internal/dag$'  -> 0
//
// ⛔ WHAT THIS PACKAGE DOES NOT DECIDE, each with its owner:
//
//   - NOT WHEN. It says how a body and its seal are written together; it never
//     says at which lifecycle moment. That is internal/session's (the memory
//     design's refusal list, the close design's close ritual).
//   - NOT WHAT IS WORTH REMEMBERING. body arrives from the caller and is written
//     unexamined, exactly as internal/memory's WriteNode does. Selecting what
//     is worth keeping is the substrate's own judgement.
//   - NOT THE SEAL NODE'S ADDRESS. Lineage, session, parents and seq come in on
//     an envelope the caller supplies. Only the party that continued the work
//     knows where in the graph the seal belongs — the same ruling that made
//     dag.Append stop declaring headship (the Append/refs separation).
//   - NOT THE memory/ HALF OF THE NO-TRANSCRIPT-TEXT RULE. "No transcript text
//     in a memory node's body" is a claim about bytes a caller hands in. A seal
//     carries a DIGEST and never the body, so nothing here can be a second home
//     for that text; but nothing here can inspect the body either. Owner
//     unchanged: the `driver memory verify` command, which is not built.
package seal

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
	"github.com/long-term-memory-structure/ltms-driver/internal/memory"
)

// Payload is what a seal node carries, and its shape is the memory design's,
// quoted:
//
//	{"uri": "mem://…", "sha256": "<hex>", "supersedes": ["mem://…"], "bytes": <n>}
//
// ⚠ `bytes` IS NOT REDUNDANT WITH `sha256`, and it is not there for arithmetic.
// A digest answers "are these the same bytes"; a length answers "how far apart
// are these two states" and, more usefully, it is the one field a human reading
// log.jsonl can compare against `ls -l` without running a tool. It is also the
// field that makes a truncation legible as a truncation rather than as a generic
// mismatch.
//
// ⚠ supersedes IS `omitempty`, AND A READER MUST SURVIVE BOTH SHAPES. A memory
// node that supersedes nothing and a transcript that supersedes nothing by
// construction both write a payload with no `supersedes` key; a node written by
// a later writer will carry one. That is the RefusalSession precedent — read
// both shapes for the life of the store — applied at the point where the two
// shapes are created rather than after they have diverged.
type Payload struct {
	URI        string   `json:"uri"`
	SHA256     string   `json:"sha256"`
	Supersedes []string `json:"supersedes,omitempty"`
	Bytes      int      `json:"bytes"`
}

// The named refusals.
var (
	// ErrEnvelopeNotEmpty is a caller that pre-filled Type or Payload on the
	// envelope. They are this package's two fields and nobody else's: a caller
	// that could choose the type could write a body under a type the verifier
	// does not scan, and a body outside the verifier's population is a body with
	// no seal wearing one.
	ErrEnvelopeNotEmpty = errors.New("seal: the envelope must not carry a Type or a Payload; the seal sets both")

	// ErrBodyWrittenWithoutSeal is THE INVARIANT'S OWN ERROR, and it is the one
	// this package cannot prevent — only report.
	//
	// ⚠ THE WINDOW IS REAL AND IT IS NAMED RATHER THAN HIDDEN. A body and a seal
	// are two writes to two artifacts with no transaction between them, so one
	// of the two orders must be chosen and each leaves a window. Body first,
	// then seal, because memory.Root.WriteNode is O_EXCL and is the operation
	// that actually refuses (an address collision), so the common failure costs
	// nothing at all.
	//
	// ⛔ THE ORPHANED BODY IS NOT DELETED. The memory design's no-deletion rule:
	// a memory node is superseded, never removed — and removing it to tidy up
	// removes the record that a write was attempted, which is the state in
	// which the next consolidation writes it again. The error names the path so
	// that an operator, and Verify, can both find it.
	ErrBodyWrittenWithoutSeal = errors.New("seal: the body was written and its seal was not appended — the invariant is broken at that address")

	// ErrNoBody is a transcript seal asked for over a file that is not there.
	// Sealing is a statement about bytes; there is nothing to say about bytes
	// that do not exist, and appending the seal anyway would manufacture the
	// exact half-state the invariant forbids.
	ErrNoBody = errors.New("seal: there is no body at that address to seal")
)

// Digest is the one hash function in this package, so that the value written
// into a seal and the value Verify recomputes cannot be produced by two code
// paths that could disagree.
func Digest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// NodeWrite is one memory node to be written and sealed in one call.
//
// ★ IT IS A STRUCT AND NOT NINE PARAMETERS because the address components
// (day, session, ordinal, slug) and the DAG components (the envelope) are two
// different vocabularies, and a positional list mixes them into one order a
// reader has to remember.
type NodeWrite struct {
	// Envelope carries the seal node's ADDRESS IN THE GRAPH: Parents, Lineage,
	// Session, Seq. Type and Payload must be zero — see ErrEnvelopeNotEmpty.
	Envelope dag.Node

	Day     time.Time
	Session string
	Ordinal int
	Slug    string

	// Body is written unexamined. See the package comment.
	Body []byte

	// Supersedes are the addresses this node replaces, per the memory design's
	// no-deletion rule. Empty is the normal case and writes no key.
	Supersedes []memory.URI
}

// Node writes one memory node's body at its mem:// address AND appends the seal
// that names it. It is the only call that produces a state satisfying the
// invariant, and it is why nothing else in the tree should call
// memory.Root.WriteNode directly.
//
// It returns the address written and the seal node as appended (with its hash).
func Node(r memory.Root, s *dag.Store, w NodeWrite) (memory.URI, dag.Node, error) {
	var zero memory.URI
	if err := checkEnvelope(w.Envelope); err != nil {
		return zero, dag.Node{}, err
	}

	// The address is computed BEFORE anything is written, so a malformed slug or
	// session fails with nothing on disk and nothing in the log.
	u, err := r.URINode(w.Day, w.Session, w.Ordinal, w.Slug)
	if err != nil {
		return zero, dag.Node{}, err
	}
	supersedes := make([]string, 0, len(w.Supersedes))
	for _, sup := range w.Supersedes {
		if _, err := r.Resolve(sup); err != nil {
			return zero, dag.Node{}, fmt.Errorf("seal: supersedes %s: %w", sup, err)
		}
		supersedes = append(supersedes, sup.String())
	}
	if len(supersedes) == 0 {
		supersedes = nil
	}

	p, err := r.WriteNode(w.Day, w.Session, w.Ordinal, w.Slug, w.Body)
	if err != nil {
		return zero, dag.Node{}, err
	}

	n, err := appendSeal(s, w.Envelope, dag.TypeMemNode, Payload{
		URI:        u.String(),
		SHA256:     Digest(w.Body),
		Supersedes: supersedes,
		Bytes:      len(w.Body),
	})
	if err != nil {
		return u, dag.Node{}, fmt.Errorf("%w: %s (%s): %w", ErrBodyWrittenWithoutSeal, p, u, err)
	}
	return u, n, nil
}

// Transcript seals an ALREADY FROZEN transcript body: it reads the bytes at the
// txt:// address, hashes them, and appends the seal.
//
// ★ IT READS RATHER THAN WRITES, AND THE ASYMMETRY WITH Node IS THE DESIGN.
// A memory node is authored in one shot, so its body and its seal are one call.
// A transcript is appended to through the handle CreateTranscript returned, for
// as long as the window is open, and it becomes sealable only when the writer
// closes it. So the seal is a second act here and a single act there, and
// pretending otherwise would mean either buffering a whole window in memory or
// sealing a body that is still growing.
//
// ⚠ THIS IS THE OTHER HALF OF THE MEMORY DESIGN'S WRITE-ONCE RULE, and
// internal/memory/write.go names it as missing on CreateTranscript: "O_EXCL
// fences the CREATION of the address … it does NOT fence writes through a
// handle already held." A re-hash against this seal is what turns "one writer
// created it" into "these are still the bytes". It is a detection, never a
// lock: nothing here can stop the first writer's handle, and Verify is where
// the detection is spent.
func Transcript(r memory.Root, s *dag.Store, env dag.Node, day time.Time, session string) (memory.URI, dag.Node, error) {
	var zero memory.URI
	if err := checkEnvelope(env); err != nil {
		return zero, dag.Node{}, err
	}
	u, err := r.URITranscript(day, session, memory.LineSpan{})
	if err != nil {
		return zero, dag.Node{}, err
	}
	p, err := r.Resolve(u)
	if err != nil {
		return zero, dag.Node{}, err
	}
	body, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return zero, dag.Node{}, fmt.Errorf("%w: %s (%s)", ErrNoBody, p, u)
		}
		return zero, dag.Node{}, err
	}
	n, err := appendSeal(s, env, dag.TypeTranscript, Payload{
		URI:    u.String(),
		SHA256: Digest(body),
		Bytes:  len(body),
	})
	if err != nil {
		return u, dag.Node{}, err
	}
	return u, n, nil
}

func checkEnvelope(env dag.Node) error {
	if env.Type != "" || len(env.Payload) != 0 {
		return fmt.Errorf("%w: got Type=%q, %d payload bytes", ErrEnvelopeNotEmpty, env.Type, len(env.Payload))
	}
	return nil
}

func appendSeal(s *dag.Store, env dag.Node, kind string, p Payload) (dag.Node, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return dag.Node{}, err
	}
	env.Type = kind
	env.Payload = raw
	return s.Append(env)
}

// ---------------------------------------------------------------------------
// THE VERIFIER — the invariant read back off the disk, in BOTH directions.
// ---------------------------------------------------------------------------

// Report is what Verify found. It is the second arm of the memory design's seal
// rule and its own words are the shape: "for each dag.TypeMemNode /
// TypeTranscript in log.jsonl, read uri, hash the bytes, compare sha256. Both
// directions: and for each file under memory/**, find a seal naming it — a file
// with no seal is as much a defect as a seal with no file."
//
// ⚠⚠ Seals AND Bodies ARE EXPORTED BECAUSE OK() OVER AN EMPTY STORE IS GREEN
// OVER NOTHING. A store with no seals and no bodies satisfies the invariant
// vacuously, and that is the honest answer for a fresh install — but a CALLER
// that reads OK() without reading the counts has measured nothing and been told
// it passed. This project has already paid for that shape twice (the identity
// design's substrate-only arm over an empty registry; the memory design's
// subagent-node integration arm after the Append/refs separation emptied
// refs/). The counts are here so that no caller can avoid the denominator, and
// Empty says it in one word.
type Report struct {
	// Seals is how many mem_node/transcript seals were read from the DAG.
	Seals int
	// Bodies is how many files were found under memory/ and transcripts/.
	Bodies int

	// Unsealed is direction B: a body on disk that no seal names.
	Unsealed []string
	// Missing is direction A: a seal naming a body that does not exist.
	Missing []string
	// Mismatched is a seal whose digest or length disagrees with the body.
	Mismatched []string
	// Malformed is a seal this package could not read at all: a payload that is
	// not JSON, a uri that does not parse, a uri whose scheme does not match the
	// node type, or an address belonging to another install.
	//
	// ⚠ IT IS A DEFECT AND NOT A SKIP. A seal that cannot be read is a seal that
	// protects nothing, and silently dropping it would let a corrupt payload
	// pass as an absence.
	Malformed []string
}

// OK reports whether the invariant holds over what was found. See the type's
// comment: a true OK over an Empty report is a statement about nothing.
func (rep Report) OK() bool {
	return len(rep.Unsealed) == 0 && len(rep.Missing) == 0 &&
		len(rep.Mismatched) == 0 && len(rep.Malformed) == 0
}

// Empty reports that there was no population to measure.
func (rep Report) Empty() bool { return rep.Seals == 0 && rep.Bodies == 0 }

// String renders the counts first, so that a report printed into a log cannot be
// read as a verdict without its denominator.
func (rep Report) String() string {
	return fmt.Sprintf("seals=%d bodies=%d unsealed=%d missing=%d mismatched=%d malformed=%d",
		rep.Seals, rep.Bodies, len(rep.Unsealed), len(rep.Missing),
		len(rep.Mismatched), len(rep.Malformed))
}

// Verify checks the invariant in both directions over one install.
//
// Direction A — every seal names a body that exists and still hashes to what the
// seal says. Direction B — every body on disk is named by some seal.
//
// ⚠ ITS READER IS MEANT TO BE A `driver memory verify` COMMAND in cmd/driver,
// the owner of the live stage, and it is NOT BUILT: nothing in the tree calls
// Verify outside the tests. It is deliberately NOT
// called at daemon boot: dag.Store.Walk reads every object file in the store, so
// a boot-time sweep is O(all nodes) of disk reads before the first window opens.
// The check is cheap to run and expensive to run at the wrong moment.
func Verify(r memory.Root, s *dag.Store) (Report, error) {
	var rep Report

	nodes, err := s.Walk("")
	if err != nil {
		return rep, err
	}

	// sealedPaths is the set direction B is answered against. A path, not a URI,
	// because direction B walks the filesystem and only the filesystem knows
	// what is actually there.
	sealedPaths := map[string]bool{}

	for _, n := range nodes {
		if n.Type != dag.TypeMemNode && n.Type != dag.TypeTranscript {
			continue
		}
		rep.Seals++

		var p Payload
		if err := json.Unmarshal(n.Payload, &p); err != nil {
			rep.Malformed = append(rep.Malformed, fmt.Sprintf("%s: payload: %v", n.Hash, err))
			continue
		}
		u, err := memory.ParseURI(p.URI)
		if err != nil {
			rep.Malformed = append(rep.Malformed, fmt.Sprintf("%s: uri %q: %v", n.Hash, p.URI, err))
			continue
		}
		// The type and the scheme are two statements of one fact and they can
		// disagree. A mem_node seal over a txt:// address would put a memory
		// node's guarantees on a transcript, so the disagreement is a defect
		// rather than a preference.
		if want := schemeFor(n.Type); u.Scheme != want {
			rep.Malformed = append(rep.Malformed,
				fmt.Sprintf("%s: type %s carries a %s address, want %s", n.Hash, n.Type, u.Scheme, want))
			continue
		}
		path, err := r.Resolve(u)
		if err != nil {
			rep.Malformed = append(rep.Malformed, fmt.Sprintf("%s: resolve %s: %v", n.Hash, p.URI, err))
			continue
		}
		path = filepath.Clean(path)
		sealedPaths[path] = true

		body, err := os.ReadFile(path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				rep.Missing = append(rep.Missing, fmt.Sprintf("%s -> %s (seal %s)", p.URI, path, n.Hash))
				continue
			}
			return rep, err
		}
		if got := Digest(body); got != p.SHA256 {
			rep.Mismatched = append(rep.Mismatched,
				fmt.Sprintf("%s: sha256 %s on disk, seal %s says %s", p.URI, got, n.Hash, p.SHA256))
			continue
		}
		if len(body) != p.Bytes {
			rep.Mismatched = append(rep.Mismatched,
				fmt.Sprintf("%s: %d bytes on disk, seal %s says %d", p.URI, len(body), n.Hash, p.Bytes))
		}
	}

	// ---- direction B: every body has a seal --------------------------------

	// memory/ — through Project, because Project is internal/memory's own
	// definition of what a memory node IS, and a second definition here could
	// disagree with it about (say) the sitemap.
	sm, err := r.Project()
	if err != nil {
		return rep, err
	}
	for _, e := range sm.Entries() {
		path, err := r.Resolve(e.URI)
		if err != nil {
			return rep, err
		}
		rep.Bodies++
		if !sealedPaths[filepath.Clean(path)] {
			rep.Unsealed = append(rep.Unsealed, path)
		}
	}

	// transcripts/ — a raw walk, because there is no projection of this root and
	// inventing one here would put a second copy of internal/memory's layout on
	// this side of the seam. EVERY regular file under transcripts/ must be
	// sealed: the rule is about the root, not about an extension this package
	// would have to know.
	root := r.Transcripts()
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && filepath.Clean(p) == filepath.Clean(root) {
				return fs.SkipAll
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		rep.Bodies++
		if !sealedPaths[filepath.Clean(p)] {
			rep.Unsealed = append(rep.Unsealed, p)
		}
		return nil
	})
	if err != nil {
		return rep, err
	}

	// Sorted so that a report is comparable between runs; WalkDir is already
	// lexical but the DAG arms are in append order.
	sort.Strings(rep.Unsealed)
	sort.Strings(rep.Missing)
	sort.Strings(rep.Mismatched)
	sort.Strings(rep.Malformed)
	return rep, nil
}

// schemeFor is the type-to-scheme table, written once. It is a function rather
// than a map literal so that a type this package does not seal cannot silently
// acquire a zero-value scheme.
func schemeFor(nodeType string) memory.Scheme {
	if nodeType == dag.TypeTranscript {
		return memory.SchemeTxt
	}
	return memory.SchemeMem
}
