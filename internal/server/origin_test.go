package server

// THE ORIGIN SEAM TEST — and the first test internal/server has ever had.
//
// The property under test is one sentence:
//
//	internal/server enforces the CLOSED CORS allow-list, read from
//	Identity.Record().Origins AND FROM NOWHERE ELSE.
//
// ★ FOUR STATES, FOUR ARMS, AND THE FOURTH IS THE ONE THE INVARIANT DOES NOT
// NAME. The specification's origin check states three: an origin ABSENT from
// the record gets no Access-Control-Allow-Origin, a LISTED origin gets that
// exact origin plus Allow-Credentials: true, and no response ever carries `*`.
// The fourth is the state the installer can actually produce — `-origin` is
// "repeatable, MAY BE GIVEN NONE" — and it splits in two on the wire, because
// InstallRecord.clone preserves the difference deliberately:
//
//	[]string{}    -> json []      the installer configured no origins
//	[]string(nil) -> json null    the installer did not speak
//
// BOTH DENY. "No origins configured, so allow anything" is the oldest defect in
// CORS, and here it would hand a shell-holding daemon to every page in the
// operator's browser.
//
// ⚠ THE EMPTY AND NIL ARMS ARE SEPARATE TESTS AND NOT ONE TABLE ROW WITH TWO
// INPUTS. A single arm covering "no origins" cannot tell you which spelling it
// exercised, and a mutation run measured the mutant that proves it:
// `origins == nil ⟹ allow` kills the nil arm alone and leaves the empty arm
// green. Two arms, two measurements.
//
// ★★ EVERY ARM ASSERTS AT THE ENTRY POINT — Handler(), through httptest,
// reading the headers off a real response — and not at the spelling of
// allowedOrigin. The local-issuer change's lesson: an instrument that scans
// source sees only the spelling it scans. prohibitions_test.go is the SECOND,
// structural method and it is deliberately the weaker of the two.

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/config"
	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
	"github.com/long-term-memory-structure/ltms-driver/internal/memory"
	"github.com/long-term-memory-structure/ltms-driver/internal/metrics"
	"github.com/long-term-memory-structure/ltms-driver/internal/session"
)

const (
	listedOrigin   = "https://ui.example"
	unlistedOrigin = "https://attacker.example"
)

// fakeInstallID is the install id this fixture's identity holds.
//
// ⚠ IT IS NON-ZERO ON PURPOSE AND THAT IS NOT COSMETIC. memory.NewRoot
// "refuses a relative or empty install root AND A ZERO INSTALL ID", and
// session.New re-asks that same predicate so that a Root which did not come
// through that door cannot enter this one. A fixture whose InstallID returned
// ident.UUID{} therefore cannot build the engine this file hangs a server on.
//
// ⛔ THE REPAIR IS A REAL ID, NOT A TOLERATED ZERO, AND NOT AN EXEMPTION.
// The zero is ident.UUID's single invalid value and the refusal is what the
// internal/memory change built it for; nothing here weakens that door, and a
// test that wants to watch it fire can still hand a zero UUID directly.
//
// The version-4 bits are set the way ident.NewUUID mints them -- byte 6 carries
// 0x40, byte 8 carries 0x80 -- so this id is indistinguishable in KIND from a
// minted one and an arm that later checks well-formedness is not surprised by the
// fixture. It is a fixed literal rather than a mint because a fixture wants a
// REPRODUCIBLE failure, and because InstallID() has nowhere to put NewUUID's error.
var fakeInstallID = ident.UUID{
	0x9f, 0x1c, 0x4a, 0x77, 0x2e, 0x88, 0x4d, 0x31,
	0xb6, 0x0a, 0xc5, 0x93, 0x71, 0xe4, 0x2f, 0x58,
}

// ---------------------------------------------------------------------------
// The instrument, and a control on the instrument.
// ---------------------------------------------------------------------------

// fakeIdentity is an ident.Identity whose record this test controls.
//
// ⚠ IT COPIES Origins THE WAY InstallRecord.clone DOES, AND FOR THE SAME
// REASON: `append([]string(nil), empty...)` yields nil, so a careless double
// would hand an EMPTY allow-list to the server as an ABSENT one — and the two
// arms below would silently become one arm run twice. Whether this double
// actually preserves the distinction is not assumed; it is asserted, in
// TestTheDoubleItselfPreservesEmptyVersusNil, because an instrument that
// collapses the two states cannot fail the test that depends on them.
//
// ident.Identity is an interface precisely so that its consumers can be handed
// one. internal/ident is READ-ONLY here and nothing in this file reaches into
// it: the record is built from the exported struct.
type fakeIdentity struct {
	mu      sync.Mutex
	origins []string
}

func (f *fakeIdentity) setOrigins(o []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.origins = o
}

func (f *fakeIdentity) Record() ident.InstallRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	rec := ident.InstallRecord{
		Schema:        ident.RecordSchema,
		IssuedBy:      "origin_test",
		OperatorGroup: "operators",
		Principal: ident.Principal{
			Authority: ident.AuthorityLocal,
			Name:      "uspcs-test",
			ID:        "1000:1000",
		},
	}
	// nil stays nil; empty stays empty and non-nil.
	if f.origins != nil {
		rec.Origins = make([]string, len(f.origins))
		copy(rec.Origins, f.origins)
	}
	return rec
}

func (f *fakeIdentity) InstallID() ident.UUID      { return fakeInstallID }
func (f *fakeIdentity) Principal() ident.Principal { return f.Record().Principal }

// Reverify exists because ident.Identity grew it and Go interfaces are
// structural: without it this fake stops being an Identity and this whole test
// file stops compiling. The CORS policy never calls it.
//
// ⛔ It returns the type's INVALID zero value TOGETHER WITH an error, which is
// the house form for a path that is not implemented — the value-types change's
// notImplementedIssuer established it so that a caller who drops the error
// still cannot proceed. A fake that returned a bare zero IssuerInfo would let a
// future test call Reverify and read StatusUnset as though it were an answer.
func (f *fakeIdentity) Reverify() (ident.IssuerInfo, error) {
	return ident.IssuerInfo{}, errors.New("fakeIdentity: Reverify is not implemented; the origin policy never asks the authority")
}

func (f *fakeIdentity) PID() int                 { return os.Getpid() }
func (f *fakeIdentity) Issuer() ident.IssuerInfo { return ident.IssuerInfo{} }

// TestTheDoubleItselfPreservesEmptyVersusNil is a POSITIVE CONTROL ON THE
// INSTRUMENT and not on the subject.
//
// The empty and nil arms below are only two measurements if the double can
// actually deliver two different records. If it flattened []string{} to nil,
// both arms would exercise the nil path, both would pass, and the pair would
// read as evidence of something it never touched.
func TestTheDoubleItselfPreservesEmptyVersusNil(t *testing.T) {
	nilID := &fakeIdentity{origins: nil}
	if got := nilID.Record().Origins; got != nil {
		t.Errorf("a nil allow-list came back as %#v, want nil", got)
	}

	emptyID := &fakeIdentity{origins: []string{}}
	got := emptyID.Record().Origins
	if got == nil {
		t.Fatal("an EMPTY allow-list came back as nil — the double collapses the two spellings, " +
			"so the empty and nil arms would be one arm run twice")
	}
	if len(got) != 0 {
		t.Errorf("an empty allow-list came back with %d entries", len(got))
	}

	// And the copy is a copy: widening what the test holds must not widen what
	// the server reads, the same property InstallRecord.clone carries.
	live := &fakeIdentity{origins: []string{listedOrigin}}
	handed := live.Record()
	handed.Origins[0] = unlistedOrigin
	if again := live.Record().Origins[0]; again != listedOrigin {
		t.Errorf("mutating a handed-out record changed the double's own list to %q", again)
	}
}

// newServer builds THE REAL STACK — a real dag.Store, a real metrics.Recorder,
// a real session.Engine and the real server — differing from cmd/driverd's boot
// only in where the identity comes from. A mock engine would leave the wiring
// this task is about untested.
func newServer(t *testing.T, id ident.Identity) *Server {
	t.Helper()
	root := t.TempDir()
	cfg := config.Default(root)
	cfg.SystemPromptFile = "" // no prompt file in a temp root; the engine has a default

	// The memory root, built the way cmd/driverd/main.go builds it: from
	// ident.MutableDir under the install root, and from THE IDENTITY'S OWN
	// install id rather than from a second id assembled here. One identity goes
	// down -- the same reason main.go hands the engine and the server the id that
	// Open returned and never a copy.
	//
	// It needs no directory to exist: a Root is an address book and NewRoot does
	// not touch the disk.
	memRoot, err := memory.NewRoot(ident.MutableDir(cfg.Root), id.InstallID())
	if err != nil {
		t.Fatalf("memory.NewRoot: %v", err)
	}
	store, err := dag.Open(cfg.StoreDir)
	if err != nil {
		t.Fatalf("dag.Open: %v", err)
	}
	rec, err := metrics.New(cfg.StoreDir)
	if err != nil {
		t.Fatalf("metrics.New: %v", err)
	}
	eng, err := session.New(cfg, id, memRoot, store, rec)
	if err != nil {
		t.Fatalf("session.New: %v", err)
	}
	return New(cfg, id, eng, store, rec)
}

// probe sends one request through Handler() and returns the response.
func probe(t *testing.T, s *Server, method, target, origin string) *http.Response {
	t.Helper()
	r := httptest.NewRequest(method, target, nil)
	r.Host = daemonHost // the daemon's own address, as every legitimate caller sends it (httptest's default is example.com)
	if origin != "" {
		r.Header.Set(hdrOrigin, origin)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w.Result()
}

// routes is the set every sweep runs over: the static subtree, an API route
// that touches the engine, and one that touches neither. The policy wraps the
// whole mux, so a claim about "every response" has to be measured over more
// than one kind of response.
var routes = []struct{ method, path string }{
	{http.MethodGet, "/"},
	{http.MethodGet, "/api/status"},
	{http.MethodGet, "/api/models"},
	{http.MethodGet, "/api/sessions"},
}

func hasHeader(resp *http.Response, name string) bool {
	_, ok := resp.Header[http.CanonicalHeaderKey(name)]
	return ok
}

// ---------------------------------------------------------------------------
// STATE 1 — A LISTED ORIGIN. That exact origin, and the credential flag.
// ---------------------------------------------------------------------------

func TestListedOriginIsEchoedExactlyAndCarriesCredentials(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{
		"https://other.example",
		listedOrigin,
		"chrome-extension://aaaabbbbccccddddeeeeffffgggghhhh",
	}})

	for _, rt := range routes {
		t.Run(rt.method+" "+rt.path, func(t *testing.T) {
			resp := probe(t, s, rt.method, rt.path, listedOrigin)

			got := resp.Header.Get(hdrAllowOrigin)
			if got != listedOrigin {
				t.Errorf("%s = %q, want the exact origin %q. The invariant is an ECHO of the "+
					"listed origin, not a rewrite of it", hdrAllowOrigin, got, listedOrigin)
			}
			if cred := resp.Header.Get(hdrAllowCredentials); cred != "true" {
				t.Errorf("%s = %q, want \"true\". Without it the browser discards the response "+
					"of every credentialed call, so the allow-list allows nothing",
					hdrAllowCredentials, cred)
			}
			if got == "*" {
				t.Errorf("the echo is a wildcard, which is incompatible with credentialed " +
					"requests by specification")
			}
		})
	}
}

// TestListedOriginPassesThePreflight is the same state on the request the
// browser actually sends first. Every /api POST is credentialed and carries
// content-type: application/json, so every one of them is preflighted; an
// allow-list that echoes on the simple request and fails the preflight is an
// allow-list that allows nothing on the wire.
func TestListedOriginPassesThePreflight(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})

	r := httptest.NewRequest(http.MethodOptions, "/api/message", nil)
	r.Host = daemonHost // a real preflight names the daemon's address; httptest's default (example.com) is refused by guard
	r.Header.Set(hdrOrigin, listedOrigin)
	r.Header.Set(hdrRequestMethod, http.MethodPost)
	r.Header.Set(hdrRequestHeaders, "content-type")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	resp := w.Result()

	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("preflight answered %d, want %d — http.ServeMux's own 405 carries no CORS "+
			"headers and fails the preflight", resp.StatusCode, http.StatusNoContent)
	}
	if got := resp.Header.Get(hdrAllowOrigin); got != listedOrigin {
		t.Errorf("preflight %s = %q, want %q", hdrAllowOrigin, got, listedOrigin)
	}
	if got := resp.Header.Get(hdrAllowCredentials); got != "true" {
		t.Errorf("preflight %s = %q, want \"true\"", hdrAllowCredentials, got)
	}
	if got := resp.Header.Get(hdrAllowMethods); got != http.MethodPost {
		t.Errorf("preflight %s = %q, want %q", hdrAllowMethods, got, http.MethodPost)
	}
}

// ---------------------------------------------------------------------------
// STATE 2 — AN ORIGIN ABSENT FROM THE RECORD. No header. NOT a 403.
// ---------------------------------------------------------------------------

func TestUnlistedOriginGetsNoAllowOriginHeader(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})

	for _, rt := range routes {
		t.Run(rt.method+" "+rt.path, func(t *testing.T) {
			resp := probe(t, s, rt.method, rt.path, unlistedOrigin)

			if hasHeader(resp, hdrAllowOrigin) {
				t.Errorf("an unlisted origin got %s: %q. The deny state is the ABSENCE of the "+
					"header", hdrAllowOrigin, resp.Header.Get(hdrAllowOrigin))
			}
			if hasHeader(resp, hdrAllowCredentials) {
				t.Errorf("an unlisted origin got %s with no %s beside it",
					hdrAllowCredentials, hdrAllowOrigin)
			}
			// ⚠ AND IT IS NOT A 403. The identity design's stated behaviour,
			// asserted by the UI design's origin-policy check in the same
			// words: the browser is the party that enforces CORS. A 403 here
			// would also break every same-origin and non-browser caller, which
			// send no Origin at all.
			if resp.StatusCode == http.StatusForbidden {
				t.Errorf("an unlisted origin was answered 403; the policy withholds a header, "+
					"it does not reject the request (route %s %s)", rt.method, rt.path)
			}
		})
	}
}

// TestAnEmptyEntryDoesNotMatchAMissingOrigin covers the case where the two
// spellings of "nothing" meet: a record carrying "" and a request carrying no
// Origin at all. A same-origin request must not be handed an allow-list match
// because both sides were empty.
func TestAnEmptyEntryDoesNotMatchAMissingOrigin(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{""}})

	resp := probe(t, s, http.MethodGet, "/api/status", "") // no Origin header
	if hasHeader(resp, hdrAllowOrigin) {
		t.Errorf("a request with NO Origin was answered %s: %q — an empty entry matched an "+
			"absent header", hdrAllowOrigin, resp.Header.Get(hdrAllowOrigin))
	}

	resp = probe(t, s, http.MethodGet, "/api/status", unlistedOrigin)
	if hasHeader(resp, hdrAllowOrigin) {
		t.Errorf("an unlisted origin matched the empty entry: %s = %q",
			hdrAllowOrigin, resp.Header.Get(hdrAllowOrigin))
	}
}

// ---------------------------------------------------------------------------
// STATE 3 — AN EMPTY ALLOW-LIST, []string{}, json []. DENY EVERYTHING.
// ---------------------------------------------------------------------------

// TestEmptyAllowListDeniesEveryOrigin is the state the installer produces when
// `-origin` is given none: the operator configured an allow-list and put
// nothing in it. It denies. It does not mean "allow all".
//
// ⛔ SEPARATE FROM THE NIL ARM ON PURPOSE. This one asserts the `[]` spelling,
// and only a record whose Origins is non-nil and zero-length exercises it.
func TestEmptyAllowListDeniesEveryOrigin(t *testing.T) {
	id := &fakeIdentity{origins: []string{}}
	if id.Record().Origins == nil {
		t.Fatal("this arm is not exercising the EMPTY spelling — the record came back nil")
	}
	s := newServer(t, id)

	for _, origin := range []string{listedOrigin, unlistedOrigin, "null", "https://localhost"} {
		t.Run(origin, func(t *testing.T) {
			for _, rt := range routes {
				resp := probe(t, s, rt.method, rt.path, origin)
				if hasHeader(resp, hdrAllowOrigin) {
					t.Errorf("%s %s: an EMPTY allow-list answered origin %q with %s: %q. "+
						"\"No origins configured, so allow anything\" is the oldest defect in "+
						"CORS, and this daemon holds shell",
						rt.method, rt.path, origin, hdrAllowOrigin,
						resp.Header.Get(hdrAllowOrigin))
				}
				if hasHeader(resp, hdrAllowCredentials) {
					t.Errorf("%s %s: an EMPTY allow-list answered origin %q with %s",
						rt.method, rt.path, origin, hdrAllowCredentials)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// STATE 4 — AN ABSENT ALLOW-LIST, []string(nil), json null. DENY EVERYTHING.
// ---------------------------------------------------------------------------

// TestNilAllowListDeniesEveryOrigin is the OTHER spelling: the installer did
// not speak. It is a different fact from an empty list and it reaches the wire
// differently, which is why InstallRecord.clone preserves the distinction — and
// why this is its own test rather than a second row in the one above.
func TestNilAllowListDeniesEveryOrigin(t *testing.T) {
	id := &fakeIdentity{origins: nil}
	if id.Record().Origins != nil {
		t.Fatal("this arm is not exercising the NIL spelling — the record came back non-nil")
	}
	s := newServer(t, id)

	for _, origin := range []string{listedOrigin, unlistedOrigin, "null", "https://localhost"} {
		t.Run(origin, func(t *testing.T) {
			for _, rt := range routes {
				resp := probe(t, s, rt.method, rt.path, origin)
				if hasHeader(resp, hdrAllowOrigin) {
					t.Errorf("%s %s: an ABSENT allow-list answered origin %q with %s: %q. "+
						"A record that never named an origin has named no origin, not every one",
						rt.method, rt.path, origin, hdrAllowOrigin,
						resp.Header.Get(hdrAllowOrigin))
				}
				if hasHeader(resp, hdrAllowCredentials) {
					t.Errorf("%s %s: an ABSENT allow-list answered origin %q with %s",
						rt.method, rt.path, origin, hdrAllowCredentials)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// THE CROSS-CUTTING CHECK — no response anywhere carries `*`.
// ---------------------------------------------------------------------------

// TestNoResponseEverCarriesTheWildcard is its own check across EVERY arm rather
// than a line inside one of them, because that is how the invariant states it:
// not "the listed origin is not a wildcard" but "no response ever carries `*`".
//
// It sweeps all four record states × several origins × every route × the
// preflight. Rejected alternative 13 is what it is defending: a wildcard is
// incompatible with credentialed requests by specification, and it would let
// any page the operator visits issue credentialed calls to a daemon holding
// shell.
func TestNoResponseEverCarriesTheWildcard(t *testing.T) {
	states := []struct {
		name    string
		origins []string
	}{
		{"listed", []string{listedOrigin}},
		{"unlisted-only", []string{"https://somewhere.else"}},
		{"empty []", []string{}},
		{"nil (absent)", nil},
		{"a literal star IN the record", []string{"*"}},
	}
	origins := []string{listedOrigin, unlistedOrigin, "*", "null", ""}

	for _, st := range states {
		t.Run(st.name, func(t *testing.T) {
			s := newServer(t, &fakeIdentity{origins: st.origins})
			for _, origin := range origins {
				for _, rt := range routes {
					resp := probe(t, s, rt.method, rt.path, origin)
					for _, v := range resp.Header.Values(hdrAllowOrigin) {
						if v == "*" {
							t.Errorf("%s %s with Origin %q answered %s: * — record state %s",
								rt.method, rt.path, origin, hdrAllowOrigin, st.name)
						}
					}
					if v := resp.Header.Get(hdrAllowMethods); v == "*" {
						t.Errorf("%s %s answered %s: *", rt.method, rt.path, hdrAllowMethods)
					}
					if v := resp.Header.Get(hdrAllowHeaders); v == "*" {
						t.Errorf("%s %s answered %s: *", rt.method, rt.path, hdrAllowHeaders)
					}
				}

				// The preflight is a different response shape and gets its own
				// pass: it short-circuits before the mux and could carry
				// headers the sweep above never sees.
				r := httptest.NewRequest(http.MethodOptions, "/api/message", nil)
				r.Host = daemonHost // a real preflight names the daemon's address; httptest's default (example.com) is refused by guard
				if origin != "" {
					r.Header.Set(hdrOrigin, origin)
				}
				r.Header.Set(hdrRequestMethod, http.MethodPost)
				w := httptest.NewRecorder()
				s.Handler().ServeHTTP(w, r)
				for _, v := range w.Result().Header.Values(hdrAllowOrigin) {
					if v == "*" {
						t.Errorf("the preflight with Origin %q answered %s: * — record state %s",
							origin, hdrAllowOrigin, st.name)
					}
				}
			}
		})
	}
}

// TestAWildcardInTheRecordGrantsNothing is the arm behind a defect this file
// FOUND rather than anticipated.
//
// "Echo only a listed origin" does not imply "no response ever carries `*`":
// they are two properties, and the exact-echo satisfies the first while leaving
// the second reachable. The record is root-owned but its contents are still
// strings someone wrote, so `*` can be listed (by hand: the installer refuses
// `-origin '*'`); and while no browser
// serialises an Origin of `*`, anything else on the loopback can send one. The
// two met and the server echoed `*` out of code that writes that literal
// nowhere.
//
// ⟹ The record naming `*` is not a switch that widens the allow-list. It grants
// nothing — not to a caller sending `*`, and not to anyone else.
func TestAWildcardInTheRecordGrantsNothing(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{wildcard}})

	for _, origin := range []string{wildcard, listedOrigin, unlistedOrigin, "null"} {
		t.Run("Origin "+origin, func(t *testing.T) {
			for _, rt := range routes {
				resp := probe(t, s, rt.method, rt.path, origin)
				if hasHeader(resp, hdrAllowOrigin) {
					t.Errorf("%s %s: a record whose only entry is %q answered origin %q with "+
						"%s: %q. An allow-list must not be widenable into an allow-all — by "+
						"anyone, root included",
						rt.method, rt.path, wildcard, origin, hdrAllowOrigin,
						resp.Header.Get(hdrAllowOrigin))
				}
			}
		})
	}

	// And a real entry beside the wildcard still works: the refusal is of the
	// entry, not of the whole record.
	s2 := newServer(t, &fakeIdentity{origins: []string{wildcard, listedOrigin}})
	if got := probe(t, s2, http.MethodGet, "/api/status", listedOrigin).Header.Get(hdrAllowOrigin); got != listedOrigin {
		t.Errorf("a legitimate entry beside a %q entry stopped working: %s = %q",
			wildcard, hdrAllowOrigin, got)
	}
	if hasHeader(probe(t, s2, http.MethodGet, "/api/status", wildcard), hdrAllowOrigin) {
		t.Errorf("a caller sending Origin: %q was answered a %s header", wildcard, hdrAllowOrigin)
	}
}

// TestANullOrWildcardEntryInTheRecordGrantsNothing is the arm behind a defect
// the browser review FOUND (2026-11-21): the code refused an entry of "*"
// and not an entry of "null", which widens the list the same way.
//
// "null" is not the origin of anything. It is how a browser serialises an
// OPAQUE origin, so every sandboxed frame, every data: URL and every file://
// page, on every site, sends exactly that string. A record listing it lists
// all of them: in Firefox 160 a sandboxed frame on another page passed the
// preflight, queued an operator line and read the system prompt, with
// credentials. The installer refuses `-origin null`, and root can still list it
// by hand.
//
// ⟹ Like "*", "null" in the record grants nothing, at all three places a
// listed origin shows: the preflight, the state change (guard's 403) and the
// read's Access-Control-Allow-Origin. The control is the listed origin beside
// it, which keeps all three.
func TestANullOrWildcardEntryInTheRecordGrantsNothing(t *testing.T) {
	for _, entry := range []string{"null", wildcard} {
		t.Run("record ["+entry+" "+listedOrigin+"]", func(t *testing.T) {
			s := newServer(t, &fakeIdentity{origins: []string{entry, listedOrigin}})
			preflight := func(origin string) *http.Response {
				r := httptest.NewRequest(http.MethodOptions, "/api/inject", nil)
				r.Host = daemonHost
				r.Header.Set(hdrOrigin, origin)
				r.Header.Set(hdrRequestMethod, http.MethodPost)
				r.Header.Set(hdrRequestHeaders, "content-type")
				w := httptest.NewRecorder()
				s.Handler().ServeHTTP(w, r)
				return w.Result()
			}

			// THE CONTROL FIRST: the listed origin beside the entry passes all three.
			if got := preflight(listedOrigin).Header.Get(hdrAllowOrigin); got != listedOrigin {
				t.Fatalf("the control failed: the listed origin's preflight got %s = %q", hdrAllowOrigin, got)
			}
			if resp, body := send(t, s, http.MethodPost, "/api/inject", daemonHost, true, listedOrigin, "application/json", `{"text":"x"}`); resp.StatusCode != http.StatusOK {
				t.Fatalf("the control failed: the listed origin's POST got %d (%q)", resp.StatusCode, body)
			}
			if got := probe(t, s, http.MethodGet, "/api/system", listedOrigin).Header.Get(hdrAllowOrigin); got != listedOrigin {
				t.Fatalf("the control failed: the listed origin's read got %s = %q", hdrAllowOrigin, got)
			}

			pf := preflight(entry)
			for _, h := range []string{hdrAllowOrigin, hdrAllowCredentials, hdrAllowMethods, hdrAllowHeaders} {
				if hasHeader(pf, h) {
					t.Errorf("the preflight from Origin %q, with %q in the record, got %s: %q: every sandboxed frame, "+
						"data: URL and file:// page on every site sends that origin", entry, entry, h, pf.Header.Get(h))
				}
			}
			if resp, body := send(t, s, http.MethodPost, "/api/inject", daemonHost, true, entry, "application/json", `{"text":"x"}`); resp.StatusCode != http.StatusForbidden || strings.Contains(body, "queued") {
				t.Errorf("POST /api/inject from Origin %q, with %q in the record: status %d (%q), want 403",
					entry, entry, resp.StatusCode, body)
			}
			rd := probe(t, s, http.MethodGet, "/api/system", entry)
			for _, h := range []string{hdrAllowOrigin, hdrAllowCredentials} {
				if hasHeader(rd, h) {
					t.Errorf("GET /api/system from Origin %q, with %q in the record, got %s: %q: the page reads "+
						"the system prompt", entry, entry, h, rd.Header.Get(h))
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// THE MATCH IS EXACT — the property none of the four states above separates.
// ---------------------------------------------------------------------------

// TestOriginMatchingIsExactAndANearMissIsRefused makes "that exact origin"
// MEASURABLE. Until this arm existed, the file asserted exactness in a comment
// and nowhere else.
//
// ★ MEASURED, NOT SUPPOSED, AND THE MEASUREMENT IS WHY IT IS HERE. Mutating
// `allowed == origin` to `allowed != "" && strings.HasPrefix(origin, allowed)`
// left the WHOLE SUITE GREEN — it compiled, and every package reported ok. A
// record listing https://ui.example would then have admitted
// https://ui.example.attacker.test, which is the exact string allowedOrigin's
// own doc comment names as the danger, and nothing here would have said a word.
//
// ⚠ AND THE OBVIOUS KILL IS THE WRONG KILL. The UNGUARDED prefix mutant does
// die — in TestAnEmptyEntryDoesNotMatchAMissingOrigin, because HasPrefix(x, "")
// is true for every x, so a record entry of "" matches everything. That is a
// DEGENERATE EMPTY ENTRY, not a near miss: it fences "an empty entry does not
// match" and cannot stand in for "the match is exact". Two facts, two arms.
//
// ⚠⚠ IT CARRIES ITS OWN POSITIVE CONTROL, and that is not decoration. A table
// of origins that must all be REFUSED reads green over an implementation that
// refuses everything — the empty-population shape. So the exact origin is
// asserted ALLOWED from the same fixture, in the same run: a mutant that denies
// the whole list fails this test instead of passing it.
//
// Every probe below is a near miss of listedOrigin and each names the WRONG
// MATCHER it exists to kill.
func TestOriginMatchingIsExactAndANearMissIsRefused(t *testing.T) {
	nearMisses := []struct{ name, origin, kills string }{
		{"suffix extension", listedOrigin + ".attacker.test",
			"strings.HasPrefix(origin, allowed) and strings.Contains(origin, allowed)"},
		{"attacker subdomain", "https://evil.ui.example",
			"strings.HasSuffix(origin, allowed)"},
		{"trailing slash", listedOrigin + "/",
			"a matcher that tolerates a trailing separator"},
		{"a path appended", listedOrigin + "/app",
			"a matcher that compares only the head of the string"},
		{"scheme downgraded to http", "http://ui.example",
			"a host-only matcher that ignores the scheme"},
		{"an explicit port added", listedOrigin + ":8443",
			"a scheme+host matcher that ignores the port"},
		{"upper-cased host", "https://UI.example",
			"strings.EqualFold(allowed, origin)"},
		{"truncated by one character", "https://ui.exampl",
			"strings.HasPrefix(allowed, origin) — the arguments the other way round"},
		{"a trailing space", listedOrigin + " ",
			"a matcher that trims before comparing"},
		{"a leading space", " " + listedOrigin,
			"a matcher that trims before comparing"},
	}

	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})

	// THE POSITIVE CONTROL, FIRST. If the exact origin is not allowed out of
	// this fixture then every refusal below is vacuous and this test is
	// measuring nothing.
	if got := probe(t, s, http.MethodGet, "/api/status", listedOrigin).Header.Get(hdrAllowOrigin); got != listedOrigin {
		t.Fatalf("the control failed: the EXACT listed origin %q was answered %s = %q. Every "+
			"near-miss arm below would pass over a policy that allows nothing at all",
			listedOrigin, hdrAllowOrigin, got)
	}

	for _, nm := range nearMisses {
		t.Run(nm.name, func(t *testing.T) {
			for _, rt := range routes {
				resp := probe(t, s, rt.method, rt.path, nm.origin)
				if hasHeader(resp, hdrAllowOrigin) {
					t.Errorf("%s %s: origin %q — which is NOT %q — was answered %s: %q.\n"+
						"The allow-list names that EXACT origin. A matcher that admits this "+
						"one is %s, and it is how an attacker-controlled host gets served a "+
						"credentialed response from a daemon holding shell.",
						rt.method, rt.path, nm.origin, listedOrigin, hdrAllowOrigin,
						resp.Header.Get(hdrAllowOrigin), nm.kills)
				}
				if hasHeader(resp, hdrAllowCredentials) {
					t.Errorf("%s %s: near-miss origin %q was answered %s",
						rt.method, rt.path, nm.origin, hdrAllowCredentials)
				}
			}
		})
	}

	// AND THE OTHER DIRECTION: a RECORD ENTRY that is a near miss of the
	// request. The first loop varies the request against a fixed record; a
	// matcher whose arguments are the wrong way round survives that and dies
	// here. The control is the same one — s above already proved the exact
	// pair matches.
	t.Run("a near-miss ENTRY does not match a real request", func(t *testing.T) {
		for _, entry := range []string{
			listedOrigin + ".attacker.test",
			"https://ui.exampl",
			listedOrigin + "/",
			"https://UI.example",
			"ui.example",
		} {
			s := newServer(t, &fakeIdentity{origins: []string{entry}})
			resp := probe(t, s, http.MethodGet, "/api/status", listedOrigin)
			if hasHeader(resp, hdrAllowOrigin) {
				t.Errorf("a record whose only entry is %q answered the DIFFERENT origin %q "+
					"with %s: %q", entry, listedOrigin, hdrAllowOrigin,
					resp.Header.Get(hdrAllowOrigin))
			}
		}
	})
}

// ---------------------------------------------------------------------------
// AND FROM NOWHERE ELSE — the half of the sentence the four states do not test.
// ---------------------------------------------------------------------------

// TestTheAllowListIsReadFromTheRecordNotCached is the arm that makes "read from
// Identity.Record().Origins AND FROM NOWHERE ELSE" measurable rather than
// asserted in a comment.
//
// ★ ALL FOUR STATE ARMS ABOVE STAY GREEN AGAINST A SERVER THAT READS THE LIST
// ONCE IN New AND KEEPS IT. That copy would be a second content-bearing home
// for the allow-list, living inside the process the list constrains — the same
// shape as the defect of a second copy of the origin list, which is why the
// list is not in driver.json. This arm changes the record between two requests
// and requires the answer to change with it: a server holding its own copy
// cannot follow.
func TestTheAllowListIsReadFromTheRecordNotCached(t *testing.T) {
	// ⚠ IT STARTS FROM THE EMPTY SPELLING, NOT THE NIL ONE, AND THAT IS
	// DELIBERATE. Starting from nil would make this arm die alongside the nil
	// arm under any mutant that special-cases nil — and the nil arm's whole
	// value is that exactly one mutant kills it and nothing else. An arm that
	// dies with another arm cannot tell you which property broke.
	id := &fakeIdentity{origins: []string{}}
	s := newServer(t, id)

	if resp := probe(t, s, http.MethodGet, "/api/status", listedOrigin); hasHeader(resp, hdrAllowOrigin) {
		t.Fatalf("before the record named it, %q was already allowed", listedOrigin)
	}

	id.setOrigins([]string{listedOrigin})
	resp := probe(t, s, http.MethodGet, "/api/status", listedOrigin)
	if got := resp.Header.Get(hdrAllowOrigin); got != listedOrigin {
		t.Errorf("after the record named %q the answer is %q — the server is not reading the "+
			"record, it is reading a copy it made. A copy inside this process is a copy this "+
			"process can widen", listedOrigin, got)
	}

	// And back the other way: a record that stops naming an origin stops
	// allowing it. This is the direction that matters for revocation.
	id.setOrigins([]string{})
	if resp := probe(t, s, http.MethodGet, "/api/status", listedOrigin); hasHeader(resp, hdrAllowOrigin) {
		t.Errorf("after the record stopped naming %q it was still allowed: %s = %q",
			listedOrigin, hdrAllowOrigin, resp.Header.Get(hdrAllowOrigin))
	}
}

// TestTheResponseVariesOnOrigin: the response depends on Origin, so a shared
// cache that does not know it may hand a listed origin's header to an unlisted
// one — the allow-list widened outside this process by a party that never read
// it.
func TestTheResponseVariesOnOrigin(t *testing.T) {
	s := newServer(t, &fakeIdentity{origins: []string{listedOrigin}})
	for _, origin := range []string{listedOrigin, unlistedOrigin, ""} {
		resp := probe(t, s, http.MethodGet, "/api/status", origin)
		var found bool
		for _, v := range resp.Header.Values(hdrVary) {
			if strings.Contains(v, hdrOrigin) {
				found = true
			}
		}
		if !found {
			t.Errorf("Origin %q: no Vary: Origin on a response whose headers depend on Origin",
				origin)
		}
	}
}

// ---------------------------------------------------------------------------
// The construction refusal.
// ---------------------------------------------------------------------------

// TestNewRefusesANilIdentity: denying every origin would be safe on the wire
// and silent on the desk — "handed no identity" and "the operator installed no
// origins" would produce byte-identical responses, and telling those two apart
// is the subject of this file.
func TestNewRefusesANilIdentity(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("server.New accepted a nil Identity and returned a Server. That server has " +
				"no allow-list to read and every response it makes is indistinguishable from a " +
				"correctly configured deny-everything install")
		}
		if msg, ok := r.(string); !ok || !strings.Contains(msg, "Identity") {
			t.Errorf("it panicked for some other reason: %v", r)
		}
	}()
	New(config.Default(t.TempDir()), nil, nil, nil, nil)
}
