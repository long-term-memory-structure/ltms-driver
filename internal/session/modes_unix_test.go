//go:build unix

package session

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/config"
)

// EVERYTHING THIS PACKAGE WRITES UNDER var/ IS ITS OWNER'S ALONE, WHATEVER THE UMASK: directories 0700 and files
// 0600, set after creation. The writers asked for 0755 and 0644, and under the usual umask 022 a member of the
// operator group read every node, transcript and workspace file (measured). Each case runs the writer under a umask
// that takes nothing (0) and one that takes the owner's write and every group and other bit (0277), then walks what
// it made. The umask is process-global: nothing in this package calls t.Parallel.
func ownerOnlyUnderUmasks(t *testing.T, write func(t *testing.T, dir string) (base string)) {
	t.Helper()
	for _, mask := range []int{0o000, 0o277} {
		dir := t.TempDir()
		var base string
		func() {
			prev := syscall.Umask(mask)
			defer syscall.Umask(prev) // restored even when write stops the test
			base = write(t, dir)
		}()
		n := 0
		_ = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				t.Errorf("umask %04o: walking %s: %v", mask, p, err)
				return nil
			}
			fi, err := os.Lstat(p)
			if err != nil {
				t.Errorf("umask %04o: %v", mask, err)
				return nil
			}
			want := fs.FileMode(0o600)
			if fi.IsDir() {
				want = 0o700
			}
			if got := fi.Mode().Perm(); got != want {
				t.Errorf("umask %04o: %s is %04o, want %04o", mask, p, got, want)
			}
			n++
			return nil
		})
		if n < 2 {
			t.Errorf("umask %04o: the walk under %s saw %d entries, so it measured nothing", mask, base, n)
		}
		// the temporary directory must stay removable whatever was made in it
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(p, 0o700)
			}
			return nil
		})
	}
}

func TestTheHandoffFilesAreWrittenOwnerOnly(t *testing.T) {
	ownerOnlyUnderUmasks(t, func(t *testing.T, dir string) string {
		base := filepath.Join(dir, "var")
		if err := os.Mkdir(base, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(base, 0o700); err != nil {
			t.Fatal(err)
		}
		e := &Engine{cfg: &config.Config{StoreDir: filepath.Join(base, "store"), Workspace: filepath.Join(base, "workspace")}}
		s := &Session{ID: "s-modes", Lineage: "L", Ordinal: 1}
		if _, err := e.writeHandoffFile(s, "## Goal\nthe test's\n", &HandoffInfo{Reason: "modes"}); err != nil {
			t.Fatalf("writeHandoffFile: %v", err)
		}
		if _, err := os.Stat(filepath.Join(base, "workspace", "handoffs", "window-01.md")); err != nil {
			t.Fatalf("the workspace copy was not written: %v", err)
		}
		return base
	})
}
