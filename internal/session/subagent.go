package session

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/dag"
	"github.com/long-term-memory-structure/ltms-driver/internal/llm"
	"github.com/long-term-memory-structure/ltms-driver/internal/metrics"
	"github.com/long-term-memory-structure/ltms-driver/internal/tools"
)

// spawnSubagent runs a self-contained task in its own context window and
// returns only its final text.
//
// This is the second half of the context-lifecycle story. A handoff moves work
// ACROSS a window boundary when the window fills; a subagent keeps work OUT of
// the window in the first place. The reading a subagent does — the file it
// opened, the directory it listed, the three wrong turns it took — never enters
// the parent's window at all. Only the answer does.
//
// It runs on the caller's goroutine, inside the engine lock already held by the
// iteration that called the tool: a subagent is a nested call, not a peer, and
// there is exactly one cognizant window advancing at a time.
func (e *Engine) spawnSubagent(ctx context.Context, task, modelKey string) (string, error) {
	parent := e.cur
	if parent == nil {
		return "", fmt.Errorf("no active session")
	}
	if modelKey == "" {
		modelKey = e.cfg.SubagentModel
	}
	if modelKey == "" {
		modelKey = parent.ModelKey
	}
	provider, info, err := e.provider(modelKey)
	if err != nil {
		return "", err
	}

	e.subN++
	subID := fmt.Sprintf("%s.sub%d", parent.ID, e.subN)
	window := info.ContextWindow
	if o := e.cfg.SubagentWindow; o > 0 && o < window {
		window = o
	}
	maxOut := e.cfg.MaxOutput
	if info.MaxOutput > 0 && maxOut > info.MaxOutput {
		maxOut = info.MaxOutput
	}

	start := time.Now()
	e.publish(EvSubagentStart, task, map[string]any{"sub": subID, "model": modelKey, "window": window})

	startPayload, _ := json.Marshal(map[string]any{"task": task, "model": modelKey, "window": window, "parent_session": parent.ID})
	startNode, err := e.store.Append(dag.Node{
		Type: dag.TypeSubagent, Parents: []string{parent.Head}, Lineage: parent.Lineage,
		Session: subID, Seq: 0, Payload: startPayload,
	})
	if err != nil {
		return "", err
	}
	head := startNode.Hash
	seq := 1

	system := subagentSystem
	msgs := []llm.Message{{Role: llm.RoleUser, Blocks: []llm.Block{llm.Text(task)}}}
	reg := e.subRegistry()
	tctx := e.toolCtx()

	var (
		final   string
		spent   float64
		lastErr error
	)
	for step := 1; step <= e.cfg.SubagentMaxSteps; step++ {
		resp, err := provider.Complete(ctx, llm.Request{
			Model: info.WireID, System: system, Messages: msgs,
			Tools: reg.Defs(), MaxTokens: maxOut,
		})
		if err != nil {
			lastErr = err
			break
		}
		cost, tier := info.CostUSD(resp.Usage, time.Now())
		spent += cost
		e.spend += cost
		e.spendByProvider[info.Provider] += cost
		pressure := 0.0
		if window > 0 {
			pressure = float64(resp.Usage.Total()) / float64(window)
		}
		_ = e.rec.Record(metrics.Sample{
			Lineage: parent.Lineage, Session: subID, Iter: 1, Step: step, Kind: metrics.KindSubagent,
			Provider: info.Provider, Model: modelKey,
			InputTokens: resp.Usage.InputTokens, CacheReadTokens: resp.Usage.CacheReadTokens,
			CacheWriteTokens: resp.Usage.CacheWriteTokens, OutputTokens: resp.Usage.OutputTokens,
			PromptTokens: resp.Usage.PromptTokens(), CostUSD: cost, PriceTier: tier,
			LatencyMS: resp.LatencyMS, Window: window, Pressure: pressure,
		})

		msgs = append(msgs, llm.Message{Role: llm.RoleAssistant, Blocks: resp.Blocks})
		payload, _ := json.Marshal(map[string]any{
			"blocks": resp.Blocks, "stop_reason": resp.StopReason, "usage": resp.Usage, "step": step,
		})
		n, err := e.store.Append(dag.Node{
			Type: dag.TypeAssistant, Parents: []string{head}, Lineage: parent.Lineage,
			Session: subID, Seq: seq, Payload: payload,
		})
		if err != nil {
			return "", err
		}
		head, seq = n.Hash, seq+1

		if t := resp.Text(); t != "" {
			final = t
		}
		calls := resp.ToolCalls()
		if resp.StopReason != llm.StopToolUse || len(calls) == 0 {
			break
		}

		results := llm.Message{Role: llm.RoleUser}
		var records []toolRecord
		for _, call := range calls {
			out, isErr := reg.Exec(ctx, tctx, call.Name, call.Input)
			rec := toolRecord{Name: call.Name, Input: string(call.Input), IsError: isErr, Bytes: len(out)}
			if cap := e.cfg.ToolResultCapBytes; cap > 0 && len(out) > cap {
				if id, err := e.store.PutBlob([]byte(out)); err == nil {
					rec.Blob = id
					out = out[:cap] + fmt.Sprintf("\n…[truncated: %d bytes total]", rec.Bytes)
				}
			}
			rec.Result = out
			records = append(records, rec)
			results.Blocks = append(results.Blocks, llm.Block{
				Type: llm.BlockToolResult, CallID: call.CallID, Name: call.Name, Text: out, IsError: isErr,
			})
		}
		msgs = append(msgs, results)
		rpayload, _ := json.Marshal(map[string]any{"results": records, "step": step})
		n, err = e.store.Append(dag.Node{
			Type: dag.TypeToolResult, Parents: []string{head}, Lineage: parent.Lineage,
			Session: subID, Seq: seq, Payload: rpayload,
		})
		if err != nil {
			return "", err
		}
		head, seq = n.Hash, seq+1
	}

	e.publish(EvSubagentDone, final, map[string]any{
		"sub": subID, "cost_usd": spent, "sec": int(time.Since(start).Seconds()), "error": errText(lastErr),
	})
	e.refreshSnap()

	if lastErr != nil && final == "" {
		return "", lastErr
	}
	if strings.TrimSpace(final) == "" {
		return "(the subagent returned no text)", nil
	}
	return final, nil
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// subRegistry is the parent's registry minus the two tools a subagent must not
// have: spawn_subagent (no recursion — one nesting level, by construction) and
// vscode (a background task must not seize the operator's editor).
func (e *Engine) subRegistry() *tools.Registry {
	return e.reg.Subset("spawn_subagent", "vscode")
}

const subagentSystem = `You are a subagent with a small context window of your own, invoked for ONE task.

You cannot see the conversation that spawned you and you cannot ask it anything.
Everything you need is in the task text; if something is genuinely missing, say so
rather than inventing it.

Your final message is the ENTIRE return value — it is inserted into the caller's
window verbatim. So: no preamble, no restating the task, no offer to help further.
Answer, and stop. Be brief: every token you return costs your caller window space.`
