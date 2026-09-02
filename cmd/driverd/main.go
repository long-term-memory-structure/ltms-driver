// Command driverd is the go-driver daemon: it owns the session state, talks to
// the model providers over raw REST, and serves the API, the SSE stream and the
// web UI.
//
//	driverd                      # defaults, from ./driver.json
//	driverd -listen :9000 -open  # different port, open the UI
//	driverd -model anthropic:claude-haiku-4-5 -window 8000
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

	"driver/internal/config"
	"driver/internal/dag"
	"driver/internal/llm"
	"driver/internal/memory"
	"driver/internal/metrics"
	"driver/internal/perm"
	"driver/internal/server"
	"driver/internal/session"
)

func main() {
	var (
		root   = flag.String("root", ".", "INSTALL root: the tree cmd/driver-install built — driver.json, identity/, run/")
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

	// ★★ THE MEMORY SEAM — A2 §5.1's M2, and it is the FIRST call to
	// memory.NewRoot anywhere in this tree. The install id is taken off the
	// identity this process was ISSUED thirty lines up and never assembled from
	// cfg: it is the authority segment of every mem:// and txt:// address this
	// daemon will ever write, so an id this process could compose for itself
	// would be an install id it issued itself — the same reasoning that hands
	// internal/server the id Open returned rather than a copy.
	//
	// ⚠ IT SITS ABOVE dag.Open AND BELOW openIdentity, and both halves matter.
	// Below openIdentity because there is no install id before it. Above
	// dag.Open because perm.RegisterMemoryRoot panics after the first InScope
	// call, and every consumer of a permission boundary lives downstream of the
	// store — registering after them would be a fence installed behind the
	// traffic it is for.
	memRoot, err := memory.NewRoot(cfg.Root, id.InstallID())
	mustHoldingClaim(err)
	prepareMemoryRoots(memRoot)

	store, err := dag.Open(cfg.StoreDir)
	mustHoldingClaim(err)
	rec, err := metrics.New(cfg.StoreDir)
	mustHoldingClaim(err)
	// ★★ THE IDENTITY GOES DOWN, not just in. I1 made this process hold an
	// issued identity; on its own that is a fact nothing downstream could see.
	// The engine and the server are both handed the SAME id — the one Open
	// returned — and never a copy assembled from cfg: internal/server reads
	// Record().Origins as the closed CORS allow-list, and an allow-list this
	// process could assemble for itself is an allow-list it issued itself.
	eng, err := session.New(cfg, id, store, rec)
	mustHoldingClaim(err)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sess, err := eng.Start(ctx, cfg.Model)
	mustHoldingClaim(err)

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           logRequests(server.New(cfg, id, eng, store, rec).Handler()),
		ReadHeaderTimeout: 10 * time.Second,
	}

	banner(cfg, sess, info)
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
	// with no recover, or a power cut all skip this line, and run/uspcs.lock
	// survives with a pid in it that nothing is allowed to trust. The flock
	// half that would drop the claim at process exit is NOT BUILT — internal/
	// ident claim.go says so and owns the fix — so recovery is an operator
	// removing that file. That is the safe half of the trade: the unsafe half
	// is two substrates writing one store.
	releaseClaim()
	log.Printf("stopped.")
}

// ---------------------------------------------------------------------------
// THE MEMORY ROOTS — A2's M2/I3, and the two instruments C9 and C9b named as
// belonging HERE and nowhere else.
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
// ⛔ THE KINDS ARE NOT A PREFERENCE AND THEY ARE NOT DERIVED. C9b's ruling
// states the geometry: memory/ and transcripts/ admit NO SUBORDINATE SCOPE —
// nobody gets a slice, so 14(e)'s "only the main UUID" is the whole answer under
// them. workspace/tasks/ IS A DIRECTORY OF SLICES, one per task, and clause
// 12(b) grants a subagent exactly its own ("to make/delete files and subfolder
// only within the a designated task specific folder"). perm refuses to guess
// this — RegisterMemoryRoot's case ③ and RootKind's own doc both say the
// registrar states the kind and the package never derives it — so the fact
// lives here, at the one call site, written down once.
//
// ⚠⚠ AND THIS IS THE LINE C9b NAMED AS UNGUARDABLE FROM INSIDE perm: "a root
// registered with the WRONG kind is a silent, plausible, wide-open fence, and
// perm cannot detect it." Registering memory/ as RootDelegable compiles, boots,
// passes every test in internal/perm, and opens the memory root to every actor
// whose Scope happens to name it. The instrument is
// TestBootRegistersTheThreeMemoryRootsWithTheirKinds, which asserts the kinds
// BEHAVIOURALLY — it asks InScope the question the kind exists to answer — and
// it lives beside this list on purpose.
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
// exist still fences correctly; what is lost is a place for the WRITERS to
// write, and there is no writer yet (measured: nothing outside internal/memory
// calls WriteNode or CreateTranscript).
//
// ⚠⚠ AND ON A ROOT cmd/driver-install BUILT, ALL THREE mkdirs FAIL, EVERY TIME.
// The install root is root:root 0755 and install.go says so in its own words:
// "the substrate can NEITHER CREATE NOR UNLINK inside it". A2 §2.3 places
// memory/, transcripts/ and workspace/ at the top of that root. The Makefile
// already writes the same sentence about store/ — "store_dir, workspace and
// secrets_file all point INSIDE run/. That is forced by the split root rather
// than chosen — the top of the root is root:root 0755 and the daemon cannot make
// a store there" — and it applies verbatim to these three. THE COLLISION IS
// REPORTED HERE AND NOT RESOLVED HERE: where the memory lives is A2's
// (perm/capability.go:21, "WHERE the memory lives is A2's; the predicate is
// ours"), and an integrator that quietly re-based the roots onto run/ would be
// deciding a layout question in the one file nobody reads for layout.
func prepareMemoryRoots(mr memory.Root) {
	regs := memoryRootRegistrations(mr)

	// ⚠ THE MODE IS internal/memory's dirMode (0755). These are the substrate's
	// own trees and the writers under them are internal/memory's, which use 0755
	// for directories and 0644 for files.
	var uncreatable []string
	for _, reg := range regs {
		if err := os.MkdirAll(reg.path, 0o755); err != nil {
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
				"    the install root is root:root 0755 by cmd/driver-install's design "+
				"(\"the substrate can neither create nor unlink inside it\"), and A2 \u00a72.3 places "+
				"memory/, transcripts/ and workspace/ at the top of it. The fence still holds \u2014 "+
				"InScope is arithmetic on strings \u2014 but nothing can write a memory node here.",
				strings.Join(uncreatable, "; "))
		}
	}
}

// checkMemoryRoots is C9's case ③ closed, and WHERE IT IS SEATED IS THE WHOLE
// OF ITS VALUE.
//
// C9's doc comment says the missing instrument is "a stat at boot, beside the
// mkdir, in cmd/driverd", because perm "cannot tell a typo'd root from a
// not-yet-created one, and NOTHING IN THIS PACKAGE CAN".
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
// C9 could not reach: the two lists now come from different sides of the seam,
// so they can disagree. Everything this boot deliberately created exists by
// construction — therefore a registered root that is MISSING is, by
// elimination, a root that came from somewhere other than the mkdir: a fourth
// registration, a hand-spelled path, a typo. That is the discrimination C9 says
// perm cannot make, and this is where the two facts finally sit side by side.
//
// ⚠ AND THE ZERO DENOMINATOR IS AN ERROR. An empty registry passes a loop over
// it while checking nothing — the shape A1's own I5 already carries a guard for
// ("the test MUST fail when len(perm.MemoryRoots()) == 0"). A daemon that
// reached this line with no roots registered has a 14(e) fence over nothing.
func checkMemoryRoots(roots []string) error {
	if len(roots) == 0 {
		return errors.New("no memory root is registered: clause 14(e)'s boundary would be a fence over nothing, " +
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
go-driver 0.2 — context window lifecycle over raw REST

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
		cfg.Listen, s.Lineage, s.ID, s.Ordinal, s.ModelKey, info.Provider,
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
