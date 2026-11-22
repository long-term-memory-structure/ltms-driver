package main

// A ROOT THE INSTALLER DID NOT MAKE IS REFUSED IN WORDS THAT NAME THE INSTALLER.
//
// The likeliest first run is `driverd` in the source tree, or `make run` before `make install`. The daemon refused
// both, correctly, with "driver.json identity.issuer: ident: unknown issuer selector: \"\" is neither \"local\" nor
// \"ad\"", which does not tell a stranger that the step they skipped is the installer. Through the binary, as every
// arm of the seam is.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestARootTheInstallerDidNotMakeIsRefusedNamingTheInstaller(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "driver.json")) // the repository's own, as `driverd` reads it there
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		make func(t *testing.T, root string)
	}{
		{"the source tree's driver.json", func(t *testing.T, root string) {
			if err := os.WriteFile(filepath.Join(root, "driver.json"), src, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"an empty root", func(*testing.T, string) {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			tc.make(t, root)
			r := runDriverd(t, root, 30*time.Second)
			if !r.exited || r.code == 0 {
				t.Fatalf("driverd did not refuse %s (exited=%v code=%d)\n%s", tc.name, r.exited, r.code, r.output)
			}
			for _, want := range []string{"make install", "cmd/driver-install", "not an install root"} {
				if !strings.Contains(r.output, want) {
					t.Errorf("the refusal does not say %q, so it does not send a stranger to the installer\n%s", want, r.output)
				}
			}
		})
	}
}
