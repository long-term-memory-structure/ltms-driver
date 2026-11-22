// Package owneronly creates the daemon's own files and directories under var/ with modes that only their owner, the
// account the daemon runs as, can use: directories 0700 and files 0600, set by a chmod after each creation, so the
// process umask can neither widen nor narrow them.
//
// ⛔ WHY NOTHING UNDER var/ IS FOR THE GROUP. var/ is <account>:<operator group> 0710, which lets the group reach an
// entry by name. Every command a member of the group runs (the terminal client's) reads the daemon through its HTTP
// API, not var/ (measured: each of the client's commands, run as a group member who is not the account, against a
// root whose var/ holds nothing the group can read). Before this package the writers asked for 0755 and 0644, so under
// the usual umask 022 the group read every node, the user's turns among them, the frozen transcripts and the
// workspace, with the daemon running or stopped (measured).
//
// It imports nothing internal, so every writer may use it.
package owneronly

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

const (
	// Dir is the mode of every directory the daemon creates under var/.
	Dir fs.FileMode = 0o700
	// File is the mode of every file the daemon creates under var/.
	File fs.FileMode = 0o600
)

// MkdirAll creates path and every missing parent, each with mode Dir exactly. A directory that already exists keeps
// its mode: what this package sets is what it creates.
func MkdirAll(path string) error {
	if fi, err := os.Stat(path); err == nil {
		if fi.IsDir() {
			return nil
		}
		return &fs.PathError{Op: "mkdir", Path: path, Err: syscall.ENOTDIR}
	}
	if parent := filepath.Dir(path); parent != path {
		if err := MkdirAll(parent); err != nil {
			return err
		}
	}
	if err := os.Mkdir(path, Dir); err != nil {
		// Another creator may have made it in between, as os.MkdirAll allows.
		if fi, lerr := os.Lstat(path); lerr == nil && fi.IsDir() {
			return nil
		}
		return err
	}
	return os.Chmod(path, Dir)
}

// WriteFile writes b to path, creating it or truncating it, with mode File exactly: the mode is set on the open file
// before the first byte is written, and a file that existed with another mode is brought to File.
func WriteFile(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, File)
	if err != nil {
		return err
	}
	if err := f.Chmod(File); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// OpenAppend opens path for appending, creating it if needed, with mode File exactly.
func OpenAppend(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, File)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(File); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// CreateExclusive creates path, which must not exist (O_EXCL: the error for an existing path matches fs.ErrExist),
// with mode File exactly.
func CreateExclusive(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, File)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(File); err != nil {
		f.Close()
		os.Remove(path)
		return nil, err
	}
	return f, nil
}
