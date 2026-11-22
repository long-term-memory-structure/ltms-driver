//go:build unix

package owneronly

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// The umask is process-global: nothing in this package calls t.Parallel.
func withUmask(t *testing.T, mask int, f func()) {
	t.Helper()
	prev := syscall.Umask(mask)
	defer syscall.Umask(prev)
	f()
}

func mode(t *testing.T, p string) fs.FileMode {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// Under a umask that takes nothing (0) and one that takes the owner's write and every group and other bit (0277),
// every directory MkdirAll creates is 0700 and every file 0600, exactly.
func TestTheModesAreExactUnderAnyUmask(t *testing.T) {
	for _, mask := range []int{0o000, 0o277, 0o022, 0o077} {
		base := t.TempDir()
		var err error
		withUmask(t, mask, func() {
			if err = MkdirAll(filepath.Join(base, "a", "b", "c")); err != nil {
				return
			}
			if err = WriteFile(filepath.Join(base, "a", "b", "c", "f"), []byte("x")); err != nil {
				return
			}
			var g *os.File
			if g, err = OpenAppend(filepath.Join(base, "a", "log")); err != nil {
				return
			}
			g.Close()
			if g, err = CreateExclusive(filepath.Join(base, "a", "b", "once")); err != nil {
				return
			}
			g.Close()
		})
		if err != nil {
			t.Fatalf("umask %04o: %v", mask, err)
		}
		for _, d := range []string{"a", "a/b", "a/b/c"} {
			if m := mode(t, filepath.Join(base, d)); m != Dir {
				t.Errorf("umask %04o: %s is %04o, want %04o", mask, d, m, Dir)
			}
		}
		for _, f := range []string{"a/b/c/f", "a/log", "a/b/once"} {
			if m := mode(t, filepath.Join(base, f)); m != File {
				t.Errorf("umask %04o: %s is %04o, want %04o", mask, f, m, File)
			}
		}
	}
}

// What exists keeps its own mode when MkdirAll passes through it; a file written or appended to is brought to File.
func TestExistingDirectoriesKeepTheirModeAndFilesAreBroughtToFile(t *testing.T) {
	base := t.TempDir()
	keep := filepath.Join(base, "keep")
	if err := os.Mkdir(keep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(keep, 0o710); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAll(filepath.Join(keep, "new")); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, keep); m != 0o710 {
		t.Errorf("an existing directory was changed to %04o", m)
	}
	for _, write := range []func(string) error{
		func(p string) error { return WriteFile(p, []byte("y")) },
		func(p string) error {
			f, err := OpenAppend(p)
			if err == nil {
				f.Close()
			}
			return err
		},
	} {
		p := filepath.Join(base, "old")
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := write(p); err != nil {
			t.Fatal(err)
		}
		if m := mode(t, p); m != File {
			t.Errorf("a 0644 file written again is %04o, want %04o", m, File)
		}
		os.Remove(p)
	}
	if _, err := CreateExclusive(filepath.Join(keep, "new")); !errors.Is(err, fs.ErrExist) {
		t.Errorf("CreateExclusive over an existing path returned %v, want fs.ErrExist", err)
	}
}
