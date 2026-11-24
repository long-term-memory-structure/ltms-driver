package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// NEITHER store_dir NOR THE WORKSPACE MAY BE var/ ITSELF OR HOLD THE DAEMON'S OWN FILES. The agent's file tools reach
// everything in the workspace, and every local user can drive the agent through the API. Measured before this check:
// workspace set to "var" started the daemon, and a user in no group of the install had the agent read the secrets
// file, the lease and the claim file; their content reached that user through GET /api/log and GET /api/transcript.

// installedLooking builds a root whose var/ holds a secrets file, a lease and a claim file, as a running daemon's root
// holds them, and returns the root.
func installedLooking(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	mutable := ident.MutableDir(root)
	if err := os.MkdirAll(mutable, 0o710); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{filepath.Join(mutable, "secrets.txt"), ident.LeasePath(root), ident.ClaimPath(root)} {
		if err := os.WriteFile(f, []byte("deepseek: sk-test-not-a-key\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func loadWith(t *testing.T, root, body string) *Config {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "driver.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cfg
}

func TestStoreAndWorkspaceMayNotHoldTheDaemonsOwnFiles(t *testing.T) {
	cases := []struct {
		name, body string
		setup      func(t *testing.T, root string)
		key, says  string // "" = accepted
	}{
		{"the installed defaults", `{"secrets_file": "var/secrets.txt", "store_dir": "var/store", "workspace": "var/workspace"}`,
			nil, "", ""},
		{"a new directory under var/ for each", `{"secrets_file": "var/secrets.txt", "store_dir": "var/s2", "workspace": "var/w2"}`,
			nil, "", ""},
		{"workspace var/ itself", `{"secrets_file": "var/secrets.txt", "workspace": "var"}`, nil, "workspace", "is var/ itself"},
		{"workspace var/ with a trailing slash", `{"secrets_file": "var/secrets.txt", "workspace": "var/"}`, nil, "workspace", "is var/ itself"},
		{"workspace var/ by an absolute path", ``, nil, "workspace", "is var/ itself"},
		{"store_dir var/ itself", `{"secrets_file": "var/secrets.txt", "store_dir": "var"}`, nil, "store_dir", "is var/ itself"},
		{"workspace a symlink to var/", `{"secrets_file": "var/secrets.txt", "workspace": "var/link"}`,
			func(t *testing.T, root string) {
				if err := os.Symlink(".", filepath.Join(ident.MutableDir(root), "link")); err != nil {
					t.Fatal(err)
				}
			}, "workspace", "is var/ itself"},
		{"store_dir a symlink to var/", `{"secrets_file": "var/secrets.txt", "store_dir": "var/link"}`,
			func(t *testing.T, root string) {
				if err := os.Symlink(".", filepath.Join(ident.MutableDir(root), "link")); err != nil {
					t.Fatal(err)
				}
			}, "store_dir", "is var/ itself"},
		{"workspace holding the secrets file", `{"secrets_file": "var/ws/keys.txt", "workspace": "var/ws"}`,
			func(t *testing.T, root string) {
				d := filepath.Join(ident.MutableDir(root), "ws")
				if err := os.MkdirAll(d, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(d, "keys.txt"), []byte("deepseek: sk-test\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}, "workspace", `holds the secrets file (secrets_file = "var/ws/keys.txt")`},
		{"store_dir holding the secrets file through a symlink", `{"secrets_file": "var/keys/k.txt", "store_dir": "var/st"}`,
			func(t *testing.T, root string) {
				m := ident.MutableDir(root)
				if err := os.MkdirAll(filepath.Join(m, "st"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(m, "st", "k.txt"), []byte("deepseek: sk-test\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("st", filepath.Join(m, "keys")); err != nil {
					t.Fatal(err)
				}
			}, "store_dir", "holds the secrets file"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := installedLooking(t)
			if tc.setup != nil {
				tc.setup(t, root)
			}
			body := tc.body
			if body == "" {
				body = `{"secrets_file": "var/secrets.txt", "workspace": "` + ident.MutableDir(root) + `"}`
			}
			cfg := loadWith(t, root, body)
			err := cfg.CheckStoreAndWorkspace()
			if tc.key == "" {
				if err != nil {
					t.Fatalf("refused %s: %v", body, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("accepted %s, whose %s %s", body, tc.key, tc.says)
			}
			for _, says := range []string{"driver.json " + tc.key + " = ", tc.says, "next: set \"" + tc.key + "\" to ",
				"sudoedit " + filepath.Join(root, "driver.json")} {
				if !strings.Contains(err.Error(), says) {
					t.Errorf("the refusal does not say %q: %v", says, err)
				}
			}
			if tc.says == "is var/ itself" {
				for _, f := range []string{"the lease " + ident.LeasePath(cfg.Root), "the claim file " + ident.ClaimPath(cfg.Root)} {
					real := f
					if r, err := filepath.EvalSymlinks(cfg.Root); err == nil {
						real = strings.Replace(f, cfg.Root, r, 1)
					}
					if !strings.Contains(err.Error(), real) {
						t.Errorf("the refusal of var/ itself does not name %q: %v", real, err)
					}
				}
			}
		})
	}
}
