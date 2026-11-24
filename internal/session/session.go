// Package session is the driver's lifecycle engine.
//
// Vocabulary — the whole experiment lives in these four words:
//
//	LINEAGE    one continuous piece of work, spanning any number of windows
//	SESSION    one context window: a system prompt and a message list that
//	           grow until the window is nearly full, then STOP for good
//	ITERATION  one user turn inside a session, possibly several tool steps
//	STEP       one HTTP round trip to a provider
//
// The engine's job is to make the lineage outlive the session. It does that by
// HANDOFF, never by compaction: at the handoff threshold the dying window is
// asked to author a document for its successor, and that document — not a
// mechanical summary of the transcript — becomes part of the next window's
// system prompt. The raw transcript is never rewritten; it stays whole in the
// DAG, and the successor's first node points at the predecessor's last.
package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/config"
	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
	"github.com/long-term-memory-structure/ltms-driver/internal/llm"
	"github.com/long-term-memory-structure/ltms-driver/internal/memory"
	"github.com/long-term-memory-structure/ltms-driver/internal/metrics"
	"github.com/long-term-memory-structure/ltms-driver/internal/owneronly"
	"github.com/long-term-memory-structure/ltms-driver/internal/tools"
)

type Session struct {
	ID         string            `json:"id"`
	Lineage    string            `json:"lineage"`
	Ordinal    int               `json:"ordinal"` // which window of the lineage, 1-based
	ModelKey   string            `json:"model"`
	Info       llm.ModelInfo     `json:"-"`
	Window     int               `json:"window"`
	MaxOutput  int               `json:"max_output"`
	Thresholds config.Thresholds `json:"thresholds"`

	System   string        `json:"-"`
	Messages []llm.Message `json:"-"`

	Iter   int    `json:"iter"`
	Seq    int    `json:"seq"`
	Head   string `json:"head"`
	Parent string `json:"parent"` // predecessor's handoff node

	// StartedAt is the window's opening instant, IN UTC, and the zone is an
	// INVARIANT OF THE FIELD rather than an accident of where it was minted.
	//
	// ⛔⛔ IT IS ONE HALF OF AN ADDRESS, AND THE OTHER HALF IS ALREADY UTC.
	// close.go's freezeTranscript hands this value straight to memory.DayOf as
	// the day segment of txt://<authority>/<YYYY>/<MM>/<DD>/<session>, and
	// DayOf "takes the calendar day of t IN ITS OWN LOCATION … the caller
	// decides which clock names the subject day" (memory.DayOf's doc comment) —
	// a requirement ON THE CALLER, which is this package. The session id in the
	// segment beside it is UTC by construction (idTimeLayout's literal "Z",
	// formatID's .UTC()). Minted from the LOCAL clock, this one field made the
	// two halves of one address name TWO DIFFERENT DAYS: 2026-09-02T21:30Z is
	// 2026/09/02 in UTC and 2026/09/03 in this host's own zone (+3), with an
	// identical id time term — for every window opened after 21:00 UTC. That is
	// the memory design's "two time spellings in one store", one field over
	// from the one the session-id change fixed, and the fix is seated HERE
	// rather than at the address site so that the next call site to take a day
	// off a Session inherits the decision instead of having to repeat it.
	//
	// ⚠ .UTC() ALSO STRIPS THE MONOTONIC READING, and that is a real change
	// rather than a cosmetic one. time.Time.UTC() → setLoc(utcLoc) → stripMono()
	// unconditionally, so time.Since(s.StartedAt) in endWindow (duration_sec)
	// and at refreshSnap below (uptime_sec) now subtracts WALL CLOCKS where it
	// used to subtract monotonic ones: the numbers are identical in a quiescent
	// process and a wall-clock step during a window moves them. It is accepted,
	// on this package's own written ruling on Engine.now — the non-decision
	// clocks are "RECORDS — timestamps, ids, elapsed measurements — and a
	// record is not falsified by being taken from the wall clock". And it is
	// not avoidable at this seating: NO UTC-located time.Time CAN CARRY A
	// MONOTONIC READING, and a second field holding the local one would be the
	// two-spellings defect with extra steps. TestUTCMintCostsTheMonotonicReading
	// pins the cost so it is visible rather than inferred.
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at,omitempty"`
	Closed    bool      `json:"closed"`

	LastPrompt int     `json:"-"`
	LastOutput int     `json:"-"`
	PendingEst int     `json:"-"`
	Peak       float64 `json:"-"`

	noticeFired bool
	warnFired   bool
	// tReserveFired / tWireFired are the projection's two thresholds, fired
	// once per window exactly as noticeFired/warnFired are. One Send can issue
	// MaxToolSteps provider calls, so a per-call event would put eight
	// identical lines on the bus for one crossing. projection.go.
	tReserveFired     bool
	tWireFired        bool
	lastTemporal      time.Time
	pendingInjections []string
}

type Engine struct {
	cfg *config.Config

	// id is the ISSUED identity of this install, held for the engine's
	// lifetime. It is threaded in so that the window lifecycle has the identity
	// in hand where the seam needs it.
	//
	// ⚠ THIS ENGINE NOW RE-ASKS THE AUTHORITY, AT THE WINDOW BOUNDARY AND
	// NOWHERE ELSE. The comment that stood here said "nothing here calls
	// Issuer.Verify yet"; the lease-check change is the activation that made
	// that false, and a comment left asserting the old state in the file that
	// now calls it is a stale fix-time claim, a kind this project has found
	// before. The check is openWindow's first act and it lives in
	// authority.go, with its sentinels and its clock.
	//
	// The refresh is LAZY: the lease is read free at every boundary and
	// Reverify() is called ONLY where Live(now) is false. See authority.go.
	id ident.Identity

	// now is THE DECISION CLOCK, and it is the only clock in this package that
	// is injectable. It is used for exactly one thing: the `now` handed to
	// ident.Lease.Live at the window boundary.
	//
	// ⛔ EVERY time.Now() CALL IN THIS PACKAGE'S NON-TEST CODE BUT THE ONE IN
	// clock()'s NIL GUARD IS NOT THIS AND MUST NOT BE CONVERTED. They are RECORDS —
	// timestamps, ids, elapsed measurements — and a record is not falsified by
	// being taken from the wall clock. The clock that has to be injectable is
	// the one that governs a DECISION, and there is exactly one of those.
	//
	// It is a func field and not a Clock interface because the fake clock this
	// seam needs is already Lease.Live's parameter: the expiry is a value on the
	// lease, so every position relative to it is a computed time.Time. See
	// ident/reverify_test.go's "THE FAKE CLOCK IS Lease.Live's `now` PARAMETER".
	//
	// ⚠ IT CAN BE NIL AND THAT IS NOT A BUG. New sets it, but New is not the
	// only construction path in this package's tests — frame_test.go builds
	// &Engine{...} by struct literal — so the read site nil-guards to time.Now
	// rather than panicking. A clock seam that turns an existing green test red
	// is a seam that gets removed. See Engine.clock in authority.go.
	now func() time.Time

	// mem is the memory design's ADDRESS BOOK for this install: the mem://,
	// txt:// and dag:// namespace the close ritual writes into. It is held for
	// the engine's lifetime for the same reason id is — the seam that needs it
	// is the window lifecycle, and there is exactly one install per engine.
	//
	// ⛔ IT IS REQUIRED AND ITS ZERO IS AN ERROR, not a tolerated absence —
	// New refuses one, and the argument is the one New's own doc already makes
	// about a nil Identity. memory.Root's fields are unexported and NewRoot is
	// the only door precisely because "a Root assembled field by field could
	// carry a relative install path or a zero id, and every address it then
	// produced would be well-formed text naming nothing" (internal/memory/
	// root.go). An engine holding memory.Root{} would compute txt:// addresses
	// under the zero UUID, Resolve them against "", and fail at the close —
	// i.e. at the one moment the window's record is being frozen and the
	// failure is least recoverable. The refusal is at construction, where it
	// costs one boot and no data.
	mem memory.Root

	store *dag.Store
	rec   *metrics.Recorder
	reg   *tools.Registry
	Bus   *Bus

	mu        sync.Mutex
	cur       *Session
	lineage   string
	base      string // system prompt without the handoff section
	providers map[string]llm.Provider
	handoffs  int
	spend     float64
	// spendByProvider keeps the ledger split per provider. The balance check
	// needs it: comparing a whole-lineage total against ONE provider's balance
	// delta would be a ratio whose two arms measured different things.
	spendByProvider map[string]float64
	baseline        *llm.Balance // provider balance when the lineage opened, if any
	busy            atomic.Bool
	snap            atomic.Pointer[Status]
	subN            int
}

type Status struct {
	Lineage   string  `json:"lineage"`
	Session   string  `json:"session"`
	Ordinal   int     `json:"ordinal"`
	Model     string  `json:"model"`
	Iter      int     `json:"iter"`
	Messages  int     `json:"messages"`
	Budget    Budget  `json:"budget"`
	Head      string  `json:"head"`
	Parent    string  `json:"parent"`
	Handoffs  int     `json:"handoffs"`
	SpendUSD  float64 `json:"spend_usd"`
	StartedAt string  `json:"started_at"`
	UptimeSec int     `json:"uptime_sec"`
	Busy      bool    `json:"busy"`
	Closed    bool    `json:"closed"`
	Workspace string  `json:"workspace"`
	StoreDir  string  `json:"store_dir"`
	PricedAt  string  `json:"priced_at"`
	Priced    string  `json:"price_confidence"`
}

// New builds the engine. The Identity is the daemon's, opened at boot by
// cmd/driverd against the root-owned install record.
//
// ⛔ A NIL Identity IS AN ERROR AND NOT A TOLERATED ZERO. This constructor
// already returns an error, so the refusal costs nothing and buys the thing a
// threaded-but-nil value takes away: an engine holding no identity is
// indistinguishable at every later call site from one holding a real identity
// whose authority has said nothing, and the difference between those two is
// what checkAuthority decides at every window boundary: no identity is
// ErrNoIdentity, and an authority that never answered is ErrNoLease.
//
// ⛔ AND THE SAME RULING NOW COVERS mr, WHICH IS WHY IT IS A PARAMETER RATHER
// THAN A SETTER. memory.Root is a VALUE with unexported fields, so its zero is
// reachable by writing memory.Root{} and by no other means — and memory.NewRoot
// refuses exactly the two states that zero carries (an empty install root, a
// zero install id), calling the result "well-formed text naming nothing". A
// Root threaded in as an option, or attached after construction, would put the
// engine in a state where the close ritual has to decide at run time whether it
// can seal — and a seal step that may be skipped is the fence you may move.
// The check below is memory.NewRoot's own predicate, re-asked here so that a
// Root that did not come through that door cannot enter this one.
func New(cfg *config.Config, id ident.Identity, mr memory.Root, store *dag.Store, rec *metrics.Recorder) (*Engine, error) {
	if id == nil {
		return nil, fmt.Errorf("session.New: nil ident.Identity — the engine is issued an " +
			"identity at boot and does not run without one")
	}
	if mr.Install() == "" || mr.InstallID().IsZero() {
		return nil, fmt.Errorf("session.New: zero memory.Root — the close ritual freezes and " +
			"seals this window's transcript at a txt:// address, and an address book with no " +
			"install root and no install id names nothing. Build it with memory.NewRoot")
	}
	base, err := cfg.SystemPrompt()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(base) == "" {
		base = defaultSystemPrompt
	}
	e := &Engine{
		cfg:             cfg,
		id:              id,
		now:             time.Now,
		mem:             mr,
		store:           store,
		rec:             rec,
		reg:             tools.Default(),
		Bus:             NewBus(),
		base:            base,
		providers:       map[string]llm.Provider{},
		spendByProvider: map[string]float64{}, // Send can open a window without Start
	}
	e.reg.Add(blobTool(store))
	if err := owneronly.MkdirAll(cfg.Workspace); err != nil {
		return nil, err
	}
	return e, nil
}

func (e *Engine) Registry() *tools.Registry { return e.reg }

// Identity is the issued identity this engine was built with. It is exposed so
// that the value is reachable rather than write-only, and so that a test can
// assert the engine holds the identity it was handed instead of asserting on an
// unexported field from inside the package.
func (e *Engine) Identity() ident.Identity { return e.id }

// blobTool is registered here rather than in tools.Default because it needs the
// store. It closes the loop opened by tool-result truncation: an oversized
// result is stored whole and addressed, and this is how the agent goes and
// reads the rest if it actually needs it.
func blobTool(store *dag.Store) tools.Tool {
	return tools.Tool{
		Def: llm.ToolDef{
			Name: "read_blob",
			Description: "Read the full content of a truncated tool result by its blob id " +
				"(the id printed in the truncation notice).",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":     map[string]any{"type": "string", "description": "Blob id (sha256 hex)."},
					"offset": map[string]any{"type": "integer", "description": "Byte offset. Default 0."},
					"limit":  map[string]any{"type": "integer", "description": "Max bytes. Default 4000."},
				},
				"required": []string{"id"},
			},
		},
		Fn: func(_ context.Context, _ *tools.Ctx, in json.RawMessage) (string, error) {
			var a struct {
				ID     string `json:"id"`
				Offset int    `json:"offset"`
				Limit  int    `json:"limit"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return "", err
			}
			b, err := store.GetBlob(a.ID)
			if err != nil {
				return "", err
			}
			if a.Limit <= 0 {
				a.Limit = 4000
			}
			if a.Offset > len(b) {
				a.Offset = len(b)
			}
			end := a.Offset + a.Limit
			if end > len(b) {
				end = len(b)
			}
			out := string(b[a.Offset:end])
			if end < len(b) {
				out += fmt.Sprintf("\n…[%d more bytes; call read_blob with offset=%d]", len(b)-end, end)
			}
			return out, nil
		},
	}
}

func (e *Engine) provider(modelKey string) (llm.Provider, llm.ModelInfo, error) {
	info, ok := llm.Lookup(modelKey)
	if !ok {
		return nil, info, fmt.Errorf("model %q is not in the catalog (see internal/llm/models.json)", modelKey)
	}
	if p, ok := e.providers[info.Provider]; ok {
		return p, info, nil
	}
	key := e.cfg.Secrets[info.Provider]
	p, err := llm.NewProvider(info.Provider, key)
	if err != nil {
		return nil, info, err
	}
	e.providers[info.Provider] = p
	return p, info, nil
}

// idTimeLayout is the TIME TERM of an id: the memory design's session-id format
// string, at nanosecond resolution.
//
// ⚠ THE TRAILING "Z" IS A LITERAL AND NOT A ZONE DIRECTIVE. Go reads a zone
// from "Z07", "Z0700", "Z07:00" and their kin; a bare final "Z" is an ordinary
// byte it copies through. So this layout applied to a LOCAL time prints a local
// wall clock stamped with a UTC marker — an id that is WRONG ABOUT ITS ZONE AND
// CONFIDENT, which is worse than the id this replaces, which was merely
// unzoned. formatID's .UTC() is what makes the letter true, and it is the one
// place that does it.
//
// ⛔ THE FRACTION IS ".000000000" AND NOT ".999999999", AND THAT IS THE WHOLE
// ORDERING PROPERTY. A Go fraction beginning ".0" keeps its trailing zeros; one
// beginning ".9" trims them, and a trimmed fraction is VARIABLE WIDTH — after
// which "…05.5" sorts after "…05.25" as a string and the additive-only
// requirement is broken by the format again, in a new way. Every field of this
// layout is fixed width.
const idTimeLayout = "20060102T150405.000000000Z"

// idSeqWidth is the width of the UNIQUENESS TERM, and it is 20 because 20 is
// the decimal width of math.MaxUint64.
//
// ★ IT IS THE COUNTER TYPE'S WIDTH, NOT AN ESTIMATE OF HOW MANY IDS A DAEMON
// MINTS. Zero-padding is not decoration: unpadded, "-10" sorts before "-2".
// Padding to a GUESSED width does not remove that failure, it moves it to the
// guess's boundary and leaves it reachable by a daemon that runs long enough.
// Padding to the width the counter CANNOT EXCEED makes it unreachable, so the
// ordering property carries no assumption underneath it. Twenty zeros in a path
// segment is what that costs.
//
// ⛔ WRITTEN DOWN ONCE. internal/memory's maxSlug records why in its own words —
// a width written twice can disagree with itself, and a mutant proved that
// package had already committed it. formatID reaches this through "%0*d" rather
// than spelling 20 a second time inside a format string, and
// TestIDSeqWidthIsTheCounterTypesOwnWidth pins it to the type.
const idSeqWidth = 20

// idSeq is the UNIQUENESS TERM's source: ONE counter for the whole PROCESS, and
// not a field on Engine. Two Engines in one process mint into one address space
// — internal/server's fixture builds one beside the daemon's — and two counters
// over one space is the collision this term exists to remove.
var idSeq atomic.Uint64

// newID mints a session or a lineage id. TWO TERMS, and each answers a
// different question.
//
// ⛔⛔ A SESSION ID IS AN ADDRESS AND NOT A LABEL. memory.CreateTranscript opens
// with O_CREATE|O_EXCL and the close ritual seals what it wrote
// (freezeTranscript), so the second window of a colliding pair CANNOT CREATE
// ITS TRANSCRIPT AND THEREFORE CANNOT SEAL AT ALL — silently, down a path the
// close records as transcript_sealed:false. That is why the second term is
// STRUCTURAL rather than "vanishingly unlikely": the failure is silent AND
// unrecoverable, and an address is the wrong place for a probability.
//
//	TIME       the memory design's shape, in UTC, for ORDER. The additive-only
//	           requirement is "monotonically rising", and under a DST fall-back
//	           a LOCAL clock repeats an hour, so an hour of ids sorts BEFORE its
//	           own predecessors: the id format was violating that requirement by
//	           itself, once a year, on a schedule. UTC has no fall-back.
//	SEQUENCE   a process-lifetime atomic counter, for IDENTITY. It never reads
//	           the clock, so ids stay distinct even if the clock is frozen or
//	           stepped backwards by NTP.
//
// ⚠ NO TIMESTAMP RESOLUTION ALONE IS UNIQUE, AND THIS IS MEASURED RATHER THAN
// FEARED. The memory design's millisecond format yields 1 to 2 distinct strings
// from 1000 back-to-back calls. Nanosecond survives a single-threaded loop and
// FAILS under concurrency — 8 goroutines × 2000 calls collided about 1000
// times, because two cores can read one CLOCK_REALTIME nanosecond and no
// increase in resolution removes parallelism. The rig that measured it is not
// in this tree; TestNewIDMintsNoDuplicatesAcrossGoroutines is the standing
// arm.
//
// ⛔ UNIQUE WITHIN ONE PROCESS, AND IT MAKES NO CROSS-PROCESS CLAIM. Two
// daemons over one install would mint from two counters, and what fences that
// is internal/ident's singleton claim, not this function.
func newID(prefix string) string {
	// ⚠ .UTC() HERE AND AGAIN IN formatID, DELIBERATELY. This one is the mint
	// site's own statement of the zone — the line an auditor greps for. The one
	// in formatID is the enforcement, and it is the load-bearing copy.
	return formatID(prefix, time.Now().UTC(), idSeq.Add(1))
}

// formatID is newID's pure half, and it exists so that the ORDERING property
// can be tested at all.
//
// ★ THE SEAM IS NOT A CONVENIENCE. The sequence term only ever decides an
// ordering when two ids share a timestamp, and at nanosecond resolution a
// sequential mint does not produce one: 100,000 back-to-back mints gave 100,000
// distinct time terms, zero ties. So a test that mints through newID and sorts
// the result is decided ENTIRELY by the time term, and passes just as green
// against an UNPADDED counter — measured, in both directions. Pinning t is the
// only way the seq field is the deciding character, and a property that cannot
// be made to decide anything is a property no test covers.
//
// It re-applies .UTC() rather than trusting its caller because idTimeLayout's
// "Z" is a literal that prints over whatever zone it is handed. Making the
// letter true is this function's, once, for every caller.
func formatID(prefix string, t time.Time, seq uint64) string {
	return fmt.Sprintf("%s-%s-%0*d", prefix, t.UTC().Format(idTimeLayout), idSeqWidth, seq)
}

// Start opens the first window of a new lineage.
//
// ⛔⛔ IT ENDS THE LIVE WINDOW FIRST, AND THAT IS A FIX RATHER THAN AN ADDITION.
// Start is reachable from outside — internal/server's POST /api/lineage calls
// it (server.go, newLineage) — and it assigns e.cur inside openWindow. On a
// daemon with a window already open that assignment was the window's END: it
// became unreachable, nothing could ever set Closed on it, and NO session_end
// was ever appended for it. The DAG then held a session_start with no matching
// session_end, for ever, and every offline reader that pairs the two (a session
// list, a duration, a lineage replay) counted that window as still running.
//
// ⟹ this is the close path that closed without a record. The write is now
// unconditional on reaching the close: endWindow is the ONE writer of
// dag.TypeSessionEnd and all three paths — shutdown, handoff and here — reach
// it. ⛔ No phase field and no state machine: a funnel is not a phase.
func (e *Engine) Start(ctx context.Context, modelKey string) (*Session, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if modelKey == "" {
		modelKey = e.cfg.Model
	}
	if s := e.cur; s != nil && !s.Closed {
		if err := e.endWindow(s, "lineage_end", false); err != nil {
			return nil, fmt.Errorf("a new lineage cannot open over an unsealed window: %w", err)
		}
		e.publish(EvSessionEnd, fmt.Sprintf(
			"window #%d closed — a new lineage was opened over it", s.Ordinal),
			map[string]any{"session": s.ID, "lineage": s.Lineage, "reason": "lineage_end"})
	}
	e.lineage = newID("lin")
	e.handoffs = 0
	e.spend = 0
	e.spendByProvider = map[string]float64{}
	e.baseline = e.readBalance(ctx, modelKey) // ground truth for the cost table
	return e.openWindow(ctx, modelKey, "", "", "genesis")
}

// readBalance resolves the provider and reads its balance. ⛔ THE CALLER HOLDS
// e.mu: e.provider reads, and on a first call writes, e.providers, the map every
// window boundary and iteration reads and writes under that lock. Start is its
// one caller; BalanceCheck resolves under the lock itself and calls balanceOf.
//
// The lineage's baseline is a balance IF ONE CAN BE READ, so a failed read here is
// no baseline and nothing more; BalanceCheck reports its own read's failure.
func (e *Engine) readBalance(ctx context.Context, modelKey string) *llm.Balance {
	p, _, err := e.provider(modelKey)
	if err != nil {
		return nil
	}
	b, _ := balanceOf(ctx, p)
	return b
}

// balanceOf is the network half of a balance read, and it touches no engine
// state, so it may run without e.mu: a provider that is slow to answer does not
// hold the engine.
func balanceOf(ctx context.Context, p llm.Provider) (*llm.Balance, error) {
	bctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	b, err := llm.BalanceOf(bctx, p)
	if err != nil {
		return nil, err
	}
	b.Raw = ""
	return &b, nil
}

// BalanceCheck compares what the price table says we spent against what the
// provider says left the account. The catalog is a claim; the balance is a
// measurement. A ratio far from 1.0 means the catalog is wrong, and the catalog
// is the thing to fix.
type BalanceCheck struct {
	Supported bool   `json:"supported"`
	Provider  string `json:"provider"`

	Start         *float64 `json:"start_balance,omitempty"`
	Now           *float64 `json:"now_balance,omitempty"`
	MeasuredSpend *float64 `json:"measured_spend,omitempty"`

	// ComputedSpend is THIS PROVIDER's computed spend, which is what the balance
	// delta can be compared with. LineageSpend is the whole lineage across every
	// provider, reported separately so the two are never confused.
	ComputedSpend float64  `json:"computed_spend"`
	LineageSpend  float64  `json:"lineage_spend"`
	Ratio         *float64 `json:"measured_over_computed,omitempty"`

	// Resolution is the granularity of the provider's balance figure. A run that
	// spends less than a few times this cannot be calibrated at all: the ratio
	// would be quantization noise wearing the costume of a measurement.
	Resolution   float64 `json:"resolution_usd"`
	BelowResolut bool    `json:"below_resolution"`
	Note         string  `json:"note"`
}

// ⛔ ONLY A PROVIDER WITH NO BALANCE ENDPOINT IS REPORTED AS ONE (llm.ErrNoBalanceEndpoint). Every other failure
// of the read is returned as an error: a DeepSeek read that failed on the network or on a 401 used to come back as
// "this provider exposes no balance endpoint", which is false for DeepSeek and hid the cause.
func (e *Engine) BalanceCheck(ctx context.Context) (BalanceCheck, error) {
	e.mu.Lock()
	model, baseline := e.cfg.Model, e.baseline
	if e.cur != nil {
		model = e.cur.ModelKey
	}
	info, _ := llm.Lookup(model)
	// Only this provider's own spend may be compared with this provider's own
	// balance; the rest of the lineage may have gone to a different vendor.
	computed := e.spendByProvider[info.Provider]
	lineage := e.spend
	// ⛔ THE PROVIDER IS RESOLVED HERE, UNDER e.mu, and only the network call is
	// made after it is released. It used to be resolved after the release, and
	// e.provider reads and writes e.providers: against a model switch the race
	// detector reported it, and in one run the runtime stopped the test process
	// with "concurrent map writes" (TestTheBalanceReadDoesNotRaceAModelSwitch).
	p, _, perr := e.provider(model)
	e.mu.Unlock()

	out := BalanceCheck{
		ComputedSpend: computed,
		LineageSpend:  lineage,
		Provider:      info.Provider,
		Resolution:    balanceResolutionUSD,
	}

	if perr != nil {
		return out, fmt.Errorf("the %s balance read failed: %w", info.Provider, perr)
	}
	now, err := balanceOf(ctx, p)
	if errors.Is(err, llm.ErrNoBalanceEndpoint) {
		out.Note = "this provider exposes no balance endpoint — the cost report can be computed, never calibrated"
		return out, nil
	}
	if err != nil {
		return out, fmt.Errorf("the %s balance read failed: %w", info.Provider, err)
	}
	out.Supported = true
	out.Now = &now.Total
	if baseline == nil {
		out.Note = "no balance was captured when the lineage opened, so only the current figure is known"
		return out, nil
	}
	out.Start = &baseline.Total
	measured := baseline.Total - now.Total
	out.MeasuredSpend = &measured

	switch {
	case computed <= 0:
		out.Note = "nothing computed for this provider yet"
	case computed < balanceResolutionUSD*10:
		out.BelowResolut = true
		out.Note = fmt.Sprintf(
			"NOT CALIBRATABLE YET: the balance is reported to $%.2f and only $%.4f has been spent on %s. "+
				"A ratio here would be quantization, not measurement — spend at least $%.2f before reading one.",
			balanceResolutionUSD, computed, info.Provider, balanceResolutionUSD*10)
	default:
		r := measured / computed
		out.Ratio = &r
		out.Note = "ratio near 1.0 means the price table matches the invoice; far from it means the TABLE is wrong"
	}
	return out, nil
}

// balanceResolutionUSD is the granularity of DeepSeek's reported balance: two
// decimal places. It is the reason a small run cannot calibrate anything.
const balanceResolutionUSD = 0.01

// thresholdsFor is the configured thresholds as a window of this size can use
// them. The handoff must itself fit in the window it is closing: the request
// that asks for it carries the whole history plus room for the document. Pull
// the threshold down if the configured one would not leave that room.
//
// ⚠ IT IS A FUNCTION OF THE WINDOW, so every place that sets a window sets the
// thresholds from it: openWindow, and SwitchModel, which used to recompute the
// window and keep the threshold computed for the old one.
func (e *Engine) thresholdsFor(window int) config.Thresholds {
	th := e.cfg.Thresholds
	if ceiling := 1.0 - float64(e.cfg.HandoffMaxTokens+768)/float64(window); th.Handoff > ceiling {
		th.Handoff = ceiling
	}
	return th
}

// openWindow creates a session. handoffDoc and parent are empty for a genesis
// window and set when the window is a successor.
func (e *Engine) openWindow(ctx context.Context, modelKey, handoffDoc, parent, reason string) (*Session, error) {
	// ⛔ THE AUTHORITY CHECK IS THE FIRST ACT OF THIS FUNCTION, and its position
	// is the property, not a preference: a refused boundary must leave NO
	// partial state — no provider lookup spent, no ordinal consumed, no
	// session_start in the DAG, no change to e.cur. A boundary that half-opened
	// is worse than one that refused.
	//
	// All three call sites funnel through here — Start ("genesis"), Send
	// ("auto-open") and handoff ("handoff:*") — so this one seat covers them
	// all and the reason string is what tells them apart in the record.
	//
	// ⚠ THE RESIDUAL, STATED WHERE THE DECISION LIVES: this makes a revocation
	// bite at the NEXT window boundary and it does not interrupt a window that
	// is already open, because Send calls openWindow only when the current
	// window is nil or closed — that is the spec's chosen granularity, put on
	// the loop that already decides when the substrate stops so that there is
	// not a second such place, and interrupting an in-flight window belongs to
	// lifecycle close, which the close design specifies and which declines it: a
	// close begins only after the turn in flight completes.
	if err := e.checkAuthority(reason); err != nil {
		return nil, err
	}
	_, info, err := e.provider(modelKey)
	if err != nil {
		return nil, err
	}
	ordinal := 1
	if e.cur != nil {
		ordinal = e.cur.Ordinal + 1
	}
	// The base system prompt is re-read from disk at every window boundary.
	//
	// It used to be read once, in New. That is invisible in ordinary use — the
	// system prompt is recomposed per window anyway, because it carries the window
	// number and the predecessor's handoff — but it makes one thing IMPOSSIBLE that
	// looks possible: an operator cannot vary the standing instructions from window
	// to window inside a single lineage. Found by an independent check, which
	// read a capture-level rotation test GREEN while the lineage trace said the
	// rotation could not have happened. Re-reading here costs one file read per
	// window and makes the frame an operator-controlled variable across a lineage.
	e.refreshBase()
	window := info.ContextWindow
	if o := e.cfg.WindowOverride; o > 0 && o < window {
		window = o
	}
	maxOut := e.cfg.MaxOutput
	if info.MaxOutput > 0 && maxOut > info.MaxOutput {
		maxOut = info.MaxOutput
	}

	th := e.thresholdsFor(window)

	s := &Session{
		ID:         newID("s"),
		Lineage:    e.lineage,
		Ordinal:    ordinal,
		ModelKey:   modelKey,
		Info:       info,
		Window:     window,
		MaxOutput:  maxOut,
		Thresholds: th,
		System:     e.composeSystem(handoffDoc, ordinal),
		Parent:     parent,
		// ⛔ .UTC() IS THE DAY SEGMENT'S ZONE AND NOT A PREFERENCE. This value
		// becomes the <YYYY>/<MM>/<DD> of the window's transcript address
		// (close.go's freezeTranscript → memory.DayOf), beside an id that is
		// already UTC. The field's own comment carries the whole argument,
		// including what the conversion costs.
		StartedAt: time.Now().UTC(),
	}

	var parents []string
	if parent != "" {
		parents = []string{parent}
	}
	payload, _ := json.Marshal(map[string]any{
		"model": modelKey, "window": window, "ordinal": ordinal,
		"reason": reason, "thresholds": th, "system_tokens": EstimateTokens(s.System),
		// The DAG stored the system prompt's SIZE and never a witness to its CONTENT,
		// so after a daemon exits the only offline evidence of what a window was
		// actually told was whatever the caller wrote down about itself. A hash the
		// daemon computes is caused by the prompt; the same 64 characters supplied by
		// the caller are a claim about it. Only the first can contradict the caller.
		"system_sha256": systemHash(s.System),
	})
	n, err := e.store.Append(dag.Node{
		Type: dag.TypeSessionStart, Parents: parents, Lineage: s.Lineage,
		Session: s.ID, Seq: 0, Payload: payload,
	})
	if err != nil {
		return nil, err
	}
	s.Head = n.Hash
	s.Seq = 1
	e.cur = s
	e.publish(EvSessionStart, fmt.Sprintf("window #%d opened on %s (%d tok)", ordinal, modelKey, window), map[string]any{
		"session": s.ID, "ordinal": ordinal, "model": modelKey, "window": window, "reason": reason,
		"system_sha256": systemHash(s.System),
	})
	e.refreshSnap()
	return s, nil
}

// systemHash is the daemon's own witness to what a window was told. It is computed
// here, from the composed prompt, and never accepted from a caller.
func systemHash(system string) string {
	sum := sha256.Sum256([]byte(system))
	return hex.EncodeToString(sum[:])
}

// refreshBase re-reads the configured system prompt file. A read error or an empty
// file leaves the current base STANDING — blanking an agent's standing instructions
// because a file was briefly unreadable is a worse failure than serving a stale one,
// and it would be silent. A real change is published, so the frame moving under a
// lineage is an event in the record rather than something inferred later.
func (e *Engine) refreshBase() {
	next, err := e.cfg.SystemPrompt()
	var refused *config.ConfinementError
	if errors.As(err, &refused) {
		// A file the daemon refuses to read (outside the install root, inside var/, or the secrets file) leaves the
		// base standing like any failed read, and says so on the event stream: a symlink changed after start is
		// the case, and it must not pass in silence.
		e.publish(EvError, "the base system prompt was not read again, and the one in use stands: "+refused.Error(), nil)
		return
	}
	if err != nil || strings.TrimSpace(next) == "" {
		return
	}
	if next == e.base {
		return
	}
	prev := systemHash(e.base)
	e.base = next
	e.publish(EvSessionStart, "base system prompt changed on disk", map[string]any{
		"base_sha256_before": prev, "base_sha256_after": systemHash(e.base),
	})
}

func (e *Engine) composeSystem(handoffDoc string, ordinal int) string {
	var b strings.Builder
	b.WriteString(e.base)
	b.WriteString("\n\n## This window\n")
	fmt.Fprintf(&b, "You are window #%d of this lineage. Your context window is finite and the driver "+
		"measures it after every turn. When it fills, you will be asked — once — to write a handoff "+
		"for the next window, and this conversation ends there. Nothing in it is carried over except "+
		"what you write in that handoff and what you put on disk with the note and write_file tools.\n", ordinal)
	if strings.TrimSpace(handoffDoc) != "" {
		b.WriteString("\n## Handoff from the previous window\n")
		b.WriteString("Written by your predecessor at its own close. It is the only thing it could carry.\n\n")
		b.WriteString(strings.TrimSpace(handoffDoc))
		b.WriteString("\n")
	}
	return b.String()
}

func (e *Engine) publish(kind, text string, data any) {
	ev := Event{Type: kind, Text: text, Data: data}
	if e.cur != nil {
		ev.Session = e.cur.ID
		ev.Lineage = e.cur.Lineage
	}
	e.Bus.Publish(ev)
}

func (e *Engine) refreshSnap() {
	st := &Status{
		Handoffs: e.handoffs, SpendUSD: e.spend, Busy: e.busy.Load(),
		Workspace: e.cfg.Workspace, StoreDir: e.cfg.StoreDir, Lineage: e.lineage,
	}
	if s := e.cur; s != nil {
		st.Session = s.ID
		st.Ordinal = s.Ordinal
		st.Model = s.ModelKey
		st.Iter = s.Iter
		st.Messages = len(s.Messages)
		st.Budget = s.budget()
		st.Head = s.Head
		st.Parent = s.Parent
		st.StartedAt = s.StartedAt.Format(time.RFC3339)
		st.UptimeSec = int(time.Since(s.StartedAt).Seconds())
		st.Closed = s.Closed
		st.PricedAt = s.Info.PricedAt
		st.Priced = s.Info.Confidence
	}
	e.snap.Store(st)
}

// Status is lock-free on purpose: the UI polls it while an iteration holds the
// engine lock for as long as the provider takes to answer.
func (e *Engine) Status() Status {
	if st := e.snap.Load(); st != nil {
		s := *st
		s.Busy = e.busy.Load()
		return s
	}
	return Status{}
}

func (e *Engine) toolCtx() *tools.Ctx {
	return &tools.Ctx{
		Workspace: e.cfg.Workspace,
		NotesPath: filepath.Join(e.cfg.Workspace, "notes.md"),
		Status: func() any {
			st := e.Status()
			return map[string]any{
				"window_number": st.Ordinal,
				"iteration":     st.Iter,
				"window_tokens": st.Budget.Window,
				"used_tokens":   st.Budget.Used,
				"remaining":     st.Budget.Remaining,
				"percent_used":  int(st.Budget.Pressure * 100),
				"handoff_at":    int(st.Budget.HandoffAt * 100),
				"notebook":      "notes.md (in your workspace, survives the handoff)",
			}
		},
		Spawn: e.spawnSubagent,
	}
}

type IterationResult struct {
	Session   string `json:"session"`
	Iter      int    `json:"iter"`
	Text      string `json:"text"`
	Steps     int    `json:"steps"`
	ToolCalls int    `json:"tool_calls"`

	// StopReason and Truncated ride in the response because a client must not
	// have to subscribe to an event stream to learn that the answer it is
	// holding is unfinished. The browser saw this and the terminal did not,
	// which meant the terminal presented a cut-off answer as a complete one —
	// worse than an error, because nothing looks wrong.
	StopReason string       `json:"stop_reason,omitempty"`
	Truncated  bool         `json:"truncated,omitempty"`
	MaxOutput  int          `json:"max_output,omitempty"`
	Usage      llm.Usage    `json:"usage"`
	CostUSD    float64      `json:"cost_usd"`
	Budget     Budget       `json:"budget"`
	HandedOff  bool         `json:"handed_off"`
	Handoff    *HandoffInfo `json:"handoff,omitempty"`
	Injected   string       `json:"injected,omitempty"`

	// QueuedMS is time spent waiting for the engine lock, i.e. behind other
	// callers. One window advances at a time by design, so under concurrency
	// this is most of the latency — and without it in the response a caller
	// cannot tell a slow model from a queue.
	QueuedMS int64 `json:"queued_ms"`
}

// Send runs one iteration and then applies the lifecycle rules. If the window
// overflows mid-flight, the message is replayed once into a fresh window: a
// context boundary is a driver concern, not something the caller should see.
func (e *Engine) Send(ctx context.Context, text string) (*IterationResult, error) {
	queueStart := time.Now()
	e.mu.Lock()
	queued := time.Since(queueStart)
	defer e.mu.Unlock()
	e.busy.Store(true)
	defer func() { e.busy.Store(false); e.refreshSnap() }()

	if e.cur == nil || e.cur.Closed {
		if _, err := e.openWindow(ctx, e.cfg.Model, "", "", "auto-open"); err != nil {
			return nil, err
		}
	}

	res, err := e.runIteration(ctx, text)
	if errors.Is(err, llm.ErrContextOverflow) {
		e.publish(EvThreshold, "provider rejected the request as too long — forcing a handoff", nil)
		e.rollbackPending()
		if hErr := e.handoff(ctx, "overflow"); hErr != nil {
			return nil, fmt.Errorf("overflow handoff failed: %w (original: %v)", hErr, err)
		}
		res, err = e.runIteration(ctx, text)
		if res != nil {
			res.HandedOff = true
		}
	}
	if err != nil {
		e.publish(EvError, err.Error(), nil)
		return nil, err
	}

	// Post-iteration lifecycle: thresholds, then possibly the handoff itself.
	if info := e.postIteration(ctx); info != nil {
		res.HandedOff = true
		res.Handoff = info
	}
	res.Budget = e.cur.budget()
	res.QueuedMS = queued.Milliseconds()
	return res, nil
}

// rollbackPending drops the window's last message if it is a user message, and
// only that one — the turn itself when the refused request was the turn's
// first, the tool results when it followed a tool step — and zeroes
// PendingEst. Used when a request never reached the model: the window must not
// keep a turn the provider never saw.
func (e *Engine) rollbackPending() {
	s := e.cur
	for len(s.Messages) > 0 {
		last := s.Messages[len(s.Messages)-1]
		if last.Role != llm.RoleUser {
			break
		}
		s.Messages = s.Messages[:len(s.Messages)-1]
		break
	}
	s.PendingEst = 0
}

func (e *Engine) runIteration(ctx context.Context, text string) (*IterationResult, error) {
	s := e.cur
	s.Iter++
	res := &IterationResult{Session: s.ID, Iter: s.Iter}

	injected := e.preIteration()
	res.Injected = injected
	body := text
	if injected != "" {
		body = injected + "\n\n" + text
	}
	userMsg := llm.Message{Role: llm.RoleUser, Blocks: []llm.Block{llm.Text(body)}}
	s.Messages = append(s.Messages, userMsg)
	s.PendingEst += estimateMessage(userMsg)

	payload, _ := json.Marshal(map[string]any{"text": text, "injected": injected, "iter": s.Iter})
	if err := e.appendNode(dag.TypeUser, payload); err != nil {
		return nil, err
	}
	e.publish(EvIterStart, text, map[string]any{"iter": s.Iter, "injected": injected})

	provider, info, err := e.provider(s.ModelKey)
	if err != nil {
		return nil, err
	}

	for step := 1; step <= e.cfg.MaxToolSteps; step++ {
		res.Steps = step

		// Catch a malformed transcript with our own instrument rather than
		// learning about it from a provider 400 several turns later.
		if orphans := UnansweredToolCalls(s.Messages); len(orphans) > 0 {
			e.publish(EvError, fmt.Sprintf(
				"transcript invariant broken: %d tool call(s) with no result (%s) — "+
					"the next request would be rejected", len(orphans), strings.Join(orphans, ", ")), nil)
		}
		maxOut := e.effectiveMaxOutput(s)
		res.MaxOutput = maxOut

		// ⛔ THE PROJECTION'S SEAT, AND IT IS INSIDE THIS LOOP ON PURPOSE.
		// postIteration runs ONCE, after all MaxToolSteps calls have already
		// returned; one Send can grow the window across every threshold in the
		// tree before it is ever reached. A guard that fires on a projection,
		// BEFORE the send, cannot be seated after the send. Measured by the
		// thresholds design, which overrode its own contract to say so. Do not
		// move it.
		e.checkProjection(s, time.Now())

		resp, err := provider.Complete(ctx, llm.Request{
			Model:     info.WireID,
			System:    s.System,
			Messages:  s.Messages,
			Tools:     e.reg.Defs(),
			MaxTokens: maxOut,
		})
		if err != nil {
			return nil, err
		}
		res.StopReason = resp.StopReason
		e.account(s, resp, info, metrics.KindIteration, step)
		res.Usage.InputTokens += resp.Usage.InputTokens
		res.Usage.CacheReadTokens += resp.Usage.CacheReadTokens
		res.Usage.CacheWriteTokens += resp.Usage.CacheWriteTokens
		res.Usage.OutputTokens += resp.Usage.OutputTokens
		stepCost, _ := info.CostUSD(resp.Usage, time.Now())
		res.CostUSD += stepCost

		s.Messages = append(s.Messages, llm.Message{Role: llm.RoleAssistant, Blocks: resp.Blocks})
		apayload, _ := json.Marshal(map[string]any{
			"blocks": resp.Blocks, "stop_reason": resp.StopReason, "usage": resp.Usage,
			"model": s.ModelKey, "latency_ms": resp.LatencyMS, "step": step,
		})
		if err := e.appendNode(dag.TypeAssistant, apayload); err != nil {
			return nil, err
		}
		// Accumulate rather than overwrite: an iteration that spoke, called a
		// tool, then spoke again produced BOTH texts, and keeping only the last
		// silently drops the reasoning that led to the tool call.
		if t := resp.Text(); t != "" {
			if res.Text != "" {
				res.Text += "\n\n"
			}
			res.Text += t
			e.publish(EvAssistant, t, map[string]any{"step": step})
		}

		// EVERY tool call gets a result, whatever the stop reason.
		//
		// A model that hits max_tokens mid-turn can still have emitted a complete
		// tool call, and stop_reason then says "max_tokens", not "tool_use". The
		// obvious loop breaks there — leaving an assistant message carrying
		// tool_calls with nothing answering them, which is a MALFORMED transcript.
		// Every later request in that window is then rejected:
		//
		//   400 An assistant message with 'tool_calls' must be followed by tool
		//       messages responding to each 'tool_call_id'
		//
		// including the handoff request, so the window cannot even author its own
		// exit and falls back to the machine-written document. One truncated turn
		// poisons the whole window. Answer first, decide whether to continue after.
		calls := resp.ToolCalls()
		if len(calls) > 0 {
			res.ToolCalls += len(calls)
			results, record := e.execTools(ctx, calls)
			s.Messages = append(s.Messages, results)
			s.PendingEst += estimateMessage(results)
			rpayload, _ := json.Marshal(map[string]any{"results": record, "step": step})
			if err := e.appendNode(dag.TypeToolResult, rpayload); err != nil {
				return nil, err
			}
		}

		if resp.StopReason != llm.StopToolUse || len(calls) == 0 {
			if resp.StopReason == llm.StopMaxToks {
				res.Truncated = true
				e.publish(EvTruncated, fmt.Sprintf(
					"answer cut at max_tokens=%d — ask for less, or raise max_output", maxOut),
					map[string]any{"max_output": maxOut, "output_tokens": resp.Usage.OutputTokens,
						"tool_calls_answered": len(calls)})
			}
			break
		}

		if step == e.cfg.MaxToolSteps {
			e.publish(EvError, fmt.Sprintf("tool step ceiling (%d) reached — iteration cut", e.cfg.MaxToolSteps), nil)
		}
	}
	return res, nil
}

// effectiveMaxOutput is the per-call output cap. The configured value is a
// CEILING, not a constant: asking for more tokens than the window has left
// guarantees blowing the budget this driver exists to manage, and asking for a
// flat 1200 when 8000 are free truncates answers for no reason.
//
// Floored at minUsefulOutput so a nearly-full window never sends max_tokens=0;
// the handoff threshold is what stops us getting that close in the first place.
func (e *Engine) effectiveMaxOutput(s *Session) int {
	// ⛔ THE 256 MOVED, IT DID NOT CHANGE. It was a function-local const here;
	// the projection's tWire threshold needs the same margin, and a second
	// literal beside this one would be one margin with two homes. It is
	// wireMargin, in projection.go, with the reasoning. Value identical.
	out := s.MaxOutput
	if headroom := s.Window - s.budget().Used - wireMargin; headroom < out {
		out = headroom
	}
	if out < minUsefulOutput {
		out = minUsefulOutput
	}
	return out
}

const minUsefulOutput = 256

type toolRecord struct {
	Name    string `json:"name"`
	Input   string `json:"input"`
	Result  string `json:"result"`
	Blob    string `json:"blob,omitempty"`
	IsError bool   `json:"is_error,omitempty"`
	Bytes   int    `json:"bytes"`
}

// execTools runs every call of one assistant turn and returns ONE user message
// carrying all the results. Splitting results across messages teaches the model
// to stop calling tools in parallel, so they stay together by construction.
func (e *Engine) execTools(ctx context.Context, calls []llm.Block) (llm.Message, []toolRecord) {
	tc := e.toolCtx()
	msg := llm.Message{Role: llm.RoleUser}
	var records []toolRecord
	for _, call := range calls {
		e.publish(EvToolCall, call.Name, map[string]any{"input": string(call.Input)})
		out, isErr := e.reg.Exec(ctx, tc, call.Name, call.Input)
		rec := toolRecord{Name: call.Name, Input: string(call.Input), IsError: isErr, Bytes: len(out)}

		// Oversized results are stored whole and addressed, never dropped: the
		// window sees a head and an id, the DAG keeps every byte.
		if cap := e.cfg.ToolResultCapBytes; cap > 0 && len(out) > cap {
			id, err := e.store.PutBlob([]byte(out))
			if err == nil {
				rec.Blob = id
				out = out[:cap] + fmt.Sprintf("\n…[truncated: %d bytes total. Full content: read_blob id=%s]", rec.Bytes, id)
			}
		}
		rec.Result = out
		records = append(records, rec)
		msg.Blocks = append(msg.Blocks, llm.Block{
			Type: llm.BlockToolResult, CallID: call.CallID, Name: call.Name, Text: out, IsError: isErr,
		})
		e.publish(EvToolResult, call.Name, map[string]any{"bytes": rec.Bytes, "is_error": isErr, "blob": rec.Blob})
	}
	return msg, records
}

// account folds one provider response into the session budget and the metrics
// stream. The provider's own prompt count replaces our estimate — this is the
// measurement the whole budget is anchored to.
func (e *Engine) account(s *Session, resp *llm.Response, info llm.ModelInfo, kind string, step int) {
	s.LastPrompt = resp.Usage.PromptTokens()
	s.LastOutput = resp.Usage.OutputTokens
	s.PendingEst = 0
	cost, tier := info.CostUSD(resp.Usage, time.Now())
	e.spend += cost
	e.spendByProvider[info.Provider] += cost
	b := s.budget()
	_ = e.rec.Record(metrics.Sample{
		Lineage: s.Lineage, Session: s.ID, Iter: s.Iter, Step: step, Kind: kind,
		Provider: info.Provider, Model: s.ModelKey,
		InputTokens: resp.Usage.InputTokens, CacheReadTokens: resp.Usage.CacheReadTokens,
		CacheWriteTokens: resp.Usage.CacheWriteTokens, OutputTokens: resp.Usage.OutputTokens,
		PromptTokens: resp.Usage.PromptTokens(), CostUSD: cost, PriceTier: tier,
		LatencyMS: resp.LatencyMS, Window: s.Window, Pressure: b.Pressure,
	})
	e.publish(EvUsage, "", map[string]any{
		"budget": b, "cost_usd": cost, "spend_usd": e.spend, "price_tier": tier,
		"latency_ms": resp.LatencyMS, "stop_reason": resp.StopReason, "kind": kind,
	})
	e.refreshSnap()
}

func (e *Engine) appendNode(kind string, payload json.RawMessage) error {
	return e.appendNodeTo(e.cur, kind, payload)
}

// appendNodeTo is appendNode with the session named rather than assumed.
//
// The close funnel ends a window that is about to stop being e.cur — Start opens
// a new lineage over a live one — and the ending node must carry the OLD
// window's lineage, session, parent and seq, none of which survive the
// assignment e.cur = next.
//
// ⚠⚠ AND THE SPLIT IS DEFENSIVE RATHER THAN LOAD-BEARING TODAY. MEASURED, not
// assumed: a mutant replaced the parameter with e.cur and the whole suite
// stayed GREEN, because all three callers end the window while it IS still
// e.cur — endWindow runs before openWindow reassigns. So this is an EQUIVALENT
// mutant, and saying that here is the point: the comment that stood in its
// place claimed the ordering was what made the parameter necessary, and the
// tree does not have that property. What the parameter buys is that a FOURTH
// caller cannot acquire the bug by being seated after the reassignment — and
// nothing in the suite would notice if it did.
func (e *Engine) appendNodeTo(s *Session, kind string, payload json.RawMessage) error {
	n, err := e.store.Append(dag.Node{
		Type: kind, Parents: []string{s.Head}, Lineage: s.Lineage,
		Session: s.ID, Seq: s.Seq, Payload: payload,
	})
	if err != nil {
		return err
	}
	s.Head = n.Hash
	s.Seq++
	return nil
}

// SwitchModel changes the model for the CURRENT window, without ending it. The
// transcript is provider-neutral, so it is simply re-rendered into the new
// provider's dialect on the next call. The switch is a node in the DAG: a lineage
// that changed models mid-flight says so in its own record.
func (e *Engine) SwitchModel(ctx context.Context, modelKey string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cur == nil {
		return fmt.Errorf("no active session")
	}
	_, info, err := e.provider(modelKey)
	if err != nil {
		return err
	}
	old := e.cur.ModelKey
	window := info.ContextWindow
	if o := e.cfg.WindowOverride; o > 0 && o < window {
		window = o
	}
	th := e.thresholdsFor(window)
	payload, _ := json.Marshal(map[string]any{"from": old, "to": modelKey, "window": window, "thresholds": th})
	if err := e.appendNode(dag.TypeModelSwitch, payload); err != nil {
		return err
	}
	e.cur.ModelKey = modelKey
	e.cur.Info = info
	e.cur.Window = window
	e.cur.Thresholds = th
	if info.MaxOutput > 0 && e.cfg.MaxOutput > info.MaxOutput {
		e.cur.MaxOutput = info.MaxOutput
	} else {
		e.cur.MaxOutput = e.cfg.MaxOutput
	}
	e.publish(EvThreshold, fmt.Sprintf("model switched %s → %s", old, modelKey), map[string]any{"window": window})
	e.refreshSnap()
	return nil
}

// Transcript returns the current window's messages, for the UI.
func (e *Engine) Transcript() []llm.Message {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cur == nil {
		return nil
	}
	return append([]llm.Message(nil), e.cur.Messages...)
}

func (e *Engine) SystemPrompt() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cur == nil {
		return e.base
	}
	return e.cur.System
}

const defaultSystemPrompt = `You are the cognizant agent driven by a Go session driver over raw REST.

You work inside a FINITE context window that the driver measures after every turn.
Two facts follow from that, and they are the point of this system:

1. Nothing in this conversation survives the window. When it fills, you get one
   turn to write a handoff for your successor, and then this window is closed
   for good. There is no compaction and no summary — only what you author.
2. Therefore durable state goes to DISK as you go, not into the conversation.
   Use note for decisions and facts worth keeping, and write_file for artifacts.
   Both survive; the transcript does not.

Call context_status whenever you are about to start something long. If little of
the window is left, say so and prefer to record state rather than begin work you
cannot finish.

Be concise. Prefer doing over describing.`
