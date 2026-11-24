package main

// THE SEAM ARMS PUT BACK WHAT THEY FOUND: THE MODE WITH THE CONTENT.
//
// DRIVERD_SEAM_ROOT may name the operator's own install root, where `make install` leaves driver.json
// root:<operator-group> 0644 (it used to leave 0664, and an operator may give it another mode). Each arm that boots
// against an installed root replaces that file and puts it back. The replacement sets 0644 (the daemon must be able
// to read what cp made), and the put-back restored the content only (cp onto an existing file keeps that file's
// mode), so `make seam ROOT=<root>` left a 0664 driver.json at 0644. The test starts from 0664, a mode the
// replacement does not set, so a put-back of the content alone shows.
//
// The arms themselves need an installed root and passwordless sudo. This test drives the one helper they share
// over a root it owns, with asRoot running each command itself, so it needs neither and runs everywhere.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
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
	// A mode the replacement does not set (the one `make install` used to leave), set apart from the write:
	// WriteFile's mode passes through the umask.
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
			"the mode was not, so the arm changed the mode the operator had", m)
	}
}

// THE ARMS NEVER WRITE THE OPERATOR'S SECRETS FILE.
//
// installSubstrateConfig used to write the arm's fake key into <root>/var/secrets.txt, which on the operator's own
// root (DRIVERD_SEAM_ROOT, `make seam ROOT=<root>`) is the file holding the operator's API keys, and nothing put it
// back: after make seam the operator's keys were gone. Measured in a throwaway container: var/secrets.txt went from
// the planted operator key (45 bytes) to the arm's key (36 bytes).
func TestTheArmsNeverWriteTheOperatorsSecretsFile(t *testing.T) {
	prev := asRoot
	asRoot = func(t *testing.T, args ...string) {
		t.Helper()
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	t.Cleanup(func() { asRoot = prev })

	root := t.TempDir()
	if err := os.MkdirAll(ident.MutableDir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "driver.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	operators := filepath.Join(ident.MutableDir(root), "secrets.txt")
	keys := "deepseek: the operator's own key\n"
	if err := os.WriteFile(operators, []byte(keys), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadDir(ident.MutableDir(root))
	if err != nil {
		t.Fatal(err)
	}

	t.Run("an arm", func(t *testing.T) {
		installSubstrateConfig(t, root, identityBlock{principalName: "seam", issuer: "local", leaseTTL: "12h"})
		if got, _ := os.ReadFile(operators); string(got) != keys {
			t.Errorf("during the arm the operator's %s holds %q, want the operator's keys untouched", operators, got)
		}
		var cfg struct {
			SecretsFile string `json:"secrets_file"`
		}
		readJSON(t, filepath.Join(root, "driver.json"), &cfg)
		b, err := os.ReadFile(filepath.Join(root, cfg.SecretsFile))
		if err != nil || string(b) != seamSecret {
			t.Errorf("the arm's driver.json names secrets_file %q, which holds %q (%v), want the arm's key",
				cfg.SecretsFile, b, err)
		}
	})

	if got, _ := os.ReadFile(operators); string(got) != keys {
		t.Errorf("after the arm the operator's %s holds %q, want the operator's keys %q: the arm wrote over them",
			operators, got, keys)
	}
	after, err := os.ReadDir(ident.MutableDir(root))
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Errorf("var/ held %d entries before the arm and %d after: the arm left a file behind", len(before), len(after))
	}
}
