package main

// THE MUTABLE-HALF SEAM TEST — its seam invariant, in both directions.
//
//	The installer creates exactly one writable directory, and EVERY path the
//	substrate writes to at runtime is inside it.
//
// ⚠⚠ IT IS TWO INSTRUMENTS AND NOT ONE, and the split is forced by the same
// argument seam_test.go opens with. A test that calls requireInsideMutableHalf
// directly stays GREEN with the call deleted from main — the boot would then
// create a store wherever driver.json pointed and nothing would say so — so the
// unit arms below are paired with an arm that starts the REAL DAEMON and judges
// what it wrote to disk. The first says the predicate is right; only the second
// says it is wired.
//
// ⛔ THIS FILE ADDS NO TestMain. seam_test.go has the package's one TestMain and
// its fixtures (installedRoot, runDriverd, startDriverd, substrateConfig) are
// reused verbatim rather than re-cut here: a second root-builder would be a
// second definition of what an installed root is, in the file whose subject is
// two parties spelling one layout once.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/config"
	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
	"github.com/long-term-memory-structure/ltms-driver/internal/memory"
)

// ---------------------------------------------------------------------------
// ① THE PREDICATE — both directions, with its own denominator asserted.
// ---------------------------------------------------------------------------

// TestTheMutableHalfCheckJudgesEveryBrokenSeating is the first direction of the
// gate the mutable-half change had to pass (red against a deliberately broken
// seam, then green): a writable path seated OUTSIDE the mutable half is caught.
//
// ★ THE FIRST CASE IS THE SEATING BEFORE THE MUTABLE-HALF CHANGE, SPELLED OUT.
// config.Default used to return filepath.Join(root, "store") and
// filepath.Join(root, "workspace") — the memory design's on-disk layout, at the
// top of a root:root 0755 install root — and this arm is what a revert to it
// runs into. The second case is the live one: every install made before this
// change carries "run/store" in its driver.json, and after the rename that path
// is a directory the installer no longer makes.
func TestTheMutableHalfCheckJudgesEveryBrokenSeating(t *testing.T) {
	const root = "/opt/driver/dev"
	mutable := ident.MutableDir(root)

	cfgWith := func(store, workspace string) *config.Config {
		return &config.Config{Root: root, StoreDir: store, Workspace: workspace}
	}

	for _, c := range []struct {
		name    string
		cfg     *config.Config
		wantErr bool
		wantSub string
	}{
		{
			name: "the seating this change makes",
			cfg:  cfgWith(filepath.Join(mutable, "store"), filepath.Join(mutable, "workspace")),
		},
		{
			name:    "the memory design's layout tree, at the top of the install root",
			cfg:     cfgWith(filepath.Join(root, "store"), filepath.Join(root, "workspace")),
			wantErr: true, wantSub: "store_dir",
		},
		{
			name:    "an un-migrated install, still saying run/",
			cfg:     cfgWith(filepath.Join(root, "run", "store"), filepath.Join(root, "run", "workspace")),
			wantErr: true, wantSub: "run/",
		},
		{
			name:    "one of the two, so a check that stops at the first is caught",
			cfg:     cfgWith(filepath.Join(mutable, "store"), filepath.Join(root, "workspace")),
			wantErr: true, wantSub: "workspace",
		},
		{
			name:    "an absolute path somewhere else entirely",
			cfg:     cfgWith("/var/tmp/driver-store", filepath.Join(mutable, "workspace")),
			wantErr: true, wantSub: "/var/tmp/driver-store",
		},
		{
			// ★ THE PREFIX CASE, AND IT IS WHY insideDir USES filepath.Rel.
			// "<root>/var-old/store" carries "<root>/var" as a STRING prefix
			// and is not inside it — a sibling directory with a different owner,
			// admitted by every strings.HasPrefix version of this check.
			name:    "a sibling whose name merely starts with the mutable half's",
			cfg:     cfgWith(mutable+"-old/store", filepath.Join(mutable, "workspace")),
			wantErr: true, wantSub: "-old",
		},
		{
			// The escape spelled with dot-dot, which Rel normalises away and a
			// naive Clean-then-prefix check would admit.
			name:    "a path that climbs back out of the mutable half",
			cfg:     cfgWith(filepath.Join(mutable, "..", "store"), filepath.Join(mutable, "workspace")),
			wantErr: true, wantSub: "store",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := requireInsideMutableHalf(c.cfg)
			if c.wantErr && err == nil {
				t.Fatalf("requireInsideMutableHalf accepted store_dir=%q workspace=%q — "+
					"the daemon would go on to CREATE it there (dag.Open creates what it is given), "+
					"outside the one directory cmd/driver-install fences",
					c.cfg.StoreDir, c.cfg.Workspace)
			}
			if !c.wantErr {
				if err != nil {
					t.Fatalf("requireInsideMutableHalf refused the seating this change makes: %v", err)
				}
				return
			}
			if !strings.Contains(err.Error(), c.wantSub) {
				t.Errorf("the refusal does not name %q, so a reader cannot tell which key to edit:\n%v",
					c.wantSub, err)
			}
			// Every refusal must name the directory the path was measured
			// against. A complaint that says only "outside" leaves the operator
			// with nowhere to put it.
			if !strings.Contains(err.Error(), mutable) {
				t.Errorf("the refusal does not name the mutable half %q:\n%v", mutable, err)
			}
		})
	}
}

// TestTheMutableHalfCheckHasAPopulation is the zero-denominator arm, and it is
// the one this project has found missing before.
//
// configuredWritePaths is a literal list one edit away from empty, and a loop
// over an empty list returns nil having measured nothing — a guard that reads
// green over no paths at all. Both halves are asserted: the list is not empty,
// and the checker refuses when it is.
func TestTheMutableHalfCheckHasAPopulation(t *testing.T) {
	cfg := &config.Config{
		Root:      "/opt/driver/dev",
		StoreDir:  filepath.Join(ident.MutableDir("/opt/driver/dev"), "store"),
		Workspace: filepath.Join(ident.MutableDir("/opt/driver/dev"), "workspace"),
	}
	paths := configuredWritePaths(cfg)
	if len(paths) == 0 {
		t.Fatal("configuredWritePaths returned nothing — requireInsideMutableHalf's green is a " +
			"green over an empty population, which is the shape it exists to prevent")
	}
	for _, sp := range paths {
		if sp.seat == "" || sp.path == "" {
			t.Errorf("a seated path with an empty half: %+v — the refusal it produces would name "+
				"either no key or no path", sp)
		}
	}

	// And the checker itself, over the population it must refuse: a Config with
	// nothing seated is not a Config that satisfies ⓪, it is one nothing asked.
	empty := &config.Config{Root: "/opt/driver/dev"}
	if err := requireInsideMutableHalf(empty); err == nil {
		t.Error("requireInsideMutableHalf accepted a Config with no store_dir and no workspace")
	}
}

// TestTheTwoWorkspacesAreOneDirectory is the second half of the memory roots'
// move into the mutable half, and it is an agreement between two packages
// rather than a restatement of either.
//
// ⛔ THE DEFECT IT CLOSES, both ends of it: internal/session MkdirAll's
// cfg.Workspace, and memory.Root.Tasks() returns <install>/workspace/tasks.
// Built on the install ROOT those were two directories with the same name and
// different parents — while internal/memory's own const block requires tasks/
// to be "inside the sandbox root the file tools already operate in". Built on
// the MUTABLE HALF, and with config's defaults MutableDir-relative, they are
// one directory.
//
// ★ NEITHER SIDE IS SPELLED HERE. config.Default answers for the sandbox root
// and memory.Root answers for the task root; this test only asks whether the
// two answers are the same place. A literal "var/workspace/tasks" would be a
// third copy of the layout and would agree with a drift in either package.
func TestTheTwoWorkspacesAreOneDirectory(t *testing.T) {
	const root = "/opt/driver/dev"
	id, err := ident.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	// Constructed the way cmd/driverd's boot constructs it — MutableDir, not
	// the install root.
	mr, err := memory.NewRoot(ident.MutableDir(root), id)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default(root)

	if !insideDir(cfg.Workspace, mr.Tasks()) {
		t.Errorf("memory.Root.Tasks() = %q is not under cfg.Workspace = %q.\n"+
			"  internal/session MkdirAlls cfg.Workspace and internal/memory writes under Tasks(); "+
			"two directories named workspace/ with different parents is the defect the memory roots' move into the mutable half exists "+
			"to kill, and the task-folder requirement's folder must be inside the sandbox root the file tools "+
			"already operate in", mr.Tasks(), cfg.Workspace)
	}

	// And every memory root is inside the mutable half, which is the ⓪ half of
	// the same fact. Roots() is memory's own set, so a fourth root added there
	// arrives here without this file being edited.
	mutable := ident.MutableDir(root)
	if len(mr.Roots()) == 0 {
		t.Fatal("memory.Root.Roots() is empty, so the loop below measures nothing")
	}
	for _, p := range mr.Roots() {
		if !insideDir(mutable, p) {
			t.Errorf("memory root %q is outside the mutable half %q — on a root cmd/driver-install "+
				"built, its MkdirAll fails and nothing can write a memory node", p, mutable)
		}
	}
}

// ---------------------------------------------------------------------------
// ② WIRED — the real daemon, against a root cmd/driver-install actually built.
// ---------------------------------------------------------------------------

// TestBootSeatsEveryRuntimeWritePathInsideTheMutableHalf is the arm that cannot
// be satisfied by a correct predicate nobody calls.
//
// It starts the shipped binary against an installed root, lets it reach the
// point where it has created everything it creates, and then judges the DISK:
// the store, the workspace, the three memory roots and the identity files are
// all inside the mutable half, and NOTHING was made at the top of the install
// root. The last clause is the one that would have been red before the
// mutable-half change — the memory roots were built from cfg.Root, so a boot
// tried (and failed) to make <root>/memory, <root>/transcripts and
// <root>/workspace.
//
// ⛔ IT FAILS RATHER THAN SKIPS without an install root; that is this tree's
// stated rule and seam_test.go's installedRoot carries the message.
func TestBootSeatsEveryRuntimeWritePathInsideTheMutableHalf(t *testing.T) {
	root := installedRoot(t)
	account := recordOf(t, root).Principal.Name

	installSubstrateConfig(t, root, identityBlock{
		principalName: account,
		issuer:        "local",
		leaseTTL:      "12h",
	})

	d := startDriverd(t, root)
	mutable := ident.MutableDir(root)

	// The claim is the last thing Open takes, so its appearance means the boot
	// is past the seam; the memory roots are made later in the same boot
	// (memory.NewRoot, then prepareMemoryRoots).
	waitFor(t, 30*time.Second, "the daemon to get past the seam", func() bool {
		_, err := os.Stat(filepath.Join(mutable, "uspcs.lock"))
		return err == nil
	})
	waitFor(t, 30*time.Second, "the memory roots to be created", func() bool {
		_, err := os.Stat(filepath.Join(mutable, "memory"))
		return err == nil
	})

	// ⓪ DIRECTION ONE — everything the daemon wrote is INSIDE.
	for _, rel := range []string{
		"store", "workspace", "memory", "transcripts",
		filepath.Join("workspace", "tasks"),
		"lease.json", "uspcs.lock",
	} {
		p := filepath.Join(mutable, rel)
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was not created inside the mutable half: %v", p, err)
		}
	}

	// ⓪ DIRECTION TWO — and NOTHING was written outside it. The install root's
	// top level is root:root 0755 and the plan puts exactly three names there.
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("the install root reads empty, so the loop below measured nothing")
	}
	// ★ THE PERMITTED SET IS THE INSTALLER'S PLAN PLUS THE OPERATOR'S ONE FILE,
	// and the mutable half's name is taken from ident rather than typed, so a
	// later rename does not turn this arm into a complaint about var/ itself.
	permitted := map[string]bool{
		"identity":           true, // the immutable half
		"driver.json":        true, // the operator's file, written by `make install`
		ident.MutableDir(""): true, // the one writable directory
	}
	var strays []string
	for _, e := range entries {
		if !permitted[e.Name()] {
			strays = append(strays, e.Name())
		}
	}
	if len(strays) > 0 {
		t.Errorf("the daemon made %v at the top of the install root %s.\n"+
			"  cmd/driver-install owns that directory root:root 0755 and plans exactly "+
			"identity/ + install.json + %s; anything else is a path the substrate writes that "+
			"nothing fences — and before the mutable-half change these were memory/, transcripts/ and workspace/, "+
			"built from cfg.Root", strays, root, ident.MutableDir(""))
	}

	out := d.stop(t)
	if strings.Contains(out, "memory:") {
		t.Errorf("boot reported something about the memory roots, which on a correctly seated "+
			"install it has nothing to say about:\n%s", out)
	}
}

// TestBootRefusesAnUnmigratedConfiguration is the wiring proof for the
// predicate, and it is the state a real operator lands in: `make install` has
// re-run, the mutable half exists under its new name, and driver.json still
// says run/ because moving the DAG is a deliberate act nobody has performed.
//
// ⛔ THE DAEMON MUST REFUSE, NOT CREATE. dag.Open creates what it is given, so
// without this refusal the daemon would make <root>/run/store — which on an
// installed root is EPERM at the top of a root:root 0755 tree, and on any root
// where it is not, is an empty DAG that reads green while the real one sits
// beside it.
func TestBootRefusesAnUnmigratedConfiguration(t *testing.T) {
	root := installedRoot(t)
	account := recordOf(t, root).Principal.Name

	// The whole config, exactly as installSubstrateConfig writes it, with the
	// three paths put back the way they were before the mutable-half change.
	var cfg map[string]any
	if err := json.Unmarshal(substrateConfig("run/secrets.txt", identityBlock{
		principalName: account, issuer: "local", leaseTTL: "12h",
	}), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["store_dir"] = "run/store"
	cfg["workspace"] = "run/workspace"
	body, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	replaceInstalledConfig(t, root, append(body, '\n'))

	r := runDriverd(t, root, 30*time.Second)
	if !r.exited || r.code == 0 {
		t.Fatalf("driverd started with store_dir=run/store on a root whose mutable half is %s "+
			"(exited=%v code=%d)\n%s", ident.MutableDir(root), r.exited, r.code, r.output)
	}
	for _, want := range []string{"outside the mutable half", "store_dir", "run/store"} {
		if !strings.Contains(r.output, want) {
			t.Errorf("the refusal does not mention %q, so it is not this refusal\n%s", want, r.output)
		}
	}
	// AND IT REFUSED WITHOUT CREATING. The proof that the check is above the
	// writers and not beside them.
	if _, err := os.Stat(filepath.Join(root, "run")); err == nil {
		t.Errorf("%s exists — the daemon created the directory it was refusing about",
			filepath.Join(root, "run"))
	}
	// AND IT GAVE THE CLAIM BACK. A refusal that keeps the lock leaves a root
	// nobody can open, which is main.go's mustHoldingClaim and not its must.
	if _, err := os.Stat(filepath.Join(ident.MutableDir(root), "uspcs.lock")); err == nil {
		t.Errorf("the claim survived the refused start, so the root is now unopenable")
	}
	t.Logf("refused, exit %d", r.code)
}
