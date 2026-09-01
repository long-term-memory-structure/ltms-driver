package server

import (
	"net/http"
)

// THE CLOSED CORS ALLOW-LIST.
//
// This file is the whole origin policy, and it has exactly one source of truth:
//
//	the allow-list is read from Identity.Record().Origins AND FROM NOWHERE ELSE.
//
// That is not a preference. `install.json` is ROOT-OWNED and the substrate
// cannot write it, and the reason the list lives there rather than in
// driver.json is stated in the spec as defect S7 — a second copy in a file the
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
// true, and it was written because a prefix mutant of the line below once left
// the whole suite green — the sentence above was a claim with no fence under it.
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
	// second reachable. A root-owned record may legitimately contain any
	// string — the installer's -origin flag takes one — so a record carrying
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
	if origin == wildcard {
		return "", false
	}
	for _, allowed := range s.id.Record().Origins {
		// ⛔ THIS GUARD IS A WITNESS. It cannot change an outcome today, it is
		// not dead code, and here is everything a reader needs to decide that
		// for themselves rather than take it on trust.
		//
		// ① THE UPSTREAM FACT THAT MAKES IT UNREACHABLE — and there are TWO of
		//    them, either of which alone would empty its population:
		//      - the request-side guard eleven lines above has already refused
		//        origin == "*", so the only origin this entry could equal never
		//        arrives here; and
		//      - MATCHING IS EXACT STRING EQUALITY, so the entry "*" cannot
		//        equal any real origin in the first place.
		//
		// ② WHERE THOSE FACTS ARE FENCED, by test name:
		//      - exactness, by TestOriginMatchingIsExactAndANearMissIsRefused,
		//        which is the arm that separates == from a prefix, suffix,
		//        case-folding, trimming or reversed-argument matcher. It was
		//        written for this comment: before it existed, mutating the line
		//        below to `allowed != "" && strings.HasPrefix(origin, allowed)`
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
// ⚠ A DENIED ORIGIN IS NOT A 403. The request is served exactly as it would be
// with no Origin at all, and the response simply carries no
// Access-Control-Allow-Origin. That is A1's stated behaviour and A5's I-16
// asserts it as "no header — NOT a 403": the browser is the party that enforces
// CORS, and a 403 here would additionally break same-origin and non-browser
// callers, which carry no Origin and are not the party this fence is about.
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
