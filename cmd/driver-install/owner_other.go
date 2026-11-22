//go:build !unix

package main

import (
	"fmt"
	"os"
	"runtime"
)

// statOwner has no implementation off unix, and it REFUSES rather than
// returning a plausible pair.
//
// This installer builds the POSIX split root: uid:gid ownership, 0710 traversal
// without listing, and root:root on the immutable half. Windows's authority is
// the SAM and its principal id is a SID, which resolveAccount already refuses
// because strconv.Atoi cannot take one. This sibling exists so the refusal has
// a NAME on every platform rather than a missing symbol, and so the pair cannot
// silently become a single file — the same device as internal/ident's
// ownership_unix.go / ownership_other.go.
func statOwner(fi os.FileInfo) (uid, gid int, err error) {
	return -1, -1, fmt.Errorf("ownership cannot be read back on %s: this installer builds the "+
		"POSIX split root, whose owners are uid:gid pairs. The %s track is the AD authority's, "+
		"and it is not built yet", runtime.GOOS, runtime.GOOS)
}
