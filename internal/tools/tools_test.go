package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func ctx(t *testing.T) *Ctx {
	t.Helper()
	root := t.TempDir()
	return &Ctx{Workspace: root, NotesPath: filepath.Join(root, "notes.md")}
}

func TestResolveContainsPathsInsideTheWorkspace(t *testing.T) {
	c := ctx(t)
	if _, err := c.resolve("sub/file.txt"); err != nil {
		t.Fatalf("a plain relative path was rejected: %v", err)
	}
	for _, bad := range []string{"../outside.txt", "../../etc/passwd", "/etc/passwd"} {
		if _, err := c.resolve(bad); err == nil {
			t.Errorf("escaped the workspace with %q", bad)
		}
	}
	if _, err := c.resolve(""); err == nil {
		t.Error("empty path accepted")
	}
}

// A symlink is the interesting case: the leaf may not exist yet, so containment
// has to be decided on the deepest ancestor that does.
func TestResolveFollowsSymlinksOutOfTheWorkspace(t *testing.T) {
	c := ctx(t)
	outside := t.TempDir()
	link := filepath.Join(c.Workspace, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := c.resolve("escape/new-file.txt"); err == nil {
		t.Fatal("a symlink pointing out of the workspace was followed without complaint")
	}
}

func TestWriteThenReadRoundTrip(t *testing.T) {
	c := ctx(t)
	r := Default()
	in, _ := json.Marshal(map[string]string{"path": "a/b.txt", "content": "hello\nworld\n"})
	if out, isErr := r.Exec(context.Background(), c, "write_file", in); isErr {
		t.Fatalf("write failed: %s", out)
	}
	in, _ = json.Marshal(map[string]string{"path": "a/b.txt"})
	out, isErr := r.Exec(context.Background(), c, "read_file", in)
	if isErr {
		t.Fatalf("read failed: %s", out)
	}
	if !strings.Contains(out, "hello") || !strings.Contains(out, "1\t") {
		t.Fatalf("read_file did not return numbered content: %q", out)
	}
}

// A failing tool must come back as a RESULT the model can see, never as a Go
// error that would leave the tool_use block unanswered.
func TestUnknownToolReturnsAnErrorResultNotACrash(t *testing.T) {
	r := Default()
	out, isErr := r.Exec(context.Background(), ctx(t), "no_such_tool", json.RawMessage(`{}`))
	if !isErr {
		t.Fatal("unknown tool did not report an error")
	}
	if !strings.Contains(out, "no such tool") {
		t.Fatalf("unhelpful error: %q", out)
	}
}

func TestSchemasAreWellFormedForStrictProviders(t *testing.T) {
	for _, d := range Default().Defs() {
		b, err := json.Marshal(d.Schema)
		if err != nil {
			t.Fatalf("%s: schema will not marshal: %v", d.Name, err)
		}
		s := string(b)
		if strings.Contains(s, `"properties":null`) {
			t.Errorf("%s: null properties — DeepSeek rejects this outright", d.Name)
		}
		if strings.Contains(s, `"required":null`) {
			t.Errorf("%s: null required", d.Name)
		}
	}
}

func TestSubsetDropsNamedToolsAndKeepsOrder(t *testing.T) {
	full := Default()
	sub := full.Subset("spawn_subagent", "vscode")
	for _, n := range sub.Names() {
		if n == "spawn_subagent" || n == "vscode" {
			t.Fatalf("%s survived the subset", n)
		}
	}
	if len(sub.Names()) != len(full.Names())-2 {
		t.Fatalf("subset has %d tools, want %d", len(sub.Names()), len(full.Names())-2)
	}
	// Order must be stable, or every request invalidates the provider's cache.
	prev := -1
	fullNames := full.Names()
	for _, n := range sub.Names() {
		idx := indexOf(fullNames, n)
		if idx <= prev {
			t.Fatalf("subset reordered tools at %s", n)
		}
		prev = idx
	}
}

func indexOf(xs []string, want string) int {
	for i, x := range xs {
		if x == want {
			return i
		}
	}
	return -1
}
