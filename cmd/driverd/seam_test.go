package main

// THE SEAM TEST.
//
// It tests ONE thing, and it tests it through the shipped binary rather than
// through the function underneath:
//
//	driverd holds a real Identity and a real Claim for its process lifetime,
//	obtained from ident.Open against a root an ELEVATED INSTALLER wrote — and
//	it REFUSES TO START otherwise.
//
// ★★ WHY THE BINARY AND NOT openIdentity(). The seam is not the helper in
// identity.go; the seam is the helper being CALLED FROM BOOT and its refusal
// being FATAL. A test that calls openIdentity directly would stay green with
// the call deleted from main — which is exactly the "green in both states"
// defect this category exists to catch, and which mutation has found here in
// five consecutive activations. So every arm below starts the real daemon and
// judges what the daemon did.
//
// ⚠ THE ROOT IS BUILT BY cmd/driver-install AND NOT BY THIS FILE. Two
// components meeting over one real file is the strongest check available; a
// record this test assembled would be this test agreeing with itself. The
// installer is EXECUTED, never imported — cmd/driver-install/prohibitions_test.go
// asserts that nothing the substrate runs can reach the site that mints an
// InstallID, and an import here would be that violation wearing a _test suffix.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
)

// seamRootEnv names a root an operator already installed (`make install`). When
// it is set this test uses it; when it is not, the test builds one with sudo.
// Either way the arms need passwordless sudo (see installedRoot).
const seamRootEnv = "DRIVERD_SEAM_ROOT"

// builtRoot is the temporary root THIS test binary installed, if it installed
// one. It is removed in TestMain rather than by t.Cleanup because it is shared
// across tests — and it is removed with sudo because the installer chowned most
// of it to root:root, which is the property that made it worth building.
//
// ⛔ A root supplied through seamRootEnv is NEVER removed: it is the operator's.
var builtRoot string

func TestMain(m *testing.M) {
	code := m.Run()
	if builtRoot != "" {
		_ = exec.Command("sudo", "-n", "rm", "-rf", filepath.Dir(builtRoot)).Run()
	}
	// The daemon under test is this process's own file, so no privilege.
	if driverdDir != "" {
		_ = os.RemoveAll(driverdDir)
	}
	os.Exit(code)
}

// A model that is IN THE CATALOG and whose provider exposes no balance
// endpoint, so a boot that gets past the seam does not spend ten seconds on a
// network call with a fake key. The key beside it is deliberately not one.
const (
	seamModel  = "anthropic:claude-haiku-4-5"
	seamSecret = "Anthropic: seam-test-not-a-real-key\n"
)

// seamSecretsFile is where an arm on an installed root keeps seamSecret: a
// file of the test's own inside the mutable half, beside the operator's
// secrets.txt and never in its place (see installSubstrateConfig).
var seamSecretsFile = filepath.Join(ident.MutableDir(""), "seam-test-secrets.txt")

// ---------------------------------------------------------------------------
// ARM ONE — THE REFUSAL. Unprivileged, and it always has a population.
// ---------------------------------------------------------------------------

// TestSeamRefusesToBootWithoutAnIssuedIdentity is the identity design's start
// rule as a test: "No identity/install.json ⟹ fatal start error naming the
// installer. Not a cue to mint one."
//
// ★ THE ROOT IS COMPLETE IN EVERY OTHER RESPECT, and that is the arm's whole
// design. It carries a driver.json with a full identity block, a model that is
// in the catalog, and a secrets file with a key for that model's provider — so
// that the ONLY thing wrong with it is the missing identity. Without that care
// the daemon would exit non-zero over a missing API key and this test would go
// green while measuring nothing about the seam.
func TestSeamRefusesToBootWithoutAnIssuedIdentity(t *testing.T) {
	for _, tc := range []struct {
		name  string
		make  func(t *testing.T, root string)
		wants []string
	}{
		{
			name: "no identity/ and no var/",
			make: func(*testing.T, string) {},
			// requireInstalledDir is the first gate: var/ is the INSTALLER's to
			// create, and a directory this process made would be owned by this
			// process.
			wants: []string{ident.ErrInstallRootIncomplete.Error(), "ELEVATED INSTALLER"},
		},
		{
			name: "var/ present, no install record",
			make: func(t *testing.T, root string) {
				if err := os.MkdirAll(ident.MutableDir(root), 0o700); err != nil {
					t.Fatal(err)
				}
			},
			// ⛔ THE SENTENCE BEING WIRED IN. Past requireInstalledDir, the
			// refusal is the one that names the installer.
			wants: []string{ident.ErrNoInstallRecord.Error(), "install.json", "cmd/driver-install"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeSubstrateConfig(t, root, identityBlock{
				principalName: currentAccount(t),
				issuer:        "local",
				leaseTTL:      "12h",
			})
			tc.make(t, root)

			r := runDriverd(t, root, 30*time.Second)
			if !r.exited {
				t.Fatalf("driverd is STILL RUNNING against a root with no issued identity. "+
					"The seam is not wired, or its refusal is not fatal — and \"no identity, "+
					"proceed anyway\" is not a start-up state this system has.\n%s", r.output)
			}
			if r.code == 0 {
				t.Errorf("driverd exited 0 against a root with no issued identity\n%s", r.output)
			}
			for _, want := range tc.wants {
				if !strings.Contains(r.output, want) {
					t.Errorf("the refusal does not mention %q, so it is not this refusal\n%s",
						want, r.output)
				}
			}
			// A POSITIVE CONTROL ON THE REASON. Nothing downstream of the seam
			// may have run: dag.Open creates the store unconditionally, so its
			// absence is evidence the boot stopped where it was supposed to.
			//
			// ⚠⚠ IT WAS STAT'ING A PATH NOTHING EVER CREATES, AND THAT IS
			// MEASURED, NOT SUSPECTED. This fixture's driver.json sets
			// store_dir, so config.Load resolves it to <root>/<mutable>/store —
			// while the control looked at <root>/store, which no boot of this
			// daemon writes at any point in its life. The arm could not fire in
			// either state: it was a green over a population of zero inside the
			// negative test it was the control for. It now stats the store this
			// fixture actually configures, derived from the SAME constant the
			// config is written with rather than spelled a second time here.
			store := filepath.Join(ident.MutableDir(root), "store")
			if _, err := os.Stat(store); err == nil {
				t.Errorf("%s exists, so boot ran PAST the seam and stopped somewhere else", store)
			}
			t.Logf("refused, exit %d", r.code)
		})
	}
}

// ---------------------------------------------------------------------------
// ARM TWO — THE HOLD. Against a root cmd/driver-install actually built.
// ---------------------------------------------------------------------------

// TestSeamHoldsAnIssuedIdentityForTheProcessLifetime is the positive half, and
// it is four assertions about one boot:
//
//	① the Identity is REAL — the banner carries the InstallID that is on disk
//	  in the root-owned record, which this test read separately;
//	② the Claim is HELD — run/uspcs.lock exists while the daemon runs and names
//	  the daemon's own pid;
//	③ the claim is a SINGLETON — a second driverd against the same root refuses;
//	④ the claim is RELEASED on the ordinary shutdown path — after SIGTERM the
//	  lock is gone, so the next start is not blocked by this one.
func TestSeamHoldsAnIssuedIdentityForTheProcessLifetime(t *testing.T) {
	root := installedRoot(t)
	account := recordOf(t, root).Principal.Name

	installSubstrateConfig(t, root, identityBlock{
		principalName: account,
		issuer:        "local",
		leaseTTL:      "12h",
	})

	d := startDriverd(t, root)

	// ② THE CLAIM IS HELD. Polled rather than slept on: a fixed sleep is a
	// deadline dressed as a measurement.
	lock := filepath.Join(ident.MutableDir(root), "uspcs.lock")
	waitFor(t, 30*time.Second, "the claim to appear at "+lock, func() bool {
		_, err := os.Stat(lock)
		return err == nil
	})
	var holder struct {
		InstallID string `json:"install_id"`
		PID       int    `json:"pid"`
	}
	readJSON(t, lock, &holder)
	if holder.PID != d.cmd.Process.Pid {
		t.Errorf("the claim names pid %d and driverd is pid %d — some other process holds this root",
			holder.PID, d.cmd.Process.Pid)
	}

	// The lease is Open's third step, and nothing but Open writes it.
	if _, err := os.Stat(filepath.Join(ident.MutableDir(root), "lease.json")); err != nil {
		t.Errorf("var/lease.json is absent, so the verdict was never minted: %v", err)
	}

	// ③ A SECOND driverd MUST REFUSE. This is the contract's own suggested
	// breakage — "the claim taken twice" — run as an assertion.
	second := runDriverd(t, root, 30*time.Second)
	if !second.exited || second.code == 0 {
		t.Errorf("a SECOND driverd did not refuse the held root (exited=%v code=%d)\n%s",
			second.exited, second.code, second.output)
	} else if !strings.Contains(second.output, ident.ErrClaimHeld.Error()) {
		t.Errorf("the second driverd failed for some other reason than the held claim\n%s",
			second.output)
	}

	// ④ RELEASE ON THE ORDINARY PATH.
	out := d.stop(t)

	// ① THE IDENTITY IS REAL: the banner's InstallID is the record's.
	want := recordOf(t, root).InstallID.String()
	if !strings.Contains(out, want) {
		t.Errorf("the banner does not carry the install id %s from %s — the identity driverd "+
			"holds did not come from the root-owned record\n%s",
			want, ident.InstallRecordPath(root), out)
	}
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Errorf("%s survived a clean shutdown (%v). A daemon that exits holding the claim "+
			"leaves a root nobody can open", lock, err)
	}
	t.Logf("held and released: install %s", want)
}

// TestSeamRefusesWhenDriverJSONDisagreesWithTheRecord is the contract's other
// suggested breakage: an Expectation the root-owned record disagrees with.
//
// ★ IT IS THE ARM THAT PROVES THE RECORD IS CONSULTED AT ALL. Every other arm
// here would stay green against a seam that took the claim and never opened
// identity/install.json.
func TestSeamRefusesWhenDriverJSONDisagreesWithTheRecord(t *testing.T) {
	root := installedRoot(t)
	real := recordOf(t, root).Principal.Name

	installSubstrateConfig(t, root, identityBlock{
		principalName: real + "-not-this-account",
		issuer:        "local",
		leaseTTL:      "12h",
	})

	r := runDriverd(t, root, 30*time.Second)
	if !r.exited || r.code == 0 {
		t.Fatalf("driverd started against a record that names %q while driver.json claims "+
			"%q-not-this-account (exited=%v code=%d)\n%s", real, real, r.exited, r.code, r.output)
	}
	if !strings.Contains(r.output, ident.ErrExpectationDisagrees.Error()) {
		t.Errorf("it refused for some other reason than the disagreement\n%s", r.output)
	}
	if _, err := os.Stat(filepath.Join(ident.MutableDir(root), "uspcs.lock")); err == nil {
		t.Errorf("the claim survived a refused start, so the root is now unopenable")
	}
	t.Logf("refused, exit %d", r.code)
}

// ---------------------------------------------------------------------------
// The machinery. Nothing below decides anything.
// ---------------------------------------------------------------------------

type identityBlock struct{ principalName, issuer, leaseTTL string }

// substrateConfig is the driver.json an installed root carries.
//
// ⚠ store_dir, workspace and secrets_file are REDIRECTED INTO the mutable half,
// and that is forced by the split root rather than chosen: the root is
// root:root 0755 and the substrate can neither create nor unlink at its top
// level, so a store at <root>/store cannot be made by the daemon.
//
// ★ THE DIRECTORY NAME COMES FROM ident.MutableDir AND IS NOT SPELLED HERE.
// This file writes a driver.json that the daemon under test then has to agree
// with; a literal "var/store" here would be this test and that daemon holding
// two copies of one name, which is the defect the rename exists to remove — and
// it would keep passing for one release after the directory was renamed again.
func substrateConfig(secretsFile string, id identityBlock) []byte {
	mutable := ident.MutableDir("")
	cfg := map[string]any{
		"store_dir":          filepath.Join(mutable, "store"),
		"workspace":          filepath.Join(mutable, "workspace"),
		"secrets_file":       secretsFile,
		"system_prompt_file": "",
		"model":              seamModel,
		"identity": map[string]string{
			"principal_name": id.principalName,
			"issuer":         id.issuer,
			"lease_ttl":      id.leaseTTL,
		},
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		panic(err)
	}
	return append(b, '\n')
}

// writeSubstrateConfig writes driver.json into a root THIS PROCESS OWNS — the
// unprivileged arm's temporary root, which has no installer behind it.
//
// ⚠ THE SECRETS FILE GOES AT THE TOP OF THIS ROOT AND NOT IN var/, and the
// reason is a defect this file had for one run: the first version created the
// mutable half here so it had somewhere to put the key, which quietly satisfied
// requireInstalledDir and made the "no var/" subcase refuse for the NEXT reason
// down instead. The helper had become a second mechanism producing the arm's
// own outcome. Measured, not reasoned about: that subcase failed on the text of
// the refusal it got.
func writeSubstrateConfig(t *testing.T, root string, id identityBlock) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "driver.json"), substrateConfig("secrets.txt", id), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secrets.txt"), []byte(seamSecret), 0o600); err != nil {
		t.Fatal(err)
	}
}

// replaceInstalledConfig puts body at <root>/driver.json for the length of the
// test. The installed file is root's, so the write is elevated (asRoot), and it
// puts back what it found when the test ends.
//
// ⛔ WHAT IT FOUND IS THE CONTENT AND THE MODE. `make install` leaves the
// operator's driver.json root:<operator-group> 0644 (it used to leave 0664), and
// an operator may have given it another mode. The write below sets 0644, and cp
// onto an existing file keeps that file's mode, so a put-back of the content
// alone left a 0664 file at 0644: `make seam ROOT=<root>` changed the mode the
// operator had.
func replaceInstalledConfig(t *testing.T, root string, body []byte) {
	t.Helper()
	live := filepath.Join(root, "driver.json")
	if prev, err := os.ReadFile(live); err == nil {
		fi, err := os.Stat(live)
		if err != nil {
			t.Fatal(err)
		}
		mode := fmt.Sprintf("%04o", fi.Mode().Perm())
		saved := filepath.Join(t.TempDir(), "driver.json.was")
		if err := os.WriteFile(saved, prev, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			asRoot(t, "cp", saved, live)
			asRoot(t, "chmod", mode, live)
		})
	}

	tmp := filepath.Join(t.TempDir(), "driver.json")
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		t.Fatal(err)
	}
	asRoot(t, "cp", tmp, live)
	asRoot(t, "chmod", "0644", live)
}

// asRoot runs one command as root: sudo -n. It is a variable so that
// TestTheConfigReplacementPutsBackWhatItFound can drive replaceInstalledConfig
// over a root it owns, with no privilege at all.
var asRoot = sudo

// installSubstrateConfig writes driver.json into an INSTALLED root, which is
// root:root 0755 — so the write is elevated, exactly as it is for an operator.
//
// ⛔ IT PUTS BACK WHAT IT FOUND. DRIVERD_SEAM_ROOT may name the operator's own
// install root, and one of the arms below deliberately writes a driver.json
// that DISAGREES with the record — a configuration that refuses to boot. A test
// that left that behind would hand back a broken installation as the price of
// having measured it.
//
// ⛔ AND THE ARM'S KEY GOES IN A FILE OF ITS OWN, NEVER IN var/secrets.txt.
// On the operator's root that file holds the operator's API keys, and the arm
// used to write its fake key over it and leave it there: after `make seam` the
// keys were gone. The arm's driver.json names seamSecretsFile instead, which
// this test writes and removes.
func installSubstrateConfig(t *testing.T, root string, id identityBlock) {
	t.Helper()
	replaceInstalledConfig(t, root, substrateConfig(seamSecretsFile, id))

	// var/ is the substrate's, so this half needs no privilege.
	secrets := filepath.Join(root, seamSecretsFile)
	if err := os.WriteFile(secrets, []byte(seamSecret), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(secrets) })
}

// refuseAHeldClaim is the check every arm makes on its root before it touches it (installedRoot calls it), and it
// is why an arm no longer removes the root's claim.
//
// ⛔ A CLAIM ON A ROOT THIS BINARY DID NOT BUILD IS NOT THE ARM'S TO REMOVE. DRIVERD_SEAM_ROOT may name the
// operator's own root, and its claim (var/uspcs.lock) exists while that root's daemon runs, or after one was
// killed. The arms used to remove it before each boot, whoever held it, which took the root from a running daemon:
// the arm booted a second daemon on the same store, and the operator's daemon ran on with no claim. Nothing here
// decides whether the holder is alive (ident's claimHolder: the pid is a message, not an identity), so the arm
// refuses and the operator, who knows, stops the daemon or removes a dead one's claim.
//
// ★ THE ROOT THIS BINARY BUILT (built, which is builtRoot) is a throwaway under $TMPDIR that only this binary's
// daemons have run on, so a claim there is the test's own and it is cleared.
func refuseAHeldClaim(root, built string) error {
	lock := filepath.Join(ident.MutableDir(root), "uspcs.lock")
	if built != "" && root == built {
		if err := os.Remove(lock); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("clearing the claim on the root this test built, %s: %v", lock, err)
		}
		return nil
	}
	b, err := os.ReadFile(lock)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	holder := "its holder could not be read: " + fmt.Sprint(err)
	if err == nil {
		var h struct {
			InstallID string    `json:"install_id"`
			PID       int       `json:"pid"`
			Since     time.Time `json:"since"`
		}
		if jerr := json.Unmarshal(b, &h); jerr != nil {
			holder = "its holder could not be parsed: " + jerr.Error()
		} else {
			holder = fmt.Sprintf("install %s, pid %d, since %s", h.InstallID, h.PID, h.Since.Format(time.RFC3339))
		}
	}
	return fmt.Errorf("%s exists (%s): a daemon holds the root %s, or one was killed and left its claim. "+
		"These tests boot daemons of their own on the root they are given, and they do not remove a claim they did "+
		"not make: removing it would take the root from a running daemon and let a second daemon write the same "+
		"store. Stop that root's daemon (SIGINT or SIGTERM releases the claim); if it was killed, remove %s yourself; "+
		"then run them again", lock, holder, root, lock)
}

// releaseOwnClaim removes root's claim when it names pid, a daemon this test started and has killed. A killed
// daemon cannot release its claim, and on the operator's root (where refuseAHeldClaim no longer clears one) it would
// leave the root unopenable and every later arm refused. A claim naming any other pid is left where it is.
//
// It is called only after the arm killed the daemon and reaped it, so the claim can name that pid only if that
// daemon wrote it: while it lived, no other process had its pid, and its claim file kept any other daemon from
// writing one (ident takes the claim by exclusive create).
func releaseOwnClaim(root string, pid int) {
	lock := filepath.Join(ident.MutableDir(root), "uspcs.lock")
	b, err := os.ReadFile(lock)
	if err != nil {
		return
	}
	var h struct {
		PID int `json:"pid"`
	}
	if json.Unmarshal(b, &h) == nil && h.PID == pid {
		_ = os.Remove(lock)
	}
}

// ---------------------------------------------------------------------------

type runResult struct {
	exited bool
	code   int
	output string
}

// runDriverd runs the daemon to completion, or reports that it did not finish.
//
// ⚠ "STILL RUNNING" IS A RESULT AND NOT AN ERROR HERE. Every negative arm's
// real failure mode is a daemon that starts happily, so the deadline expiring
// is the finding, not a flake.
func runDriverd(t *testing.T, root string, wait time.Duration) runResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()

	cmd := exec.CommandContext(ctx, driverdPath(t), "-root", root, "-listen", freeLoopbackAddr(t))
	cmd.WaitDelay = 5 * time.Second
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf

	err := cmd.Run()
	if ctx.Err() != nil {
		// The deadline killed it, and a killed daemon cannot release its claim.
		if cmd.Process != nil {
			releaseOwnClaim(root, cmd.Process.Pid)
		}
		return runResult{exited: false, code: -1, output: buf.String()}
	}
	if err == nil {
		return runResult{exited: true, code: 0, output: buf.String()}
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return runResult{exited: true, code: ee.ExitCode(), output: buf.String()}
	}
	t.Fatalf("running driverd: %v\n%s", err, buf.String())
	return runResult{}
}

// daemon is a driverd left running, so the arms that are about what it HOLDS
// can look at the disk while it holds it.
type daemon struct {
	cmd *exec.Cmd
	buf *lockedBuffer
}

func startDriverd(t *testing.T, root string) *daemon {
	t.Helper()
	cmd := exec.Command(driverdPath(t), "-root", root, "-listen", freeLoopbackAddr(t))
	buf := &lockedBuffer{}
	cmd.Stdout, cmd.Stderr = buf, buf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		// After the arm's own checks: a daemon that was killed, or that exited without releasing, leaves its claim.
		releaseOwnClaim(root, cmd.Process.Pid)
	})
	return &daemon{cmd: cmd, buf: buf}
}

// freeLoopbackAddr is 127.0.0.1 and a port that was free a moment ago, for a
// daemon an arm starts. The daemon refuses an empty port and port 0, which let
// the system pick one, so the arm picks it: it listens on port 0 itself, takes
// the port the system gave it and closes the listener. Another process could
// take that port before the daemon binds it; the daemon would then exit with
// its listen error, a failure that names itself.
func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("finding a free loopback port for the daemon: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("closing the listener that found the port %s: %v", addr, err)
	}
	return addr
}

// stop sends SIGTERM — the ORDINARY shutdown path, the one that releases — and
// returns everything the daemon said.
func (d *daemon) stop(t *testing.T) string {
	t.Helper()
	if err := d.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("signalling driverd: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- d.cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("driverd did not shut down cleanly: %v\n%s", err, d.buf.String())
		}
	case <-time.After(45 * time.Second):
		_ = d.cmd.Process.Kill()
		t.Fatalf("driverd did not exit on SIGTERM\n%s", d.buf.String())
	}
	return d.buf.String()
}

// lockedBuffer exists because os/exec writes from its own goroutine and the
// arms above read while the daemon runs.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// ---------------------------------------------------------------------------

// driverdPath builds the daemon under test, once per test binary.
var driverdBinary = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "driverd-seam-")
	if err != nil {
		return "", err
	}
	driverdDir = dir
	return build(dir, "driverd", "github.com/long-term-memory-structure/ltms-driver/cmd/driverd")
})

// driverdDir is the directory driverdBinary built the daemon in, and TestMain
// removes it when the run ends. It used to stay behind: every go test run that
// included this package left a driverd of about 12 MB in
// $TMPDIR/driverd-seam-*.
var driverdDir string

func driverdPath(t *testing.T) string {
	t.Helper()
	p, err := driverdBinary()
	if err != nil {
		t.Fatalf("the daemon under test could not be built, so this arm measured NOTHING: %v", err)
	}
	return p
}

func build(dir, name, pkg string) (string, error) {
	bin := filepath.Join(dir, name)
	out, err := exec.Command("go", "build", "-o", bin, pkg).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("go build -o %s %s: %v\n%s", bin, pkg, err, out)
	}
	return bin, nil
}

// ---------------------------------------------------------------------------

// installedRoot returns a root cmd/driver-install BUILT.
//
// ⛔ IT FAILS RATHER THAN SKIPS when it cannot get one, and that is this tree's
// own stated rule — cmd/driver-install/prohibitions_test.go: "A FAILURE, NOT A
// SKIP. The instrument being unavailable is not evidence that the property
// holds; a skipped arm is a green over a population of zero with a nicer name
// on it." The cost is stated where it belongs: on a machine without
// passwordless sudo these arms are RED, and the message says what they need.
//
// ⚠ PASSWORDLESS sudo IN EVERY CASE. With DRIVERD_SEAM_ROOT they use that root
// instead of installing one, and they still replace its driver.json, which is
// root's file, with sudo (replaceInstalledConfig). The message used to offer
// the variable as an alternative to sudo, and with it alone all four arms
// failed at their first `sudo -n cp`.
var installed = sync.OnceValues(installRoot)

// It takes a testing.TB so that TestEveryArmChecksTheClaimBeforeItTouchesTheRoot can drive it and read its refusal.
func installedRoot(t testing.TB) string {
	t.Helper()
	root, err := installed()
	if err != nil {
		t.Fatalf("no install root these arms can use, so this arm measured NOTHING: %v\n"+
			"They need passwordless sudo (`sudo -n`) in every case: with it they install a throwaway "+
			"root with cmd/driver-install and remove it, or, with %s=<a root you installed with `make install`>, "+
			"they use that root, replacing its driver.json with sudo for each arm and putting it back. "+
			"%s alone is not enough.",
			err, seamRootEnv, seamRootEnv)
	}
	// Before the arm writes anything in the root: a root whose daemon holds it is refused.
	if err := refuseAHeldClaim(root, builtRoot); err != nil {
		t.Fatalf("this arm measured NOTHING: %v", err)
	}
	return root
}

func installRoot() (string, error) {
	if r := os.Getenv(seamRootEnv); r != "" {
		if _, err := os.Stat(ident.InstallRecordPath(r)); err != nil {
			return "", fmt.Errorf("%s=%s carries no install record: %v", seamRootEnv, r, err)
		}
		if err := exec.Command("sudo", "-n", "true").Run(); err != nil {
			return "", fmt.Errorf("%s=%s is set, and `sudo -n` is unavailable: %v", seamRootEnv, r, err)
		}
		return r, nil
	}
	if err := exec.Command("sudo", "-n", "true").Run(); err != nil {
		return "", fmt.Errorf("%s is unset and `sudo -n` is unavailable: %v", seamRootEnv, err)
	}

	u, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		return "", err
	}
	g, err := user.LookupGroupId(u.Gid)
	if err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp("", "driverd-seam-root-")
	if err != nil {
		return "", err
	}
	installer, err := build(tmp, "driver-install", "github.com/long-term-memory-structure/ltms-driver/cmd/driver-install")
	if err != nil {
		return "", err
	}
	prompt := filepath.Join(tmp, "main.md")
	if err := os.WriteFile(prompt, []byte("the seam test's disposition file\n"), 0o644); err != nil {
		return "", err
	}

	root := filepath.Join(tmp, "root")
	builtRoot = root
	// ★ THE ELEVATED STAGE. chown to 0:0 is EPERM for anyone but root, which is
	// why this needs sudo and why an install root cannot be something the
	// substrate's own user produced.
	out, err := exec.Command("sudo", "-n", installer,
		"-root", root,
		"-account", u.Username,
		"-principal", u.Username,
		"-operator-group", g.Name,
		"-issuer", "local",
		"-prompt", prompt,
	).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("driver-install: %v\n%s", err, out)
	}
	return root, nil
}

// ---------------------------------------------------------------------------

// recordOf reads identity/install.json THROUGH ident's own type, so the test
// and the daemon read one schema. It is the second party at that file.
func recordOf(t *testing.T, root string) ident.InstallRecord {
	t.Helper()
	var rec ident.InstallRecord
	readJSON(t, ident.InstallRecordPath(root), &rec)
	return rec
}

func readJSON(t *testing.T, path string, into any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	if err := json.Unmarshal(b, into); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
}

func currentAccount(t *testing.T) string {
	t.Helper()
	u, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	return u.Username
}

func sudo(t *testing.T, args ...string) {
	t.Helper()
	out, err := exec.Command("sudo", append([]string{"-n"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("sudo -n %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func waitFor(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("waited %s for %s and it did not happen", limit, what)
}
