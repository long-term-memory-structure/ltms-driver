package metrics

import "time"

// Economics answers the question the experiment was set up to ask: what does
// this actually cost per hour of use, and how does that compare to a seat?
//
// The honest denominator is WALL CLOCK, not tokens: a subscription charges for
// the month whether you use it or not, so the only comparable figure is spend
// per hour of active driving. Idle time is counted the same way both sides
// count it — the span from first call to last.
type Economics struct {
	Total     Rollup   `json:"total"`
	ByModel   []Rollup `json:"by_model"`
	BySession []Rollup `json:"by_session"`
	ByKind    []Rollup `json:"by_kind"`
	ByTier    []Rollup `json:"by_price_tier"`

	// LegacyPriced counts samples recorded before the catalog carried a price
	// tier — i.e. before the prices were verified against the vendors. Their
	// cost field is an older table's CLAIM, and repricing them silently would
	// rewrite the record, so they are counted and named instead.
	LegacyPriced int `json:"legacy_priced_samples"`

	WallSec    float64 `json:"wall_sec"`
	USDPerHour float64 `json:"usd_per_hour"`

	SubscriptionUSDPerMonth   float64 `json:"subscription_usd_per_month"`
	SubscriptionHoursPerMonth float64 `json:"subscription_hours_per_month"`
	SubscriptionUSDPerHour    float64 `json:"subscription_usd_per_hour"`

	// BreakevenHours is how many hours a month you would have to drive at this
	// observed rate before the API bill reaches the subscription price.
	BreakevenHours float64 `json:"breakeven_hours_per_month"`

	// ProjectedMonthlyUSD is this rate applied to the configured monthly hours.
	ProjectedMonthlyUSD float64 `json:"projected_monthly_usd"`

	// HandoffOverheadPct is the share of spend that went to writing handoffs
	// rather than to the work — the price of the lifecycle mechanism itself.
	HandoffOverheadPct float64 `json:"handoff_overhead_pct"`
	SubagentPct        float64 `json:"subagent_pct"`

	Samples int `json:"samples"`
}

func Compute(samples []Sample, subMonthlyUSD, subHoursMonth float64) Economics {
	e := Economics{
		Total:     Total(samples),
		ByModel:   GroupBy(samples, func(s Sample) string { return s.Model }),
		BySession: GroupBy(samples, func(s Sample) string { return s.Session }),
		ByKind:    GroupBy(samples, func(s Sample) string { return s.Kind }),
		ByTier: GroupBy(samples, func(s Sample) string {
			if s.PriceTier == "" {
				return "unrecorded (priced before the catalog was verified)"
			}
			return s.PriceTier
		}),
		SubscriptionUSDPerMonth:   subMonthlyUSD,
		SubscriptionHoursPerMonth: subHoursMonth,
		Samples:                   len(samples),
	}
	for _, s := range samples {
		if s.PriceTier == "" {
			e.LegacyPriced++
		}
	}
	e.WallSec = e.Total.Wall().Seconds()
	if e.WallSec > 0 {
		e.USDPerHour = e.Total.CostUSD / (e.WallSec / 3600)
	}
	if subHoursMonth > 0 {
		e.SubscriptionUSDPerHour = subMonthlyUSD / subHoursMonth
		e.ProjectedMonthlyUSD = e.USDPerHour * subHoursMonth
	}
	if e.USDPerHour > 0 {
		e.BreakevenHours = subMonthlyUSD / e.USDPerHour
	}
	for _, r := range e.ByKind {
		if e.Total.CostUSD <= 0 {
			break
		}
		switch r.Key {
		case KindHandoff:
			e.HandoffOverheadPct = r.CostUSD / e.Total.CostUSD * 100
		case KindSubagent:
			e.SubagentPct = r.CostUSD / e.Total.CostUSD * 100
		}
	}
	return e
}

// Since filters samples to those at or after t.
func Since(samples []Sample, t time.Time) []Sample {
	cut := t.Format(time.RFC3339Nano)
	var out []Sample
	for _, s := range samples {
		if s.TS >= cut {
			out = append(out, s)
		}
	}
	return out
}
