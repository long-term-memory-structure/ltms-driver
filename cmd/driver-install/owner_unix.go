//go:build unix

package main

import (
	"fmt"
	"os"
	"syscall"
)

// statOwner reads the uid and gid the FILESYSTEM actually carries.
//
// It is build-tagged for the same reason internal/ident's ownership pair is:
// an owner is not on os.FileInfo, it is on the platform's stat struct, and a
// platform whose file information has no owner in it must SAY SO rather than
// answer with a zero. A uid of 0 returned by a stat that never ran would read
// as root:root — the exact value this installer is checking for.
func statOwner(fi os.FileInfo) (uid, gid int, err error) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return -1, -1, fmt.Errorf("the file information for this path carries no owner on this "+
			"platform (%T), so ownership cannot be MEASURED here and reporting it would be "+
			"reporting a check that never ran", fi.Sys())
	}
	return int(st.Uid), int(st.Gid), nil
}
