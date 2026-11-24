package memory

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/owneronly"
)

// The modes: internal/owneronly's, directories 0700 and files 0600, as for
// everything the daemon writes under var/, set after creation so the umask
// cannot change them (they were 0755 and 0644, and under umask 022 the operator
// group read every transcript). They are NOT the identity roots' modes —
// identity/ 0755 root:root and var/ 0710 are the installer's knowledge and live
// in cmd/driver-install. These two have a reader here: the writers below.
const (
	dirMode  fs.FileMode = owneronly.Dir
	fileMode fs.FileMode = owneronly.File
)

// CreateTranscript creates the transcript file for one session-day and
// REFUSES a path that already exists.
//
// ★ THIS IS THE MEMORY DESIGN'S WRITE-ONCE RULE, and the mechanism is
// O_CREATE|O_EXCL — one syscall, no stat-then-open window, so two processes
// racing to create one transcript produce one file and one ErrExists rather
// than two writers on one body.
//
// ⚠ AND HERE IS THE HONEST SCOPE OF THE FENCE, because that rule is worded more
// broadly than any code in this package can deliver. O_EXCL fences the
// CREATION of the address: the second Create of one transcript is an error.
// It does NOT fence writes through a handle already held — the returned *os.File
// is how a session appends its turns while it is live, and it must be. So:
//
//	"a txt:// body is never rewritten" is enforced here against a SECOND
//	WRITER and is NOT enforced against the FIRST writer's own handle.
//
// The remaining half is re-hashing every transcript against its
// dag.TypeTranscript seal, at live stage, in a package that is allowed to read
// the DAG: seal.Verify does it, and the command meant to run it,
// `driver memory verify`, is not built. Stating this rather than letting the
// O_EXCL stand for the whole claim is the difference between a fence and a
// promise.
//
// The caller closes the file.
func (r Root) CreateTranscript(day time.Time, session string) (*os.File, error) {
	p, err := r.TranscriptPath(day, session)
	if err != nil {
		return nil, err
	}
	if err := owneronly.MkdirAll(filepath.Dir(p)); err != nil {
		return nil, err
	}
	f, err := owneronly.CreateExclusive(p)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("%w: %s", ErrExists, p)
		}
		return nil, err
	}
	return f, nil
}

// WriteNode writes one memory node's body at its address and REFUSES a path
// that already exists.
//
// ★ THE REFUSAL IS THE MEMORY DESIGN'S NO-DELETION RULE, not a safety belt.
// The additive-only requirement reads "monotonically rising additive only",
// and a node removed or overwritten to remove its content also removes the
// record that a decision was made — after which the next consolidation
// re-derives it from the transcript and writes it back, so the deletion did
// not even hold. A node is SUPERSEDED: the writer authors a NEW node whose
// front matter names this one, and the supersession is itself in the
// append-only log.
//
// ⛔ IT DOES NOT DECIDE WHAT THE BODY SAYS. body arrives from the caller and is
// written unexamined. No summarisation, no compaction, no selection of what is
// worth remembering: that judgement is the substrate's own, and this package
// refuses it. This function's whole judgement is about the ADDRESS.
//
// It returns the path written.
func (r Root) WriteNode(day time.Time, session string, ord int, slug string, body []byte) (string, error) {
	p, err := r.NodePath(day, session, ord, slug)
	if err != nil {
		return "", err
	}
	if err := owneronly.MkdirAll(filepath.Dir(p)); err != nil {
		return "", err
	}
	f, err := owneronly.CreateExclusive(p)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("%w: %s", ErrExists, p)
		}
		return "", err
	}
	if _, err := f.Write(body); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return p, nil
}

// WriteSitemap writes the projection to memory/sitemap.jsonl, replacing what
// is there.
//
// ⚠ IT IS THE ONE WRITER IN THIS PACKAGE THAT OVERWRITES, AND THE ASYMMETRY IS
// THE POINT. A memory node and a transcript are AUTHORED, so a second write to
// one address is two authors on one name and is refused. The sitemap is
// AUTHORED BY NOBODY — it is a projection of the tree, and the memory design's
// rule is that nothing may be authored twice, not that nothing may be written
// twice. Refusing to overwrite it would freeze the index against the tree it
// describes, which is the stale-index failure the whole design is arranged to
// prevent.
//
// It writes through a temporary file in the same directory and renames, so a
// reader never sees a half-written index, and it takes the bytes from Render
// so the file and Matches's comparison cannot be produced by two different
// code paths.
func (r Root) WriteSitemap(s Sitemap) (string, error) {
	p := r.SitemapPath()
	if err := owneronly.MkdirAll(filepath.Dir(p)); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), sitemapName+".tmp")
	if err != nil {
		return "", err
	}
	name := tmp.Name()
	defer os.Remove(name) // no-op after a successful rename
	if _, err := tmp.Write(s.Render()); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(name, fileMode); err != nil {
		return "", err
	}
	if err := os.Rename(name, p); err != nil {
		return "", err
	}
	return p, nil
}
