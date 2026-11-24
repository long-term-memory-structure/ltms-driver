package main

// THE BANNER NAMES THIS RELEASE, FROM ITS ONE CONSTANT.
//
// It said "go-driver 0.2", typed into the format string, after the tree had become 1.0.0.

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/config"
	"github.com/long-term-memory-structure/ltms-driver/internal/llm"
	"github.com/long-term-memory-structure/ltms-driver/internal/session"
	"github.com/long-term-memory-structure/ltms-driver/internal/version"
)

func TestTheBannerNamesTheVersionConstant(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	prev := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	cfg := config.Default(t.TempDir())
	banner(cfg, &session.Session{ID: "s-banner", Lineage: "l-banner", Ordinal: 1, ModelKey: "anthropic:claude-haiku-4-5",
		Window: 200000}, llm.ModelInfo{Provider: "anthropic"})
	os.Stdout = prev
	_ = w.Close()
	out := <-done

	if want := "go-driver " + version.Version + " "; !strings.Contains(out, want) {
		t.Errorf("the banner does not carry %q (version.Version):\n%s", want, out)
	}
	if strings.Contains(out, "0.2 ") {
		t.Errorf("the banner still names release 0.2:\n%s", out)
	}
}
