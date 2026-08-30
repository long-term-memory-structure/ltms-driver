package session

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"driver/internal/dag"
)

// Close ends the current window cleanly. It is the session-end hook: the last
// thing that runs before the process exits.
//
// It does NOT ask for a handoff. A handoff is written when a window fills, which
// is a statement about the work; a shutdown is a statement about the process,
// and asking a healthy window to write a farewell every time the daemon
// restarts would fill the record with documents nobody needed. Use
// `driver handoff` first if the window should hand off before stopping.
func (e *Engine) Close(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cur == nil || e.cur.Closed {
		return nil
	}
	s := e.cur
	payload, _ := json.Marshal(map[string]any{
		"reason": "shutdown", "iters": s.Iter, "messages": len(s.Messages),
		"peak_pressure": s.Peak, "duration_sec": int(time.Since(s.StartedAt).Seconds()),
		"handoff_written": false,
	})
	if err := e.appendNode(dag.TypeSessionEnd, payload); err != nil {
		return err
	}
	s.Closed = true
	s.EndedAt = time.Now()
	e.publish(EvSessionEnd, "daemon shutting down — window sealed without a handoff", nil)

	if e.cfg.GitAutoCommit {
		if out, err := e.gitSnapshot(ctx, fmt.Sprintf("driver: seal %s (window #%d, %d iters)", s.ID, s.Ordinal, s.Iter)); err != nil {
			e.publish(EvError, "git snapshot failed: "+err.Error()+" "+out, nil)
		}
	}
	e.refreshSnap()
	return nil
}

// gitSnapshot commits the store, so the append-only DAG gets a second,
// independent witness: the hash chain proves the log was not rewritten, and git
// timestamps when each piece of it appeared. Neither alone is enough; together
// they are cheap.
func (e *Engine) gitSnapshot(ctx context.Context, msg string) (string, error) {
	root := e.cfg.Root
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		return "", nil // not a repo: nothing to do, and not an error
	}
	run := func(args ...string) (string, error) {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, "git", append([]string{"-C", root}, args...)...)
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	if out, err := run("add", "-A", "store", "workspace"); err != nil {
		return out, err
	}
	out, err := run("commit", "-m", msg)
	if err != nil && strings.Contains(out, "nothing to commit") {
		return out, nil
	}
	return out, err
}
