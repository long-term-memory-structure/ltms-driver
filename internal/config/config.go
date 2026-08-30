// Package config loads driver settings and provider credentials.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Thresholds struct {
	// Fractions of the window at which the lifecycle hooks fire.
	Notice  float64 `json:"notice"`  // start telling the agent where it stands
	Warn    float64 `json:"warn"`    // tell it to converge and write state to disk
	Handoff float64 `json:"handoff"` // stop the window and hand off
}

type Config struct {
	Listen    string `json:"listen"`
	Root      string `json:"-"` // directory holding driver.json; not serialized
	StoreDir  string `json:"store_dir"`
	Workspace string `json:"workspace"` // sandbox root for the file tools

	Model          string `json:"model"`           // provider:wire_id
	WindowOverride int    `json:"window_override"` // 0 = use the catalog window
	MaxOutput      int    `json:"max_output"`      // per-response cap sent to the provider

	Thresholds         Thresholds `json:"thresholds"`
	MaxToolSteps       int        `json:"max_tool_steps"`        // per iteration
	ToolResultCapBytes int        `json:"tool_result_cap_bytes"` // truncate, store full by hash
	HandoffMaxTokens   int        `json:"handoff_max_tokens"`    // ceiling on the handoff document
	SubagentModel      string     `json:"subagent_model"`        // "" = same as main
	SubagentWindow     int        `json:"subagent_window"`
	SubagentMaxSteps   int        `json:"subagent_max_steps"`

	SystemPromptFile string `json:"system_prompt_file"`

	// Economics: what a seat costs, so the API ledger has something to compare to.
	SubscriptionUSDPerMonth   float64 `json:"subscription_usd_per_month"`
	SubscriptionHoursPerMonth float64 `json:"subscription_hours_per_month"`

	GitAutoCommit bool `json:"git_auto_commit"` // commit the store at session end

	SecretsFile string            `json:"secrets_file"`
	Secrets     map[string]string `json:"-"` // provider -> key, never serialized
}

func Default(root string) *Config {
	return &Config{
		Listen:                    "127.0.0.1:8178",
		Root:                      root,
		StoreDir:                  filepath.Join(root, "store"),
		Workspace:                 filepath.Join(root, "workspace"),
		Model:                     "deepseek:deepseek-chat",
		WindowOverride:            24000,
		MaxOutput:                 1500,
		Thresholds:                Thresholds{Notice: 0.55, Warn: 0.75, Handoff: 0.88},
		MaxToolSteps:              8,
		ToolResultCapBytes:        6000,
		HandoffMaxTokens:          1200,
		SubagentModel:             "",
		SubagentWindow:            12000,
		SubagentMaxSteps:          6,
		SystemPromptFile:          "prompts/main.md",
		SubscriptionUSDPerMonth:   200,
		SubscriptionHoursPerMonth: 40,
		GitAutoCommit:             true,
		SecretsFile:               "secrets.txt",
	}
}

// Load reads driver.json from root, filling anything absent with defaults, then
// loads credentials. A missing driver.json is not an error: defaults are a
// working configuration.
func Load(root string) (*Config, error) {
	cfg := Default(root)
	path := filepath.Join(root, "driver.json")
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, cfg); err != nil {
			return nil, fmt.Errorf("driver.json: %w", err)
		}
		cfg.Root = root
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	cfg.StoreDir = cfg.abs(cfg.StoreDir)
	cfg.Workspace = cfg.abs(cfg.Workspace)

	secrets, err := LoadSecrets(cfg.abs(cfg.SecretsFile))
	if err != nil {
		return nil, err
	}
	cfg.Secrets = secrets
	return cfg, nil
}

func (c *Config) abs(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(c.Root, p)
}

func (c *Config) Save() error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(c.Root, "driver.json"), append(b, '\n'), 0o600)
}

// SystemPrompt returns the main agent's system prompt, or "" if none is set.
func (c *Config) SystemPrompt() (string, error) {
	if c.SystemPromptFile == "" {
		return "", nil
	}
	b, err := os.ReadFile(c.abs(c.SystemPromptFile))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// LoadSecrets parses the "Provider: key" file. Environment variables win over
// the file, so a shell can point one run at a different account without edits.
//
// The file is the only place keys live on disk; it is git-ignored, and no key
// is ever written into the transcript, the DAG or the metrics stream.
func LoadSecrets(path string) (map[string]string, error) {
	out := map[string]string{}
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, key, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		switch name {
		case "grok":
			name = "xai"
		case "google":
			name = "gemini"
		case "claude":
			name = "anthropic"
		}
		out[name] = key
	}
	for provider, env := range map[string]string{
		"anthropic": "ANTHROPIC_API_KEY",
		"deepseek":  "DEEPSEEK_API_KEY",
		"xai":       "XAI_API_KEY",
		"gemini":    "GEMINI_API_KEY",
	} {
		if v := os.Getenv(env); v != "" {
			out[provider] = v
		}
	}
	return out, nil
}

// Redact renders a key as a fingerprint safe to log: enough to tell two keys
// apart, never enough to use one.
func Redact(key string) string {
	if len(key) <= 12 {
		return "…"
	}
	return key[:6] + "…" + key[len(key)-4:]
}
