package server

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// unpairedBracketHosts are Hosts whose brackets are not one pair around an IPv6 literal. The guard trimmed one "["
// and one "]" separately, and net.SplitHostPort takes the brackets off any host before a port, so with that guard
// the first ten got 200 in process and over the wire (measured), each naming an IP address or localhost once its
// brackets were gone. The rest were refused already, and must stay refused.
var unpairedBracketHosts = []string{
	"[localhost", "localhost]", "[localhost]", "[localhost]:8178", "[127.0.0.1]", "[127.0.0.1]:8178",
	"[127.0.0.1", "127.0.0.1]", "[::1", "::1]",
	"[::1]]", "[[::1]]", "[::1]x", "[::1]:8178]", "[localhost:8178", "localhost]:8178", "[]", "[]:8178", "[", "]",
	"[fe80::1%25lo]:8178",
}

// legitimateHosts are the Host forms a caller of this daemon sends: localhost, an IPv4 literal and the IPv6
// literal in its brackets, each with and without a port, and the listen address's own host (127.0.0.1:8178,
// config.Default's).
var legitimateHosts = []string{
	"localhost", "localhost:8178", "LOCALHOST:8178", "127.0.0.1", daemonHost, "127.0.0.2:9000", "[::1]", "[::1]:8178",
	"[::ffff:127.0.0.1]:8178", "192.0.2.7:8178",
}

// A Host whose brackets are not one pair around an IPv6 literal names no host, so it is not this daemon's: 421 for a
// read and for a state-changing request from the page that Host would make the daemon's own origin.
func TestAHostWithUnpairedBracketsIsRefused(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	for _, host := range unpairedBracketHosts {
		for _, rq := range []struct{ method, path string }{{http.MethodGet, "/api/status"}, {http.MethodGet, "/api/transcript"}, {http.MethodPost, "/api/inject"}} {
			resp, body := send(t, s, rq.method, rq.path, host, true, "http://"+host, "application/json", `{"text":"x"}`)
			if resp.StatusCode != http.StatusMisdirectedRequest {
				t.Errorf("%s %s with Host %q: status %d, want 421 (body %q)", rq.method, rq.path, host, resp.StatusCode, body)
			}
		}
	}
}

func TestAHostWithUnpairedBracketsIsRefusedOverTheWire(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	const body = `{"text":"x"}`
	for _, host := range unpairedBracketHosts {
		code, reply := exchange(t, addr, "GET /api/status HTTP/1.1\r\nHost: "+host+"\r\nConnection: close\r\n\r\n")
		if code != http.StatusMisdirectedRequest {
			t.Errorf("over the wire, GET /api/status with Host %q: status %d, want 421 (body %q)", host, code, reply)
		}
		code, reply = exchange(t, addr, "POST /api/inject HTTP/1.1\r\nHost: "+host+"\r\nOrigin: http://"+host+
			"\r\nContent-Type: application/json\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\nConnection: close\r\n\r\n"+body)
		if code != http.StatusMisdirectedRequest {
			t.Errorf("over the wire, POST /api/inject with Host %q and its own Origin: status %d, want 421 (body %q)", host, code, reply)
		}
	}
}

// Every Host form a caller sends still reaches its handler, read and write alike, the write from the page the Host
// makes the daemon's own origin; and a listen host that is localhost or the IPv6 literal is the daemon's too.
func TestEveryLegitimateHostFormStillReachesItsHandler(t *testing.T) {
	const body = `{"text":"x"}`
	for _, listen := range []string{daemonHost, "localhost:8178", "[::1]:8178"} {
		// A server of its own for each listen value, set before it serves: the handler reads it on every request.
		s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
		s.cfg.Listen = listen
		srv := httptest.NewServer(s.Handler())
		addr := srv.Listener.Addr().String()
		for _, host := range legitimateHosts {
			if resp, reply := send(t, s, http.MethodGet, "/api/status", host, false, "", "", ""); resp.StatusCode != http.StatusOK {
				t.Errorf("listen %s, GET /api/status with Host %q: status %d, want 200 (body %q)", listen, host, resp.StatusCode, reply)
			}
			resp, reply := send(t, s, http.MethodPost, "/api/inject", host, true, "http://"+host, "application/json", body)
			if resp.StatusCode != http.StatusOK || !strings.Contains(reply, "queued") {
				t.Errorf("listen %s, POST /api/inject with Host %q and its own Origin: status %d, body %q; want 200 and its handler's reply", listen, host, resp.StatusCode, reply)
			}
			if code, reply := exchange(t, addr, "GET /api/status HTTP/1.1\r\nHost: "+host+"\r\nConnection: close\r\n\r\n"); code != http.StatusOK {
				t.Errorf("listen %s, over the wire, GET /api/status with Host %q: status %d, want 200 (body %q)", listen, host, code, reply)
			}
			code, reply := exchange(t, addr, "POST /api/inject HTTP/1.1\r\nHost: "+host+"\r\nOrigin: http://"+host+
				"\r\nContent-Type: application/json\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\nConnection: close\r\n\r\n"+body)
			if code != http.StatusOK || !strings.Contains(reply, "queued") {
				t.Errorf("listen %s, over the wire, POST /api/inject with Host %q and its own Origin: status %d, body %q; want 200 and its handler's reply", listen, host, code, reply)
			}
		}
		srv.Close()
	}
}
