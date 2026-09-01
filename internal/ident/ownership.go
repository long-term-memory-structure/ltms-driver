package ident

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// VerifyOwnedBySameAuthority reports whether a file the substrate is about to
// TRUST was placed there by the authority that issued this substrate's
// principal, rather than by the substrate itself.
//
// ★ ONE FUNCTION, ONE HOME, ONE SIGNATURE, and it takes a PATH. That is not a
// style choice: the caller is internal/config, on the disposition override it
// is asked to load, and a Principal-typed parameter there would give
// internal/config an internal import and turn its leaf claim false. The path
// crosses instead of the type.
//
// The rule it enforces is the one this system states everywhere else in a
// different register: a set the substrate can widen is a set the substrate
// ISSUED. A disposition file the substrate can write is a disposition the
// substrate wrote, and asking it to check its own homework is not a check.
//
// Refused, each as a named path:
//
//   - the path is absent, is a symlink, or is not a regular file. A symlink is
//     a REPLACEMENT mechanism: the target's mode says nothing about who may
//     re-point the link.
//   - the file is owned by the substrate's own uid.
//   - the file is writable by group or by other.
//   - the PARENT DIRECTORY is owned by the substrate, or is group- or
//     world-writable. This arm is the one that is easy to leave out and it is
//     load-bearing: a file the substrate cannot write is still replaceable if
//     it can rename the directory the file sits in.
//
// ⚠ IT REFUSES RATHER THAN PASSES WHERE IT CANNOT MEASURE. On the AD track the
// principal's id is a SID and not a uid, and on a platform whose file
// information carries no owner, the comparison has no basis at all — both
// return ErrOwnershipUnverifiable. A check that returned nil there would be
// reporting a verification it never performed, over exactly the file it exists
// to guard.
func VerifyOwnedBySameAuthority(path string, p Principal) error {
	uid, err := substrateUID(p)
	if err != nil {
		return err
	}

	fi, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("%w: %s: %v", ErrNotOwnedBySameAuthority, path, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s is a symlink. The mode of what it points at says nothing "+
			"about who may re-point it", ErrNotOwnedBySameAuthority, path)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%w: %s is not a regular file (mode %v)",
			ErrNotOwnedBySameAuthority, path, fi.Mode())
	}
	if err := notTheSubstrates(path, fi, uid); err != nil {
		return err
	}

	dir := filepath.Dir(path)
	di, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("%w: %s, the directory holding %s: %v",
			ErrNotOwnedBySameAuthority, dir, path, err)
	}
	if err := notTheSubstrates(dir, di, uid); err != nil {
		return fmt.Errorf("%w — and the DIRECTORY owner is the load-bearing half: a file this "+
			"process cannot write is still replaceable if it can rename the directory", err)
	}
	return nil
}

// notTheSubstrates is the owner-and-mode arm, applied to a file and to the
// directory holding it by the same rule, because both are ways to replace the
// content.
func notTheSubstrates(name string, fi os.FileInfo, uid uint32) error {
	owner, ok := fileOwnerUID(fi)
	if !ok {
		return fmt.Errorf("%w: %s: this platform's file information carries no owner, so "+
			"\"issued by the same authority\" cannot be measured here", ErrOwnershipUnverifiable, name)
	}
	if owner == uid {
		return fmt.Errorf("%w: %s is owned by uid %d, which is the account this substrate runs "+
			"as. A file the substrate owns is a file the substrate issued",
			ErrNotOwnedBySameAuthority, name, owner)
	}
	if perm := fi.Mode().Perm(); perm&0o022 != 0 {
		return fmt.Errorf("%w: %s is mode %04o: writable beyond its owner, so its content is not "+
			"the owner's assertion", ErrNotOwnedBySameAuthority, name, perm)
	}
	return nil
}

// substrateUID reads the uid out of the principal's id.
//
// ⚠ The POSIX form is "uid:gid" and the Windows/AD form is a SID. Only the
// first can be compared against a file owner, so the AD track is refused here
// rather than compared against something that is not a uid.
func substrateUID(p Principal) (uint32, error) {
	switch p.Authority {
	case AuthorityLocal:
	case AuthorityAD:
		return 0, fmt.Errorf("%w: the principal's id on the AD track is a SID and a file's owner "+
			"is a uid; there is nothing to compare", ErrOwnershipUnverifiable)
	default:
		return 0, fmt.Errorf("%w: the principal carries no authority, so there is no authority "+
			"to be the same as", ErrOwnershipUnverifiable)
	}

	field, _, found := strings.Cut(p.ID, ":")
	if !found {
		return 0, fmt.Errorf("%w: the principal's id is %q and the POSIX form is \"uid:gid\"",
			ErrOwnershipUnverifiable, p.ID)
	}
	n, err := strconv.ParseUint(field, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("%w: the principal's id is %q and %q is not a uid",
			ErrOwnershipUnverifiable, p.ID, field)
	}
	return uint32(n), nil
}
