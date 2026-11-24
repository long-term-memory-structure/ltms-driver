// Package server exposes the engine over HTTP: a small JSON API, an SSE event
// stream, and the vanilla web UI.
//
// The daemon is the only process that holds session state. The terminal client
// and the browser are both just clients of this API — which is what lets you
// drive a lineage from a shell while watching the same window fill in a browser.
package server

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/config"
	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
	"github.com/long-term-memory-structure/ltms-driver/internal/llm"
	"github.com/long-term-memory-structure/ltms-driver/internal/metrics"
	"github.com/long-term-memory-structure/ltms-driver/internal/session"
	"github.com/long-term-memory-structure/ltms-driver/internal/version"
)

//go:embed web
var webFS embed.FS

type Server struct {
	cfg *config.Config

	// id is the ISSUED identity of this install, and this package reads exactly
	// one thing from it: Record().Origins, the closed CORS allow-list. See
	// origin.go. It is held as the Identity rather than as the list it carries
	// so that there is no second, widenable copy of that list in this process.
	id ident.Identity

	eng     *session.Engine
	store   *dag.Store
	rec     *metrics.Recorder
	mux     *http.ServeMux
	handler http.Handler
	Booted  time.Time
}

// New builds the server. The Identity is the daemon's, opened at boot by
// cmd/driverd against the root-owned install record.
//
// ⛔ IT PANICS ON A NIL Identity RATHER THAN DENYING EVERY ORIGIN. Denying
// would be safe on the wire and silent on the desk: "this server was handed no
// identity" and "the operator installed no origins" would produce byte-identical
// responses at every request, and telling those two states apart is the whole
// subject of origin.go. routes() already panics on a broken embed.FS, so a
// construction that cannot produce a correct server stopping loudly is this
// package's existing register.
func New(cfg *config.Config, id ident.Identity, eng *session.Engine, store *dag.Store, rec *metrics.Recorder) *Server {
	if id == nil {
		panic("server.New: nil ident.Identity — the CORS allow-list is read from " +
			"Identity.Record().Origins and from nowhere else, and a server with no identity " +
			"has no allow-list to read")
	}
	s := &Server{cfg: cfg, id: id, eng: eng, store: store, rec: rec, mux: http.NewServeMux(), Booted: time.Now()}
	s.routes()
	// The origin policy wraps EVERY route, static assets included — see cors;
	// and in front of it the guard, which refuses what CORS cannot: see guard;
	// and outermost, so that guard's own refusals carry it too, the refusal to
	// be framed: see noFraming.
	s.handler = noFraming(s.guard(s.cors(s.mux)))
	return s
}

func (s *Server) Handler() http.Handler { return s.handler }

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/status", s.status)
	s.mux.HandleFunc("POST /api/message", s.message)
	s.mux.HandleFunc("POST /api/handoff", s.handoff)
	s.mux.HandleFunc("POST /api/model", s.model)
	s.mux.HandleFunc("POST /api/inject", s.inject)
	s.mux.HandleFunc("POST /api/lineage", s.newLineage)
	s.mux.HandleFunc("GET /api/stream", s.stream)
	s.mux.HandleFunc("GET /api/transcript", s.transcript)
	s.mux.HandleFunc("GET /api/system", s.systemPrompt)
	s.mux.HandleFunc("GET /api/metrics", s.metricsHandler)
	s.mux.HandleFunc("GET /api/cost", s.cost)
	// ⛔ POST, THOUGH IT CHANGES NOTHING HERE: it calls the provider with the
	// operator's API key, and a GET is what any web page can make this daemon
	// send without asking (an <img>, a no-cors fetch, a HEAD), with no Origin for
	// guard to read. As a POST it is guard's: JSON only, and from a browser only
	// after a preflight that only a listed origin passes. provider_test.go sweeps
	// every GET route for a provider call.
	s.mux.HandleFunc("POST /api/balance", s.balance)
	// A GET of it is what a driver older than 1.0 sends: answered 405 with words
	// it prints, and it calls nothing (see balanceIsAPost).
	s.mux.HandleFunc("GET /api/balance", s.balanceIsAPost)
	s.mux.HandleFunc("GET /api/models", s.models)
	s.mux.HandleFunc("GET /api/verify", s.verify)
	s.mux.HandleFunc("GET /api/log", s.log)
	s.mux.HandleFunc("GET /api/sessions", s.sessions)

	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		panic(err)
	}
	s.mux.Handle("GET /", http.FileServer(http.FS(sub)))
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func fail(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"version":    version.Version,
		"status":     s.eng.Status(),
		"uptime_sec": int(time.Since(s.Booted).Seconds()),
		"now":        time.Now().Format(time.RFC3339),
		"tools":      s.eng.Registry().Names(),
	})
}

func (s *Server) message(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, 400, err)
		return
	}
	if body.Text == "" {
		fail(w, 400, fmt.Errorf("text is required"))
		return
	}
	res, err := s.eng.Send(r.Context(), body.Text)
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handoff(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	info, err := s.eng.Handoff(r.Context(), body.Reason)
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, info)
}

func (s *Server) model(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model string `json:"model"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, 400, err)
		return
	}
	if err := s.eng.SwitchModel(r.Context(), body.Model); err != nil {
		fail(w, 400, err)
		return
	}
	writeJSON(w, 200, s.eng.Status())
}

func (s *Server) inject(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, 400, err)
		return
	}
	// The answer is what the engine did: a blank line is refused (it used to be
	// answered {"queued": ""} and dropped), and a queued one is named as queued.
	line, err := s.eng.Inject(body.Text)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, 200, map[string]string{"queued": line})
}

func (s *Server) newLineage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model string `json:"model"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	sess, err := s.eng.Start(r.Context(), body.Model)
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, sess)
}

// stream is the SSE endpoint. Events are lifecycle-grained, not token-grained.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		fail(w, 500, fmt.Errorf("streaming unsupported"))
		return
	}
	w.Header().Set("content-type", "text/event-stream")
	w.Header().Set("cache-control", "no-cache")
	w.Header().Set("connection", "keep-alive")
	w.WriteHeader(200)

	// ?replay=0 suppresses the backlog. Default on: a browser opening the page
	// mid-run should see how it got here.
	ch, cancel := s.eng.Bus.Subscribe(r.URL.Query().Get("replay") != "0")
	defer cancel()

	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, b)
			flusher.Flush()
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) transcript(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.eng.Transcript())
}

func (s *Server) systemPrompt(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("content-type", "text/plain; charset=utf-8")
	fmt.Fprint(w, s.eng.SystemPrompt())
}

func (s *Server) metricsHandler(w http.ResponseWriter, r *http.Request) {
	samples, err := s.rec.All()
	if err != nil {
		fail(w, 500, err)
		return
	}
	if sess := r.URL.Query().Get("session"); sess != "" {
		var f []metrics.Sample
		for _, x := range samples {
			if x.Session == sess {
				f = append(f, x)
			}
		}
		samples = f
	}
	writeJSON(w, 200, samples)
}

func (s *Server) cost(w http.ResponseWriter, r *http.Request) {
	samples, err := s.rec.All()
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, metrics.Compute(samples, s.cfg.SubscriptionUSDPerMonth, s.cfg.SubscriptionHoursPerMonth))
}

func (s *Server) balance(w http.ResponseWriter, r *http.Request) {
	bc, err := s.eng.BalanceCheck(r.Context())
	if err != nil {
		// The provider's read failed (not "no endpoint": that is a report, answered 200).
		fail(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, 200, bc)
}

// balanceIsPostNote is what a GET of /api/balance is told.
const balanceIsPostNote = "the balance read is a POST since 1.0 (it calls the provider with the operator's API key, " +
	"which no web page may make this daemon do with a GET): this driver is older than this daemon; use the driver " +
	"built with it. Nothing was read: the figures under this line are not this daemon's"

// balanceIsAPost answers a GET (and a HEAD) of /api/balance, the method a driver
// older than 1.0 reads the balance with. Without it the GET fell through to the
// file server's 404 page, and the old client, which decodes the body whatever the
// status, printed "invalid character 'p' after top-level value".
//
// ⛔ IT CALLS NOTHING AND READS NOTHING: a static answer. The body has the shape
// the old client decodes (supported false, a provider and a note), so it prints
// the note; it carries "error" too, for anything that reads an error. The old
// client still exits 0 on it: its get() never read the status.
func (s *Server) balanceIsAPost(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Allow", http.MethodPost)
	writeJSON(w, http.StatusMethodNotAllowed, map[string]any{
		"error":     balanceIsPostNote,
		"supported": false,
		"provider":  "driverd",
		"note":      balanceIsPostNote,
	})
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, llm.Models())
}

func (s *Server) verify(w http.ResponseWriter, r *http.Request) {
	rep, err := s.store.Verify()
	if err != nil {
		fail(w, 500, err)
		return
	}
	code := 200
	if !rep.OK() {
		code = 409
	}
	writeJSON(w, code, rep)
}

func (s *Server) log(w http.ResponseWriter, r *http.Request) {
	nodes, err := s.store.Walk(r.URL.Query().Get("session"))
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, nodes)
}

func (s *Server) sessions(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.Sessions()
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, list)
}
