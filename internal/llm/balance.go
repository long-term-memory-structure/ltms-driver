package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// ErrNoBalanceEndpoint is BalanceOf's answer for a provider that has no balance endpoint at all. It is the ONE
// failure that may be reported as "this provider exposes no balance endpoint"; every other error of a balance read
// is a read that failed.
var ErrNoBalanceEndpoint = errors.New("llm: this provider exposes no account balance endpoint")

// Balance is a provider's own statement of what is left in the account.
//
// It exists for one reason: the cost report is ARITHMETIC over a price table
// that this program cannot verify, and a balance delta across a run is a
// MEASUREMENT of the same quantity from a source that has no reason to agree
// with us. Two independent methods for one number. When they disagree, the
// price table is wrong — it is never the invoice.
type Balance struct {
	Provider  string  `json:"provider"`
	Currency  string  `json:"currency"`
	Total     float64 `json:"total"`
	Available bool    `json:"available"`
	Raw       string  `json:"raw,omitempty"`
}

// BalanceOf reports the account balance where the provider exposes one.
// Only DeepSeek does today; the others return a "not supported" error rather
// than a zero, because a zero would read as a real balance.
func BalanceOf(ctx context.Context, p Provider) (Balance, error) {
	ds, ok := p.(*OpenAICompat)
	if !ok || ds.ProviderName != "deepseek" {
		return Balance{}, fmt.Errorf("%w: %s", ErrNoBalanceEndpoint, p.Name())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.deepseek.com/user/balance", nil)
	if err != nil {
		return Balance{}, err
	}
	req.Header.Set("authorization", "Bearer "+ds.APIKey)
	resp, err := httpClient.Do(req)
	if err != nil {
		return Balance{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return Balance{}, classify("deepseek", resp.StatusCode, raw)
	}
	var body struct {
		IsAvailable  bool `json:"is_available"`
		BalanceInfos []struct {
			Currency     string `json:"currency"`
			TotalBalance string `json:"total_balance"`
		} `json:"balance_infos"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return Balance{}, err
	}
	b := Balance{Provider: "deepseek", Available: body.IsAvailable, Raw: string(raw)}
	if len(body.BalanceInfos) > 0 {
		b.Currency = body.BalanceInfos[0].Currency
		fmt.Sscanf(body.BalanceInfos[0].TotalBalance, "%f", &b.Total)
	}
	return b, nil
}
