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
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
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

// F8 (S388): the body arm takes application/json in ASCII and nothing else. mime.ParseMediaType takes some values
// with a byte outside ASCII as application/json, by three routes, and such a request reached its handler: it
// lower-cases the media type with strings.ToLower, which maps U+0130 LATIN CAPITAL LETTER I WITH DOT ABOVE to "i",
// so a Content-Type of "appl\u0130cation/json" came out of it as application/json; it trims Unicode white space
// (unicode.IsSpace: U+00A0, U+3000 and others) around the media type and its parameters; and it keeps the bytes of a
// quoted parameter value as they are. A Content-Type with any byte outside ASCII is refused before it is parsed, with
// the refusal every other body that is not JSON gets; ASCII case and parameters pass as before.
var bodyArmCases = []struct {
	contentType string
	want        int
}{
	{"application/json", http.StatusOK},
	{"APPLICATION/JSON", http.StatusOK},
	{"application/json; charset=utf-8", http.StatusOK},
	{"Application/JSON; Charset=UTF-8", http.StatusOK},
	{"appl\u0130cation/json", http.StatusUnsupportedMediaType},
	{"applicat\u0130on/json", http.StatusUnsupportedMediaType},
	{"APPL\u0130CAT\u0130ON/JSON", http.StatusUnsupportedMediaType},
	{"appl\u0130cation/json; charset=utf-8", http.StatusUnsupportedMediaType},
	{"application/json; charset=\"\u00fctf-8\"", http.StatusUnsupportedMediaType},
	{"application/json; charset=\"\x80\"", http.StatusUnsupportedMediaType}, // 0x80, the first byte outside ASCII
	{"application/j\u017fon", http.StatusUnsupportedMediaType},
	// Unicode white space, which ParseMediaType trims around the media type and its parameters (round 9).
	{"application/json\u00a0", http.StatusUnsupportedMediaType},
	{"\u3000application/json", http.StatusUnsupportedMediaType},
	{"application/json;\u2028charset=utf-8", http.StatusUnsupportedMediaType},
	{"application/json; charset\u202f=utf-8", http.StatusUnsupportedMediaType},
	{"application/json; charset=utf-8\u0085", http.StatusUnsupportedMediaType},
}

func TestAContentTypeOutsideASCIIIsNotJSON(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	for _, c := range bodyArmCases {
		resp, body := send(t, s, http.MethodPost, "/api/inject", daemonHost, false, "", c.contentType, `{"text":"x"}`)
		checkBodyArm(t, "in process", c.contentType, c.want, resp.StatusCode, body)
	}
}

// The same requests over the wire: raw bytes on a TCP connection to a net/http server that serves the handler, so
// the Content-Type reaches the guard as net/http read it off the connection.
func TestAContentTypeOutsideASCIIIsNotJSONOverTheWire(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	const body = `{"text":"x"}`
	for _, c := range bodyArmCases {
		code, reply := exchange(t, addr, "POST /api/inject HTTP/1.1\r\nHost: "+addr+"\r\nContent-Type: "+c.contentType+
			"\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\nConnection: close\r\n\r\n"+body)
		checkBodyArm(t, "over the wire", c.contentType, c.want, code, reply)
	}
}

// exchange writes request, byte for byte, on a new connection to addr and returns the status code and the body of
// the reply.
func exchange(t *testing.T, addr, request string) (int, string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("set a deadline on the connection to %s: %v", addr, err)
	}
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatalf("write %q to %s: %v", request, addr, err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read the reply to %q from %s: %v", request, addr, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read the body of the reply to %q: %v", request, err)
	}
	return resp.StatusCode, string(b)
}

// checkBodyArm: a 200 must be the handler's own reply (the line queued), and a 415 the guard's refusal, word for
// word the one every other body that is not JSON gets.
func checkBodyArm(t *testing.T, where, contentType string, want, code int, body string) {
	t.Helper()
	if code != want {
		t.Errorf("%s, POST /api/inject as %q: status %d, want %d (body %q)", where, contentType, code, want, body)
		return
	}
	if want == http.StatusOK {
		if !strings.Contains(body, "queued") {
			t.Errorf("%s, POST /api/inject as %q: 200 without its handler's reply (body %q)", where, contentType, body)
		}
		return
	}
	var refusal struct {
		Error string `json:"error"`
	}
	wantText := fmt.Sprintf("a POST here takes a body of Content-Type application/json; this one was %q", contentType)
	if err := json.Unmarshal([]byte(body), &refusal); err != nil || refusal.Error != wantText {
		t.Errorf("%s, POST /api/inject as %q: refusal %q (decode error %v), want the error %q", where, contentType, body, err, wantText)
	}
}

// Round 9 (S388): the body arm decides by EVERY Content-Type field a request carries. It read only the first
// (r.Header.Get), so a request whose first field was application/json was queued whatever followed it:
// application/json and then appl\u0130cation/json got 200, in process and over the wire (round 8's check). A
// state-changing request must carry exactly one Content-Type field, and that one application/json; a request with
// more is refused (415) whatever they say, two fields of application/json included, and the refusal quotes every
// field. A request with one field is decided as before.
var bodyArmFieldCases = []struct {
	fields []string
	want   int
}{
	{[]string{"application/json"}, http.StatusOK},
	{[]string{"Application/JSON; Charset=UTF-8"}, http.StatusOK},
	{[]string{"text/plain"}, http.StatusUnsupportedMediaType},
	{[]string{"application/json", "appl\u0130cation/json"}, http.StatusUnsupportedMediaType},
	{[]string{"application/json", "application/json; charset=\"\x80\""}, http.StatusUnsupportedMediaType},
	{[]string{"application/json", "text/plain"}, http.StatusUnsupportedMediaType},
	{[]string{"application/json", ""}, http.StatusUnsupportedMediaType},
	{[]string{"application/json", "application/json"}, http.StatusUnsupportedMediaType},
	{[]string{"Application/JSON; Charset=UTF-8", "application/json"}, http.StatusUnsupportedMediaType},
	{[]string{"appl\u0130cation/json", "application/json"}, http.StatusUnsupportedMediaType},
	{[]string{"text/plain", "application/json"}, http.StatusUnsupportedMediaType},
	{[]string{"application/json", "application/json", "application/json"}, http.StatusUnsupportedMediaType},
}

func TestTheBodyArmReadsEveryContentTypeField(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	for _, c := range bodyArmFieldCases {
		r := httptest.NewRequest(http.MethodPost, "/api/inject", strings.NewReader(`{"text":"x"}`))
		r.Host = daemonHost
		r.Header["Content-Type"] = append([]string(nil), c.fields...)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		checkBodyArmFields(t, "in process", c.fields, c.want, w.Code, w.Body.String())
	}
}

// The same requests over the wire, each field on a line of its own: net/http keeps every field it reads under the
// one name, an empty one included.
func TestTheBodyArmReadsEveryContentTypeFieldOverTheWire(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	const body = `{"text":"x"}`
	for _, c := range bodyArmFieldCases {
		fields := ""
		for _, f := range c.fields {
			fields += "Content-Type: " + f + "\r\n"
		}
		code, reply := exchange(t, addr, "POST /api/inject HTTP/1.1\r\nHost: "+addr+"\r\n"+fields+
			"Content-Length: "+strconv.Itoa(len(body))+"\r\nConnection: close\r\n\r\n"+body)
		checkBodyArmFields(t, "over the wire", c.fields, c.want, code, reply)
	}
}

// checkBodyArmFields: checkBodyArm for a request that carried these Content-Type fields. With one field it is
// checkBodyArm; with more, the reply must be the refusal that says how many there were and quotes each of them, word
// for word.
func checkBodyArmFields(t *testing.T, where string, fields []string, want, code int, body string) {
	t.Helper()
	if len(fields) == 1 {
		checkBodyArm(t, where, fields[0], want, code, body)
		return
	}
	if code != want {
		t.Errorf("%s, POST /api/inject with the Content-Type fields %q: status %d, want %d (body %q)", where, fields, code, want, body)
		return
	}
	var refusal struct {
		Error string `json:"error"`
	}
	wantText := fmt.Sprintf("a POST here takes one Content-Type field, application/json; this one had %d: %q", len(fields), fields)
	if err := json.Unmarshal([]byte(body), &refusal); err != nil || refusal.Error != wantText {
		t.Errorf("%s, POST /api/inject with the Content-Type fields %q: refusal %q (decode error %v), want the error %q", where, fields, body, err, wantText)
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
// and the same name in ASCII upper case is. The first two arms take every IP literal and localhost, so the third
// decides alone only for a listen host that is neither: a name CheckListen refuses at start, which this test sets
// directly. With listen kiosk.example:8178, KIOSK.EXAMPLE:8178 is this daemon's, because the arm folds ASCII case,
// and the name spelled with U+017F for its "s" is not.
func TestTheListenHostArmComparesInASCIICaseOnly(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	for _, c := range []struct {
		listen, host string
		want         int
	}{
		{"localhost:8178", "LOCALHOST:8178", http.StatusOK},
		{"localhost:8178", "localho\u017ft:8178", http.StatusMisdirectedRequest},
		{"localhost:8178", "LOCALHO\u017fT:8178", http.StatusMisdirectedRequest},
		{"kiosk.example:8178", "kiosk.example:8178", http.StatusOK},
		{"kiosk.example:8178", "KIOSK.EXAMPLE:8178", http.StatusOK},
		{"kiosk.example:8178", "kio\u017fk.example:8178", http.StatusMisdirectedRequest},
		{"kiosk.example:8178", "KIO\u017fK.EXAMPLE:8178", http.StatusMisdirectedRequest},
	} {
		s.cfg.Listen = c.listen
		resp, body := send(t, s, http.MethodGet, "/api/status", c.host, false, "", "", "")
		if resp.StatusCode != c.want {
			t.Errorf("listen %q, GET /api/status with Host %q: status %d, want %d (body %q)", c.listen, c.host, resp.StatusCode, c.want, body)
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

// Round 10 (S389): the Origin arm decides by EVERY Origin field a request carries. It read only the first (vals[0]),
// so a state-changing request whose first Origin field was this daemon's own or a listed origin was queued whatever
// followed it: over the wire, the fields [http://localhost:8178, https://attacker.example] got 200, and so did [a
// listed origin, the attacker], [the own origin, null] and [the own origin, an empty field] (round 9's check). A
// browser sends one Origin field. A state-changing request with more is refused (403) whatever they say, two copies
// of the daemon's own origin included, and the refusal quotes every field. A request with one field, or none, is
// decided as before: no Origin field at all is a caller that is not a browser.
//
// One field that holds several origins separated by spaces (RFC 6454's origin-list) is one value, compared whole as
// any other value is: it is neither a listed origin nor this daemon's own, so it gets the one-field refusal, which
// names the whole value. So does one field that holds two origins joined by a comma.
const ownLocalhost = "http://localhost:8178" // the daemon's own origin for the Host localhost:8178

var originFieldCases = []struct {
	fields []string // nil: no Origin field at all
	want   int
}{
	{nil, http.StatusOK},
	{[]string{ownLocalhost}, http.StatusOK},
	{[]string{listedOrigin}, http.StatusOK},
	{[]string{unlistedOrigin}, http.StatusForbidden},
	{[]string{"null"}, http.StatusForbidden},
	{[]string{""}, http.StatusForbidden},
	{[]string{ownLocalhost, unlistedOrigin}, http.StatusForbidden},
	{[]string{listedOrigin, unlistedOrigin}, http.StatusForbidden},
	{[]string{ownLocalhost, "null"}, http.StatusForbidden},
	{[]string{ownLocalhost, ""}, http.StatusForbidden},
	{[]string{unlistedOrigin, ownLocalhost}, http.StatusForbidden},
	{[]string{ownLocalhost, ownLocalhost}, http.StatusForbidden},
	{[]string{listedOrigin, listedOrigin}, http.StatusForbidden},
	{[]string{ownLocalhost, listedOrigin}, http.StatusForbidden},
	{[]string{ownLocalhost, ownLocalhost, ownLocalhost}, http.StatusForbidden},
	// One field, several origins.
	{[]string{ownLocalhost + " " + unlistedOrigin}, http.StatusForbidden},
	{[]string{listedOrigin + " " + unlistedOrigin}, http.StatusForbidden},
	{[]string{unlistedOrigin + " " + ownLocalhost}, http.StatusForbidden},
	{[]string{ownLocalhost + " " + listedOrigin}, http.StatusForbidden},
	{[]string{ownLocalhost + ", " + unlistedOrigin}, http.StatusForbidden},
}

func TestTheOriginArmReadsEveryOriginField(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	for _, c := range originFieldCases {
		r := httptest.NewRequest(http.MethodPost, "/api/inject", strings.NewReader(`{"text":"x"}`))
		r.Host = "localhost:8178"
		if c.fields != nil {
			r.Header[hdrOrigin] = append([]string(nil), c.fields...)
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		checkOriginArm(t, "in process", c.fields, c.want, w.Code, w.Body.String())
	}
}

// The same requests over the wire, each Origin field on a line of its own: net/http keeps every field it reads under
// the one name, an empty one included.
func TestTheOriginArmReadsEveryOriginFieldOverTheWire(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	const body = `{"text":"x"}`
	for _, c := range originFieldCases {
		fields := ""
		for _, f := range c.fields {
			fields += "Origin: " + f + "\r\n"
		}
		code, reply := exchange(t, addr, "POST /api/inject HTTP/1.1\r\nHost: localhost:8178\r\n"+fields+
			"Content-Type: application/json\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\nConnection: close\r\n\r\n"+body)
		checkOriginArm(t, "over the wire", c.fields, c.want, code, reply)
	}
}

// checkOriginArm: a 200 must be the handler's own reply (the line queued); a 403 for one field the refusal that names
// it, and for more the refusal that says how many there were and quotes each of them, word for word.
func checkOriginArm(t *testing.T, where string, fields []string, want, code int, body string) {
	t.Helper()
	if code != want {
		t.Errorf("%s, POST /api/inject with the Origin fields %q: status %d, want %d (body %q)", where, fields, code, want, body)
		return
	}
	if want == http.StatusOK {
		if !strings.Contains(body, "queued") {
			t.Errorf("%s, POST /api/inject with the Origin fields %q: 200 without its handler's reply (body %q)", where, fields, body)
		}
		return
	}
	wantText := fmt.Sprintf("a POST here takes at most one Origin field; this one had %d: %q", len(fields), fields)
	if len(fields) == 1 {
		wantText = fmt.Sprintf("the origin %q may not change state here: it is neither in the install record's origins nor this daemon's own", fields[0])
	}
	var refusal struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &refusal); err != nil || refusal.Error != wantText {
		t.Errorf("%s, POST /api/inject with the Origin fields %q: refusal %q (decode error %v), want the error %q", where, fields, body, err, wantText)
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
