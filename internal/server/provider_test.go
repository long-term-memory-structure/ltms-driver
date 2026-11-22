package server

// NO READ REACHES THE PROVIDER: what a web page can make this daemon do without changing state.
//
// guard checks the Origin and the body only on a method that changes state, because a read from another origin
// is answered without Access-Control-Allow-Origin and the page cannot see the reply. That holds for what a page
// may READ; it says nothing about what the handler DOES. GET /api/balance read the DeepSeek balance with the
// operator's API key, and a page reaches a GET without asking: <img src>, fetch in no-cors mode, a HEAD (which
// http.ServeMux routes to the GET handler) carry no Origin, so no Origin rule can see them. In the browser review
// of 2026-11-21 (F1, Firefox 160) each of 32 requests from a page on this machine made the daemon send that
// authenticated call, and 10 of 10 from a page on a private address. The balance read is now POST /api/balance:
// the guard's Origin and Content-Type rules cover it, and a browser sends a cross-origin application/json POST
// only after a preflight that only a listed origin passes.
//
// ⚠ THE POPULATION IS EVERY GET ROUTE THIS PACKAGE REGISTERS, read from its own source, so a future GET route that
// reaches a provider is caught without anyone remembering to list it. The source reading is tied to the live mux:
// each pattern read must be the pattern the mux resolves its own path to, or the arm fails.

import (
	"context"
	"errors"
	"go/ast"
	"go/token"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// providerCounter replaces http.DefaultTransport, which every provider call in internal/llm goes through (its
// client sets no Transport of its own): it counts each outbound request and refuses it, so nothing leaves the
// process. No test in this package runs in parallel, so the swap is seen by this test alone.
type providerCounter struct {
	n    atomic.Int64
	mu   sync.Mutex
	urls []string
}

func (c *providerCounter) RoundTrip(r *http.Request) (*http.Response, error) {
	c.n.Add(1)
	c.mu.Lock()
	c.urls = append(c.urls, r.Method+" "+r.URL.String())
	c.mu.Unlock()
	return nil, errors.New("provider_test: every provider call is refused in-process")
}

func countProviderCalls(t *testing.T) *providerCounter {
	t.Helper()
	c := &providerCounter{}
	prev := http.DefaultTransport
	http.DefaultTransport = c
	t.Cleanup(func() { http.DefaultTransport = prev })
	return c
}

// keyedServer is newServer with a DeepSeek key configured: the default model is a DeepSeek model, and without a
// key the engine builds no provider and the balance read never gets as far as the network.
func keyedServer(t *testing.T, origins []string) *Server {
	t.Helper()
	s := newServer(t, &fakeIdentity{origins: origins})
	s.cfg.Secrets = map[string]string{"deepseek": "sk-provider-test-not-a-key"}
	return s
}

// registeredRoutes reads every s.mux.Handle / s.mux.HandleFunc pattern in this package's non-test sources.
func registeredRoutes(t *testing.T) []string {
	t.Helper()
	fset, files, _ := packageFiles(t)
	var pats []string
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "Handle" && sel.Sel.Name != "HandleFunc") {
				return true
			}
			recv, ok := sel.X.(*ast.SelectorExpr)
			if !ok || recv.Sel.Name != "mux" {
				return true
			}
			if len(call.Args) == 0 {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				t.Errorf("%s: a route registered with a pattern that is not a string literal cannot be swept",
					fset.Position(call.Pos()))
				return true
			}
			p, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatalf("%s: %v", fset.Position(lit.Pos()), err)
			}
			pats = append(pats, p)
			return true
		})
	}
	return pats
}

// pageRead sends one read the way a page on another origin sends it, and returns the status.
func pageRead(t *testing.T, s *Server, method, path string, origin string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond) // /api/stream ends only with its context
	defer cancel()
	r := httptest.NewRequest(method, path, nil).WithContext(ctx)
	r.Host = daemonHost
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	if origin != "" {
		r.Header.Set(hdrOrigin, origin)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w.Code
}

func TestNoReadReachesTheProvider(t *testing.T) {
	calls := countProviderCalls(t)
	s := keyedServer(t, []string{listedOrigin})

	var reads []string
	for _, p := range registeredRoutes(t) {
		method, path, ok := strings.Cut(p, " ")
		if !ok {
			t.Errorf("route %q names no method, so it answers every method, the state-changing ones without "+
				"the guard's view of them as reads", p)
			continue
		}
		if method != http.MethodGet {
			continue
		}
		// The source reading is tied to the live mux: the path must resolve to the very pattern read.
		if _, got := s.mux.Handler(httptest.NewRequest(http.MethodGet, path, nil)); got != p {
			t.Errorf("the source registers %q but the mux resolves GET %s to %q", p, path, got)
			continue
		}
		reads = append(reads, path)
	}
	// A ZERO DENOMINATOR IS A RED: a sweep over no routes passes for the wrong reason.
	if len(reads) < 2 {
		t.Fatalf("only %d GET routes found in the package's source (%q): the sweep has no population", len(reads), reads)
	}
	t.Logf("GET routes swept (each as GET and HEAD, without and with a foreign Origin): %d: %s", len(reads), strings.Join(reads, " "))

	for _, path := range reads {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			for _, origin := range []string{"", unlistedOrigin} {
				before := calls.n.Load()
				code := pageRead(t, s, method, path, origin)
				if d := calls.n.Load() - before; d != 0 {
					t.Errorf("%s %s (Origin %q, as a page sends it): status %d and %d provider call(s): a page can "+
						"make the daemon call the provider with the operator's key, and no Origin rule sees a no-cors read",
						method, path, origin, code, d)
				}
			}
		}
	}
	if n := calls.n.Load(); n != 0 {
		t.Logf("provider calls made: %d: %s", n, strings.Join(calls.urls, ", "))
	}
}

// The balance read itself: a state-changing request in the guard's sense, which the CLI sends as JSON with no
// Origin. The positive control is the CLI's request, which must still reach the provider exactly once. The counter
// refuses that call, so the read fails and the handler answers 502 with the cause (balance_test.go): a status only
// the handler gives, after the guard let the request through.
func TestTheBalanceReadIsAPostTheGuardCovers(t *testing.T) {
	calls := countProviderCalls(t)
	s := keyedServer(t, []string{listedOrigin})

	cases := []struct {
		name          string
		method        string
		originPresent bool
		origin        string
		contentType   string
		wantStatus    int
		wantCalls     int64
	}{
		{"the CLI: JSON, no Origin", http.MethodPost, false, "", "application/json", http.StatusBadGateway, 1},
		{"a listed origin, JSON (after its preflight)", http.MethodPost, true, listedOrigin, "application/json", http.StatusBadGateway, 1},
		{"a page's simple POST, text/plain", http.MethodPost, true, unlistedOrigin, "text/plain", http.StatusForbidden, 0},
		{"a page's form POST", http.MethodPost, true, unlistedOrigin, "application/x-www-form-urlencoded", http.StatusForbidden, 0},
		{"a sandboxed frame (Origin null)", http.MethodPost, true, "null", "text/plain", http.StatusForbidden, 0},
		{"no Origin, not JSON", http.MethodPost, false, "", "text/plain", http.StatusUnsupportedMediaType, 0},
	}
	for _, c := range cases {
		before := calls.n.Load()
		resp, body := send(t, s, c.method, "/api/balance", daemonHost, c.originPresent, c.origin, c.contentType, "{}")
		got := calls.n.Load() - before
		if resp.StatusCode != c.wantStatus || got != c.wantCalls {
			t.Errorf("%s: %s /api/balance: status %d with %d provider call(s), want %d with %d (body %q)",
				c.name, c.method, resp.StatusCode, got, c.wantStatus, c.wantCalls, body)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		before := calls.n.Load()
		code := pageRead(t, s, method, "/api/balance", "")
		if d := calls.n.Load() - before; d != 0 || code == http.StatusOK {
			t.Errorf("%s /api/balance: status %d with %d provider call(s); want no handler and no call", method, code, d)
		}
	}
}
