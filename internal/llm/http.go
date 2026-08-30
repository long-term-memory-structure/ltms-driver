package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"time"
)

// shared transport for every provider: one connection pool, one retry policy.
var httpClient = &http.Client{Timeout: 180 * time.Second}

const (
	maxRetries = 3
	baseDelay  = 700 * time.Millisecond
)

// postJSON does a JSON POST with retries on 429/5xx and transport errors.
// It decodes into out and returns the raw body so the caller can put the exact
// bytes the provider sent into the DAG.
func postJSON(ctx context.Context, provider, url string, headers map[string]string, payload any, out any) (json.RawMessage, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%s: marshal request: %w", provider, err)
	}

	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			delay := time.Duration(float64(baseDelay) * math.Pow(2, float64(attempt-1)))
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(delay):
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("content-type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}

		resp, err := httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("%s: transport: %w", provider, err)
			continue
		}
		raw, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			lastErr = fmt.Errorf("%s: read body: %w", provider, readErr)
			continue
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if err := json.Unmarshal(raw, out); err != nil {
				return raw, fmt.Errorf("%s: decode response: %w", provider, err)
			}
			return raw, nil
		}

		err = classify(provider, resp.StatusCode, raw)
		// 429 and 5xx are worth another attempt; everything else is terminal.
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = err
			continue
		}
		return raw, err
	}
	return nil, lastErr
}
