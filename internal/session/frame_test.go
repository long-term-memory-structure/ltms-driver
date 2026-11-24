package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/config"
)

// The frame — the base system prompt — used to be read once per PROCESS. Nothing
// about that is visible in ordinary use, because the composed system prompt changes
// every window anyway (it carries the window number and the predecessor's handoff).
// What it made impossible is varying the STANDING instructions across the windows of
// one lineage, which is exactly what an experiment on resident-versus-rotating rules
// has to do. It was found at S181 by an independent verifier, whose capture-level
// rotation check read GREEN while the lineage trace said the rotation could not have
// occurred: three distinct prompts in a fixture that one process could not produce.
//
// These tests assert the fix at the level the defect lived at.

func engineWithPromptFile(t *testing.T, contents string) (*Engine, string) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "prompt.md")
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Root: root, SystemPromptFile: "prompt.md"}
	return &Engine{cfg: cfg, base: contents, Bus: NewBus()}, path
}

func TestBaseIsRereadSoAFrameCanRotateWithinOneLineage(t *testing.T) {
	e, path := engineWithPromptFile(t, "RULES: alpha")
	first := e.composeSystem("", 1)
	if !strings.Contains(first, "alpha") {
		t.Fatalf("window 1 did not carry the first frame: %q", first)
	}

	// the operator rewrites the frame between windows — the rotating arm's whole move
	if err := os.WriteFile(path, []byte("RULES: beta"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.refreshBase()
	second := e.composeSystem("", 2)

	if !strings.Contains(second, "beta") {
		t.Errorf("window 2 did not pick up the rewritten frame: %q", second)
	}
	if strings.Contains(second, "alpha") {
		t.Errorf("window 2 still carries the old frame: %q", second)
	}
	if first == second {
		t.Error("two windows of one lineage produced an identical frame — this is the " +
			"exact condition that made the rotating arm impossible")
	}
	// and the ordinal line must still be there: rotation must not cost the lineage
	// its window numbering, which is what a daemon restart would have cost.
	if !strings.Contains(second, "window #2") {
		t.Errorf("ordinal lost from the composed prompt: %q", second)
	}
}

func TestRefreshBaseLeavesTheStandingPromptWhenTheFileGoesBad(t *testing.T) {
	// Blanking an agent's standing instructions because a file was briefly unreadable
	// is a worse failure than serving a stale one, and it would be silent.
	for _, tc := range []struct {
		name   string
		mutate func(path string) error
	}{
		{"empty file", func(p string) error { return os.WriteFile(p, []byte("   \n"), 0o644) }},
		{"deleted file", func(p string) error { return os.Remove(p) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, path := engineWithPromptFile(t, "RULES: alpha")
			if err := tc.mutate(path); err != nil {
				t.Fatal(err)
			}
			e.refreshBase()
			if !strings.Contains(e.composeSystem("", 1), "alpha") {
				t.Error("the standing frame was dropped; a bad read must leave it standing")
			}
		})
	}
}

// A prompt file changed after start to lead out of the install root (here, replaced by a symlink to a file outside it)
// is refused at the read a window opening makes: the standing frame stays, nothing of the outside file is taken, and
// the refusal is published on the event stream rather than passing in silence.
func TestRefreshBaseRefusesAPromptThatNowLeadsOutOfTheRoot(t *testing.T) {
	e, path := engineWithPromptFile(t, "RULES: alpha")
	outside := filepath.Join(t.TempDir(), "elsewhere.md")
	if err := os.WriteFile(outside, []byte("R5-OUTSIDE-THE-ROOT"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	e.refreshBase()
	got := e.composeSystem("", 2)
	if strings.Contains(got, "R5-OUTSIDE-THE-ROOT") || !strings.Contains(got, "alpha") {
		t.Errorf("the next window's frame took the file outside the root, or dropped the standing one: %q", got)
	}
	said := false
	for _, ev := range e.Bus.Recent() {
		if ev.Type == EvError && strings.Contains(ev.Text, "system_prompt_file") && strings.Contains(ev.Text, "outside the install root") {
			said = true
		}
	}
	if !said {
		t.Errorf("the refusal was not published on the event stream: %+v", e.Bus.Recent())
	}
}

func TestSystemHashIsTheDaemonsOwnWitness(t *testing.T) {
	// Checked against constants from outside this program. sha256("") and
	// sha256("abc") are published values; if the hash agreed only with itself it
	// would be an instrument verified by the thing it measures.
	cases := map[string]string{
		"":    "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		"abc": "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
	}
	for in, want := range cases {
		if got := systemHash(in); got != want {
			t.Errorf("systemHash(%q) = %s, want %s", in, got, want)
		}
	}

	// It must track the COMPOSED prompt, not the base — the base is only part of
	// what a window is actually told.
	e, _ := engineWithPromptFile(t, "RULES: alpha")
	if systemHash(e.composeSystem("", 1)) == systemHash(e.composeSystem("", 2)) {
		t.Error("two different composed prompts hashed the same")
	}
	if systemHash(e.composeSystem("", 1)) == systemHash(e.base) {
		t.Error("the hash is over the base, not over what the window was told")
	}
	// A handoff document changes what the window was told, and must move the hash.
	if systemHash(e.composeSystem("", 2)) == systemHash(e.composeSystem("carry this", 2)) {
		t.Error("the handoff section did not move the hash")
	}
}
