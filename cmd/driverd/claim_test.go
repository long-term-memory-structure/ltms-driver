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

	"driver/internal/ident"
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
