// Package metrics is the driver's time series: one append-only record per API
// call, carrying tokens, money, latency and the context pressure at that moment.
//
// It is deliberately separate from the DAG. The DAG answers "what happened and
// in what order"; the metrics stream answers "what did it cost and how full was
// the window" — a question you want to chart without parsing transcripts.
package metrics

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/owneronly"
)

// Kinds of call, so economics can be split by what the spend bought.
const (
	KindIteration = "iteration" // a normal turn in the main window
	KindHandoff   = "handoff"   // the last call of a window: writing the handoff
	KindSubagent  = "subagent"  // a call inside a spawned subagent
)

type Sample struct {
	TS      string `json:"ts"`
	Lineage string `json:"lineage"`
	Session string `json:"session"`
	Iter    int    `json:"iter"`
	Step    int    `json:"step"`
	Kind    string `json:"kind"`

	Provider string `json:"provider"`
	Model    string `json:"model"`

	InputTokens      int `json:"input_tokens"`
	CacheReadTokens  int `json:"cache_read_tokens"`
	CacheWriteTokens int `json:"cache_write_tokens"`
	OutputTokens     int `json:"output_tokens"`
	PromptTokens     int `json:"prompt_tokens"` // whole rendered prompt, provider-counted

	CostUSD float64 `json:"cost_usd"`
	// PriceTier names the rates that priced this call: base, long-context,
	// off-peak, or a combination. Without it a cost report cannot be audited —
	// the same model legitimately bills at two rates on the same day.
	PriceTier string `json:"price_tier,omitempty"`
	LatencyMS int64  `json:"latency_ms"`

	Window   int     `json:"window"`
	Pressure float64 `json:"pressure"` // prompt+output over window, 0..1
}

type Recorder struct {
	path string
	mu   sync.Mutex
}

func New(dir string) (*Recorder, error) {
	if err := owneronly.MkdirAll(dir); err != nil {
		return nil, err
	}
	return &Recorder{path: filepath.Join(dir, "metrics.jsonl")}, nil
}

func (r *Recorder) Record(s Sample) error {
	if s.TS == "" {
		s.TS = time.Now().Format(time.RFC3339Nano)
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	f, err := owneronly.OpenAppend(r.path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(b, '\n'))
	return err
}

func (r *Recorder) All() ([]Sample, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := os.ReadFile(r.path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Sample
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var s Sample
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			continue // a torn last line must not lose the whole series
		}
		out = append(out, s)
	}
	return out, nil
}

// Rollup aggregates a set of samples along one key.
type Rollup struct {
	Key          string  `json:"key"`
	Calls        int     `json:"calls"`
	InputTokens  int     `json:"input_tokens"`
	CachedTokens int     `json:"cached_tokens"`
	OutputTokens int     `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
	LatencyMS    int64   `json:"latency_ms"`
	FirstTS      string  `json:"first_ts"`
	LastTS       string  `json:"last_ts"`
}

func (r *Rollup) add(s Sample) {
	r.Calls++
	r.InputTokens += s.InputTokens
	r.CachedTokens += s.CacheReadTokens
	r.OutputTokens += s.OutputTokens
	r.CostUSD += s.CostUSD
	r.LatencyMS += s.LatencyMS
	if r.FirstTS == "" || s.TS < r.FirstTS {
		r.FirstTS = s.TS
	}
	if s.TS > r.LastTS {
		r.LastTS = s.TS
	}
}

// Wall returns the span between the first and last sample in a rollup. It is
// the honest denominator for a $/hour figure: a session idle for an hour costs
// nothing on the API, and this measures the same clock a subscription charges.
func (r Rollup) Wall() time.Duration {
	f, err1 := time.Parse(time.RFC3339Nano, r.FirstTS)
	l, err2 := time.Parse(time.RFC3339Nano, r.LastTS)
	if err1 != nil || err2 != nil {
		return 0
	}
	return l.Sub(f)
}

// GroupBy rolls samples up by an arbitrary key function, preserving first-seen
// order so reports read chronologically.
func GroupBy(samples []Sample, key func(Sample) string) []Rollup {
	idx := map[string]int{}
	var out []Rollup
	for _, s := range samples {
		k := key(s)
		i, ok := idx[k]
		if !ok {
			out = append(out, Rollup{Key: k})
			i = len(out) - 1
			idx[k] = i
		}
		out[i].add(s)
	}
	return out
}

func Total(samples []Sample) Rollup {
	r := Rollup{Key: "total"}
	for _, s := range samples {
		r.add(s)
	}
	return r
}
