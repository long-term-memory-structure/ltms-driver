package server

import (
	"fmt"
	"mime"
	"net"
	"net/http"
	"strings"

	"github.com/long-term-memory-structure/ltms-driver/internal/config"
)

// THE CLOSED CORS ALLOW-LIST.
//
// This file is the whole origin policy, and it has exactly one source of truth:
//
//	the allow-list is read from Identity.Record().Origins AND FROM NOWHERE ELSE.
//
// That is not a preference. `install.json` is ROOT-OWNED and the substrate
// cannot write it, and the reason the list lives there rather than in
// driver.json is stated in the spec as a defect — a second copy in a file the
// daemon can write would be *a set the substrate can widen, which is a set the
// substrate issued*. This daemon holds `shell`; an origin it could add to its
// own allow-list is an origin it granted itself.
//
// ⛔ THE WILDCARD IS NOT AN OPTION AND IS NOT A FALLBACK. Rejected alternative
// 13, already argued: `Access-Control-Allow-Origin: *` is incompatible with
// credentialed requests BY SPECIFICATION, so it cannot coexist with the session
// cookie at all; and it would let any web page the operator happens to visit
// issue credentialed calls to this daemon. No path in this file writes "*".
//
// ⛔ AND AN EMPTY OR ABSENT LIST DENIES EVERY ORIGIN. It is a reachable state —
// cmd/driver-install's -origin flag is "repeatable, may be given none" — and
// the two spellings reach the wire differently:
//
//	[]string{}    -> json []    "the installer configured no origins"
//	[]string(nil) -> json null  "the installer did not speak"
//
// InstallRecord.clone preserves that distinction deliberately. BOTH DENY. "No
// origins configured, so allow anything" is the oldest defect in CORS, and here
// it would hand a shell-holding daemon to every page in the operator's browser.
// The code below gets this for free — ranging over an empty or nil slice
// matches nothing — and origin_test.go asserts it as two separate arms so that
// a future edit cannot quietly special-case either spelling.

const (
	hdrAllowOrigin      = "Access-Control-Allow-Origin"
	hdrAllowCredentials = "Access-Control-Allow-Credentials"
	hdrAllowMethods     = "Access-Control-Allow-Methods"
	hdrAllowHeaders     = "Access-Control-Allow-Headers"
	hdrRequestMethod    = "Access-Control-Request-Method"
	hdrRequestHeaders   = "Access-Control-Request-Headers"
	hdrVary             = "Vary"
	hdrOrigin           = "Origin"

	// wildcard is written down once, here, so that the two places that REFUSE
	// it refuse the same string. It is never written into a response.
	wildcard = "*"

	// opaqueOrigin is what a browser sends as the Origin of an OPAQUE origin:
	// every sandboxed frame, data: URL and file:// page, on every site. It names
	// no one, so it is refused as a request's origin exactly as wildcard is.
	opaqueOrigin = "null"
)

// allowedOrigin is the ONE decision this policy makes, and the only place the
// allow-list is read.
//
// ★ IT READS THE RECORD ON EVERY CALL AND CACHES NOTHING, which is a decision
// rather than an oversight. A `origins []string` field filled in New would be a
// second content-bearing home for the allow-list, living inside the very
// process the list constrains — the same shape as the defect that moved the
// list out of driver.json. Identity.Record() hands out a deep copy, so the
// value here can be neither widened by this package nor reached back through.
// The cost is one small copy per request; TestTheAllowListIsReadFromTheRecordNotCached
// is the arm that keeps the property true.
//
// Comparison is EXACT. No case folding, no prefix or suffix match, no port
// wildcard: the invariant says "that exact origin", and a prefix match is how
// `https://ui.example.attacker.test` gets served.
// TestOriginMatchingIsExactAndANearMissIsRefused is the arm that keeps that
// true, and it was written because a prefix mutant of the exact comparison in
// its loop (`allowed == origin`) once left the whole suite green — the
// sentence above was a claim with no fence under it.
func (s *Server) allowedOrigin(origin string) (string, bool) {
	// A request with no Origin is not a cross-origin request and there is
	// nothing to echo. It is NOT an allowed origin either: "" must never match
	// an empty entry in the list.
	if origin == "" {
		return "", false
	}
	// ⛔ `*` IS NOT AN ORIGIN AND IS REFUSED ON BOTH SIDES.
	//
	// ★ THIS WAS FOUND BY THE TEST, NOT REASONED OUT BEFOREHAND. "Echo only a
	// listed origin" does NOT imply "no response ever carries `*`": those are
	// two properties, and exact-echo satisfies the first while leaving the
	// second reachable. A root-owned record may hold any string — root can
	// write one by hand, though the installer refuses an -origin that is not
	// one origin as a browser sends it — so a record carrying
	// `*` plus a caller that sends `Origin: *` (no browser does; anything else
	// can) produced `Access-Control-Allow-Origin: *` out of code that never
	// writes that literal anywhere.
	//
	// Both halves are refused, and they say different things:
	//   - a REQUEST bearing `*` is not bearing an origin;
	//   - an ENTRY of `*` in the record is not a switch that widens the list.
	//     It grants nothing, so the list that names only it is a list that
	//     allows nobody — which is the correct reading of an allow-list that
	//     cannot be widened into an allow-all by anyone, root included.
	//
	// ⛔ AND "null" WITH IT, found by the browser review (2026-11-21) after
	// the paragraph above was written: an entry of "null" widens the list the
	// same way, because every sandboxed frame, data: URL and file:// page on
	// every site sends Origin: null. A record listing it let a sandboxed frame on
	// another page pass the preflight, queue an operator line and read the system
	// prompt (Firefox 160). Refused on the request side, a "null" entry can match
	// nothing, as a "*" entry cannot: TestANullOrWildcardEntryInTheRecordGrantsNothing.
	if origin == wildcard || origin == opaqueOrigin {
		return "", false
	}
	for _, allowed := range s.id.Record().Origins {
		// ⛔ THIS GUARD IS A WITNESS. It cannot change an outcome today, it is
		// not dead code, and here is everything a reader needs to decide that
		// for themselves rather than take it on trust.
		//
		// ① THE UPSTREAM FACT THAT MAKES IT UNREACHABLE — and there are TWO of
		//    them, either of which alone would empty its population:
		//      - the request-side guard above this loop has already refused
		//        origin == "*", so the only origin this entry could equal never
		//        arrives here; and
		//      - MATCHING IS EXACT STRING EQUALITY, so the entry "*" cannot
		//        equal any real origin in the first place.
		//
		// ② WHERE THOSE FACTS ARE FENCED, by test name:
		//      - exactness, by TestOriginMatchingIsExactAndANearMissIsRefused,
		//        which is the arm that separates == from a prefix, suffix,
		//        case-folding, trimming or reversed-argument matcher. It was
		//        written for this comment: before it existed, mutating the
		//        comparison `allowed == origin` below to
		//        `allowed != "" && strings.HasPrefix(origin, allowed)`
		//        left the WHOLE SUITE GREEN, and a record listing
		//        https://ui.example admitted https://ui.example.attacker.test.
		//      - the pair's OUTCOME, by TestAWildcardInTheRecordGrantsNothing
		//        and TestNoResponseEverCarriesTheWildcard.
		//        ⚠ THEY FENCE THE CONJUNCTION AND NEITHER GUARD ALONE. Deleting
		//        either one leaves the suite green; deleting BOTH turns both
		//        those tests red. That is measured, it is the signature of a
		//        redundant pair, and it is stated here rather than left for the
		//        next reader to rediscover as a dead line.
		//
		// ③ WHAT WOULD REVIVE IT — the condition, not a hope:
		//      ANY MATCHER UNDER WHICH A RECORD ENTRY OF "*" CAN MATCH A STRING
		//      THAT IS NOT THE LITERAL "*" — glob, pattern or regex semantics.
		//    The ordinary way that arrives is a `*.example.com` subdomain
		//    feature. Add one, and this `continue` is the ONLY thing left
		//    between an entry of "*" and an allow-all: with the feature added
		//    and this guard kept, the suite stays green; with the feature added
		//    and this guard removed, TestAWildcardInTheRecordGrantsNothing goes
		//    red on three origins that are not "*". One variable, flipped
		//    verdict.
		//    ⚠ A PREFIX OR SUFFIX MATCH IS *NOT* THAT CONDITION. Under either,
		//    "*" still matches nothing, and removing this guard changes no test
		//    result at all — measured, identical failure sets. The revival is
		//    wildcard SEMANTICS, not inexactness.
		//
		// ⟹ THE SEMANTIC READING, which is older than this comment and stands:
		// an ENTRY of "*" in the record is not a switch that widens the list.
		// It grants nothing, so a list naming only it allows nobody — the
		// correct reading of an allow-list that cannot be widened into an
		// allow-all by anyone, root included. ①②③ say when the machine agrees;
		// this sentence says why we would want it to.
		if allowed == wildcard {
			continue
		}
		if allowed == origin {
			return origin, true
		}
	}
	return "", false
}

// cors is the policy as middleware, wrapping EVERY route rather than /api/*.
//
// The static subtree is included on purpose: "no response ever carries `*`" is
// a claim about every response this server can produce, and a claim scoped to
// one subtree would be a smaller claim wearing the same words.
//
// ⚠ A DENIED ORIGIN IS NOT A 403 — FOR A READ. A GET or HEAD is served exactly as
// it would be with no Origin at all, and the response simply carries no
// Access-Control-Allow-Origin. A STATE-CHANGING request from a denied origin
// never gets here: guard refuses it first (403), because the browser does not
// protect the server from a request it sends, only the page from the reply. That
// is the identity design's stated behaviour and the UI design's origin-policy
// check asserts it as "no header — NOT a 403": the browser is the party that
// enforces CORS, and a 403 here would additionally break same-origin and
// non-browser callers, which carry no Origin and are not the party this fence is
// about.
func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Vary is set whether or not the origin is allowed, because the
		// response DEPENDS on Origin either way. Without it a shared cache may
		// hand a listed origin's Access-Control-Allow-Origin to an unlisted
		// one — the allow-list widened outside this process by a party that
		// never read it.
		w.Header().Add(hdrVary, hdrOrigin)

		origin := r.Header.Get(hdrOrigin)
		echo, ok := s.allowedOrigin(origin)
		if ok {
			// The exact origin, and the credential flag beside it. These two
			// are written together and nowhere else: Allow-Credentials without
			// Allow-Origin means nothing, and Allow-Origin with a wildcard
			// cannot carry credentials at all.
			w.Header().Set(hdrAllowOrigin, echo)
			w.Header().Set(hdrAllowCredentials, "true")
		}

		// THE PREFLIGHT. Every /api POST the browser makes is credentialed and
		// sends content-type: application/json, so every one of them is
		// preflighted. http.ServeMux answers OPTIONS with 405 and no headers,
		// so without this branch the "listed origin" state would be true of the
		// simple request and false on the wire — an allow-list that allows
		// nothing.
		//
		// It obeys the SAME decision above: an origin that is not allowed gets
		// no headers here either, and the preflight fails in the browser.
		//
		// ⚠ What is echoed back comes from the REQUEST, deliberately. A second
		// list of permitted methods and headers would be policy this file
		// invented; the fence is the closed origin allow-list, and it has
		// already been passed by the time anything is echoed.
		if r.Method == http.MethodOptions && r.Header.Get(hdrRequestMethod) != "" {
			if ok {
				w.Header().Set(hdrAllowMethods, r.Header.Get(hdrRequestMethod))
				if h := r.Header.Get(hdrRequestHeaders); h != "" {
					w.Header().Set(hdrAllowHeaders, h)
				}
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// THE GUARD: what CORS cannot refuse, refused before anything is served.
//
// CORS is enforced by the BROWSER, and only on what a page may READ. A
// cross-origin POST that is "simple" (text/plain, a form, multipart, no custom
// header) is sent WITHOUT a preflight, so cors() above never sees it as one; and
// every handler decoded its JSON whatever the Content-Type. So a page the
// operator merely visited could open a lineage, queue an operator line and reach
// the provider through this daemon (measured in-process on the
// public candidate, 2026-11-21). Three refusals close it, in this order:
//
//  1. THE HOST (421). A request must name this daemon's own address: an IP
//     literal, "localhost", or the host part of the configured listen address.
//     A page on a DNS name that resolves to the loopback address (DNS
//     rebinding) is same-origin with ITSELF, so the browser lets it read and
//     post freely, and its Origin looks like its own Host; only the Host it
//     names gives it away. This applies to reads too: the transcript and the
//     system prompt are what such a page would take.
//     ⚠ THAT HOLDS ONLY WHILE THE LISTEN HOST IS NO SUCH NAME. The third arm
//     trusts whatever host the listen address names, and with listen set to a
//     DNS name that resolved to 127.0.0.1 at start, requests naming that Host
//     and Origin read the transcript and drove the agent (measured). driverd
//     therefore starts only on a listen host that is an IP address or
//     localhost (config.CheckListen refuses every other name, before resolving
//     it), so on a daemon driverd started the third arm accepts nothing the
//     first two do not.
//  2. THE ORIGIN, on a state-changing method (403). An Origin header that is
//     present must be a listed origin (allowedOrigin, the one read of the list)
//     or this daemon's own (its scheme and the Host already checked in 1). A
//     header present and empty, or "null" (a sandboxed frame, a file:// page),
//     is neither. No header at all is a non-browser caller (the driver CLI, the
//     soak tester), which a web page cannot impersonate. A browser sends one
//     Origin field, and a request with more is refused whatever they say: the
//     arm read only the first, so the daemon's own origin followed by any other
//     was queued. One field that holds several origins separated by spaces
//     (RFC 6454's origin-list) is one value, compared whole, so it is neither,
//     unless the install record lists that same string.
//  3. THE BODY, on a state-changing method (415). It must be application/json,
//     in ASCII (isJSONContentType), in exactly one Content-Type field. A request
//     with more is refused whatever they say: the arm read only the first, so
//     application/json followed by a second field that was not JSON was queued.
//     A browser never sends that cross-origin without a preflight, and the
//     preflight succeeds only for a listed origin; so even a client that sends
//     no Origin cannot make this daemon act on a simple request.
//
// Reads (GET, HEAD) and the preflight (OPTIONS) pass 2 and 3 untouched.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostIsOurs(r.Host) {
			fail(w, http.StatusMisdirectedRequest, fmt.Errorf("the Host %q is not this daemon's address "+
				"(an IP address, localhost, or the listen address's host)", r.Host))
			return
		}
		if changesState(r.Method) {
			if vals, present := r.Header[hdrOrigin]; present {
				if len(vals) > 1 {
					fail(w, http.StatusForbidden, fmt.Errorf("a %s here takes at most one Origin field; "+
						"this one had %d: %q", r.Method, len(vals), vals))
					return
				}
				origin := ""
				if len(vals) > 0 {
					origin = vals[0]
				}
				_, listed := s.allowedOrigin(origin)
				if !listed && !config.EqualFoldASCII(origin, ownOrigin(r)) {
					fail(w, http.StatusForbidden, fmt.Errorf("the origin %q may not change state here: "+
						"it is neither in the install record's origins nor this daemon's own", origin))
					return
				}
			}
			if cts := r.Header.Values("Content-Type"); len(cts) > 1 {
				fail(w, http.StatusUnsupportedMediaType, fmt.Errorf("a %s here takes one Content-Type field, "+
					"application/json; this one had %d: %q", r.Method, len(cts), cts))
				return
			}
			if ct := r.Header.Get("Content-Type"); !isJSONContentType(ct) {
				fail(w, http.StatusUnsupportedMediaType, fmt.Errorf("a %s here takes a body of "+
					"Content-Type application/json; this one was %q", r.Method, ct))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// noFraming: NO PAGE MAY SHOW THIS DAEMON INSIDE ITSELF.
//
// A page that frames the web UI can lay a decoy over it and take the
// operator's clicks, and what those clicks send comes from the daemon's own
// origin, which guard lets through by design. In the browser review of
// 2026-11-21 (Firefox 160) a click on a decoy landed on the new-lineage
// button inside a cross-site frame and opened a lineage; the UI sent neither
// header below. frame-ancestors 'none' is the rule a current browser applies;
// X-Frame-Options DENY says the same to one that predates it.
//
// It is set on EVERY response the handler writes, outermost, so guard's own
// refusals carry it as well (TestEveryResponseRefusesToBeFramed sweeps them).
// A response net/http writes before any handler runs (a malformed request)
// cannot carry it.
func noFraming(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

// changesState: every method but the reads and the preflight.
func changesState(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

// isJSONContentType: the Content-Type names application/json, in any ASCII case and with any parameters that
// mime.ParseMediaType accepts. A value with a byte outside ASCII is refused before it is parsed: ParseMediaType
// took such values as application/json by three routes, and the guard let each reach its handler (measured on
// an earlier version of the tree, in process and over the wire). It lower-cases the media type with strings.ToLower,
// which maps U+0130 LATIN CAPITAL LETTER I WITH DOT ABOVE to "i", so application/json spelled with U+0130 for an "i"
// came out of it as application/json; it trims Unicode white space (unicode.IsSpace: U+0085, U+00A0, U+2028, U+202F,
// U+3000 and others) around the media type and its parameters; and it keeps the bytes of a quoted parameter value as
// they are.
func isJSONContentType(contentType string) bool {
	for i := 0; i < len(contentType); i++ {
		if contentType[i] > 0x7f {
			return false
		}
	}
	mt, _, err := mime.ParseMediaType(contentType)
	return err == nil && mt == "application/json"
}

// ownOrigin is the origin of a page this daemon served at the address the
// request names. It is trusted only because hostIsOurs has already refused
// every Host that is not this daemon's own address.
func ownOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// hostIsOurs: the host part of a Host header is an IP literal, "localhost", or
// the configured listen address's host, the names compared in ASCII case only
// (config.EqualFoldASCII). An empty Host names nothing and is
// refused. A DNS name a rebinding page controls is none of these on a daemon
// driverd started, because driverd refuses at start a listen host that is
// neither an IP address nor localhost (config.CheckListen). This function does
// not check that itself: handed a configuration whose listen host is such a
// name, it accepts that name as this daemon's own.
//
// Brackets are taken off only as one pair around an IPv6 literal that is the
// whole host, as in "[::1]" and "[::1]:8178". Any other bracket names no host.
// An earlier version took "[localhost" and "::1]" as this daemon's, trimming
// one "[" and one "]" apart, and "[127.0.0.1]:8178" too, because
// net.SplitHostPort takes the brackets off any host before a port, whatever
// they hold (measured).
func (s *Server) hostIsOurs(hostport string) bool {
	h := hostport
	if hh, _, err := net.SplitHostPort(hostport); err == nil {
		h = hh
	} else if len(h) >= 2 && h[0] == '[' && h[len(h)-1] == ']' {
		h = h[1 : len(h)-1]
	}
	// A bracket left in h fails every arm below, so only a pair that was taken off needs a check of its own.
	if strings.HasPrefix(hostport, "[") && !(strings.Contains(h, ":") && net.ParseIP(h) != nil) {
		return false
	}
	if h == "" {
		return false
	}
	if net.ParseIP(h) != nil || config.EqualFoldASCII(h, "localhost") {
		return true
	}
	if lh, _, err := net.SplitHostPort(s.cfg.Listen); err == nil && lh != "" && config.EqualFoldASCII(lh, h) {
		return true
	}
	return false
}
