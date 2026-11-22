package server

// NO PAGE MAY FRAME THIS DAEMON: every response the handler writes refuses to be shown inside another page.
//
// A page that frames the web UI can lay a decoy over it and take the operator's clicks, and the requests those
// clicks make come from the daemon's own origin, which guard lets through by design. In the browser review of
// 2026-11-21 (F4, Firefox 160) a click on a decoy landed on the new-lineage button inside a cross-site frame and
// the lineage changed (POST /api/lineage, 200). The UI sent neither X-Frame-Options nor a Content-Security-Policy.
//
// ⚠ THE CLAIM IS ABOUT EVERY RESPONSE, SO THE SWEEP IS OVER EVERY KIND OF RESPONSE: the static files, every GET
// route (read from the package's source, as provider_test.go reads it) as GET and HEAD, the state-changing
// routes, the preflight, the mux's own 404 and 405, and guard's own refusals (421, 403, 415), which are written
// before cors and the mux are reached. Responses net/http writes itself before any handler runs (a malformed
// request line) are outside it: no handler can set their headers.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEveryResponseRefusesToBeFramed(t *testing.T) {
	countProviderCalls(t) // the POST /api/balance row must not leave the process
	s := keyedServer(t, []string{listedOrigin})

	type req struct {
		name, method, path, host string
		originPresent            bool
		origin, contentType      string
		body                     string
		acrm                     string
		wantStatus               int
	}
	reqs := []req{
		{"the UI", http.MethodGet, "/", daemonHost, false, "", "", "", "", http.StatusOK},
		{"the UI's script", http.MethodGet, "/app.js", daemonHost, false, "", "", "", "", http.StatusOK},
		{"the UI's style", http.MethodGet, "/style.css", daemonHost, false, "", "", "", "", http.StatusOK},
		{"index.html (redirected)", http.MethodGet, "/index.html", daemonHost, false, "", "", "", "", http.StatusMovedPermanently},
		{"no such file", http.MethodGet, "/nope.html", daemonHost, false, "", "", "", "", http.StatusNotFound},
		{"a state change", http.MethodPost, "/api/inject", daemonHost, false, "", "application/json", `{"text":"x"}`, "", http.StatusOK},
		{"a state change the handler refuses", http.MethodPost, "/api/model", daemonHost, false, "", "application/json", `{"model":"nope:nope"}`, "", http.StatusBadRequest},
		// The counter refuses the provider call, so the read fails and the handler answers 502 (balance_test.go).
		{"the balance read", http.MethodPost, "/api/balance", daemonHost, false, "", "application/json", `{}`, "", http.StatusBadGateway},
		{"a method the route does not take", http.MethodPut, "/api/status", daemonHost, false, "", "application/json", `{}`, "", http.StatusMethodNotAllowed},
		{"the preflight", http.MethodOptions, "/api/inject", daemonHost, true, listedOrigin, "", "", http.MethodPost, http.StatusNoContent},
		{"an OPTIONS that is not a preflight", http.MethodOptions, "/api/inject", daemonHost, false, "", "", "", "", http.StatusMethodNotAllowed},
		{"guard: a foreign Host", http.MethodGet, "/", "attacker.example:8178", false, "", "", "", "", http.StatusMisdirectedRequest},
		{"guard: a foreign origin's state change", http.MethodPost, "/api/inject", daemonHost, true, unlistedOrigin, "text/plain", `{"text":"x"}`, "", http.StatusForbidden},
		{"guard: a body that is not JSON", http.MethodPost, "/api/inject", daemonHost, false, "", "text/plain", `{"text":"x"}`, "", http.StatusUnsupportedMediaType},
	}
	for _, p := range registeredRoutes(t) {
		method, path, _ := strings.Cut(p, " ")
		if method == http.MethodGet {
			reqs = append(reqs, req{"GET route " + path, http.MethodGet, path, daemonHost, false, "", "", "", "", 0},
				req{"HEAD of GET route " + path, http.MethodHead, path, daemonHost, false, "", "", "", "", 0})
		}
	}

	for _, q := range reqs {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond) // /api/stream ends with its context
		r := httptest.NewRequest(q.method, q.path, strings.NewReader(q.body)).WithContext(ctx)
		r.Host = q.host
		if q.originPresent {
			r.Header.Set(hdrOrigin, q.origin)
		}
		if q.contentType != "" {
			r.Header.Set("Content-Type", q.contentType)
		}
		if q.acrm != "" {
			r.Header.Set(hdrRequestMethod, q.acrm)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		cancel()
		resp := w.Result()
		if q.wantStatus != 0 && resp.StatusCode != q.wantStatus {
			t.Errorf("%s: %s %s answered %d, want %d: the sweep is not reaching the response it names",
				q.name, q.method, q.path, resp.StatusCode, q.wantStatus)
		}
		var fa bool
		for _, v := range resp.Header.Values("Content-Security-Policy") {
			for _, d := range strings.Split(v, ";") {
				if strings.Join(strings.Fields(d), " ") == "frame-ancestors 'none'" {
					fa = true
				}
			}
		}
		if !fa {
			t.Errorf("%s: %s %s (%d) carries no Content-Security-Policy frame-ancestors 'none' (got %q)",
				q.name, q.method, q.path, resp.StatusCode, resp.Header.Values("Content-Security-Policy"))
		}
		if got := resp.Header.Values("X-Frame-Options"); len(got) != 1 || got[0] != "DENY" {
			t.Errorf("%s: %s %s (%d) carries X-Frame-Options %q, want exactly DENY",
				q.name, q.method, q.path, resp.StatusCode, got)
		}
	}
	t.Logf("responses swept: %d", len(reqs))
}
