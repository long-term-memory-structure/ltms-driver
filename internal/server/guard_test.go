package server

// THE STATE-CHANGING GUARD (guard in origin.go), tested from the request a hostile page can actually make.
//
// A browser sends a cross-origin POST WITHOUT a preflight when it is "simple": text/plain,
// application/x-www-form-urlencoded or multipart/form-data, no custom header. The preflight branch in cors()
// never sees it, and before the guard every handler decoded its JSON whatever the Content-Type: a page the
// operator merely visited could open a lineage, queue an operator line and reach the provider (measured on
// the candidate, in-process, 2026-11-21). These arms pin the three refusals: a Host that is not this daemon's
// own address (421), an Origin that is neither listed nor the daemon's own on a state-changing method (403),
// and a state-changing body that is not application/json (415). Reads are left as they were.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// daemonHost is the Host every legitimate caller sends: config.Default's listen address, which newServer uses.
const daemonHost = "127.0.0.1:8178"

// send builds one request as the guard sees it. originPresent=false sends no Origin header at all; true sends
// the given value, even "" (a header present and empty is not the same request as no header).
func send(t *testing.T, s *Server, method, target, host string, originPresent bool, origin, contentType, body string) (*http.Response, string) {
	t.Helper()
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Host = host
	if originPresent {
		r.Header[hdrOrigin] = []string{origin}
	}
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	resp := w.Result()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

var stateChanging = []string{"/api/inject", "/api/message", "/api/model", "/api/handoff", "/api/lineage"}

// The attack itself: every state-changing route, from an unlisted origin, as each kind of simple request.
func TestACrossOriginSimplePostIsRefusedBeforeItsHandler(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	for _, ct := range []string{"text/plain", "text/plain;charset=UTF-8", "application/x-www-form-urlencoded", "multipart/form-data; boundary=x"} {
		for _, path := range stateChanging {
			resp, body := send(t, s, http.MethodPost, path, daemonHost, true, unlistedOrigin, ct, `{"text":"from a page you visited","model":"x","reason":"x"}`)
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("POST %s from %s as %q: status %d, want 403 (body %q)", path, unlistedOrigin, ct, resp.StatusCode, body)
			}
			if strings.Contains(body, "queued") {
				t.Errorf("POST %s from %s as %q reached its handler: %q", path, unlistedOrigin, ct, body)
			}
		}
	}
}

// The origins a browser sends that are not origins of anything listed: a sandboxed frame or a file:// page
// sends "null"; a header present and empty is not a missing header.
func TestANullOrEmptyOriginMayNotChangeState(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	for _, o := range []string{"null", ""} {
		resp, body := send(t, s, http.MethodPost, "/api/inject", daemonHost, true, o, "application/json", `{"text":"x"}`)
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("POST /api/inject with Origin %q: status %d, want 403 (body %q)", o, resp.StatusCode, body)
		}
	}
}

// Even with no Origin (an old browser, a plugin, a tool), a body that is not JSON never reaches a handler.
func TestAStateChangingBodyThatIsNotJSONIsRefused(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	for _, ct := range []string{"", "text/plain", "application/x-www-form-urlencoded", "multipart/form-data; boundary=x", "application/jsonx", "text/json"} {
		resp, body := send(t, s, http.MethodPost, "/api/inject", daemonHost, false, "", ct, `{"text":"x"}`)
		if resp.StatusCode != http.StatusUnsupportedMediaType {
			t.Errorf("POST /api/inject with no Origin as %q: status %d, want 415 (body %q)", ct, resp.StatusCode, body)
		}
	}
}

// A page on a DNS name that resolves to the loopback address (DNS rebinding) is same-origin with itself, so the
// browser lets it read and post freely: only the Host it names gives it away. Reads and writes alike.
func TestARebindingHostIsRefused(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	for _, host := range []string{"attacker.example:8178", "attacker.example", "127.0.0.1.attacker.example:8178", "localhost.attacker.example:8178",
		// F7 (S388): localhost spelled with U+017F, which strings.EqualFold folds to "s".
		"localho\u017ft:8178", "LOCALHO\u017fT:8178", "localho\u017ft", ""} {
		for _, rq := range []struct{ method, path string }{{http.MethodGet, "/api/transcript"}, {http.MethodGet, "/api/system"}, {http.MethodGet, "/"}, {http.MethodPost, "/api/inject"}} {
			resp, body := send(t, s, rq.method, rq.path, host, true, "http://"+host, "application/json", `{"text":"x"}`)
			if resp.StatusCode != http.StatusMisdirectedRequest {
				t.Errorf("%s %s with Host %q: status %d, want 421 (body %q)", rq.method, rq.path, host, resp.StatusCode, body)
			}
		}
	}
}

// What must keep working: the daemon's own page (its own origin), a listed origin, and every non-browser caller
// (the driver CLI and the soak tester send JSON and no Origin); a Host that is an address or localhost.
func TestLegitimateCallersStillReachTheirHandlers(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	cases := []struct {
		name, host    string
		originPresent bool
		origin        string
	}{
		{"no Origin (the CLI)", daemonHost, false, ""},
		{"the daemon's own page", daemonHost, true, "http://" + daemonHost},
		{"the daemon's own page, by localhost", "localhost:8178", true, "http://localhost:8178"},
		{"the daemon's own page, by LOCALHOST (ASCII case is folded)", "LOCALHOST:8178", true, "http://LOCALHOST:8178"},
		{"a listed origin", daemonHost, true, listedOrigin},
		{"IPv6 loopback, no Origin", "[::1]:8178", false, ""},
		{"a LAN address, no Origin", "192.0.2.7:8178", false, ""},
	}
	for _, c := range cases {
		resp, body := send(t, s, http.MethodPost, "/api/inject", c.host, c.originPresent, c.origin, "application/json; charset=utf-8", `{"text":"x"}`)
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "queued") {
			t.Errorf("%s: POST /api/inject status %d, body %q; want 200 and its handler's reply", c.name, resp.StatusCode, body)
		}
	}
}

// F7 (S388): the third arm, the listen address's host, is compared in ASCII case only too. With listen
// localhost:8178 (the one name CheckListen accepts), a Host of localhost spelled with U+017F is not this daemon's,
// and the same name in ASCII upper case is.
func TestTheListenHostArmComparesInASCIICaseOnly(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	s.cfg.Listen = "localhost:8178"
	for _, c := range []struct {
		host string
		want int
	}{
		{"LOCALHOST:8178", http.StatusOK},
		{"localho\u017ft:8178", http.StatusMisdirectedRequest},
		{"LOCALHO\u017fT:8178", http.StatusMisdirectedRequest},
	} {
		resp, body := send(t, s, http.MethodGet, "/api/status", c.host, false, "", "", "")
		if resp.StatusCode != c.want {
			t.Errorf("listen %q, GET /api/status with Host %q: status %d, want %d (body %q)", s.cfg.Listen, c.host, resp.StatusCode, c.want, body)
		}
	}
}

// F7 (S388): the daemon's own origin is compared in ASCII case only. With a Host that is this daemon's
// (localhost:8178), an Origin spelled with U+017F (which strings.EqualFold folds to "s") is neither listed nor
// its own, so a state-changing request carrying it is refused; the same Origin in ASCII upper case is its own.
func TestTheOwnOriginIsComparedInASCIICaseOnly(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	for _, c := range []struct {
		origin string
		want   int
	}{
		{"http://LOCALHOST:8178", http.StatusOK},
		{"http://localho\u017ft:8178", http.StatusForbidden},
		{"http://LOCALHO\u017fT:8178", http.StatusForbidden},
	} {
		resp, body := send(t, s, http.MethodPost, "/api/inject", "localhost:8178", true, c.origin, "application/json", `{"text":"x"}`)
		if resp.StatusCode != c.want {
			t.Errorf("POST /api/inject with Host localhost:8178 and Origin %q: status %d, want %d (body %q)", c.origin, resp.StatusCode, c.want, body)
		}
	}
}

// Reads from an unlisted origin are served as before (no header, NOT a 403): the browser withholds the
// response from the page, and same-origin and non-browser readers are unaffected.
func TestReadsFromAnUnlistedOriginAreServedWithoutTheHeader(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	resp, _ := send(t, s, http.MethodGet, "/api/status", daemonHost, true, unlistedOrigin, "", "")
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /api/status from an unlisted origin: status %d, want 200", resp.StatusCode)
	}
	if hasHeader(resp, hdrAllowOrigin) {
		t.Errorf("GET /api/status from an unlisted origin carried %s", hdrAllowOrigin)
	}
}
