package memory

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Entry is one memory node in the sitemap: its address, and the ONE fact about
// it that the address does not already carry.
//
// ⚠ IT CARRIES NOTHING ELSE, AND THAT IS THE DESIGN. Day, session, ordinal and
// slug are all recoverable from the URI by ParseURI, so a copy of any of them
// here would be a second content-bearing instance of one fact — and the test
// is not "is it duplicated" but "can these two disagree". They can: a sitemap
// row whose "session" field and whose "uri" field name different sessions is a
// state this struct simply cannot enter. Bytes is here because it is the one
// value that is caused by the FILE rather than derivable from its name, which
// is exactly what makes the regenerate-and-compare check able to fail.
type Entry struct {
	URI   URI   `json:"-"`
	Bytes int64 `json:"bytes"`
}

// entryJSON is the wire form. The URI renders as text, once, and reads back
// through ParseURI, so the file and the type are held to one grammar —
// ident.UUID's MarshalText reasoning, applied to an address.
type entryJSON struct {
	URI   string `json:"uri"`
	Bytes int64  `json:"bytes"`
}

// MarshalJSON writes the address as text.
func (e Entry) MarshalJSON() ([]byte, error) {
	return json.Marshal(entryJSON{URI: e.URI.String(), Bytes: e.Bytes})
}

// UnmarshalJSON reads it back through ParseURI, so a hand-edited sitemap that
// names a malformed address is an error rather than a row nobody can resolve.
func (e *Entry) UnmarshalJSON(b []byte) error {
	var w entryJSON
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	u, err := ParseURI(w.URI)
	if err != nil {
		return err
	}
	e.URI, e.Bytes = u, w.Bytes
	return nil
}

// Sitemap is the projection of the memory tree: every memory node that exists
// on disk, in one stable order.
//
// ★ IT IS RETURNED, NEVER WRITTEN BY THE FUNCTION THAT BUILDS IT. A function
// that wrote the index would have one caller and no reader; a function that
// returns it can be called twice — once to write and once to compare — and the
// comparison is the only thing that makes the index a PROJECTION rather than a
// second store that can be fresh over a body that is stale. That comparison is
// the memory design's projection rule, and Matches is it.
type Sitemap struct {
	entries []Entry
}

// Entries returns a copy. The slice is copied rather than shared because a
// Sitemap that a caller can append to is a Sitemap that no longer equals the
// tree it was projected from, which is the one property it has.
func (s Sitemap) Entries() []Entry {
	out := make([]Entry, len(s.entries))
	copy(out, s.entries)
	return out
}

// Len is the number of memory nodes projected. It is here so that a caller —
// and a subject probe — can assert the population is NON-EMPTY before reading
// anything as evidence: a comparison that passes over an empty tree has
// measured nothing, and the projection rule's own subject-probe column says so.
func (s Sitemap) Len() int { return len(s.entries) }

// Project walks the memory root and returns what is there.
//
// ⛔ IT NEVER READS sitemap.jsonl. There is no code path by which a stored
// index is an input to the projection — that is what keeps the stored file a
// derived artifact rather than a second authority. The file is skipped by name
// during the walk.
//
// A missing memory root is an EMPTY sitemap and not an error: an install that
// has not written a memory node yet is a normal state, and an error here would
// make every caller's first run look like a failure.
//
// ⚠ It stats each node, so it does touch the disk. Resolve is the function
// that must not; a projection of a tree is a reading of that tree by
// definition, and the two are deliberately different functions.
func (r Root) Project() (Sitemap, error) {
	root := r.Memory()
	var entries []Entry
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) && p == root {
				return fs.SkipAll
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		// Only .md leaves are memory nodes. sitemap.jsonl is skipped BY THIS
		// LINE and not by a name check of its own — a redundant `p ==
		// SitemapPath()` clause stood here until a mutant deleted it and the
		// suite stayed GREEN, which is what a dead fence looks like from the
		// outside. TestTheSitemapCannotBecomeANode is what keeps the two
		// names from colliding, and it is a fence that can fail.
		if !strings.HasSuffix(p, nodeExt) {
			return nil
		}
		u, err := r.uriOfNodePath(p)
		if err != nil {
			return fmt.Errorf("projecting %s: %w", p, err)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entries = append(entries, Entry{URI: u, Bytes: info.Size()})
		return nil
	})
	if err != nil {
		return Sitemap{}, err
	}
	// Sorted by the address, so the projection's order is a property of the
	// NAMES and not of the filesystem's readdir order — otherwise the
	// regenerate-and-compare check would fail on a tree nobody touched.
	sort.Slice(entries, func(i, j int) bool { return entries[i].URI.String() < entries[j].URI.String() })
	return Sitemap{entries: entries}, nil
}

// uriOfNodePath is Resolve run backwards, and it is the only place that
// inversion exists. It exists so that Project produces the SAME address the
// writer used rather than a second spelling assembled from path segments.
func (r Root) uriOfNodePath(p string) (URI, error) {
	rel, err := filepath.Rel(r.Memory(), p)
	if err != nil {
		return URI{}, err
	}
	rel = filepath.ToSlash(rel)
	if !strings.HasSuffix(rel, nodeExt) {
		return URI{}, fmt.Errorf("%w: %q is not a memory node", ErrMalformedURI, rel)
	}
	// The URI's own grammar does the rest: build the canonical text and parse
	// it, so a path that does not correspond to any addressable node is an
	// error here rather than an entry nobody can resolve.
	return ParseURI(schemeWord[SchemeMem] + "://" + r.id.String() + "/" + strings.TrimSuffix(rel, nodeExt))
}

// Render is the bytes sitemap.jsonl is expected to contain: one JSON object
// per line, in Project's order, each line newline-terminated.
//
// It is deterministic — no map iteration, no timestamp, no host — because a
// renderer that varied between two runs would make the projection rule fail
// over a tree nobody touched, and a check that cries wolf is a check that gets
// turned off.
func (s Sitemap) Render() []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	for _, e := range s.entries {
		// Encode writes the newline. An error here is unreachable: every
		// field is a string or an int64 and bytes.Buffer's Write never fails.
		_ = enc.Encode(e)
	}
	return b.Bytes()
}

// Matches is the memory design's projection rule as a predicate: the stored
// sitemap's bytes equal a fresh projection's. It returns the two byte slices on
// mismatch so a caller can print the diff rather than only the verdict.
//
// ⚠ A MISSING sitemap.jsonl OVER A NON-EMPTY TREE IS A MISMATCH, not an
// absence. That is the direction the projection rule's subject-probe column
// exists to protect: "a green over an empty tree is the failure this column
// exists for."
func (r Root) Matches() (ok bool, want, got []byte, err error) {
	sm, err := r.Project()
	if err != nil {
		return false, nil, nil, err
	}
	want = sm.Render()
	got, err = os.ReadFile(r.SitemapPath())
	if err != nil {
		if !os.IsNotExist(err) {
			return false, want, nil, err
		}
		got = nil
	}
	return bytes.Equal(want, got), want, got, nil
}
