package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The balance read is POST /api/balance with a JSON body (internal/server routes it so, because it calls the
// provider with the operator's key and a GET is what any web page can make the daemon send). The client must send
// exactly that: a GET now reaches no handler at all.
func TestBalanceIsAPostOfJSON(t *testing.T) {
	var method, path, ctype, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		method, path, ctype, body = r.Method, r.URL.Path, r.Header.Get("Content-Type"), string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"supported":false,"provider":"deepseek","note":"test","computed_spend":0,"lineage_spend":0}`)
	}))
	defer srv.Close()
	prev := addr
	addr = srv.URL
	defer func() { addr = prev }()

	if err := balance(); err != nil {
		t.Fatalf("balance(): %v", err)
	}
	if method != http.MethodPost || path != "/api/balance" || ctype != "application/json" || body != "{}" {
		t.Errorf("driver balance sent %s %s (Content-Type %q, body %q); want POST /api/balance, application/json, {}",
			method, path, ctype, body)
	}
}
