package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeSecrets writes a dummy key file with exactly mode (chmod after the write, so the test's umask cannot change it).
func writeSecrets(t *testing.T, dir string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(dir, "secrets.txt")
	if err := os.WriteFile(p, []byte("deepseek: not-a-real-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return p
}

// THE SECRETS FILE IS ITS OWNER'S ALONE, OR IT IS NOT READ. Measured before this check: a var/secrets.txt made by
// hand under umask 022 was 0644, the daemon started with it, and a member of the operator group read the keys.
func TestASecretsFileOthersCanOpenIsRefused(t *testing.T) {
	for _, mode := range []os.FileMode{0o644, 0o640, 0o604, 0o660, 0o606, 0o610, 0o601, 0o666, 0o777} {
		t.Run(fmt.Sprintf("%04o", uint32(mode)), func(t *testing.T) {
			p := writeSecrets(t, t.TempDir(), mode)
			keys, err := LoadSecrets(p)
			if err == nil {
				t.Fatalf("a secrets file of mode %04o was read (%d keys): its group or other users can open it", uint32(mode), len(keys))
			}
			for _, says := range []string{p, fmt.Sprintf("mode %04o", uint32(mode)), "next: chmod 600 " + p} {
				if !strings.Contains(err.Error(), says) {
					t.Errorf("the refusal does not say %q: %v", says, err)
				}
			}
		})
	}
}

func TestASecretsFileOnlyItsOwnerCanOpenIsRead(t *testing.T) {
	for _, mode := range []os.FileMode{0o600, 0o400} {
		p := writeSecrets(t, t.TempDir(), mode)
		keys, err := LoadSecrets(p)
		if err != nil {
			t.Errorf("a secrets file of mode %04o was refused: %v", uint32(mode), err)
		}
		if keys["deepseek"] != "not-a-real-key" {
			t.Errorf("mode %04o: the key was not read: %v", uint32(mode), keys)
		}
	}
}

// Keys from the environment with no file are unaffected: no file is not an error.
func TestNoSecretsFileLeavesTheEnvironmentsKeys(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", "env-not-a-real-key")
	keys, err := LoadSecrets(filepath.Join(t.TempDir(), "secrets.txt"))
	if err != nil {
		t.Fatalf("no secrets file was an error: %v", err)
	}
	if keys["deepseek"] != "env-not-a-real-key" {
		t.Errorf("the environment's key was not taken: %v", keys)
	}
}

// Load reads the secrets file driver.json names, so a refused file stops Load, before anything uses a key.
func TestLoadStopsOnASecretsFileOthersCanOpen(t *testing.T) {
	root := writeConfig(t, `{"secrets_file": "secrets.txt"}`)
	p := writeSecrets(t, root, 0o644)
	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "chmod 600 "+p) {
		t.Errorf("Load over a 0644 secrets file returned %v, want the refusal naming chmod 600 %s", err, p)
	}
}
