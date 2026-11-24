package main

// THE SEAM ARMS DO NOT TAKE A ROOT FROM ITS DAEMON.
//
// DRIVERD_SEAM_ROOT (`make seam ROOT=<root>`) names the operator's own install root. Each arm that boots a daemon on
// an installed root used to remove var/uspcs.lock first, whoever held it, to clear a claim a killed daemon of the
// test's own might have left. On a root whose daemon was running that took the claim from the running daemon: the
// arm then booted a second daemon on the same root and store, and the operator's daemon ran on with no claim.
// Measured in a throwaway container: the claim was present before `make seam` and absent after, and the store went
// from 1 session to 2 while the operator's daemon still answered.
//
// Now an arm refuses a root it did not build when the claim is there, and it releases a claim only when it is the
// one a daemon of its own left when the arm killed it. Both helpers are driven here over roots this test owns, so it
// needs no install root and no sudo.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// plantClaim writes a claim file in root's var/ the way ident's takeClaim does (its holder's JSON) and returns its
// path and bytes.
func plantClaim(t *testing.T, root string, pid int) (string, []byte) {
	t.Helper()
	if err := os.MkdirAll(ident.MutableDir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(map[string]any{"install_id": "00000000-0000-4000-8000-000000000000", "pid": pid,
		"since": time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(ident.MutableDir(root), "uspcs.lock")
	if err := os.WriteFile(lock, append(b, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return lock, append(b, '\n')
}

func TestTheArmsRefuseARootWhoseClaimIsHeld(t *testing.T) {
	operators := t.TempDir()
	lock, held := plantClaim(t, operators, 4242)

	err := refuseAHeldClaim(operators, "")
	if err == nil {
		t.Fatalf("an arm accepted the root %s while %s names a holder: it would boot a second daemon on that root's store", operators, lock)
	}
	for _, says := range []string{lock, "pid 4242", "SIGTERM", "remove"} {
		if !strings.Contains(err.Error(), says) {
			t.Errorf("the refusal does not say %q: %v", says, err)
		}
	}
	if got, rerr := os.ReadFile(lock); rerr != nil || string(got) != string(held) {
		t.Errorf("the arm changed or removed the claim it refused over: %q (%v), want %q", got, rerr, held)
	}

	// A root with no claim is taken: nothing holds it.
	free := t.TempDir()
	if err := os.MkdirAll(ident.MutableDir(free), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := refuseAHeldClaim(free, ""); err != nil {
		t.Errorf("an arm refused a root with no claim: %v", err)
	}

	// The throwaway root THIS test binary built holds no daemon but the test's own, so a claim left there is cleared.
	built := t.TempDir()
	builtLock, _ := plantClaim(t, built, 4343)
	if err := refuseAHeldClaim(built, built); err != nil {
		t.Errorf("an arm refused the root this binary built: %v", err)
	}
	if _, err := os.Stat(builtLock); !os.IsNotExist(err) {
		t.Errorf("a claim left on the root this binary built was not cleared (%v)", err)
	}
}

// AN UNREADABLE CLAIM IS REFUSED, NOT TAKEN. An arm takes a root it did not build only when the root's claim file
// does not exist. A claim file that exists and cannot be read names no holder the arm can see, so the arm cannot
// tell that nothing holds the root, and it refuses as it does over a claim it can read. The claim here is a
// directory, which exists and cannot be read as a file whoever runs the test (root reads a file of mode 0000).
func TestTheArmsRefuseARootWhoseClaimCannotBeRead(t *testing.T) {
	root := t.TempDir()
	lock := filepath.Join(ident.MutableDir(root), "uspcs.lock")
	if err := os.MkdirAll(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(lock); err == nil {
		t.Fatalf("%s reads as a file, so this test measures nothing", lock)
	}

	err := refuseAHeldClaim(root, "")
	if err == nil {
		t.Fatalf("an arm accepted the root %s while its claim %s exists and cannot be read: it would boot a second "+
			"daemon on a root whose holder it could not see", root, lock)
	}
	for _, says := range []string{lock, "could not be read"} {
		if !strings.Contains(err.Error(), says) {
			t.Errorf("the refusal does not say %q: %v", says, err)
		}
	}
	if fi, serr := os.Stat(lock); serr != nil || !fi.IsDir() {
		t.Errorf("the arm changed or removed the claim it refused over (%v)", serr)
	}
}

func TestAnArmReleasesOnlyTheClaimOfTheDaemonItKilled(t *testing.T) {
	root := t.TempDir()
	lock, held := plantClaim(t, root, 4242)

	releaseOwnClaim(root, 4343)
	if got, err := os.ReadFile(lock); err != nil || string(got) != string(held) {
		t.Fatalf("the claim of pid 4242 was changed or removed when the arm released pid 4343's: %q (%v)", got, err)
	}
	releaseOwnClaim(root, 4242)
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Errorf("the claim of the daemon the arm killed (pid 4242) is still there (%v): the root stays unopenable", err)
	}
	// Nothing to release is not an error.
	releaseOwnClaim(root, 4242)
}

// fatalRecorder is a testing.TB whose Fatalf records the message and ends the calling goroutine, as t.Fatalf does.
type fatalRecorder struct {
	testing.TB
	msg string
}

func (f *fatalRecorder) Helper() {}
func (f *fatalRecorder) Fatalf(format string, args ...any) {
	f.msg = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// THE CHECK IS WIRED. The two tests above drive the helpers; this one drives installedRoot, which every arm that
// boots on an installed root calls first, with the root it hands out swapped for one this test owns, so it needs no
// sudo. An arm whose root's claim is held must be stopped there, before it writes anything in the root.
func TestEveryArmChecksTheClaimBeforeItTouchesTheRoot(t *testing.T) {
	root := t.TempDir()
	lock, held := plantClaim(t, root, 4242)
	prev := installed
	installed = func() (string, error) { return root, nil }
	t.Cleanup(func() { installed = prev })

	rec := &fatalRecorder{TB: t}
	var handed string
	done := make(chan struct{})
	go func() {
		defer close(done)
		handed = installedRoot(rec)
	}()
	<-done
	if rec.msg == "" {
		t.Fatalf("installedRoot handed an arm the root %q while %s names a holder: the arm would boot a second daemon on it", handed, lock)
	}
	if !strings.Contains(rec.msg, lock) || !strings.Contains(rec.msg, "measured NOTHING") {
		t.Errorf("installedRoot stopped the arm, but not with the held-claim refusal: %s", rec.msg)
	}
	if got, err := os.ReadFile(lock); err != nil || string(got) != string(held) {
		t.Errorf("the claim was changed or removed: %q (%v), want %q", got, err, held)
	}
}

// fakeDaemon stands in for the daemon under test: a script that takes the claim the way driverd does (var/uspcs.lock
// naming its own pid; exec keeps the pid) and then runs until it is killed. It is swapped in for driverdBinary, so the
// two kill paths run without an install root, without sudo and without building the daemon.
func fakeDaemon(t *testing.T) {
	t.Helper()
	script := filepath.Join(t.TempDir(), "fake-driverd")
	body := "#!/bin/sh\n# args: -root <root> -listen <addr>\nprintf '{\"pid\":%d}\\n' \"$$\" > \"$2/var/uspcs.lock\" || exit 3\nexec sleep 120\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	prev := driverdBinary
	driverdBinary = func() (string, error) { return script, nil }
	t.Cleanup(func() { driverdBinary = prev })
}

// THE KILL PATHS RELEASE THEIR OWN DAEMON'S CLAIM. An arm kills its daemon in two places: runDriverd when the
// deadline passes (the negative arms' finding is a daemon that keeps running), and startDriverd's cleanup when the
// arm ended before stopping it. A killed daemon cannot release its claim, so each releases it.
//
// The cleanup arm waits until the claim names the fake daemon's pid, not only until the file exists. The fake's
// shell creates the file (the redirection) before printf writes the pid into it, and a cleanup that killed the fake
// between the two found an empty file, which names no pid, and left it: this test failed so, once in four runs of
// the full suite in the golang:1.26 image, and every time with a pause between creating the file and writing the pid.
func TestTheKillPathsReleaseTheClaimOfTheDaemonTheyKilled(t *testing.T) {
	fakeDaemon(t)
	lockOf := func(root string) string { return filepath.Join(ident.MutableDir(root), "uspcs.lock") }
	heldBy := func(t *testing.T, lock string, pid int) {
		t.Helper()
		waitFor(t, 10*time.Second, fmt.Sprintf("the fake daemon's claim at %s naming its pid %d", lock, pid), func() bool {
			b, err := os.ReadFile(lock)
			var h struct {
				PID int `json:"pid"`
			}
			return err == nil && json.Unmarshal(b, &h) == nil && h.PID == pid
		})
	}

	t.Run("runDriverd past its deadline", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(ident.MutableDir(root), 0o700); err != nil {
			t.Fatal(err)
		}
		r := runDriverd(t, root, 2*time.Second)
		if r.exited {
			t.Fatalf("the fake daemon exited by itself (code %d), so the deadline path was not taken:\n%s", r.code, r.output)
		}
		if _, err := os.Stat(lockOf(root)); !os.IsNotExist(err) {
			t.Errorf("runDriverd killed its daemon at the deadline and left its claim at %s (%v)", lockOf(root), err)
		}
	})

	root := t.TempDir()
	if err := os.MkdirAll(ident.MutableDir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Run("startDriverd's cleanup", func(t *testing.T) {
		d := startDriverd(t, root)
		heldBy(t, lockOf(root), d.cmd.Process.Pid)
		// The arm ends here without stopping its daemon; its cleanup kills it.
	})
	if _, err := os.Stat(lockOf(root)); !os.IsNotExist(err) {
		t.Errorf("startDriverd's cleanup killed its daemon and left its claim at %s (%v)", lockOf(root), err)
	}
}
