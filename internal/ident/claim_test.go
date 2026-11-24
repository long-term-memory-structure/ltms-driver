package ident

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// ★ ONE SUBSTRATE PER ROOT, and the claim is what enforces it rather than what
// asserts it. Two live substrates over one store is a corruption born at
// authorship — before the claim, no lock was taken anywhere in this tree — and
// first visible much later, which is why the claim is taken at Open and held
// for the process.
func TestTheRootCanBeClaimedOnlyOnce(t *testing.T) {
	root := newRoot(t, testRecord(t))
	exp := testExpectation()

	id, claim, err := Open(root, exp, agreeingIssuer(StatusValid))
	if err != nil {
		t.Fatalf("the first Open: %v", err)
	}

	second := agreeingIssuer(StatusValid)
	id2, claim2, err := Open(root, exp, second)
	if !errors.Is(err, ErrClaimHeld) {
		t.Fatalf("the second Open error = %v, want ErrClaimHeld", err)
	}
	if id2 != nil || claim2 != nil {
		t.Fatal("the second Open returned an Identity while the first still holds the root")
	}
	if second.resolveCalls != 0 || second.verifyCalls != 0 {
		t.Error("the refused start still went to the authority")
	}

	// The refusal NAMES the holder, so an operator reading it knows which
	// process to look at.
	install, pid, _ := claim.Holder()
	if !strings.Contains(err.Error(), install.String()) {
		t.Errorf("the refusal does not name the holding install: %v", err)
	}
	if pid != id.PID() {
		t.Errorf("Claim.Holder()'s pid is %d and Identity.PID() is %d — one fact with two values", pid, id.PID())
	}

	// Released, the root is claimable again. This is the arm that says the
	// claim is a claim and not a tombstone.
	if err := claim.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if exists(t, claimPath(root)) {
		t.Error("Release left the lock file behind")
	}
	_, claim3, err := Open(root, exp, agreeingIssuer(StatusValid))
	if err != nil {
		t.Fatalf("Open after Release: %v", err)
	}
	if err := claim3.Release(); err != nil {
		t.Errorf("releasing the third claim: %v", err)
	}
}

// ⛔ A PID IS NOT CONSULTED TO DECIDE WHETHER TO TAKE THE ROOT. A lock file
// naming a pid that is certainly not running is STILL a refusal: pids are
// recycled, so "that process is gone" is a conclusion this code is not
// entitled to draw, and the one time it is wrong it is wrong about two
// substrates writing one store.
func TestAStaleClaimIsStillAClaim(t *testing.T) {
	root := newRoot(t, testRecord(t))
	planted := claimHolder{PID: 999999, Since: testRecord(t).IssuedAt}
	b, err := json.Marshal(planted)
	if err != nil {
		t.Fatalf("encoding the planted holder: %v", err)
	}
	if err := os.WriteFile(claimPath(root), b, 0o600); err != nil {
		t.Fatalf("planting the lock file: %v", err)
	}

	if _, _, err := Open(root, testExpectation(), agreeingIssuer(StatusValid)); !errors.Is(err, ErrClaimHeld) {
		t.Fatalf("Open error = %v, want ErrClaimHeld", err)
	}
	if !exists(t, claimPath(root)) {
		t.Error("the refused Open removed somebody else's lock file")
	}
}

// A lock file that cannot be parsed is still a lock. The refusal says so
// instead of treating an unreadable claim as an absent one.
func TestAnUnreadableClaimIsStillAClaim(t *testing.T) {
	root := newRoot(t, testRecord(t))
	if err := os.WriteFile(claimPath(root), []byte("not json"), 0o600); err != nil {
		t.Fatalf("planting the lock file: %v", err)
	}
	_, _, err := Open(root, testExpectation(), agreeingIssuer(StatusValid))
	if !errors.Is(err, ErrClaimHeld) {
		t.Fatalf("Open error = %v, want ErrClaimHeld", err)
	}
	if !strings.Contains(err.Error(), "could not be parsed") {
		t.Errorf("the refusal does not say why the holder is unnamed: %v", err)
	}
}

// A second Release is an ERROR and not a no-op: a caller that has lost track of
// the claim has lost track of who may write the store, and a silent success
// hides that while it is still cheap to see.
func TestReleasingTwiceIsAnError(t *testing.T) {
	root := newRoot(t, testRecord(t))
	_, claim, err := Open(root, testExpectation(), agreeingIssuer(StatusValid))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := claim.Release(); err != nil {
		t.Fatalf("the first Release: %v", err)
	}
	if err := claim.Release(); !errors.Is(err, ErrClaimNotHeld) {
		t.Fatalf("the second Release returned %v, want ErrClaimNotHeld", err)
	}
}

// The lock file carries the holder so a refusal can name it, and the mode is
// 0600 because it lives in the substrate's own directory.
func TestTheClaimRecordsItsHolder(t *testing.T) {
	rec := testRecord(t)
	root := newRoot(t, rec)
	id, claim, err := Open(root, testExpectation(), agreeingIssuer(StatusValid))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer claim.Release()

	install, pid, since := claim.Holder()
	if install != rec.InstallID {
		t.Errorf("Claim.Holder() names install %s, want %s", install, rec.InstallID)
	}
	if pid != os.Getpid() {
		t.Errorf("Claim.Holder() names pid %d, want this process %d", pid, os.Getpid())
	}
	if since.IsZero() {
		t.Error("Claim.Holder() has no since")
	}
	if install != id.InstallID() {
		t.Error("the claim and the identity name different installs")
	}

	fi, err := os.Stat(claimPath(root))
	if err != nil {
		t.Fatalf("stat the lock file: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("the lock file is mode %04o, want 0600", perm)
	}
}

// ⛔ Claim's method set is exactly two. A Steal, a Force or a Take here would
// be the singleton's own override, and it would be reached exactly when two
// processes both wanted the root.
func TestClaimHasNoOverride(t *testing.T) {
	rt := reflect.TypeOf((*Claim)(nil)).Elem()
	var got []string
	for i := 0; i < rt.NumMethod(); i++ {
		got = append(got, rt.Method(i).Name)
	}
	sort.Strings(got)
	want := []string{"Holder", "Release"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Claim's method set is %v, want exactly %v", got, want)
	}
}
