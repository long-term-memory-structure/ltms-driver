//go:build !unix

package ident

import "os"

// fileOwnerUID has no answer on a platform whose file information carries no
// owning uid. It returns false rather than a zero uid, and the caller turns
// that into a REFUSAL: a check that cannot measure must not report a pass.
// The symbol exists on every platform so that its absence can never be the
// silent reason a guard stopped guarding.
func fileOwnerUID(os.FileInfo) (uint32, bool) { return 0, false }
