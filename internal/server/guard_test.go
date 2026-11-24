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
	"mime"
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

// The body arm takes application/json in ASCII and nothing else. mime.ParseMediaType takes some values
// with a byte outside ASCII as application/json, by three routes, and such a request reached its handler: it
// lower-cases the media type with strings.ToLower, which maps U+0130 LATIN CAPITAL LETTER I WITH DOT ABOVE to "i",
// so a Content-Type of "appl\u0130cation/json" came out of it as application/json; it trims Unicode white space
// (unicode.IsSpace: U+00A0, U+3000 and others) around the media type and its parameters; and it keeps the bytes of a
// quoted parameter value as they are. A Content-Type with any byte outside ASCII is refused before it is parsed, with
// the refusal every other body that is not JSON gets; ASCII case and parameters pass as before.
var bodyArmCases = []struct {
	method      string
	contentType string
	want        int
}{
	{http.MethodPost, "application/json", http.StatusOK},
	{http.MethodPost, "APPLICATION/JSON", http.StatusOK},
	{http.MethodPost, "application/json; charset=utf-8", http.StatusOK},
	{http.MethodPost, "Application/JSON; Charset=UTF-8", http.StatusOK},
	{http.MethodPost, "appl\u0130cation/json", http.StatusUnsupportedMediaType},
	{http.MethodPost, "applicat\u0130on/json", http.StatusUnsupportedMediaType},
	{http.MethodPost, "APPL\u0130CAT\u0130ON/JSON", http.StatusUnsupportedMediaType},
	{http.MethodPost, "appl\u0130cation/json; charset=utf-8", http.StatusUnsupportedMediaType},
	{http.MethodPost, "application/json; charset=\"\u00fctf-8\"", http.StatusUnsupportedMediaType},
	{http.MethodPost, "application/json; charset=\"\x80\"", http.StatusUnsupportedMediaType}, // 0x80, the first byte outside ASCII
	{http.MethodPost, "application/j\u017fon", http.StatusUnsupportedMediaType},
	// Unicode white space, which ParseMediaType trims around the media type and its parameters.
	{http.MethodPost, "application/json\u00a0", http.StatusUnsupportedMediaType},
	{http.MethodPost, "\u3000application/json", http.StatusUnsupportedMediaType},
	{http.MethodPost, "application/json;\u2028charset=utf-8", http.StatusUnsupportedMediaType},
	{http.MethodPost, "application/json; charset\u202f=utf-8", http.StatusUnsupportedMediaType},
	{http.MethodPost, "application/json; charset=utf-8\u0085", http.StatusUnsupportedMediaType},
	// The other methods that change state. Every state-changing route is a POST, and the mux answers any other method
	// with 405, but only after the guard, which refuses such a body first, naming the method. With POST rows alone, a
	// check of the body made on POST alone, or a refusal that always named POST, passed every test.
	{http.MethodPut, "text/plain", http.StatusUnsupportedMediaType},
	{http.MethodPatch, "text/plain", http.StatusUnsupportedMediaType},
	{http.MethodDelete, "text/plain", http.StatusUnsupportedMediaType},
	// Method tokens are case-sensitive: "post" is not POST; the guard takes it as changing state and names it as sent.
	{"post", "text/plain", http.StatusUnsupportedMediaType},
}

func TestAContentTypeOutsideASCIIIsNotJSON(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	for _, c := range bodyArmCases {
		resp, body := send(t, s, c.method, "/api/inject", daemonHost, false, "", c.contentType, `{"text":"x"}`)
		checkBodyArm(t, "in process", c.method, c.contentType, c.want, resp.StatusCode, body)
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
		code, reply := exchange(t, addr, c.method+" /api/inject HTTP/1.1\r\nHost: "+addr+"\r\nContent-Type: "+c.contentType+
			"\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\nConnection: close\r\n\r\n"+body)
		checkBodyArm(t, "over the wire", c.method, c.contentType, c.want, code, reply)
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
// word the one every other body that is not JSON gets, naming the request's method.
func checkBodyArm(t *testing.T, where, method, contentType string, want, code int, body string) {
	t.Helper()
	if code != want {
		t.Errorf("%s, %s /api/inject as %q: status %d, want %d (body %q)", where, method, contentType, code, want, body)
		return
	}
	if want == http.StatusOK {
		if !strings.Contains(body, "queued") {
			t.Errorf("%s, %s /api/inject as %q: 200 without its handler's reply (body %q)", where, method, contentType, body)
		}
		return
	}
	var refusal struct {
		Error string `json:"error"`
	}
	wantText := bodyArmRefusal(method, contentType)
	if err := json.Unmarshal([]byte(body), &refusal); err != nil || refusal.Error != wantText {
		t.Errorf("%s, %s /api/inject as %q: refusal %q (decode error %v), want the error %q", where, method, contentType, body, err, wantText)
	}
}

// bodyArmRefusal is the guard's refusal of a request whose one Content-Type field is not JSON, word for word: it
// names the request's method.
func bodyArmRefusal(method, contentType string) string {
	return fmt.Sprintf("a %s here takes a body of Content-Type application/json; this one was %q", method, contentType)
}

// The ASCII scan, fenced at every position of the value. Every byte outside ASCII in bodyArmCases
// sits at byte 31 or earlier, and a review measured that with the scan cut to the first 32 bytes of the value,
// or to the first 64, every test passed while the guard queued application/json; charset="utf-8" with the byte 0x80
// before the closing quote (its first byte outside ASCII at byte 32), and the same value followed by U+00A0 (at byte
// 33). These two tests put each byte 0x80-0xFF, and U+00A0 and U+0130, at every position of longJSONContentType, a
// value the guard takes as JSON: before its first byte, between each two, and after its last. The guard must refuse
// every one, with the refusal word for word. The value holds two quoted parameters, whose bytes mime.ParseMediaType
// keeps, and the places around ";" and "=" where it trims Unicode white space, so that up to its last byte some of
// these values are ones that ParseMediaType alone takes as application/json, and only the scan refuses them. The tests
// count those values and check the count.
const longJSONContentType = `application/json; charset="utf-8"; profile="https://example.org/schemas/driver/inject.json"`

// outsideASCIIValue is longJSONContentType with one byte or character outside ASCII put in at position at, which is
// then the position of its first byte outside ASCII.
type outsideASCIIValue struct {
	value string
	at    int
}

// outsideASCIIInserts: the 130 inserts, each byte 0x80-0xFF alone, and U+00A0 and U+0130.
func outsideASCIIInserts() []string {
	var inserts []string
	for v := 0x80; v <= 0xff; v++ {
		inserts = append(inserts, string([]byte{byte(v)}))
	}
	inserts = append(inserts, "\u00a0", "\u0130")
	return inserts
}

func outsideASCIIAtEveryPosition() []outsideASCIIValue {
	inserts := outsideASCIIInserts()
	var values []outsideASCIIValue
	for p := 0; p <= len(longJSONContentType); p++ {
		for _, x := range inserts {
			values = append(values, outsideASCIIValue{longJSONContentType[:p] + x + longJSONContentType[p:], p})
		}
	}
	return values
}

func TestAByteOutsideASCIIAtAnyPositionIsNotJSON(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	checkEveryPosition(t, "in process", func(contentType string) (int, string) {
		resp, body := send(t, s, http.MethodPost, "/api/inject", daemonHost, false, "", contentType, `{"text":"x"}`)
		return resp.StatusCode, body
	})
}

// The same values over the wire, one request after another on a kept-alive connection to a net/http server that
// serves the handler, so that each Content-Type reaches the guard as net/http read it off the connection.
func TestAByteOutsideASCIIAtAnyPositionIsNotJSONOverTheWire(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	conn := &keptAlive{addr: addr}
	defer conn.close()
	const body = `{"text":"x"}`
	checkEveryPosition(t, "over the wire", func(contentType string) (int, string) {
		return conn.exchange(t, "POST /api/inject HTTP/1.1\r\nHost: "+addr+"\r\nContent-Type: "+contentType+
			"\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\n\r\n"+body)
	})
}

// checkEveryPosition posts longJSONContentType, which must be queued, then every value outsideASCIIAtEveryPosition
// makes, each of which must get the refusal. It shows the first 5 values that did not, and counts the rest. It also
// checks the values it sent: 130 at each of the 92 positions, of which mime.ParseMediaType alone takes 6,902 as
// application/json, 6,246 of them with their first byte outside ASCII at byte 32 or later and 3,511 at byte 64 or
// later. Those four figures were computed apart from this test, by a formula over the positions inside the quotes and
// the places of white space, and by running ParseMediaType over the same values in a program of its own; they agree.
func checkEveryPosition(t *testing.T, where string, post func(contentType string) (int, string)) {
	t.Helper()
	code, reply := post(longJSONContentType)
	checkBodyArm(t, where, http.MethodPost, longJSONContentType, http.StatusOK, code, reply)
	values := outsideASCIIAtEveryPosition()
	taken, taken32, taken64, wrong := 0, 0, 0, 0
	for _, v := range values {
		if mt, _, err := mime.ParseMediaType(v.value); err == nil && mt == "application/json" {
			taken++
			if v.at >= 32 {
				taken32++
			}
			if v.at >= 64 {
				taken64++
			}
		}
		code, reply := post(v.value)
		var refusal struct {
			Error string `json:"error"`
		}
		err := json.Unmarshal([]byte(reply), &refusal)
		if code == http.StatusUnsupportedMediaType && err == nil && refusal.Error == bodyArmRefusal(http.MethodPost, v.value) {
			continue
		}
		if wrong++; wrong <= 5 {
			t.Errorf("%s, POST /api/inject as %q (its first byte outside ASCII at byte %d): status %d, reply %q; want 415 and the error %q",
				where, v.value, v.at, code, reply, bodyArmRefusal(http.MethodPost, v.value))
		}
	}
	if wrong > 5 {
		t.Errorf("%s: and %d more values got something other than the refusal", where, wrong-5)
	}
	if len(values) != 11960 || taken != 6902 || taken32 != 6246 || taken64 != 3511 {
		t.Errorf("%s: sent %d values, of which mime.ParseMediaType alone takes %d as application/json, %d of them with their first byte "+
			"outside ASCII at byte 32 or later and %d at byte 64 or later; want 11960, 6902, 6246 and 3511", where, len(values), taken, taken32, taken64)
	}
}

// keptAlive writes requests one after another on one connection to addr, as exchange does on a new connection for
// each, and dials again when the server has closed the connection: thousands of requests go over one connection, not
// thousands of them.
type keptAlive struct {
	addr string
	conn net.Conn
	r    *bufio.Reader
}

func (k *keptAlive) exchange(t *testing.T, request string) (int, string) {
	t.Helper()
	if k.conn == nil {
		conn, err := net.DialTimeout("tcp", k.addr, 5*time.Second)
		if err != nil {
			t.Fatalf("dial %s: %v", k.addr, err)
		}
		k.conn, k.r = conn, bufio.NewReader(conn)
	}
	if err := k.conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("set a deadline on the connection to %s: %v", k.addr, err)
	}
	if _, err := io.WriteString(k.conn, request); err != nil {
		t.Fatalf("write %q to %s: %v", request, k.addr, err)
	}
	resp, err := http.ReadResponse(k.r, nil)
	if err != nil {
		t.Fatalf("read the reply to %q from %s: %v", request, k.addr, err)
	}
	b, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("read the body of the reply to %q: %v", request, err)
	}
	if resp.Close {
		k.close()
	}
	return resp.StatusCode, string(b)
}

func (k *keptAlive) close() {
	if k.conn != nil {
		k.conn.Close()
		k.conn = nil
	}
}

// The ASCII scan, fenced to the end of a value of kilobytes. The every-position tests above fence it
// over the first 92 bytes of a value only, since their value is 91 bytes. A review measured that with the scan
// cut at byte 92, 93 or 128 every test passed, and that with it cut at 92 the guard queued a Content-Type of 9,029
// bytes with the byte 0x80 before its closing quote, and one of 9,030 bytes with U+00A0 after it, in process and over
// the wire. These two tests take longQuotedJSONContentType, a value of 9,028 bytes that the guard queues (one quoted
// parameter of 9,000 letters), and put each of the 130 inserts at its end: inside the quotes, before the closing one,
// and after them. The guard must refuse each of the 260 values, with the refusal word for word. mime.ParseMediaType
// alone takes 131 of them as application/json: the 130 inside the quotes, whose bytes it keeps, and U+00A0 after them,
// which it trims as white space. Only the scan refuses those, and the earliest has its first byte outside ASCII at byte
// 9,027. The tests count those values and check the count.
var longQuotedJSONContentType = `application/json; profile="` + strings.Repeat("a", 9000) + `"`

// outsideASCIIAtTheEndOfALongValue: longQuotedJSONContentType with each insert put in before its closing quote, and
// after it.
func outsideASCIIAtTheEndOfALongValue() []outsideASCIIValue {
	v := longQuotedJSONContentType
	var values []outsideASCIIValue
	for _, x := range outsideASCIIInserts() {
		values = append(values, outsideASCIIValue{v[:len(v)-1] + x + v[len(v)-1:], len(v) - 1}) // inside the quotes
		values = append(values, outsideASCIIValue{v + x, len(v)})                               // after them
	}
	return values
}

func TestAByteOutsideASCIIAtTheEndOfALongValueIsNotJSON(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	checkTheEndOfALongValue(t, "in process", func(contentType string) (int, string) {
		resp, body := send(t, s, http.MethodPost, "/api/inject", daemonHost, false, "", contentType, `{"text":"x"}`)
		return resp.StatusCode, body
	})
}

// The same values over the wire, one request after another on a kept-alive connection to a net/http server that
// serves the handler. Each Content-Type line is longer than the 4,096 bytes of the buffer that net/http's server reads
// a connection through.
func TestAByteOutsideASCIIAtTheEndOfALongValueIsNotJSONOverTheWire(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	conn := &keptAlive{addr: addr}
	defer conn.close()
	const body = `{"text":"x"}`
	checkTheEndOfALongValue(t, "over the wire", func(contentType string) (int, string) {
		return conn.exchange(t, "POST /api/inject HTTP/1.1\r\nHost: "+addr+"\r\nContent-Type: "+contentType+
			"\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\n\r\n"+body)
	})
}

// checkTheEndOfALongValue posts longQuotedJSONContentType, which must be queued, then every value
// outsideASCIIAtTheEndOfALongValue makes, each of which must get the refusal. It shows the first 5 values that did not,
// by their length and their last bytes, and counts the rest. It also checks the values it sent: 260, of which
// mime.ParseMediaType alone takes 131 as application/json, the earliest with its first byte outside ASCII at byte 9,027.
// Those figures were computed apart from this test, by a formula over the value's structure and by running
// ParseMediaType over the same values in a program of its own; they agree.
func checkTheEndOfALongValue(t *testing.T, where string, post func(contentType string) (int, string)) {
	t.Helper()
	code, reply := post(longQuotedJSONContentType)
	checkBodyArm(t, where, http.MethodPost, longQuotedJSONContentType, http.StatusOK, code, reply)
	values := outsideASCIIAtTheEndOfALongValue()
	taken, earliest, wrong := 0, -1, 0
	for _, v := range values {
		if mt, _, err := mime.ParseMediaType(v.value); err == nil && mt == "application/json" {
			taken++
			if earliest < 0 || v.at < earliest {
				earliest = v.at
			}
		}
		code, reply := post(v.value)
		var refusal struct {
			Error string `json:"error"`
		}
		err := json.Unmarshal([]byte(reply), &refusal)
		if code == http.StatusUnsupportedMediaType && err == nil && refusal.Error == bodyArmRefusal(http.MethodPost, v.value) {
			continue
		}
		if wrong++; wrong <= 5 {
			t.Errorf("%s, POST /api/inject as a value of %d bytes ending %q (its first byte outside ASCII at byte %d): status %d, "+
				"reply ending %q; want 415 and the refusal word for word", where, len(v.value), v.value[len(v.value)-12:], v.at, code, lastBytes(reply, 120))
		}
	}
	if wrong > 5 {
		t.Errorf("%s: and %d more values got something other than the refusal", where, wrong-5)
	}
	if len(values) != 260 || taken != 131 || earliest != 9027 {
		t.Errorf("%s: sent %d values, of which mime.ParseMediaType alone takes %d as application/json, the earliest with its "+
			"first byte outside ASCII at byte %d; want 260, 131 and 9027", where, len(values), taken, earliest)
	}
}

// lastBytes: s, or its last n bytes when it is longer.
func lastBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// A byte outside ASCII in the middle of a value of kilobytes. The two tests above put it only at the end of their
// value, so a guard whose scan read only the first 128 bytes of a value and its last 4 passed them, while it queued a
// long value with a byte outside ASCII in the middle of a quoted parameter. These two tests take
// longTwoQuotedJSONContentType, a value of 9,038 bytes that the guard queues (two quoted parameters of 4,500 letters
// each), and put each of the 130 inserts in its middle: inside the first parameter's quotes, before its closing one,
// and right after it; and at every 512th byte of the value, from byte 512 to byte 8,704: 8 places inside the first
// parameter's quotes and 9 inside the second's. With the middle alone, a scan that read the first 4,600 bytes and the
// last 4, or the first 8,192 and the last 4, passed every test (measured: with either scan in the guard, the
// unprivileged set passed, 709 of 709). The guard must refuse each of the 2,470
// values, with the refusal word for word. mime.ParseMediaType alone takes 2,341 of them as application/json: every
// value with the insert inside the quotes, whose bytes it keeps, and U+00A0 right after the first parameter's, which
// it trims as white space before the ";". Only the scan refuses those, and their first bytes outside ASCII sit at 19
// places, from byte 512 to byte 8,704. The tests count those values and check the count.
var longTwoQuotedJSONContentType = `application/json; profile="` + strings.Repeat("a", 4500) + `"; title="` +
	strings.Repeat("a", 4500) + `"`

// outsideASCIIInTheMiddleOfALongValue: longTwoQuotedJSONContentType with each insert put in before the first
// parameter's closing quote, and right after it; then at every 512th byte of the value.
func outsideASCIIInTheMiddleOfALongValue() []outsideASCIIValue {
	v := longTwoQuotedJSONContentType
	q := strings.Index(v, `";`) // the first parameter's closing quote
	var values []outsideASCIIValue
	for _, x := range outsideASCIIInserts() {
		values = append(values, outsideASCIIValue{v[:q] + x + v[q:], q})         // inside the first parameter's quotes
		values = append(values, outsideASCIIValue{v[:q+1] + x + v[q+1:], q + 1}) // right after them
	}
	for p := 512; p < len(v); p += 512 { // each of these places falls inside one of the two parameters' quotes
		for _, x := range outsideASCIIInserts() {
			values = append(values, outsideASCIIValue{v[:p] + x + v[p:], p})
		}
	}
	return values
}

func TestAByteOutsideASCIIInTheMiddleOfALongValueIsNotJSON(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	checkTheMiddleOfALongValue(t, "in process", func(contentType string) (int, string) {
		resp, body := send(t, s, http.MethodPost, "/api/inject", daemonHost, false, "", contentType, `{"text":"x"}`)
		return resp.StatusCode, body
	})
}

// The same values over the wire, one request after another on a kept-alive connection to a net/http server that
// serves the handler.
func TestAByteOutsideASCIIInTheMiddleOfALongValueIsNotJSONOverTheWire(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	conn := &keptAlive{addr: addr}
	defer conn.close()
	const body = `{"text":"x"}`
	checkTheMiddleOfALongValue(t, "over the wire", func(contentType string) (int, string) {
		return conn.exchange(t, "POST /api/inject HTTP/1.1\r\nHost: "+addr+"\r\nContent-Type: "+contentType+
			"\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\n\r\n"+body)
	})
}

// checkTheMiddleOfALongValue posts longTwoQuotedJSONContentType, which must be queued, then every value
// outsideASCIIInTheMiddleOfALongValue makes, each of which must get the refusal. It shows the first 5 values that did
// not, by their length and the bytes around the insert, and counts the rest. It also checks the values it sent: 2,470,
// of which mime.ParseMediaType alone takes 2,341 as application/json, with their first bytes outside ASCII at 19 places
// from byte 512 to byte 8,704. Those figures were computed apart from this test, by a formula over the value's
// structure and by running ParseMediaType over the same values in a program of its own; they agree.
func checkTheMiddleOfALongValue(t *testing.T, where string, post func(contentType string) (int, string)) {
	t.Helper()
	code, reply := post(longTwoQuotedJSONContentType)
	checkBodyArm(t, where, http.MethodPost, longTwoQuotedJSONContentType, http.StatusOK, code, reply)
	values := outsideASCIIInTheMiddleOfALongValue()
	taken, earliest, latest, wrong := 0, -1, -1, 0
	places := map[int]bool{}
	for _, v := range values {
		if mt, _, err := mime.ParseMediaType(v.value); err == nil && mt == "application/json" {
			taken++
			places[v.at] = true
			if earliest < 0 || v.at < earliest {
				earliest = v.at
			}
			if v.at > latest {
				latest = v.at
			}
		}
		code, reply := post(v.value)
		var refusal struct {
			Error string `json:"error"`
		}
		err := json.Unmarshal([]byte(reply), &refusal)
		if code == http.StatusUnsupportedMediaType && err == nil && refusal.Error == bodyArmRefusal(http.MethodPost, v.value) {
			continue
		}
		if wrong++; wrong <= 5 {
			t.Errorf("%s, POST /api/inject as a value of %d bytes with %q at byte %d (its first byte outside ASCII): status %d, "+
				"reply ending %q; want 415 and the refusal word for word", where, len(v.value), v.value[v.at-4:v.at+6], v.at, code,
				lastBytes(reply, 120))
		}
	}
	if wrong > 5 {
		t.Errorf("%s: and %d more values got something other than the refusal", where, wrong-5)
	}
	if len(values) != 2470 || taken != 2341 || len(places) != 19 || earliest != 512 || latest != 8704 {
		t.Errorf("%s: sent %d values, of which mime.ParseMediaType alone takes %d as application/json, with their first bytes "+
			"outside ASCII at %d places from byte %d to byte %d; want 2470, 2341, 19, 512 and 8704", where, len(values), taken,
			len(places), earliest, latest)
	}
}

// The body arm decides by EVERY Content-Type field a request carries. It read only the first
// (r.Header.Get), so a request whose first field was application/json was queued whatever followed it:
// application/json and then appl\u0130cation/json got 200, in process and over the wire (a review). A
// state-changing request must carry exactly one Content-Type field, and that one application/json; a request with
// more is refused (415) whatever they say, two fields of application/json included, and the refusal quotes every
// field. A request with one field is decided as before.
var bodyArmFieldCases = []struct {
	method string
	fields []string
	want   int
}{
	{http.MethodPost, []string{"application/json"}, http.StatusOK},
	{http.MethodPost, []string{"Application/JSON; Charset=UTF-8"}, http.StatusOK},
	{http.MethodPost, []string{"text/plain"}, http.StatusUnsupportedMediaType},
	{http.MethodPost, []string{"application/json", "appl\u0130cation/json"}, http.StatusUnsupportedMediaType},
	{http.MethodPost, []string{"application/json", "application/json; charset=\"\x80\""}, http.StatusUnsupportedMediaType},
	{http.MethodPost, []string{"application/json", "text/plain"}, http.StatusUnsupportedMediaType},
	{http.MethodPost, []string{"application/json", ""}, http.StatusUnsupportedMediaType},
	{http.MethodPost, []string{"application/json", "application/json"}, http.StatusUnsupportedMediaType},
	{http.MethodPost, []string{"Application/JSON; Charset=UTF-8", "application/json"}, http.StatusUnsupportedMediaType},
	{http.MethodPost, []string{"appl\u0130cation/json", "application/json"}, http.StatusUnsupportedMediaType},
	{http.MethodPost, []string{"text/plain", "application/json"}, http.StatusUnsupportedMediaType},
	{http.MethodPost, []string{"application/json", "application/json", "application/json"}, http.StatusUnsupportedMediaType},
	// The other methods that change state: two fields, the first of them JSON, are refused as they are on a POST,
	// and the refusal names the method.
	{http.MethodPut, []string{"application/json", "text/plain"}, http.StatusUnsupportedMediaType},
	{http.MethodPatch, []string{"application/json", "text/plain"}, http.StatusUnsupportedMediaType},
	{http.MethodDelete, []string{"application/json", "text/plain"}, http.StatusUnsupportedMediaType},
	// Method tokens are case-sensitive: "post" is not POST; the guard takes it as changing state and names it as sent.
	{"post", []string{"application/json", "text/plain"}, http.StatusUnsupportedMediaType},
}

func TestTheBodyArmReadsEveryContentTypeField(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	for _, c := range bodyArmFieldCases {
		r := httptest.NewRequest(c.method, "/api/inject", strings.NewReader(`{"text":"x"}`))
		r.Host = daemonHost
		r.Header["Content-Type"] = append([]string(nil), c.fields...)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		checkBodyArmFields(t, "in process", c.method, c.fields, c.want, w.Code, w.Body.String())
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
		code, reply := exchange(t, addr, c.method+" /api/inject HTTP/1.1\r\nHost: "+addr+"\r\n"+fields+
			"Content-Length: "+strconv.Itoa(len(body))+"\r\nConnection: close\r\n\r\n"+body)
		checkBodyArmFields(t, "over the wire", c.method, c.fields, c.want, code, reply)
	}
}

// checkBodyArmFields: checkBodyArm for a request that carried these Content-Type fields. With one field it is
// checkBodyArm; with more, the reply must be the refusal that names the request's method, says how many fields there
// were and quotes each of them, word for word.
func checkBodyArmFields(t *testing.T, where, method string, fields []string, want, code int, body string) {
	t.Helper()
	if len(fields) == 1 {
		checkBodyArm(t, where, method, fields[0], want, code, body)
		return
	}
	if code != want {
		t.Errorf("%s, %s /api/inject with the Content-Type fields %q: status %d, want %d (body %q)", where, method, fields, code, want, body)
		return
	}
	var refusal struct {
		Error string `json:"error"`
	}
	wantText := fmt.Sprintf("a %s here takes one Content-Type field, application/json; this one had %d: %q", method, len(fields), fields)
	if err := json.Unmarshal([]byte(body), &refusal); err != nil || refusal.Error != wantText {
		t.Errorf("%s, %s /api/inject with the Content-Type fields %q: refusal %q (decode error %v), want the error %q", where, method, fields, body, err, wantText)
	}
}

// A page on a DNS name that resolves to the loopback address (DNS rebinding) is same-origin with itself, so the
// browser lets it read and post freely: only the Host it names gives it away. Reads and writes alike.
func TestARebindingHostIsRefused(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	for _, host := range []string{"attacker.example:8178", "attacker.example", "127.0.0.1.attacker.example:8178", "localhost.attacker.example:8178",
		// localhost spelled with U+017F, which strings.EqualFold folds to "s".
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

// The third arm, the listen address's host, is compared in ASCII case only too. With listen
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

// The daemon's own origin is compared in ASCII case only. With a Host that is this daemon's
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

// The Origin arm decides by EVERY Origin field a request carries. It read only the first (vals[0]),
// so a state-changing request whose first Origin field was this daemon's own or a listed origin was queued whatever
// followed it: over the wire, the fields [http://localhost:8178, https://attacker.example] got 200, and so did [a
// listed origin, the attacker], [the own origin, null] and [the own origin, an empty field] (a review). A
// browser sends one Origin field. A state-changing request with more is refused (403) whatever they say, two copies
// of the daemon's own origin included, and the refusal quotes every field. A request with one field, or none, is
// decided as before: no Origin field at all is a caller that is not a browser.
//
// One field that holds several origins separated by spaces (RFC 6454's origin-list) is one value, compared whole as
// any other value is. With this table's record, which lists https://ui.example alone, it is neither a listed origin
// nor this daemon's own, so it gets the one-field refusal, which names the whole value; so does one field that holds
// two origins joined by a comma. A record that lists that same string makes it a listed origin.
const ownLocalhost = "http://localhost:8178" // the daemon's own origin for the Host localhost:8178

var originFieldCases = []struct {
	method string
	fields []string // nil: no Origin field at all
	want   int
}{
	{http.MethodPost, nil, http.StatusOK},
	{http.MethodPost, []string{ownLocalhost}, http.StatusOK},
	{http.MethodPost, []string{listedOrigin}, http.StatusOK},
	{http.MethodPost, []string{unlistedOrigin}, http.StatusForbidden},
	{http.MethodPost, []string{"null"}, http.StatusForbidden},
	{http.MethodPost, []string{""}, http.StatusForbidden},
	{http.MethodPost, []string{ownLocalhost, unlistedOrigin}, http.StatusForbidden},
	{http.MethodPost, []string{listedOrigin, unlistedOrigin}, http.StatusForbidden},
	{http.MethodPost, []string{ownLocalhost, "null"}, http.StatusForbidden},
	{http.MethodPost, []string{ownLocalhost, ""}, http.StatusForbidden},
	{http.MethodPost, []string{unlistedOrigin, ownLocalhost}, http.StatusForbidden},
	{http.MethodPost, []string{ownLocalhost, ownLocalhost}, http.StatusForbidden},
	{http.MethodPost, []string{listedOrigin, listedOrigin}, http.StatusForbidden},
	{http.MethodPost, []string{ownLocalhost, listedOrigin}, http.StatusForbidden},
	{http.MethodPost, []string{ownLocalhost, ownLocalhost, ownLocalhost}, http.StatusForbidden},
	// One field, several origins.
	{http.MethodPost, []string{ownLocalhost + " " + unlistedOrigin}, http.StatusForbidden},
	{http.MethodPost, []string{listedOrigin + " " + unlistedOrigin}, http.StatusForbidden},
	{http.MethodPost, []string{unlistedOrigin + " " + ownLocalhost}, http.StatusForbidden},
	{http.MethodPost, []string{ownLocalhost + " " + listedOrigin}, http.StatusForbidden},
	{http.MethodPost, []string{ownLocalhost + ", " + unlistedOrigin}, http.StatusForbidden},
	// The other methods that change state. Every state-changing route is a POST, and the mux answers
	// any other method with 405, but only after the guard, which refuses first; its refusal of several fields names
	// the method. With only POST rows, a count of fields checked on POST alone, and a refusal that always named POST,
	// each passed every test (a review).
	{http.MethodPut, []string{ownLocalhost, unlistedOrigin}, http.StatusForbidden},
	{http.MethodPut, []string{unlistedOrigin}, http.StatusForbidden},
	{http.MethodPatch, []string{ownLocalhost, unlistedOrigin}, http.StatusForbidden},
	{http.MethodPatch, []string{unlistedOrigin}, http.StatusForbidden},
	{http.MethodDelete, []string{ownLocalhost, unlistedOrigin}, http.StatusForbidden},
	{http.MethodDelete, []string{unlistedOrigin}, http.StatusForbidden},
	// A method token outside the four. Method tokens are case-sensitive, so "post" is not POST, and the guard takes
	// every method but GET, HEAD and OPTIONS as one that changes state; its refusal names the method as sent. With rows
	// on the four methods alone, a guard that took only those four as changing state passed every test.
	{"post", []string{ownLocalhost, unlistedOrigin}, http.StatusForbidden},
}

func TestTheOriginArmReadsEveryOriginField(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	for _, c := range originFieldCases {
		r := httptest.NewRequest(c.method, "/api/inject", strings.NewReader(`{"text":"x"}`))
		r.Host = "localhost:8178"
		if c.fields != nil {
			r.Header[hdrOrigin] = append([]string(nil), c.fields...)
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		checkOriginArm(t, "in process", c.method, c.fields, c.want, w.Code, w.Body.String())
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
		code, reply := exchange(t, addr, c.method+" /api/inject HTTP/1.1\r\nHost: localhost:8178\r\n"+fields+
			"Content-Type: application/json\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\nConnection: close\r\n\r\n"+body)
		checkOriginArm(t, "over the wire", c.method, c.fields, c.want, code, reply)
	}
}

// checkOriginArm: a 200 must be the handler's own reply (the line queued); a 403 for one field the refusal that names
// it, and for more the refusal that names the request's method, says how many fields there were and quotes each of
// them, word for word.
func checkOriginArm(t *testing.T, where, method string, fields []string, want, code int, body string) {
	t.Helper()
	if code != want {
		t.Errorf("%s, %s /api/inject with the Origin fields %q: status %d, want %d (body %q)", where, method, fields, code, want, body)
		return
	}
	if want == http.StatusOK {
		if !strings.Contains(body, "queued") {
			t.Errorf("%s, %s /api/inject with the Origin fields %q: 200 without its handler's reply (body %q)", where, method, fields, body)
		}
		return
	}
	wantText := fmt.Sprintf("a %s here takes at most one Origin field; this one had %d: %q", method, len(fields), fields)
	if len(fields) == 1 {
		wantText = fmt.Sprintf("the origin %q may not change state here: it is neither in the install record's origins nor this daemon's own", fields[0])
	}
	var refusal struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &refusal); err != nil || refusal.Error != wantText {
		t.Errorf("%s, %s /api/inject with the Origin fields %q: refusal %q (decode error %v), want the error %q", where, method, fields, body, err, wantText)
	}
}

// One Origin field that holds several origins separated by spaces is one value, compared whole, so it is a listed
// origin when the install record lists that same string. These rows run against a record that lists such a string
// and nothing else: the field that holds it is queued, and each origin in it alone, the same origins in the other
// order, the two as two fields, and the string twice are refused.
const listedOriginList = listedOrigin + " https://other.example"

var originListRecord = []string{listedOriginList}

var originListCases = []struct {
	fields []string
	want   int
}{
	{[]string{listedOriginList}, http.StatusOK},
	{[]string{listedOrigin}, http.StatusForbidden},
	{[]string{"https://other.example"}, http.StatusForbidden},
	{[]string{"https://other.example " + listedOrigin}, http.StatusForbidden},
	{[]string{listedOrigin, "https://other.example"}, http.StatusForbidden},
	{[]string{listedOriginList, listedOriginList}, http.StatusForbidden},
}

func TestAnOriginListTheRecordListsIsOneListedOrigin(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: originListRecord})
	for _, c := range originListCases {
		r := httptest.NewRequest(http.MethodPost, "/api/inject", strings.NewReader(`{"text":"x"}`))
		r.Host = "localhost:8178"
		r.Header[hdrOrigin] = append([]string(nil), c.fields...)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		checkOriginArm(t, "in process", http.MethodPost, c.fields, c.want, w.Code, w.Body.String())
	}
}

// The same requests over the wire, each Origin field on a line of its own.
func TestAnOriginListTheRecordListsIsOneListedOriginOverTheWire(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: originListRecord})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	const body = `{"text":"x"}`
	for _, c := range originListCases {
		fields := ""
		for _, f := range c.fields {
			fields += "Origin: " + f + "\r\n"
		}
		code, reply := exchange(t, addr, "POST /api/inject HTTP/1.1\r\nHost: localhost:8178\r\n"+fields+
			"Content-Type: application/json\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\nConnection: close\r\n\r\n"+body)
		checkOriginArm(t, "over the wire", http.MethodPost, c.fields, c.want, code, reply)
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
