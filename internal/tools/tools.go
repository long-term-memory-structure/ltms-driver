// Package tools is the driver's tool surface: JSON-schema'd functions the model
// can call, executed locally and fed back as tool results.
//
// The surface is deliberately small. Two of the seven exist for the lifecycle
// experiment rather than for the task: context_status lets the agent PULL its
// own budget instead of only being pushed a warning, and note gives it a place
// to put durable state that survives the window it was written in.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/long-term-memory-structure/ltms-driver/internal/llm"
	"github.com/long-term-memory-structure/ltms-driver/internal/owneronly"
)

// Ctx carries what handlers need without importing the session package, which
// would be a cycle: session builds the registry, tools call back through these.
type Ctx struct {
	Workspace string                                                        // sandbox root for file tools
	NotesPath string                                                        // durable per-lineage scratchpad
	Status    func() any                                                    // context_status payload
	Spawn     func(ctx context.Context, task, model string) (string, error) // subagent entry point
}

type Handler func(ctx context.Context, c *Ctx, input json.RawMessage) (string, error)

type Tool struct {
	Def llm.ToolDef
	Fn  Handler
}

type Registry struct {
	byName map[string]Tool
	order  []string
}

func (r *Registry) Add(t Tool) {
	if r.byName == nil {
		r.byName = map[string]Tool{}
	}
	if _, exists := r.byName[t.Def.Name]; !exists {
		r.order = append(r.order, t.Def.Name)
	}
	r.byName[t.Def.Name] = t
}

func (r *Registry) Names() []string { return append([]string(nil), r.order...) }

func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.byName[name]
	return t, ok
}

// Subset builds a new registry from this one, keeping declaration order and
// omitting the named tools. Used to hand a subagent a narrower surface.
func (r *Registry) Subset(exclude ...string) *Registry {
	drop := map[string]bool{}
	for _, n := range exclude {
		drop[n] = true
	}
	out := &Registry{}
	for _, n := range r.order {
		if drop[n] {
			continue
		}
		out.Add(r.byName[n])
	}
	return out
}

// Defs returns tool definitions in a STABLE order. Order matters: providers
// cache on a prefix of the rendered request, and a tool list that reshuffles
// between calls invalidates that cache every turn.
func (r *Registry) Defs() []llm.ToolDef {
	out := make([]llm.ToolDef, 0, len(r.order))
	for _, n := range r.order {
		out = append(out, r.byName[n].Def)
	}
	return out
}

// Exec runs a tool. A tool that fails returns its error AS THE RESULT with
// isErr set, never as a Go error: the model has to see the failure to correct
// it, and an unreturned tool_result would break the conversation invariant.
func (r *Registry) Exec(ctx context.Context, c *Ctx, name string, input json.RawMessage) (result string, isErr bool) {
	t, ok := r.byName[name]
	if !ok {
		return fmt.Sprintf("no such tool: %q (available: %s)", name, strings.Join(r.order, ", ")), true
	}
	out, err := t.Fn(ctx, c, input)
	if err != nil {
		return "error: " + err.Error(), true
	}
	return out, false
}

// obj builds a JSON-Schema object. Both maps are non-nil by construction:
// a nil map marshals to `null`, and a schema with "properties": null is
// rejected outright (DeepSeek: `null is not of type "object"`). A no-argument
// tool needs an empty object, not an absent one.
func obj(props map[string]any, required ...string) map[string]any {
	if props == nil {
		props = map[string]any{}
	}
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required}
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func num(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }

// resolve contains a path inside the workspace. Symlinks are resolved on the
// deepest existing ancestor, so a link pointing out of the sandbox is caught
// even when the leaf does not exist yet.
func (c *Ctx) resolve(p string) (string, error) {
	if p == "" {
		return "", fmt.Errorf("path is required")
	}
	root, err := filepath.EvalSymlinks(c.Workspace)
	if err != nil {
		root = filepath.Clean(c.Workspace)
	}
	full := p
	if !filepath.IsAbs(full) {
		full = filepath.Join(root, full)
	}
	full = filepath.Clean(full)

	probe := full
	for {
		if resolved, err := filepath.EvalSymlinks(probe); err == nil {
			full = filepath.Join(resolved, strings.TrimPrefix(full, probe))
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		probe = parent
	}
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q is outside the workspace (%s)", p, root)
	}
	return full, nil
}

// Default builds the standard registry.
func Default() *Registry {
	r := &Registry{}

	r.Add(Tool{
		Def: llm.ToolDef{
			Name:        "read_file",
			Description: "Read a UTF-8 text file from the workspace. Optional line window via offset/limit.",
			Schema: obj(map[string]any{
				"path":   str("Path relative to the workspace root."),
				"offset": num("First line to return, 1-based. Default 1."),
				"limit":  num("Maximum number of lines. Default 400."),
			}, "path"),
		},
		Fn: func(_ context.Context, c *Ctx, in json.RawMessage) (string, error) {
			var a struct {
				Path   string `json:"path"`
				Offset int    `json:"offset"`
				Limit  int    `json:"limit"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return "", err
			}
			p, err := c.resolve(a.Path)
			if err != nil {
				return "", err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return "", err
			}
			lines := strings.Split(string(b), "\n")
			if a.Offset < 1 {
				a.Offset = 1
			}
			if a.Limit <= 0 {
				a.Limit = 400
			}
			start := a.Offset - 1
			if start > len(lines) {
				start = len(lines)
			}
			end := start + a.Limit
			if end > len(lines) {
				end = len(lines)
			}
			var sb strings.Builder
			for i := start; i < end; i++ {
				fmt.Fprintf(&sb, "%d\t%s\n", i+1, lines[i])
			}
			if end < len(lines) {
				fmt.Fprintf(&sb, "… %d more lines\n", len(lines)-end)
			}
			return sb.String(), nil
		},
	})

	r.Add(Tool{
		Def: llm.ToolDef{
			Name:        "write_file",
			Description: "Create or overwrite a text file in the workspace. Parent directories are created.",
			Schema: obj(map[string]any{
				"path":    str("Path relative to the workspace root."),
				"content": str("Full file content."),
			}, "path", "content"),
		},
		Fn: func(_ context.Context, c *Ctx, in json.RawMessage) (string, error) {
			var a struct {
				Path    string `json:"path"`
				Content string `json:"content"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return "", err
			}
			p, err := c.resolve(a.Path)
			if err != nil {
				return "", err
			}
			if err := owneronly.MkdirAll(filepath.Dir(p)); err != nil {
				return "", err
			}
			if err := owneronly.WriteFile(p, []byte(a.Content)); err != nil {
				return "", err
			}
			return fmt.Sprintf("wrote %d bytes to %s", len(a.Content), a.Path), nil
		},
	})

	r.Add(Tool{
		Def: llm.ToolDef{
			Name:        "list_dir",
			Description: "List a directory in the workspace.",
			Schema:      obj(map[string]any{"path": str("Directory relative to the workspace root. Default '.'")}),
		},
		Fn: func(_ context.Context, c *Ctx, in json.RawMessage) (string, error) {
			var a struct {
				Path string `json:"path"`
			}
			_ = json.Unmarshal(in, &a)
			if a.Path == "" {
				a.Path = "."
			}
			p, err := c.resolve(a.Path)
			if err != nil {
				return "", err
			}
			entries, err := os.ReadDir(p)
			if err != nil {
				return "", err
			}
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				if e.IsDir() {
					names = append(names, e.Name()+"/")
					continue
				}
				info, _ := e.Info()
				size := int64(0)
				if info != nil {
					size = info.Size()
				}
				names = append(names, fmt.Sprintf("%s (%d B)", e.Name(), size))
			}
			sort.Strings(names)
			if len(names) == 0 {
				return "(empty)", nil
			}
			return strings.Join(names, "\n"), nil
		},
	})

	r.Add(Tool{
		Def: llm.ToolDef{
			Name: "vscode",
			Description: "Drive the VS Code CLI on the operator's desktop: open a file (optionally at a line), " +
				"open a diff between two files, or open a folder. Use it to SHOW the operator something.",
			Schema: obj(map[string]any{
				"action": map[string]any{
					"type": "string", "enum": []string{"open", "diff", "folder"},
					"description": "open = open file (with optional line); diff = compare two files; folder = open a directory",
				},
				"path":  str("Primary path, relative to the workspace root."),
				"path2": str("Second path, for action=diff."),
				"line":  num("Line to jump to, for action=open."),
			}, "action", "path"),
		},
		Fn: func(ctx context.Context, c *Ctx, in json.RawMessage) (string, error) {
			var a struct {
				Action string `json:"action"`
				Path   string `json:"path"`
				Path2  string `json:"path2"`
				Line   int    `json:"line"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return "", err
			}
			p, err := c.resolve(a.Path)
			if err != nil {
				return "", err
			}
			var args []string
			switch a.Action {
			case "open":
				target := p
				if a.Line > 0 {
					target = fmt.Sprintf("%s:%d", p, a.Line)
				}
				args = []string{"--reuse-window", "--goto", target}
			case "diff":
				p2, err := c.resolve(a.Path2)
				if err != nil {
					return "", err
				}
				args = []string{"--reuse-window", "--diff", p, p2}
			case "folder":
				args = []string{"--reuse-window", p}
			default:
				return "", fmt.Errorf("unknown action %q", a.Action)
			}
			cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(cctx, "code", args...)
			out, err := cmd.CombinedOutput()
			if err != nil {
				return "", fmt.Errorf("code %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
			}
			return fmt.Sprintf("vscode: %s %s", a.Action, a.Path), nil
		},
	})

	r.Add(Tool{
		Def: llm.ToolDef{
			Name: "context_status",
			Description: "Report how full this context window is right now: tokens used and remaining, " +
				"iteration number, and how close the handoff threshold is. Call it before starting " +
				"anything long, so you can decide whether to start it in this window at all.",
			Schema: obj(nil),
		},
		Fn: func(_ context.Context, c *Ctx, _ json.RawMessage) (string, error) {
			if c.Status == nil {
				return "", fmt.Errorf("no status source wired")
			}
			b, err := json.MarshalIndent(c.Status(), "", "  ")
			if err != nil {
				return "", err
			}
			return string(b), nil
		},
	})

	r.Add(Tool{
		Def: llm.ToolDef{
			Name: "note",
			Description: "Append a durable note to the lineage notebook. The notebook OUTLIVES this context " +
				"window and is handed to your successor. Anything you would regret losing at the " +
				"window boundary belongs here, not in the conversation.",
			Schema: obj(map[string]any{"text": str("The note. One fact or decision per call.")}, "text"),
		},
		Fn: func(_ context.Context, c *Ctx, in json.RawMessage) (string, error) {
			var a struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return "", err
			}
			if strings.TrimSpace(a.Text) == "" {
				return "", fmt.Errorf("empty note")
			}
			if c.NotesPath == "" {
				return "", fmt.Errorf("no notebook configured")
			}
			if err := owneronly.MkdirAll(filepath.Dir(c.NotesPath)); err != nil {
				return "", err
			}
			f, err := owneronly.OpenAppend(c.NotesPath)
			if err != nil {
				return "", err
			}
			defer f.Close()
			line := fmt.Sprintf("- [%s] %s\n", time.Now().Format("15:04:05"), strings.TrimSpace(a.Text))
			if _, err := f.WriteString(line); err != nil {
				return "", err
			}
			return "noted", nil
		},
	})

	r.Add(Tool{
		Def: llm.ToolDef{
			Name: "spawn_subagent",
			Description: "Run a self-contained task in a SEPARATE context window and get back only its final " +
				"answer. Use it for work whose intermediate reading you do not want in your own window. " +
				"The subagent cannot see this conversation: give it everything it needs in the task.",
			Schema: obj(map[string]any{
				"task":  str("Complete, self-contained instructions. State what to return."),
				"model": str("Optional provider:model override, e.g. deepseek:deepseek-chat."),
			}, "task"),
		},
		Fn: func(ctx context.Context, c *Ctx, in json.RawMessage) (string, error) {
			var a struct {
				Task  string `json:"task"`
				Model string `json:"model"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return "", err
			}
			if c.Spawn == nil {
				return "", fmt.Errorf("subagents are not enabled")
			}
			if strings.TrimSpace(a.Task) == "" {
				return "", fmt.Errorf("empty task")
			}
			return c.Spawn(ctx, a.Task, a.Model)
		},
	})

	return r
}
