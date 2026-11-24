//go:build race

package session

// THE BALANCE READ RESOLVES ITS PROVIDER UNDER THE ENGINE LOCK.
//
// ⚠ THIS FILE BUILDS ONLY UNDER THE RACE DETECTOR (go test -race; `make race`), BECAUSE THAT IS THE INSTRUMENT.
// Without it a lost race leaves no trace a test can read, so an arm here would be green on the defect it names.
//
// BalanceCheck took e.mu for the model and the spend, released it, and then called readBalance, which looked up,
// and on a first call created, e.providers[...]: the map that SwitchModel, Start and every iteration read and write
// under e.mu. A Go map read concurrent with a write can crash the daemon. The browser review (2026-11-21, its
// verdict on the balance read) measured a DATA RACE in 3 of 3 runs, a balance read against a model switch.

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/config"
	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
	"github.com/long-term-memory-structure/ltms-driver/internal/llm"
)

type raceRefusingTransport struct{}

func (raceRefusingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("balance_race_test: every provider call is refused in-process")
}

func TestTheBalanceReadDoesNotRaceAModelSwitch(t *testing.T) {
	prev := http.DefaultTransport
	http.DefaultTransport = raceRefusingTransport{}
	defer func() { http.DefaultTransport = prev }()

	// Twenty fresh engines, each with an empty provider cache, so each round's first lookups WRITE the map. A round
	// in which the balance read takes e.mu first leaves its map access unordered with the switch's under the old code.
	for round := 0; round < 20; round++ {
		root := t.TempDir()
		store, err := dag.Open(root)
		if err != nil {
			t.Fatal(err)
		}
		e := &Engine{
			cfg: &config.Config{Root: root, StoreDir: root, Model: "deepseek:deepseek-chat",
				Secrets: map[string]string{"deepseek": "sk-race-test", "anthropic": "sk-race-test"}},
			id: &fakeIdentity{}, store: store, Bus: NewBus(), base: "TEST FRAME", lineage: "lin-race-test",
			providers: map[string]llm.Provider{}, spendByProvider: map[string]float64{},
		}
		e.cur = &Session{ID: "sess-race-test", Lineage: "lin-race-test", ModelKey: "deepseek:deepseek-chat"}

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); <-start; _, _ = e.BalanceCheck(context.Background()) }()
		go func() { defer wg.Done(); <-start; _ = e.SwitchModel(context.Background(), testModel) }()
		close(start)
		wg.Wait()
	}
}
