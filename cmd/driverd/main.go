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
	"syscall"
	"time"

	"driver/internal/config"
	"driver/internal/dag"
	"driver/internal/llm"
	"driver/internal/metrics"
	"driver/internal/server"
	"driver/internal/session"
)

func main() {
	var (
		root   = flag.String("root", ".", "driver root: holds driver.json, store/, workspace/")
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

	// An operator-supplied catalog wins over the embedded one: prices drift and
	// nobody should have to rebuild a binary to correct a number.
	must(llm.LoadCatalogOverride(filepath.Join(absRoot, "models.json")))

	if _, ok := llm.Lookup(cfg.Model); !ok {
		log.Fatalf("model %q is not in the catalog; known models:\n%s", cfg.Model, modelList())
	}
	info, _ := llm.Lookup(cfg.Model)
	if cfg.Secrets[info.Provider] == "" {
		log.Fatalf("no API key for provider %q — add it to %s or set the env var", info.Provider, cfg.SecretsFile)
	}

	store, err := dag.Open(cfg.StoreDir)
	must(err)
	rec, err := metrics.New(cfg.StoreDir)
	must(err)
	eng, err := session.New(cfg, store, rec)
	must(err)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sess, err := eng.Start(ctx, cfg.Model)
	must(err)

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           logRequests(server.New(cfg, eng, store, rec).Handler()),
		ReadHeaderTimeout: 10 * time.Second,
	}

	banner(cfg, sess, info)
	warnCaching(sess.Window, info)

	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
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
	log.Printf("stopped.")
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
