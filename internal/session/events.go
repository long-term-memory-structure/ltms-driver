package session

import (
	"sync"
	"time"
)

// Event kinds published on the bus. The web UI and the CLI both read this one
// stream — "low resolution real time": one event per lifecycle step, not per
// token. Token-level streaming is deliberately not implemented: provider calls
// are not streamed (the CHANGELOG says so, under "What it does not do").
const (
	EvSessionStart = "session_start"
	EvIterStart    = "iteration_start"
	EvInjection    = "injection"
	EvAssistant    = "assistant"
	EvToolCall     = "tool_call"
	EvToolResult   = "tool_result"
	EvUsage        = "usage"
	EvThreshold    = "threshold"
	// EvTruncated is NOT an error: the call succeeded and the turn is usable.
	// It has its own kind so the error channel keeps meaning what it says —
	// a soak that counts error events must not count a long answer as a fault.
	EvTruncated     = "truncated"
	EvHandoffStart  = "handoff_start"
	EvHandoffDone   = "handoff_done"
	EvSessionEnd    = "session_end"
	EvSubagentStart = "subagent_start"
	EvSubagentDone  = "subagent_done"
	EvError         = "error"
)

type Event struct {
	Type    string `json:"type"`
	TS      string `json:"ts"`
	Session string `json:"session"`
	Lineage string `json:"lineage"`
	Text    string `json:"text,omitempty"`
	Data    any    `json:"data,omitempty"`
}

// Bus is a fan-out of lifecycle events to any number of subscribers.
// Slow subscribers are dropped rather than allowed to stall the engine: an
// observer must never be able to block the thing it observes.
type Bus struct {
	mu   sync.Mutex
	next int
	subs map[int]chan Event
	last []Event // small replay buffer so a late subscriber sees recent history
}

func NewBus() *Bus { return &Bus{subs: map[int]chan Event{}} }

const replayDepth = 200

func (b *Bus) Publish(ev Event) {
	if ev.TS == "" {
		ev.TS = time.Now().Format(time.RFC3339Nano)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.last = append(b.last, ev)
	if len(b.last) > replayDepth {
		b.last = b.last[len(b.last)-replayDepth:]
	}
	for _, ch := range b.subs {
		select {
		case ch <- ev:
		default: // subscriber is behind; drop this event for it
		}
	}
}

// Subscribe returns a buffered channel of events plus a cancel function.
//
// replay pre-loads the recent history, which is what a browser joining late
// wants and exactly what a MEASURING client must not have: a soak run counted
// the previous run's replayed events as its own and reported 87 iterations
// where 56 had happened. An instrument that includes history in "now" is
// reporting something other than what it claims.
func (b *Bus) Subscribe(replay bool) (<-chan Event, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	id := b.next
	b.next++
	ch := make(chan Event, replayDepth+64)
	if replay {
		for _, ev := range b.last {
			ch <- ev
		}
	}
	b.subs[id] = ch
	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if c, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(c)
		}
	}
}

func (b *Bus) Recent() []Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Event(nil), b.last...)
}
