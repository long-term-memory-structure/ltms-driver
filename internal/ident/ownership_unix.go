//go:build unix

package ident

import (
	"os"
	"syscall"
)

// fileOwnerUID reads the owning uid out of the stat the kernel already
// returned. It is split out behind a build tag because it is the ONE
// platform-specific fact this package needs, and the tag is the standard
// library's own — this is conforming to the tree's build-tag layout rather
// than authoring a second one.
func fileOwnerUID(fi os.FileInfo) (uint32, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}
