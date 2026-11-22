package ident

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Claim is the singleton claim on an install root: exactly one live substrate
// per root, and the claim is how that is enforced rather than asserted.
type Claim interface {
	Holder() (install UUID, pid int, since time.Time)
	Release() error
}

// claimPath is the ONE place var/uspcs.lock's location is spelled.
func claimPath(root string) string { return filepath.Join(MutableDir(root), "uspcs.lock") }

// claimHolder is what the lock file carries. It is DIAGNOSTIC: it exists so a
// refusal can name who is holding the root, not so anything can decide whether
// that holder is still alive.
//
// ⛔ THE PID HERE IS NOT CONSULTED BY ANY DECISION. PIDs are recycled, so a
// stale pid names a different process WITH CONFIDENCE — reading this field and
// concluding "that process is gone, take the lock" is the same mistake as
// treating a pid as an identity, and it would break the singleton exactly when
// it matters. The exclusive create is the decision; this file is the message.
type claimHolder struct {
	InstallID UUID      `json:"install_id"`
	PID       int       `json:"pid"`
	Since     time.Time `json:"since"`
}

// fileClaim is the Claim held for the process lifetime.
type fileClaim struct {
	path     string
	holder   claimHolder
	released bool
}

// Holder names the process that owns this root.
func (c *fileClaim) Holder() (UUID, int, time.Time) {
	return c.holder.InstallID, c.holder.PID, c.holder.Since
}

// Release gives the root up. A second Release is an ERROR and not a no-op: a
// caller releasing a claim it does not hold has lost track of who holds the
// root, and a silent success there would hide that at the one moment it is
// still cheap to see.
func (c *fileClaim) Release() error {
	if c.released {
		return fmt.Errorf("%w: %s was already released by this process", ErrClaimNotHeld, c.path)
	}
	c.released = true
	if err := os.Remove(c.path); err != nil {
		return fmt.Errorf("%w: removing %s: %v", ErrClaimNotHeld, c.path, err)
	}
	return nil
}

// takeClaim takes the singleton claim on root, by EXCLUSIVE CREATE.
//
// The failure is loud and it is the correct direction: if the file exists, this
// call fails and names the recorded holder. It does not inspect that holder to
// decide whether to proceed, and it does not remove the file. A crashed
// substrate therefore leaves a claim that a human clears, which is the safe
// half of the trade — the unsafe half is two substrates writing one store.
//
// ⚠ THE flock HALF OF THE SPECIFIED MECHANISM IS NOT BUILT HERE, deliberately.
// "flock + O_EXCL" is the specified claim, and flock is what would release the
// claim automatically at process exit. syscall.Flock has no Windows definition,
// the build-tag layout for this tree is owned elsewhere and is to be conformed
// to rather than invented twice, and O_EXCL alone fails closed. The cost is
// recorded where it belongs: a stale lock blocks a restart until it is removed.
func takeClaim(root string, install UUID) (*fileClaim, error) {
	path := claimPath(root)
	h := claimHolder{InstallID: install, PID: os.Getpid(), Since: time.Now()}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("%w: %s exists: %s", ErrClaimHeld, path, describeHolder(path))
		}
		return nil, fmt.Errorf("%w: creating %s: %v", ErrClaimHeld, path, err)
	}
	// 0600 exactly, whatever the umask took from the request above (ident imports nothing internal, so this is
	// internal/owneronly's rule written out here).
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		os.Remove(path)
		return nil, fmt.Errorf("%w: setting the mode of %s: %v", ErrClaimHeld, path, err)
	}

	b, err := json.Marshal(h)
	if err != nil {
		f.Close()
		os.Remove(path)
		return nil, fmt.Errorf("%w: encoding the holder for %s: %v", ErrClaimHeld, path, err)
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		os.Remove(path)
		return nil, fmt.Errorf("%w: writing %s: %v", ErrClaimHeld, path, err)
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return nil, fmt.Errorf("%w: closing %s: %v", ErrClaimHeld, path, err)
	}
	return &fileClaim{path: path, holder: h}, nil
}

// describeHolder renders the existing claim for the refusal message. It is
// best-effort BY DESIGN: an unreadable or unparseable lock file still refuses
// the claim, and says so, rather than being treated as absent.
func describeHolder(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "the holder could not be read: " + err.Error()
	}
	var h claimHolder
	if err := json.Unmarshal(b, &h); err != nil {
		return "the holder could not be parsed: " + err.Error()
	}
	return fmt.Sprintf("install %s, pid %d, since %s", h.InstallID, h.PID, h.Since.Format(time.RFC3339))
}
