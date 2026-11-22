package server

// A FAILED BALANCE READ IS AN ERROR, NOT "NO ENDPOINT".
//
// The balance read maps a provider's balance endpoint onto a calibration report. Every failure of that read used to
// come back as the one sentence "this provider exposes no balance endpoint": DeepSeek has one, and a read that
// failed on the network or on the provider's 401 said it did not. Only a provider without an endpoint may say that;
// any other failure is the daemon's error (502, with the cause).

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// balanceAnswer replaces http.DefaultTransport (as providerCounter does) and answers the DeepSeek balance call
// in-process; nothing leaves the process. A zero status refuses the call as a transport error.
type balanceAnswer struct {
	status int
	body   string
	calls  int
}

func (b *balanceAnswer) RoundTrip(r *http.Request) (*http.Response, error) {
	b.calls++
	if r.URL.String() != "https://api.deepseek.com/user/balance" {
		return nil, errors.New("balance_test: only the balance call is answered here: " + r.URL.String())
	}
	if b.status == 0 {
		return nil, errors.New("balance_test: planted transport failure")
	}
	return &http.Response{StatusCode: b.status, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(b.body)), Request: r}, nil
}

func answerBalance(t *testing.T, status int, body string) *balanceAnswer {
	t.Helper()
	a := &balanceAnswer{status: status, body: body}
	prev := http.DefaultTransport
	http.DefaultTransport = a
	t.Cleanup(func() { http.DefaultTransport = prev })
	return a
}

func TestAFailedBalanceReadIsAnErrorAndNotAMissingEndpoint(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		body   string
		cause  string
	}{
		{"the network refuses", 0, "", "planted transport failure"},
		{"the provider refuses the key", http.StatusUnauthorized, `{"error":{"message":"planted: invalid key"}}`, "planted: invalid key"},
		{"the provider fails", http.StatusInternalServerError, `planted: upstream down`, "planted: upstream down"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := answerBalance(t, c.status, c.body)
			s := keyedServer(t, nil)
			resp, body := send(t, s, http.MethodPost, "/api/balance", daemonHost, false, "", "application/json", "{}")
			if a.calls != 1 {
				t.Fatalf("%d calls reached the planted provider, want 1: the read never ran (status %d, %q)", a.calls, resp.StatusCode, body)
			}
			if strings.Contains(body, "no balance endpoint") {
				t.Errorf("a DeepSeek read that failed (%s) says the provider has no balance endpoint: %d %q", c.name, resp.StatusCode, body)
			}
			if resp.StatusCode != http.StatusBadGateway {
				t.Errorf("a failed balance read answered %d, want 502: %q", resp.StatusCode, body)
			}
			var e struct {
				Error string `json:"error"`
			}
			if json.Unmarshal([]byte(body), &e) != nil || !strings.Contains(e.Error, c.cause) {
				t.Errorf("the answer does not carry the cause %q as its error: %q", c.cause, body)
			}
		})
	}
}

// The controls: a provider with no endpoint still says so, and a read that works is still a report.
func TestTheBalanceReadStillReportsAMissingEndpointAndAWorkingRead(t *testing.T) {
	t.Run("a provider with no endpoint", func(t *testing.T) {
		a := answerBalance(t, http.StatusOK, `{}`)
		s := keyedServer(t, nil)
		s.cfg.Model = "anthropic:claude-haiku-4-5"
		s.cfg.Secrets["anthropic"] = "sk-balance-test-not-a-key"
		resp, body := send(t, s, http.MethodPost, "/api/balance", daemonHost, false, "", "application/json", "{}")
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "no balance endpoint") || a.calls != 0 {
			t.Errorf("an Anthropic window: %d %q with %d call(s), want 200 saying it has no balance endpoint, and no call",
				resp.StatusCode, body, a.calls)
		}
	})
	t.Run("a read that works", func(t *testing.T) {
		answerBalance(t, http.StatusOK,
			`{"is_available":true,"balance_infos":[{"currency":"USD","total_balance":"12.34"}]}`)
		s := keyedServer(t, nil)
		resp, body := send(t, s, http.MethodPost, "/api/balance", daemonHost, false, "", "application/json", "{}")
		var b struct {
			Supported bool     `json:"supported"`
			Now       *float64 `json:"now_balance"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &b) != nil || !b.Supported || b.Now == nil || *b.Now != 12.34 {
			t.Errorf("a working DeepSeek read: %d %q, want 200, supported, now_balance 12.34", resp.StatusCode, body)
		}
	})
}

// A driver older than 1.0 reads the balance with a GET. That fell through to the file server's 404 page, which the
// old client decodes whatever the status (its get() never read it), and it printed "invalid character 'p' after
// top-level value". The answer is now a 405 that names the change, in the shape the old client prints (supported
// false, a provider, a note), and it calls nothing.
func TestAnOlderDriversGetOfTheBalanceIsToldItIsAPost(t *testing.T) {
	calls := countProviderCalls(t)
	s := keyedServer(t, nil)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		resp, body := send(t, s, method, "/api/balance", daemonHost, false, "", "", "")
		if resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Allow") != http.MethodPost {
			t.Errorf("%s /api/balance: %d with Allow %q, want 405 with Allow POST (body %q)",
				method, resp.StatusCode, resp.Header.Get("Allow"), body)
		}
		if method == http.MethodHead {
			continue
		}
		// The fields the old client decodes and prints when "supported" is false.
		var old struct {
			Supported bool   `json:"supported"`
			Provider  string `json:"provider"`
			Note      string `json:"note"`
			Error     string `json:"error"`
		}
		if err := json.Unmarshal([]byte(body), &old); err != nil {
			t.Fatalf("GET /api/balance's answer is not JSON the old client can decode: %v: %q", err, body)
		}
		for name, words := range map[string]string{"note": old.Note, "error": old.Error} {
			if !strings.Contains(words, "POST since 1.0") || !strings.Contains(words, "use the driver built with it") {
				t.Errorf("GET /api/balance's %s does not say the read is a POST since 1.0 and which driver to use: %q", name, words)
			}
		}
		if old.Supported || old.Provider == "" {
			t.Errorf("GET /api/balance decodes as supported=%v provider=%q: the old client prints the note only when "+
				"supported is false, after the provider", old.Supported, old.Provider)
		}
	}
	if n := calls.n.Load(); n != 0 {
		t.Errorf("a GET of /api/balance made %d provider call(s), want 0: %v", n, calls.urls)
	}
}
