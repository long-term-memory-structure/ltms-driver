package llm

import (
	"testing"
	"time"
)

// DeepSeek's peak windows, as published: 01:00-04:00 and 06:00-10:00 UTC,
// Monday to Friday. Everything else is half price. These cases are the reason
// CostUSD takes a clock at all.
func TestOffPeakWindows(t *testing.T) {
	m, ok := Lookup("deepseek:deepseek-v4-flash")
	if !ok {
		t.Fatal("deepseek-v4-flash missing from the catalog")
	}
	if m.OffPeak == nil {
		t.Fatal("deepseek row has no off-peak schedule — its price is time-dependent")
	}

	cases := []struct {
		name string
		when time.Time
		peak bool
	}{
		{"tuesday 02:30 UTC — inside the first peak window", utc(2026, 8, 25, 2, 30), true},
		{"tuesday 04:00 UTC — the boundary is exclusive at the top", utc(2026, 8, 25, 4, 0), false},
		{"tuesday 06:00 UTC — inclusive at the bottom", utc(2026, 8, 25, 6, 0), true},
		{"tuesday 09:59 UTC — last peak minute", utc(2026, 8, 25, 9, 59), true},
		{"tuesday 10:00 UTC — off-peak resumes", utc(2026, 8, 25, 10, 0), false},
		{"tuesday 17:00 UTC — the hour the first live run happened", utc(2026, 8, 25, 17, 0), false},
		{"saturday 02:30 UTC — weekends are never peak", utc(2026, 8, 29, 2, 30), false},
		{"sunday 07:00 UTC — weekends are never peak", utc(2026, 8, 30, 7, 0), false},
	}
	for _, c := range cases {
		if got := m.OffPeak.isPeak(c.when); got != c.peak {
			t.Errorf("%s: isPeak = %v, want %v", c.name, got, c.peak)
		}
	}

	peakCost, peakTier := m.CostUSD(Usage{InputTokens: 1_000_000}, utc(2026, 8, 25, 2, 30))
	offCost, offTier := m.CostUSD(Usage{InputTokens: 1_000_000}, utc(2026, 8, 25, 17, 0))
	if peakTier != "base" || offTier != "base+off-peak" {
		t.Errorf("tiers = %q / %q, want base / base+off-peak", peakTier, offTier)
	}
	if ratio := peakCost / offCost; ratio < 1.99 || ratio > 2.01 {
		t.Errorf("peak/off-peak = %.3f, want 2.0 — the discount factor is not being applied", ratio)
	}
}

// xAI and the Gemini Pro models double every rate above 200k prompt tokens.
// Pricing a 300k-token prompt at the base rate under-bills by half.
func TestLongContextTierFiresOnPromptSize(t *testing.T) {
	m, ok := Lookup("xai:grok-4.3")
	if !ok {
		t.Fatal("grok-4.3 missing from the catalog")
	}
	if m.LongContext == nil || m.LongContext.Threshold != 200_000 {
		t.Fatalf("grok-4.3 long-context tier missing or wrong: %+v", m.LongContext)
	}
	at := utc(2026, 8, 25, 12, 0)

	short, shortTier := m.CostUSD(Usage{InputTokens: 199_999}, at)
	long, longTier := m.CostUSD(Usage{InputTokens: 200_000}, at)
	if shortTier != "base" || longTier != "long-context" {
		t.Fatalf("tiers = %q / %q at the threshold", shortTier, longTier)
	}
	// One extra token past the threshold roughly doubles the bill.
	if ratio := long / short; ratio < 1.99 || ratio > 2.01 {
		t.Errorf("long/short = %.3f, want ~2.0", ratio)
	}
	// The tier is chosen on the WHOLE prompt, cached tokens included — they
	// occupy the context window just as uncached ones do.
	_, tier := m.CostUSD(Usage{InputTokens: 1000, CacheReadTokens: 250_000}, at)
	if tier != "long-context" {
		t.Errorf("tier = %q; cached tokens must count toward the prompt-size tier", tier)
	}
}

// Anthropic states explicitly that the full 1M window is billed at one rate.
// A long-context tier on those rows would over-bill every large prompt.
func TestAnthropicHasNoLongContextSurcharge(t *testing.T) {
	for _, key := range []string{"anthropic:claude-opus-5", "anthropic:claude-sonnet-5", "anthropic:claude-haiku-4-5"} {
		m, ok := Lookup(key)
		if !ok {
			t.Fatalf("%s missing", key)
		}
		if m.LongContext != nil {
			t.Errorf("%s carries a long-context tier; the vendor documents flat pricing across 1M", key)
		}
	}
}

// The catalog is data, and a wrong row is a silently wrong invoice. These are
// the values read off each vendor's own price table on 2026-08-25.
func TestCatalogMatchesPublishedPrices(t *testing.T) {
	want := map[string]Rates{
		"anthropic:claude-opus-5":      {In: 5, Out: 25, CacheRead: 0.5, CacheWrite: 6.25},
		"anthropic:claude-sonnet-5":    {In: 2, Out: 10, CacheRead: 0.2, CacheWrite: 2.5},
		"anthropic:claude-haiku-4-5":   {In: 1, Out: 5, CacheRead: 0.1, CacheWrite: 1.25},
		"deepseek:deepseek-v4-flash":   {In: 0.44, Out: 1.32, CacheRead: 0.014, CacheWrite: 0.44},
		"xai:grok-4.3":                 {In: 1.25, Out: 2.5, CacheRead: 0.2, CacheWrite: 1.25},
		"xai:grok-4.6":                 {In: 2, Out: 6, CacheRead: 0.5, CacheWrite: 2},
		"gemini:gemini-2.5-flash":      {In: 0.3, Out: 2.5, CacheRead: 0.03, CacheWrite: 0.3},
		"gemini:gemini-2.5-flash-lite": {In: 0.1, Out: 0.4, CacheRead: 0.01, CacheWrite: 0.1},
	}
	for key, w := range want {
		m, ok := Lookup(key)
		if !ok {
			t.Errorf("%s missing from the catalog", key)
			continue
		}
		if m.Rates != w {
			t.Errorf("%s rates = %+v, want %+v", key, m.Rates, w)
		}
		if m.Source == "" || m.PricedAt == "" || m.Confidence == "" {
			t.Errorf("%s is missing its provenance (source/priced_at/confidence)", key)
		}
	}
}

// Every row must state a window and an output cap; a zero here silently
// disables the budget the whole driver is built around.
func TestEveryCatalogRowIsComplete(t *testing.T) {
	for _, m := range Models() {
		if m.ContextWindow <= 0 {
			t.Errorf("%s: no context window", m.Key)
		}
		if m.MaxOutput <= 0 {
			t.Errorf("%s: no max output", m.Key)
		}
		if m.Rates.In <= 0 || m.Rates.Out <= 0 {
			t.Errorf("%s: incomplete rates %+v", m.Key, m.Rates)
		}
		if p, w, err := SplitKey(m.Key); err != nil || p != m.Provider || w != m.WireID {
			t.Errorf("%s: key does not decompose to provider/wire_id (%v)", m.Key, err)
		}
	}
}

func utc(y int, mo time.Month, d, h, mi int) time.Time {
	return time.Date(y, mo, d, h, mi, 0, 0, time.UTC)
}
