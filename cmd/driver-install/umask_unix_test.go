//go:build unix

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// ★★ THE UMASK ARM — the reason every mode in this command is set with
// os.Chmod after creation rather than passed to MkdirAll and WriteFile.
//
// The mode argument to both of those is a REQUEST. The kernel clears the bits
// in the process umask from it, and the umask belongs to whoever launched the
// installer. Under the common 0022 a 0755 request lands as 0755 and nothing
// looks wrong; under 0077 the same request lands as 0700, install.json's 0644
// lands as 0600, and the world-readable record an admin is supposed to be able
// to enumerate is readable only by root.
//
// This is a MEASURED defect in this project, not a hypothetical: the ident.Open
// change shipped two negative test arms that were green over a population of
// ZERO because os.WriteFile's mode passed through the umask and its 0600
// fixtures were really 0644 — a fixture that does not construct the case it is
// the negative arm for.
//
// ⟹ this test moves the umask to 0077, the most hostile setting an operator can
// plausibly have, and asserts the modes come out exactly as the identity design
// states them. It is what makes a deleted os.Chmod in create() red on a FRESH
// tree; TestCreateCorrectsModesThatAreAlreadyWrong is the same mutation caught
// on an EXISTING one, and neither subsumes the other.
//
// ⚠ Reach, stated: syscall.Umask is POSIX, so this arm exists only on unix. On
// a platform without it the fresh-tree half of the chmod discipline has no
// witness, and TestCreateCorrectsModesThatAreAlreadyWrong is the only one that
// runs there.
//
// ⚠⚠ The umask is PROCESS-GLOBAL. Nothing in this package calls t.Parallel, and
// nothing may start doing so while this test exists: a parallel sibling
// creating a file inside this window would get a mode nobody asked for,
// intermittently.
func TestTheModesSurviveAHostileUmask(t *testing.T) {
	const hostile = 0o077
	previous := syscall.Umask(hostile)
	t.Cleanup(func() { syscall.Umask(previous) })

	f := newFixture(t)
	p, err := resolve(f.in)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}

	// ⚠ THE INSTRUMENT CHECKS ITSELF FIRST. If the umask did not actually take,
	// this test is a second copy of the ordinary layout test wearing a
	// hostile-looking name. So: create one path the ordinary way, with the same
	// mode argument the installer uses, and require that it comes out WRONG.
	probe := filepath.Join(f.root, "umask-probe")
	if err := os.Mkdir(probe, modeImmutableDir); err != nil {
		t.Fatalf("creating the umask probe: %v", err)
	}
	fi, err := os.Stat(probe)
	if err != nil {
		t.Fatalf("stat of the umask probe: %v", err)
	}
	if fi.Mode().Perm() == modeImmutableDir {
		t.Fatalf("a directory created with mode %#o under umask %#o came out as %#o — the umask "+
			"did not take, so everything below would pass without the chmod it is testing",
			modeImmutableDir, hostile, fi.Mode().Perm())
	}
	if err := os.Remove(probe); err != nil {
		t.Fatalf("removing the umask probe: %v", err)
	}

	if err := create(p); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := verifyModes(p); err != nil {
		t.Errorf("under umask %#o the install root did not come out at the modes the identity design states. The "+
			"mode arguments to MkdirAll and WriteFile pass through the umask; only the explicit "+
			"chmod does not: %v", hostile, err)
	}

	// And the mode that costs the most if it is wrong, named on its own:
	// install.json is world-readable so an admin can enumerate installs, and
	// 0600 under a hostile umask is the failure that looks like nothing.
	record, err := os.Stat(ident.InstallRecordPath(f.root))
	if err != nil {
		t.Fatalf("stat of the record: %v", err)
	}
	if got := record.Mode().Perm(); got != modeImmutableFile {
		t.Errorf("the install record came out %#o under umask %#o, want %#o — it is world-readable "+
			"BY DESIGN, for admin enumeration", got, hostile, modeImmutableFile)
	}
}
