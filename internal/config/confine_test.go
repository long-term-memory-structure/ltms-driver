package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// THE FILES driver.json NAMES FOR THE DAEMON TO READ STAY INSIDE THE INSTALL ROOT. Measured before this check: a
// member of the operator group pointed system_prompt_file at var/secrets.txt (driver.json was 0664), and at its next
// start the daemon served the keys to every local user through GET /api/system and sent them to the provider; pointed
// at a file only the account could read, the same. The escapes below are the ones a path can take: "..", an absolute
// path, a symlink inside the root that points out, var/, and the secrets file by another name.

// confineRoot builds an install-root-shaped directory: identity/prompts/main.md, var/ (0700) with var/secrets.txt
// (0600, a dummy key), and, outside it, outside/outside.md and outside/outside-secrets.txt (0600).
func confineRoot(t *testing.T) (root, outside string) {
	t.Helper()
	base := t.TempDir()
	root, outside = filepath.Join(base, "root"), filepath.Join(base, "outside")
	for _, d := range []string{filepath.Join(root, "identity", "prompts"), filepath.Join(root, "var", "workspace"), outside} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for p, body := range map[string]string{
		filepath.Join(root, "identity", "prompts", "main.md"): "R5-INSTALLED-PROMPT\n",
		filepath.Join(root, "var", "secrets.txt"):             "deepseek: R5-KEY-MARKER-IN-ROOT\n",
		filepath.Join(root, "var", "workspace", "p.md"):       "R5-AGENT-WROTE-THIS\n",
		filepath.Join(outside, "outside.md"):                  "R5-OUTSIDE-PROMPT\n",
		filepath.Join(outside, "outside-secrets.txt"):         "deepseek: R5-KEY-MARKER-OUTSIDE\n",
	} {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root, outside
}

func writeDriverJSON(t *testing.T, root, prompt, secrets string) {
	t.Helper()
	body := fmt.Sprintf(`{"system_prompt_file": %q, "secrets_file": %q}`, prompt, secrets)
	if err := os.WriteFile(filepath.Join(root, "driver.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRefusesAPromptOrSecretsFileOutsideTheRoot(t *testing.T) {
	type tc struct {
		name, key       string
		prompt, secrets func(root, outside string) string
		setup           func(t *testing.T, root, outside string)
		says            []string
	}
	rel := func(root, p string) string { r, _ := filepath.Rel(root, p); return r }
	inPrompt := func(string, string) string { return "identity/prompts/main.md" }
	inSecrets := func(string, string) string { return "var/secrets.txt" }
	cases := []tc{
		{"system_prompt_file with ..", "system_prompt_file",
			func(root, outside string) string { return rel(root, filepath.Join(outside, "outside.md")) }, inSecrets, nil,
			[]string{"outside the install root"}},
		{"system_prompt_file absolute, outside", "system_prompt_file",
			func(_, outside string) string { return filepath.Join(outside, "outside.md") }, inSecrets, nil,
			[]string{"outside the install root"}},
		{"system_prompt_file a symlink inside the root pointing out", "system_prompt_file",
			func(string, string) string { return "identity/prompts/link.md" }, inSecrets,
			func(t *testing.T, root, outside string) {
				symlink(t, filepath.Join(outside, "outside.md"), filepath.Join(root, "identity", "prompts", "link.md"))
			}, []string{"outside the install root"}},
		{"system_prompt_file the secrets file in var/", "system_prompt_file",
			func(string, string) string { return "var/secrets.txt" }, inSecrets, nil, []string{"var/", "inside"}},
		{"system_prompt_file a file the agent can write in var/workspace", "system_prompt_file",
			func(string, string) string { return "var/workspace/p.md" }, inSecrets, nil, []string{"inside", "var/"}},
		{"system_prompt_file a hard link to the secrets file outside var/", "system_prompt_file",
			func(string, string) string { return "identity/prompts/hl.md" }, inSecrets,
			func(t *testing.T, root, _ string) {
				if err := os.Link(filepath.Join(root, "var", "secrets.txt"), filepath.Join(root, "identity", "prompts", "hl.md")); err != nil {
					t.Fatal(err)
				}
			}, []string{"is the secrets file"}},
		{"secrets_file absolute, outside", "secrets_file", inPrompt,
			func(_, outside string) string { return filepath.Join(outside, "outside-secrets.txt") }, nil,
			[]string{"outside the install root"}},
		{"secrets_file with ..", "secrets_file", inPrompt,
			func(root, outside string) string { return rel(root, filepath.Join(outside, "outside-secrets.txt")) }, nil,
			[]string{"outside the install root"}},
		{"secrets_file a symlink in var/ pointing out", "secrets_file", inPrompt,
			func(string, string) string { return "var/link-secrets.txt" },
			func(t *testing.T, root, outside string) {
				symlink(t, filepath.Join(outside, "outside-secrets.txt"), filepath.Join(root, "var", "link-secrets.txt"))
			}, []string{"outside the install root"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root, outside := confineRoot(t)
			if c.setup != nil {
				c.setup(t, root, outside)
			}
			prompt, secrets := c.prompt(root, outside), c.secrets(root, outside)
			writeDriverJSON(t, root, prompt, secrets)
			cfg, err := Load(root)
			if err == nil {
				got, _ := cfg.SystemPrompt()
				t.Fatalf("Load accepted %s (system_prompt_file %q, secrets_file %q); the prompt read %q, keys %v",
					c.key, prompt, secrets, got, cfg.Secrets)
			}
			value := prompt
			if c.key == "secrets_file" {
				value = secrets
			}
			for _, says := range append([]string{"driver.json " + c.key + " = " + fmt.Sprintf("%q", value), "next:",
				"sudoedit " + filepath.Join(root, "driver.json")}, c.says...) {
				if !strings.Contains(err.Error(), says) {
					t.Errorf("the refusal does not say %q: %v", says, err)
				}
			}
		})
	}
}

func TestLoadAcceptsFilesInsideTheRoot(t *testing.T) {
	root, _ := confineRoot(t)
	symlink(t, "main.md", filepath.Join(root, "identity", "prompts", "inside-link.md"))
	for _, prompt := range []string{"identity/prompts/main.md", "identity/prompts/inside-link.md",
		filepath.Join(root, "identity", "prompts", "main.md"), "identity/prompts/none.md"} {
		writeDriverJSON(t, root, prompt, "var/secrets.txt")
		cfg, err := Load(root)
		if err != nil {
			t.Errorf("system_prompt_file %q inside the root was refused: %v", prompt, err)
			continue
		}
		got, err := cfg.SystemPrompt()
		want := "R5-INSTALLED-PROMPT\n"
		if prompt == "identity/prompts/none.md" {
			want = ""
		}
		if err != nil || got != want {
			t.Errorf("system_prompt_file %q read %q, %v; want %q", prompt, got, err, want)
		}
		if cfg.Secrets["deepseek"] != "R5-KEY-MARKER-IN-ROOT" {
			t.Errorf("the secrets file inside the root was not read: %v", cfg.Secrets)
		}
	}
	// A secrets file that does not exist is not refused: the keys may come from the environment.
	writeDriverJSON(t, root, "identity/prompts/main.md", "var/no-such-secrets.txt")
	if _, err := Load(root); err != nil {
		t.Errorf("a secrets_file that does not exist was refused: %v", err)
	}
	// Empty values name no file at all: no prompt file (the engine's default prompt), and no secrets file.
	writeDriverJSON(t, root, "", "")
	cfg, err := Load(root)
	if err != nil {
		t.Fatalf("empty system_prompt_file and secrets_file were refused: %v", err)
	}
	if got, err := cfg.SystemPrompt(); got != "" || err != nil {
		t.Errorf("an empty system_prompt_file read %q, %v; want nothing", got, err)
	}
}

// THE CHECK RUNS AT EVERY READ. The daemon reads the base prompt again each time a window opens, so a symlink on its
// path changed after start must be refused at that read, not only at start.
func TestTheSystemPromptIsCheckedAgainAtEveryRead(t *testing.T) {
	root, outside := confineRoot(t)
	link := filepath.Join(root, "identity", "prompts", "swap.md")
	symlink(t, "main.md", link)
	writeDriverJSON(t, root, "identity/prompts/swap.md", "var/secrets.txt")
	cfg, err := Load(root)
	if err != nil {
		t.Fatalf("the start was refused: %v", err)
	}
	if got, err := cfg.SystemPrompt(); err != nil || got != "R5-INSTALLED-PROMPT\n" {
		t.Fatalf("the first read gave %q, %v", got, err)
	}
	for _, swap := range []struct{ name, target, says string }{
		{"to the secrets file, by a relative link", "../../var/secrets.txt", "inside"},
		{"out of the root, by an absolute link", filepath.Join(outside, "outside.md"), "outside the install root"},
	} {
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		symlink(t, swap.target, link)
		got, err := cfg.SystemPrompt()
		if err == nil || strings.Contains(got, "MARKER") || strings.Contains(got, "OUTSIDE") {
			t.Errorf("swapped %s: the read gave %q, %v; want a refusal and nothing read", swap.name, got, err)
			continue
		}
		if !strings.Contains(err.Error(), swap.says) || !strings.Contains(err.Error(), "system_prompt_file") {
			t.Errorf("swapped %s: the refusal does not say %q: %v", swap.name, swap.says, err)
		}
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(root, "var", "secrets.txt"), link); err != nil {
		t.Fatal(err)
	}
	if got, err := cfg.SystemPrompt(); err == nil || strings.Contains(got, "MARKER") {
		t.Errorf("swapped to a hard link of the secrets file: the read gave %q, %v; want a refusal", got, err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}
