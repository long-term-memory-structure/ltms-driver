package llm

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed models.json
var embeddedCatalog []byte

// Rates are USD per million tokens for the four things a call is billed for.
type Rates struct {
	In         float64 `json:"in"`
	Out        float64 `json:"out"`
	CacheRead  float64 `json:"cache_read"`
	CacheWrite float64 `json:"cache_write"`
}

func (r Rates) scaled(f float64) Rates {
	return Rates{r.In * f, r.Out * f, r.CacheRead * f, r.CacheWrite * f}
}

// LongContext is a price tier that starts above a prompt size. xAI and the
// Gemini Pro models double every rate above 200k prompt tokens; Anthropic
// explicitly does not, and says so in its own docs.
type LongContext struct {
	Threshold int   `json:"threshold"`
	Rates     Rates `json:"rates"`
}

// OffPeak is a time-of-day discount. DeepSeek charges full price during two
// weekday windows and half everywhere else — which means a scalar price table
// is wrong for most of the week.
type OffPeak struct {
	Factor         float64  `json:"factor"`           // multiplier applied OUTSIDE peak
	PeakDays       string   `json:"peak_days"`        // "Mon-Fri" or "" for every day
	PeakWindowsUTC []string `json:"peak_windows_utc"` // "HH:MM-HH:MM", UTC
}

// isPeak reports whether t falls in a full-price window.
func (o *OffPeak) isPeak(t time.Time) bool {
	t = t.UTC()
	if strings.EqualFold(o.PeakDays, "Mon-Fri") {
		if d := t.Weekday(); d == time.Saturday || d == time.Sunday {
			return false
		}
	}
	mins := t.Hour()*60 + t.Minute()
	for _, w := range o.PeakWindowsUTC {
		from, to, ok := strings.Cut(w, "-")
		if !ok {
			continue
		}
		a, errA := parseHHMM(from)
		b, errB := parseHHMM(to)
		if errA != nil || errB != nil {
			continue
		}
		if a <= b {
			if mins >= a && mins < b {
				return true
			}
		} else if mins >= a || mins < b { // window wraps midnight
			return true
		}
	}
	return false
}

func parseHHMM(s string) (int, error) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok {
		return 0, fmt.Errorf("bad time %q", s)
	}
	hh, err := strconv.Atoi(h)
	if err != nil {
		return 0, err
	}
	mm, err := strconv.Atoi(m)
	if err != nil {
		return 0, err
	}
	return hh*60 + mm, nil
}

// ModelInfo is the per-model data the engine needs: how big the window is and
// what a token costs. Both are DATA, kept out of code, because both drift —
// prices fast, windows slowly. Every row states its source, when it was priced,
// and how much the number should be trusted.
type ModelInfo struct {
	Key           string `json:"key"` // "provider:wire_id" — the id used everywhere
	Provider      string `json:"provider"`
	WireID        string `json:"wire_id"`
	ContextWindow int    `json:"context_window"`
	MaxOutput     int    `json:"max_output"`

	Rates       Rates        `json:"rates"`
	LongContext *LongContext `json:"long_context,omitempty"`
	OffPeak     *OffPeak     `json:"off_peak,omitempty"`

	// MinCachePrefix is the smallest prompt that will cache at all. Below it the
	// provider caches NOTHING and says nothing about it — no error, no cache
	// write, just full price forever. Measured on claude-haiku-4-5 by bisection
	// on 2026-08-25: 3509 tokens did not cache, 4909 did. 0 means unknown or
	// no floor (DeepSeek and xAI cache automatically at any size).
	MinCachePrefix int `json:"min_cache_prefix,omitempty"`

	PricedAt   string `json:"priced_at"`
	Source     string `json:"source"`
	Confidence string `json:"confidence"`
}

// RatesAt resolves the rates that actually apply to one call, and names the
// tier it picked. The name is recorded with the sample: a cost report whose
// arithmetic cannot be audited is decoration.
func (m ModelInfo) RatesAt(promptTokens int, at time.Time) (Rates, string) {
	r, tier := m.Rates, "base"
	if lc := m.LongContext; lc != nil && lc.Threshold > 0 && promptTokens >= lc.Threshold {
		r, tier = lc.Rates, "long-context"
	}
	if op := m.OffPeak; op != nil && op.Factor > 0 && !op.isPeak(at) {
		r = r.scaled(op.Factor)
		tier += "+off-peak"
	}
	return r, tier
}

// CostUSD prices one call. Cached prompt tokens are charged at the cache rate,
// which is the whole reason Usage keeps them apart from InputTokens — on
// DeepSeek a cache hit is a thirty-first of a miss, and cache hits are most of
// an agent's prompt.
func (m ModelInfo) CostUSD(u Usage, at time.Time) (float64, string) {
	r, tier := m.RatesAt(u.PromptTokens(), at)
	const mtok = 1_000_000.0
	cost := float64(u.InputTokens)/mtok*r.In +
		float64(u.CacheReadTokens)/mtok*r.CacheRead +
		float64(u.CacheWriteTokens)/mtok*r.CacheWrite +
		float64(u.OutputTokens)/mtok*r.Out
	return cost, tier
}

type catalogFile struct {
	Models []ModelInfo `json:"models"`
}

var (
	catalogMu sync.RWMutex
	catalog   = map[string]ModelInfo{}
)

func init() {
	if err := loadCatalogBytes(embeddedCatalog); err != nil {
		panic("llm: embedded model catalog is malformed: " + err.Error())
	}
}

func loadCatalogBytes(b []byte) error {
	var cf catalogFile
	if err := json.Unmarshal(b, &cf); err != nil {
		return err
	}
	catalogMu.Lock()
	defer catalogMu.Unlock()
	for _, m := range cf.Models {
		if m.Key == "" {
			m.Key = m.Provider + ":" + m.WireID
		}
		catalog[m.Key] = m
	}
	return nil
}

// LoadCatalogOverride merges a user-supplied models.json over the embedded one.
// A missing file is not an error — the override is optional by design.
func LoadCatalogOverride(path string) error {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return loadCatalogBytes(b)
}

func Lookup(key string) (ModelInfo, bool) {
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	m, ok := catalog[key]
	return m, ok
}

func Models() []ModelInfo {
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	out := make([]ModelInfo, 0, len(catalog))
	for _, m := range catalog {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// SplitKey parses "provider:wire_id". A bare id is rejected rather than
// guessed at: two providers can host the same model name.
func SplitKey(key string) (provider, wireID string, err error) {
	i := strings.Index(key, ":")
	if i <= 0 || i == len(key)-1 {
		return "", "", fmt.Errorf("model key %q must be provider:model (e.g. deepseek:deepseek-v4-flash)", key)
	}
	return key[:i], key[i+1:], nil
}
