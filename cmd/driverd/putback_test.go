package main

// THE SEAM ARMS PUT BACK WHAT THEY FOUND: THE MODE WITH THE CONTENT.
//
// DRIVERD_SEAM_ROOT may name the operator's own install root, where `make install` leaves driver.json
// root:<operator-group> 0664 so that the operator's group can edit it. Each arm that boots against an installed
// root replaces that file and puts it back. The replacement sets 0644 (the daemon must be able to read what cp
// made), and the put-back restored the content only (cp onto an existing file keeps that file's mode), so
// `make seam ROOT=<root>` left the operator's driver.json at 0644 and the group without write.
//
// The arms themselves need an installed root and passwordless sudo. This test drives the one helper they share
// over a root it owns, with asRoot running each command itself, so it needs neither and runs everywhere.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheConfigReplacementPutsBackWhatItFound(t *testing.T) {
	prev := asRoot
	asRoot = func(t *testing.T, args ...string) {
		t.Helper()
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	t.Cleanup(func() { asRoot = prev })

	root := t.TempDir()
	live := filepath.Join(root, "driver.json")
	found := "{\"model\": \"the operator's own\"}\n"
	if err := os.WriteFile(live, []byte(found), 0o600); err != nil {
		t.Fatal(err)
	}
	// The mode `make install` leaves, set apart from the write: WriteFile's mode passes through the umask.
	if err := os.Chmod(live, 0o664); err != nil {
		t.Fatal(err)
	}

	arms := "{\"model\": \"the arm's\"}\n"
	t.Run("an arm", func(t *testing.T) {
		replaceInstalledConfig(t, root, []byte(arms))
		got, err := os.ReadFile(live)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != arms {
			t.Errorf("during the arm driver.json is %q, want the arm's %q", got, arms)
		}
	})

	got, err := os.ReadFile(live)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != found {
		t.Errorf("after the arm driver.json is %q, want what was found, %q", got, found)
	}
	fi, err := os.Stat(live)
	if err != nil {
		t.Fatal(err)
	}
	if m := fi.Mode().Perm(); m != 0o664 {
		t.Errorf("after the arm driver.json is mode %04o, and it was found at 0664: the content was put back and "+
			"the mode was not, so the operator's group has lost write", m)
	}
}
