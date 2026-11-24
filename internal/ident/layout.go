package ident

import "path/filepath"

// This file is THE INSTALL ROOT'S ADDRESS, written once, and it is exported
// because that address now has TWO PARTIES.
//
// ★ Until the elevated installer existed, every path below was a private fact:
// one package opened these files and nothing else knew their names, so an
// unexported helper per file was the whole of the discipline. `cmd/driver-install`
// changes the shape of the problem rather than the size of it — it WRITES the
// record this package READS, and it CREATES the directory this package REFUSES
// TO START WITHOUT (see requireInstalledDir). Two parties addressing one file
// from opposite directions is exactly the case where a second spelling is not a
// duplicate string but a file one of them cannot find.
//
// ⛔ THE MODES ARE DELIBERATELY NOT HERE. `identity/` 0755, `install.json` 0644
// and `var/` 0710 are the INSTALLER's knowledge: this package requires var/ to
// EXIST and never asks what mode it has, so a mode constant here would be a
// value with one producer, one consumer and no reader in this package at all —
// a fact filed under the wrong owner. They live in cmd/driver-install.
//
// The unexported spellings elsewhere in this package are kept as ALIASES rather
// than renamed away. That is not timidity: prohibitions_test.go's forbidden
// list names installRecordPath, leasePath and recordSchema, and checks itself
// against declaredInPackage — a rename would turn three of its arms into
// searches for symbols that do not exist, which is the green-over-nothing this
// package's whole test file exists to prevent.

const (
	identityDirName   = "identity"
	installRecordName = "install.json"

	// ⚠⚠ THE ON-DISK NAME IS `var` AND IT WAS `run`, AND THE RENAME IS AN OPS
	// FACT RATHER THAN A TASTE. Everything under this directory PERSISTS —
	// lease.json, secrets.txt, workspace/ and store/, which is the append-only
	// DAG. Under the FHS `run/` means runtime state cleared at boot and `var/`
	// means variable data that persists, and the name is what a systemd
	// RuntimeDirectory=, a tmpfiles.d rule, a backup glob excluding */run/* or
	// an ops cleanup script reads BEFORE it acts. A directory named run/ that
	// holds the store is a name that invites its own deletion.
	mutableDirName = "var"
)

// IdentityDir is the IMMUTABLE HALF of the split root: root:root, and the
// substrate cannot create, unlink or rename inside it.
//
// ★ The DIRECTORY is the load-bearing part, not the file. Under POSIX, unlink
// and create are governed by write+execute on the directory rather than by the
// entry's own owner and mode, so a 0444 install.json inside a substrate-owned
// directory can be removed and rewritten with both of the naive checks green.
// That measurement is why this name is a directory rather than a prefix.
func IdentityDir(root string) string { return filepath.Join(root, identityDirName) }

// InstallRecordPath is identity/install.json — the ISSUED record.
//
// It derives from IdentityDir rather than joining three segments of its own, so
// the directory name is written down once and the file cannot end up beside the
// directory it is supposed to be inside.
func InstallRecordPath(root string) string {
	return filepath.Join(IdentityDir(root), installRecordName)
}

// MutableDir is the MUTABLE HALF: <account>:<operator-group> 0710, the only place
// the substrate's persistent state lives, and the ONE writable directory the
// installer creates.
//
// ★ THE SYMBOL NAMES THE GEOMETRY AND THE CONSTANT NAMES THE SPELLING, and they
// are decoupled on purpose. `var` speaks to the OPS READER in their own
// convention; `MutableDir` speaks to the code reader in this system's — the
// half of the split root the substrate owns, against IdentityDir's immutable
// half. It is deliberately NOT `VarDir`: the directory can be renamed again
// without a symbol rename, and the comment above this file's constant is then
// the only place the on-disk spelling is argued.
//
// ⛔ This package never creates it. Open refuses to start when it is absent
// (requireInstalledDir), because a directory this process created would be
// owned by this process — the fence built out of the material it is fencing.
// The elevated installer creates it; this function is how both of them agree on
// which directory that is.
func MutableDir(root string) string { return filepath.Join(root, mutableDirName) }

// LeasePath is var/lease.json and ClaimPath is var/uspcs.lock, the daemon's own files in the mutable half. They are
// exported for the start check that keeps store_dir and workspace from holding them (internal/config), and they are
// the values of the unexported spellings this package uses.
func LeasePath(root string) string { return leasePath(root) }

// ClaimPath: see LeasePath.
func ClaimPath(root string) string { return claimPath(root) }

// PrincipalIDSeparator is the separator in Principal.ID's POSIX form,
// "uid:gid" (the identity design).
//
// ★ It is exported for the same reason the paths are, and the cost of a second
// copy is sharper here than anywhere else in this file: the installer WRITES
// this string into the record and localVerdict compares the result BYTE FOR
// BYTE against the account database's answer. Two spellings that drifted would
// not produce a path error — they would produce StatusRevoked, which is a fatal
// start error issued in the AUTHORITY'S NAME over a verdict it never gave.
const PrincipalIDSeparator = ":"
