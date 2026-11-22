//go:build unix

package ident

import (
	"os"
	"syscall"
	"testing"
)

// The claim file is 0600 exactly whatever the umask: the open asks 0600 and the umask can only take bits from that
// request (under 0277 the file came out 0400), so the mode is set on the open file afterwards. The umask is
// process-global: nothing in this package calls t.Parallel.
func TestTheClaimFileIsOwnerOnlyUnderAnyUmask(t *testing.T) {
	for _, mask := range []int{0o000, 0o277} {
		root := newRoot(t, testRecord(t))
		var claim Claim
		var err error
		func() {
			prev := syscall.Umask(mask)
			defer syscall.Umask(prev)
			_, claim, err = Open(root, testExpectation(), agreeingIssuer(StatusValid))
		}()
		if err != nil {
			t.Fatalf("umask %04o: Open: %v", mask, err)
		}
		fi, serr := os.Stat(claimPath(root))
		if serr != nil {
			t.Fatalf("umask %04o: stat the claim file: %v", mask, serr)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Errorf("umask %04o: the claim file is mode %04o, want 0600", mask, perm)
		}
		if err := claim.Release(); err != nil {
			t.Fatalf("umask %04o: Release: %v", mask, err)
		}
	}
}
