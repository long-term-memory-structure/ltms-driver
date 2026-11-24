// Command driverd is the ltms-driver daemon: it owns the session state, talks to
// the model providers over raw REST, and serves the API, the SSE stream and the
// web UI.
//
//	driverd -root /opt/driver/dev                # an install root `make install` made
//	driverd -root /opt/driver/dev -listen 127.0.0.1:9000 -open
//	driverd -root /opt/driver/dev -model anthropic:claude-haiku-4-5 -window 8000
//
// -root defaults to the current directory, and driverd refuses to start in a
// directory the installer did not make, the source tree among them: the
// refusal names `make install`.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/config"
	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
	"github.com/long-term-memory-structure/ltms-driver/internal/llm"
	"github.com/long-term-memory-structure/ltms-driver/internal/memory"
	"github.com/long-term-memory-structure/ltms-driver/internal/metrics"
	"github.com/long-term-memory-structure/ltms-driver/internal/owneronly"
	"github.com/long-term-memory-structure/ltms-driver/internal/perm"
	"github.com/long-term-memory-structure/ltms-driver/internal/server"
	"github.com/long-term-memory-structure/ltms-driver/internal/session"
	"github.com/long-term-memory-structure/ltms-driver/internal/version"
)

func main() {
	var (
		root   = flag.String("root", ".", "INSTALL root: the tree cmd/driver-install built — driver.json, identity/, var/")
		listen = flag.String("listen", "", "listen address (overrides driver.json)")
		model  = flag.String("model", "", "provider:model for the first lineage (overrides driver.json)")
		window = flag.Int("window", -1, "context window override in tokens; 0 disables the override")
		open   = flag.Bool("open", false, "open the web UI in the default browser at boot")
	)
	flag.Parse()

	absRoot, err := filepath.Abs(*root)
	must(err)

	cfg, err := config.Load(absRoot)
	must(err)
	if *listen != "" {
		cfg.Listen = *listen
	}
	if *model != "" {
		cfg.Model = *model
	}
	if *window >= 0 {
		cfg.WindowOverride = *window
	}

	// ★★ THE SEAM — see identity.go. This process now holds an ISSUED identity
	// and the singleton claim on this root for its whole lifetime, or it does
	// not start.
	//
	// ⚠ IT SITS AT THE TOP OF THE GAP BETWEEN config.Load AND dag.Open, NOT AT
	// THE BOTTOM, and the difference is measurable rather than aesthetic. The
	// three checks below it — the catalog override, the model lookup, the API
	// key — are each a log.Fatal INSIDE that same gap. Wired underneath them, a
	// boot with no install record would die of a missing API key instead, and
	// every negative test of this seam would go green for a reason that has
	// nothing to do with identity. That is the defect this category exists to
	// catch, built into the wiring where no test could see it.
	//
	// ⛔ must, and nothing softer. There is no third start-up state.
	id, claim, err := openIdentity(cfg)
	must(err)

	// ⚠ THE CLAIM MUST BE GIVEN BACK ON EVERY ORDINARY EXIT, and from here down
	// "ordinary" includes the fatals. takeClaim is an exclusive create with no
	// flock half (internal/ident claim.go: "a stale lock blocks a restart until
	// it is removed"), so a daemon that exits holding it leaves a root nobody
	// can open — and the three checks below this line are exactly the ones an
	// operator trips repeatedly while configuring a fresh install.
	//
	// OnceFunc, so the deferred call and an explicit one cannot both fire:
	// Claim.Release is an ERROR on a second call by design, and a clean
	// shutdown must not print one.
	releaseClaim := sync.OnceFunc(func() {
		if err := claim.Release(); err != nil {
			log.Printf("identity: giving back the claim on %s: %v", cfg.Root, err)
		}
	})
	defer releaseClaim()
	mustHoldingClaim := func(err error) {
		if err != nil {
			releaseClaim()
			log.Fatal(err)
		}
	}

	// ★★ THE SEAM INVARIANT, ENFORCED AT BOOT: "the installer creates
	// exactly one writable directory, and EVERY path the substrate writes to at
	// runtime is inside it."
	//
	// ⚠⚠ ITS SEAT IS THE WHOLE OF ITS VALUE, and the reasoning is the same one
	// written above the openIdentity call, in both directions.
	//
	// BELOW openIdentity, because ident.Open's requireInstalledDir is what makes
	// the run/ → var/ rename fail CLOSED: pointed at an install nobody migrated,
	// this daemon must refuse with the INSTALLER-OWNED-DIRECTORY refusal, naming
	// the party that creates var/. A layout complaint fired first would replace
	// that sentence with a different one and the seam's own negative test would
	// go green for the wrong reason.
	//
	// ABOVE the catalog, the model and the API key, because those three are
	// log.Fatal inside the same gap: seated under them, a half-migrated root —
	// var/ made, driver.json still saying run/ — would die of a missing API key
	// instead, and this refusal would have no population on the machines that
	// need it most. It is above every WRITER for the plainer reason: dag.Open
	// and prepareMemoryRoots CREATE what they are given.
	mustHoldingClaim(requireInsideMutableHalf(cfg))

	// Neither store_dir nor the workspace may be var/ itself or hold the secrets file, the lease or the claim file:
	// the agent's file tools reach everything in the workspace, and every local user can drive the agent.
	mustHoldingClaim(cfg.CheckStoreAndWorkspace())

	// The address the API listens on is its only fence: it has no authentication. The daemon judges the address it
	// will listen on, after -listen has overridden driver.json's, and names where that value came from. Its host must
	// be an IP address or localhost, because the API's guard takes the listen host as the daemon's own; localhost is
	// resolved there, and the server listens on the address that was checked, not on the name.
	listenAddr, err := checkListen(cfg, *listen != "")
	mustHoldingClaim(err)

	// An operator-supplied catalog wins over the embedded one: prices drift and
	// nobody should have to rebuild a binary to correct a number.
	mustHoldingClaim(llm.LoadCatalogOverride(filepath.Join(absRoot, "models.json")))

	if _, ok := llm.Lookup(cfg.Model); !ok {
		releaseClaim()
		log.Fatalf("model %q is not in the catalog; known models:\n%s", cfg.Model, modelList())
	}
	info, _ := llm.Lookup(cfg.Model)
	if cfg.Secrets[info.Provider] == "" {
		releaseClaim()
		log.Fatalf("no API key for provider %q — add it to %s or set the env var", info.Provider, cfg.SecretsFile)
	}

	// ★★ THE MEMORY SEAM — the memory design's boot step, and it is the FIRST
	// call to memory.NewRoot anywhere in this tree. The install id is taken off
	// the identity this process was ISSUED by openIdentity, above, and never
	// assembled from cfg: it is the authority segment of every mem:// and
	// txt:// address this daemon will ever write, so an id this process could
	// compose for itself would be an install id it issued itself — the same
	// reasoning that hands internal/server the id Open returned rather than a
	// copy.
	//
	// ⚠ IT SITS ABOVE dag.Open AND BELOW openIdentity, and both halves matter.
	// Below openIdentity because there is no install id before it. Above
	// dag.Open because perm.RegisterMemoryRoot panics after the first InScope
	// call, and every consumer of a permission boundary lives downstream of the
	// store — registering after them would be a fence installed behind the
	// traffic it is for.
	//
	// ★★ AND IT IS BUILT ON ident.MutableDir(cfg.Root), NOT ON cfg.Root — the
	// memory roots moved into the mutable half, and it is the whole of a live
	// defect's fix rather than a tidy-up. memory.Root resolves memory/,
	// transcripts/ and workspace/tasks/ against whatever install path it is
	// handed; handed the install ROOT it produced three directories at the top
	// of a root:root 0755 tree, where all three mkdirs below FAILED on every
	// real install, and it produced <root>/workspace/tasks while
	// internal/session was already creating cfg.Workspace — TWO directories
	// named workspace/, with different parents, and internal/memory's own const
	// block requires tasks/ to be "inside the sandbox root the file tools
	// already operate in". With the defaults now MutableDir-relative too,
	// cfg.Workspace and mr.Tasks()'s parent are one directory, and the second
	// workspace is gone.
	//
	// ⛔ internal/memory IS NOT EDITED FOR THIS. What it COMPUTES is the
	// internal/memory change's and the memory design's; what it is CONSTRUCTED
	// WITH is this call site's, and this line is the only place in the tree that
	// decides it.
	//
	// ⚠ A THIRD REASON THIS CALL MUST STAY BELOW openIdentity, acquired here:
	// prepareMemoryRoots MkdirAlls under this root, and MkdirAll would now
	// CREATE var/ itself — the very directory requireInstalledDir refuses to
	// start without, built by the process it is supposed to be fencing.
	memRoot, err := memory.NewRoot(ident.MutableDir(cfg.Root), id.InstallID())
	mustHoldingClaim(err)
	prepareMemoryRoots(memRoot)

	store, err := dag.Open(cfg.StoreDir)
	mustHoldingClaim(err)
	rec, err := metrics.New(cfg.StoreDir)
	mustHoldingClaim(err)
	// ★★ THE IDENTITY GOES DOWN, not just in. The change that wired the
	// identity into boot made this process hold an issued identity; on its own
	// that is a fact nothing downstream could see. The engine and the server
	// are both handed the SAME id — the one Open returned — and never a copy
	// assembled from cfg: internal/server reads Record().Origins as the closed
	// CORS allow-list, and an allow-list this process could assemble for itself
	// is an allow-list it issued itself.
	eng, err := session.New(cfg, id, memRoot, store, rec)
	mustHoldingClaim(err)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sess, err := eng.Start(ctx, cfg.Model)
	mustHoldingClaim(err)

	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           logRequests(server.New(cfg, id, eng, store, rec).Handler()),
		ReadHeaderTimeout: 10 * time.Second,
	}

	banner(cfg, sess, info)
	if listenAddr != cfg.Listen {
		fmt.Printf("  listening on %s, the address %s resolved to\n\n", listenAddr, cfg.Listen)
	}
	identityBanner(os.Stdout, id, claim)
	warnCaching(sess.Window, info)

	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			releaseClaim()
			log.Fatalf("listen: %v", err)
		}
	}()
	if *open {
		go openBrowser("http://" + cfg.Listen)
	}

	<-ctx.Done()
	log.Printf("shutting down…")

	shutCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := eng.Close(shutCtx); err != nil {
		log.Printf("session close: %v", err)
	}
	if err := srv.Shutdown(shutCtx); err != nil {
		log.Printf("http shutdown: %v", err)
	}

	// ⚠ LAST, AND EXPLICITLY RATHER THAN ONLY BY defer, so the root is free
	// before this process says it stopped. The deferred call above stays as the
	// panic path; OnceFunc makes the pair safe.
	//
	// ⛔ THE CRASH PATH LEAVES THE LOCK BEHIND. SIGKILL, a panic in a goroutine
	// with no recover, or a power cut all skip this line, and var/uspcs.lock
	// survives with a pid in it that nothing is allowed to trust. The flock
	// half that would drop the claim at process exit is NOT BUILT — internal/
	// ident claim.go says so and owns the fix — so recovery is an operator
	// removing that file. That is the safe half of the trade: the unsafe half
	// is two substrates writing one store.
	releaseClaim()
	log.Printf("stopped.")
}

// ---------------------------------------------------------------------------
// THE MEMORY ROOTS — the memory design's boot step and boot-registration rule,
// and the two instruments the memory-roots change and the root-kind change
// named as belonging HERE and nowhere else.
// ---------------------------------------------------------------------------

// memoryRootReg is one root and the KIND it is registered with.
//
// ★ THE PAIR IS A TYPE AND NOT TWO PARALLEL SLICES because the failure this
// whole file exists to prevent is a path meeting the wrong kind. Two slices
// indexed together is that failure with an off-by-one added to it.
type memoryRootReg struct {
	path string
	kind perm.RootKind
}

// memoryRootRegistrations IS THE LIST, and it is the only place in the tree
// where a memory root meets a RootKind.
//
// ⛔ THE KINDS ARE NOT A PREFERENCE AND THEY ARE NOT DERIVED. The root-kind
// decision of 2026-09-02 states the geometry: memory/ and transcripts/ admit
// NO SUBORDINATE SCOPE — nobody gets a slice, so the memory-write
// requirement's "only the main UUID" is the whole answer under them.
// workspace/tasks/ IS A DIRECTORY OF SLICES, one per task, and the task-folder
// requirement grants a subagent exactly its own ("to make/delete files and
// subfolder only within the a designated task specific folder"). perm refuses
// to guess this — RegisterMemoryRoot's case ③ and RootKind's own doc both say
// the registrar states the kind and the package never derives it — so the fact
// lives here, at the one call site, written down once.
//
// ⚠⚠ AND THIS IS THE LINE THE ROOT-KIND CHANGE NAMED AS UNGUARDABLE FROM INSIDE
// perm: "a root registered with the WRONG kind is a silent, plausible,
// wide-open fence, and perm cannot detect it." Registering memory/ as
// RootDelegable compiles, boots, passes every test in internal/perm, and opens
// the memory root to every actor whose Scope happens to name it. The instrument
// is TestBootRegistersTheThreeMemoryRootsWithTheirKinds, which asserts the
// kinds BEHAVIOURALLY — it asks InScope the question the kind exists to answer
// — and it lives beside this list on purpose.
func memoryRootRegistrations(mr memory.Root) []memoryRootReg {
	return []memoryRootReg{
		{mr.Memory(), perm.RootExclusive},
		{mr.Transcripts(), perm.RootExclusive},
		{mr.Tasks(), perm.RootDelegable},
	}
}

// prepareMemoryRoots is the whole of the boot sequence: create the three roots,
// register them with their kinds, then CHECK WHAT THE FENCE ACTUALLY HOLDS and
// REPORT what is missing.
//
// ⛔⛔ IT REPORTS AND DOES NOT REFUSE, AND THAT IS perm's OWN RULING RATHER THAN A
// SOFTENING. RegisterMemoryRoot case ③: "A PATH THAT DOES NOT EXIST IS ACCEPTED
// … at daemon boot 'not yet created' is the NORMAL case … and a boundary
// conditioned on the disk is a boundary that OPENS when the directory is
// removed." A fatal here would make the daemon refuse to start over a condition
// the permission package deliberately admits, and would put a second, stricter
// verdict on the far side of a seam from the one that owns it. InScope is
// arithmetic on strings and never touches the disk, so a root that does not
// exist still fences correctly; what is lost is A PLACE FOR THE WRITERS TO
// WRITE, and that is now a live cost rather than a future one.
//
// ⚠ THE WRITERS ARRIVED WITH THE CLOSE-WRITES CHANGE, AND THIS SENTENCE USED TO
// SAY THERE WERE NONE. Re-measured, same command, and the filter is the
// comment's own — the question is who calls these from OUTSIDE the package that
// defines them:
//
//	$ grep -rn 'WriteNode(\|CreateTranscript(' --include='*.go' . \
//	    | grep -v '^./internal/memory/'                         → 7 lines
//	    internal/session/close.go      e.mem.CreateTranscript    ← PRODUCTION
//	    internal/seal/seal.go          r.WriteNode               ← PRODUCTION
//	    cmd/driverd/memory_seam_test.go, four lines              ← this package's tests
//	    cmd/driverd/main.go            this comment's $ line     ← the command itself
//
// (Unfiltered, the same pattern is 25 lines: the 7 above, internal/memory's own
// tests, and the two definitions. The filter narrows, so the denominator is
// written down beside it.) The close ritual freezes its transcript at a txt://
// address and seals it, so an unwritable transcripts/ root no longer costs a
// hypothetical writer a hypothetical file: it costs THIS daemon the seal, and
// the close records transcript_sealed:false and carries on.
//
// ⛔ THE CONCLUSION IS UNCHANGED, AND IT DOES NOT REST ON THE COUNT. Report and
// do not refuse: perm's ruling admits a registered root that does not exist,
// the mkdir failure is reported here, and the close reports its own failure
// where it happens. Two verdicts on one condition, on two sides of a seam, is
// what a fatal here would create — and it would now break a daemon that can
// still run every window it is asked for.
//
// ⚠⚠ ON A ROOT cmd/driver-install BUILT, ALL THREE mkdirs USED TO FAIL, EVERY
// TIME, AND THE MUTABLE-HALF CHANGE IS WHY THEY NO LONGER DO. The install root
// is root:root 0755 and install.go says so in its own words: "the substrate can
// NEITHER CREATE NOR UNLINK inside it", and the memory design's on-disk layout
// placed memory/, transcripts/ and workspace/ at the top of that root. The
// roots are now built on ident.MutableDir(cfg.Root) — see the call to
// memory.NewRoot above, which carries the mutable-half change's decision — so
// all three land inside the one writable directory the installer creates and
// these mkdirs succeed on a real install.
//
// ⛔ THE REPORT BELOW IS KEPT ANYWAY, and keeping it is deliberate. Its
// population did not disappear with the collision: perm accepts a registered
// root that does not exist, so a fourth registration or a hand-spelled path is
// still invisible to everything but this stat — and its FIRST call is now the
// negative control that says so (memory_seam_test.go asserts the silence before
// it asserts the speech).
func prepareMemoryRoots(mr memory.Root) {
	regs := memoryRootRegistrations(mr)

	// ⚠ THE MODE IS internal/owneronly's (0700), as for everything the daemon
	// creates under var/: these are its own trees, and no command a member of the
	// operator group runs reads them from disk.
	var uncreatable []string
	for _, reg := range regs {
		if err := owneronly.MkdirAll(reg.path); err != nil {
			uncreatable = append(uncreatable, err.Error())
		}
	}

	for _, reg := range regs {
		// ⛔ EVERY REFUSAL HERE IS A PANIC BY perm's OWN DESIGN and that is
		// correct at boot: "a permission boundary that is malformed at boot
		// SHOULD stop the daemon: it will otherwise run with a fence that
		// matches nothing, and a fence that matches nothing is
		// indistinguishable, from inside, from a fence that is being honoured."
		// A malformed root is a different thing from a missing one, and only
		// the first is fatal.
		perm.RegisterMemoryRoot(reg.path, reg.kind)
	}

	if err := checkMemoryRoots(perm.MemoryRoots()); err != nil {
		log.Printf("\u26a0 memory: %v", err)
		if len(uncreatable) > 0 {
			log.Printf("\u26a0 memory: and this boot could not create them: %s\n"+
				"    these roots are built on the MUTABLE HALF (ident.MutableDir), which "+
				"cmd/driver-install creates <account>:<operator-group> 0710 \u2014 so a failure here is "+
				"NOT the old one, when these roots were built at the top of the root:root install root, and it "+
				"wants a look at that directory's owner and mode. The fence still holds \u2014 "+
				"InScope is arithmetic on strings \u2014 but nothing can write a memory node here.",
				strings.Join(uncreatable, "; "))
		}
	}
}

// ---------------------------------------------------------------------------
// ⓪ THE MUTABLE HALF — its seam invariant, as a boot-time refusal.
// ---------------------------------------------------------------------------

// seatedPath is one runtime write path together with the thing that SEATS it.
// The pair is a type because a refusal that names the path without naming the
// key the operator has to edit leaves the reader to find it — and the key is
// in a file this process cannot write.
type seatedPath struct {
	seat string
	path string
}

// configuredWritePaths is the population requireInsideMutableHalf judges, and
// its MEMBERSHIP is the whole of the design.
//
// ⛔ IT HOLDS ONLY THE PATHS THAT COME FROM OUTSIDE THIS BINARY. store_dir and
// workspace are driver.json's — the OPERATOR's file, root:<operator-group>
// 0644, which this process reads and must never write — and on every install
// made before the mutable-half change they still say run/. Every other runtime
// writer in the tree derives its path from one of these two (dag.Open,
// metrics.New, session.MkdirAll(cfg.Workspace), handoff's two files, tools'
// sandbox and notes.md) or from ident.MutableDir itself (var/lease.json,
// var/uspcs.lock, and the three memory roots, built from MutableDir in main's
// call to memory.NewRoot).
//
// ⚠⚠ AND THE ident-DERIVED PATHS ARE LEFT OUT ON PURPOSE. filepath.Join(
// MutableDir(root), …) is inside MutableDir(root) by arithmetic, so an arm over
// them CANNOT FAIL — the class this file already names in checkMemoryRoots'
// doc comment ("a guard that cannot fail is not a guard; it is a line that
// reads green forever"). Two paths that can fail is a smaller population than
// five and it is a population; five would have been a longer green over the
// same two.
//
// ⚠ REACH, STATED. It judges where a path is SEATED and nothing else. It cannot
// see a writer that takes no path from cfg at all — an exec'd command with its
// own working directory, for instance — and it cannot tell a var/store the
// operator moved the data into from a var/store dag.Open created empty this
// morning. Both are stated here rather than implied by a green.
func configuredWritePaths(cfg *config.Config) []seatedPath {
	return []seatedPath{
		{"driver.json store_dir", cfg.StoreDir},
		{"driver.json workspace", cfg.Workspace},
	}
}

// requireInsideMutableHalf is ⓪ as a refusal: every configured runtime write
// path is inside the one writable directory the installer creates, or this
// daemon does not start.
//
// ★ WHY REFUSE RATHER THAN REPORT, when prepareMemoryRoots, above,
// deliberately does the opposite. That one reports because perm's own ruling
// says a nonexistent root is the normal case at boot and a boundary conditioned
// on the disk OPENS when a directory is removed. This one is not about the
// disk: it is arithmetic on two strings, its answer cannot change between the
// check and the write, and what it catches is a daemon about to CREATE a store
// somewhere the installer never fenced. dag.Open creates what it is given, so a
// report here would be a sentence in a log beside a store being written to the
// wrong place.
//
// ⚠ THE ZERO DENOMINATOR IS AN ERROR, for the same reason it is at
// checkMemoryRoots: a loop over an empty population passes while measuring
// nothing, and the population here is a literal list one edit away from empty.
func requireInsideMutableHalf(cfg *config.Config) error {
	mutable := ident.MutableDir(cfg.Root)

	paths := configuredWritePaths(cfg)
	if len(paths) == 0 {
		return fmt.Errorf("the mutable-half check ran over NO paths: %s would be a fence over "+
			"nothing, and a green from it would say only that the list is empty", mutable)
	}

	var bad []string
	for _, sp := range paths {
		if !insideDir(mutable, sp.path) {
			bad = append(bad, fmt.Sprintf("%s = %s", sp.seat, sp.path))
		}
	}
	if len(bad) == 0 {
		return nil
	}
	return fmt.Errorf("this daemon writes outside the mutable half: %s\n"+
		"  the installer creates exactly ONE writable directory, %s (<account>:<operator-group> 0710), "+
		"and every path the substrate writes at runtime belongs inside it. The rest of the install "+
		"root is root:root 0755, where this process can neither create nor unlink.\n"+
		"  ⚠ IF THIS SAYS run/: that directory was RENAMED to var/ because everything under it "+
		"PERSISTS — lease.json, secrets.txt, workspace/ and store/, the append-only DAG — while "+
		"run/ means \"cleared at boot\" to systemd, tmpfiles.d and every backup glob. Moving the "+
		"data and editing driver.json is the OPERATOR's, by hand; this process does not migrate an "+
		"install and does not start on half of one",
		strings.Join(bad, "; "), mutable)
}

// checkListen is config.CheckListen on the address this daemon will listen on, with the seat and the fix named for
// where that value came from: the -listen flag when it was given, else driver.json's listen. It returns the address to
// listen on: cfg.Listen when its host is an IP address, else the loopback address localhost resolved to (any other
// name is refused).
func checkListen(cfg *config.Config, fromFlag bool) (string, error) {
	if fromFlag {
		return config.CheckListen("the -listen flag", cfg.Listen,
			"start driverd with -listen 127.0.0.1:8178, or without -listen to use driver.json's listen")
	}
	path := filepath.Join(cfg.Root, "driver.json")
	return config.CheckListen("driver.json listen", cfg.Listen,
		fmt.Sprintf("set \"listen\" to \"127.0.0.1:8178\" in %s (sudoedit %s), then start driverd -root %s again", path, path, cfg.Root))
}

// insideDir reports whether p is dir or a path beneath it.
//
// ★ filepath.Rel AND NOT strings.HasPrefix. "<root>/var-old/store" carries
// "<root>/var" as a string prefix and is not inside it, and the fence that
// admitted it would be admitting a directory with a different owner.
func insideDir(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkMemoryRoots is RegisterMemoryRoot's case ③ closed, and WHERE IT IS
// SEATED IS THE WHOLE OF ITS VALUE.
//
// RegisterMemoryRoot's doc comment says the missing instrument is "a stat at
// boot, beside the mkdir, in cmd/driverd", because perm "cannot tell a typo'd
// root from a not-yet-created one, and NOTHING IN THIS PACKAGE CAN".
//
// ⛔⛔ SEATED LITERALLY — stat the same list the mkdir above just created — IT
// CANNOT FAIL. os.MkdirAll over those three paths makes os.Stat of those three
// paths succeed unconditionally, and a guard that cannot fail is not a guard;
// it is a line that reads green forever. That is this project's own measured
// class (an axis that cannot fail against its corpus describes the lens, not
// the subject), and it is the reason this function's ARGUMENT is
// perm.MemoryRoots() and not regs.
//
// ★ SEATED ON perm.MemoryRoots() IT CAN FAIL, and it fails on exactly the case
// the memory-roots change could not reach: the two lists now come from
// different sides of the seam, so they can disagree. Everything this boot
// deliberately created exists by construction — therefore a registered root
// that is MISSING is, by elimination, a root that came from somewhere other
// than the mkdir: a fourth registration, a hand-spelled path, a typo. That is
// the discrimination RegisterMemoryRoot's doc says perm cannot make, and this
// is where the two facts finally sit side by side.
//
// ⚠ AND THE ZERO DENOMINATOR IS AN ERROR. An empty registry passes a loop over
// it while checking nothing — the shape the identity design's substrate-only
// rule already carries a guard for ("the test MUST fail when
// len(perm.MemoryRoots()) == 0"). A daemon that reached this line with no roots
// registered has a memory-write fence over nothing.
func checkMemoryRoots(roots []string) error {
	if len(roots) == 0 {
		return errors.New("no memory root is registered: the rule that only the substrate writes under an " +
			"exclusive memory root would be a fence over nothing, " +
			"and every InScope answer under it would be a pass that measured no root")
	}
	var bad []string
	for _, p := range roots {
		fi, err := os.Stat(p)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", p, err))
			continue
		}
		if !fi.IsDir() {
			bad = append(bad, fmt.Sprintf("%s: not a directory", p))
		}
	}
	if len(bad) > 0 {
		// ⚠ THE MESSAGE STATES WHAT WAS MEASURED AND NAMES THE TWO CAUSES
		// WITHOUT CHOOSING BETWEEN THEM. A registered root can be missing
		// because this boot could not create it, or because it was never one of
		// the paths this boot creates — a typo, or a registration from
		// somewhere else. The stat cannot tell those apart; the caller can,
		// because it holds the mkdir's own errors, and it adds them when it has
		// them. Writing one of the two causes into the measurement's own
		// sentence would give a guess the measurement's authority.
		return fmt.Errorf("registered memory root(s) are not present on disk: %s\n"+
			"  perm accepts a nonexistent root by design (RegisterMemoryRoot case ③, \"nothing here stats it\") "+
			"and says the instrument belongs here. Either this boot could not create them, or a path was "+
			"registered that this boot does not create at all",
			strings.Join(bad, "; "))
	}
	return nil
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		h.ServeHTTP(w, r)
		if r.URL.Path != "/api/stream" && r.URL.Path != "/api/status" {
			log.Printf("%s %s (%s)", r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
		}
	})
}

func banner(cfg *config.Config, s *session.Session, info llm.ModelInfo) {
	fmt.Printf(`
ltms-driver %s — context window lifecycle over raw REST

  listen      http://%s
  lineage     %s
  session     %s  (window #%d)
  model       %s  [%s]
  window      %d tokens%s
  thresholds  notice %.0f%%  warn %.0f%%  handoff %.0f%%
  store       %s
  workspace   %s
  pricing     %s (%s)

  drive it:   driver chat        watch it:  driver watch
  cost:       driver cost        verify:    driver verify

`,
		version.Version, cfg.Listen, s.Lineage, s.ID, s.Ordinal, s.ModelKey, info.Provider,
		s.Window, overrideNote(cfg, info), s.Thresholds.Notice*100, s.Thresholds.Warn*100,
		s.Thresholds.Handoff*100, cfg.StoreDir, cfg.Workspace, info.PricedAt, info.Confidence)
}

// warnCaching says out loud when the configured window cannot reach the
// provider's caching floor. Below it nothing caches and nothing complains, so
// the only symptom is a bill — which is precisely the kind of silence worth
// spending three lines of banner on.
func warnCaching(window int, info llm.ModelInfo) {
	if info.MinCachePrefix <= 0 {
		return
	}
	if window < info.MinCachePrefix*2 {
		fmt.Printf("  \u26a0 %s caches nothing below ~%d prompt tokens, and this window is %d.\n"+
			"    Expect no cache reads: every turn pays full input price. Raise -window to change that.\n\n",
			info.Key, info.MinCachePrefix, window)
	}
}

func overrideNote(cfg *config.Config, info llm.ModelInfo) string {
	if cfg.WindowOverride > 0 && cfg.WindowOverride < info.ContextWindow {
		return fmt.Sprintf("  (override; the model's real window is %d)", info.ContextWindow)
	}
	return ""
}

func modelList() string {
	var s string
	for _, m := range llm.Models() {
		s += "  " + m.Key + "\n"
	}
	return s
}

func openBrowser(url string) {
	time.Sleep(300 * time.Millisecond)
	_ = exec.Command("xdg-open", url).Start()
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
