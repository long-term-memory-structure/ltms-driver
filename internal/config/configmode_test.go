package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A driver.json ITS GROUP OR OTHER USERS CAN WRITE IS REFUSED. It decides what the daemon reads, where it listens and
// where the agent's file tools reach. Measured before this check: on a root an earlier build installed, driver.json
// stayed 0664, a member of the operator group set workspace to "var", and the daemon ran on it.
func TestADriverJSONOthersCanWriteIsRefused(t *testing.T) {
	for _, mode := range []os.FileMode{0o664, 0o646, 0o660, 0o622, 0o666, 0o620, 0o602} {
		t.Run(fmt.Sprintf("%04o", uint32(mode)), func(t *testing.T) {
			root := t.TempDir()
			p := filepath.Join(root, "driver.json")
			if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(p, mode); err != nil {
				t.Fatal(err)
			}
			_, err := Load(root)
			if err == nil {
				t.Fatalf("Load accepted a driver.json with mode %04o", uint32(mode))
			}
			for _, says := range []string{p, fmt.Sprintf("has mode %04o", uint32(mode)), "can write it",
				"next: sudo chmod 644 " + p, "driverd -root " + root} {
				if !strings.Contains(err.Error(), says) {
					t.Errorf("the refusal does not say %q: %v", says, err)
				}
			}
		})
	}
	for _, mode := range []os.FileMode{0o644, 0o640, 0o604, 0o600, 0o444, 0o400} {
		t.Run(fmt.Sprintf("%04o accepted", uint32(mode)), func(t *testing.T) {
			root := t.TempDir()
			p := filepath.Join(root, "driver.json")
			if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(p, mode); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(root); err != nil {
				t.Errorf("Load refused a driver.json with mode %04o: %v", uint32(mode), err)
			}
		})
	}
}

// THE MODE IS READ FROM THE FILE THAT WAS OPENED. A driver.json that is a symlink to a group-writable file is judged
// by that file's mode, not the link's.
func TestTheConfigModeIsTheOpenedFiles(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "real.json")
	if err := os.WriteFile(target, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o664); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "driver.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "has mode 0664") {
		t.Fatalf("Load through a symlink to a 0664 file: %v", err)
	}
}
