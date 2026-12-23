// Package config loads and manages AxolCode's YAML configuration.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Version is the config schema version.
const Version = 1

type Config struct {
	Version     int                  `yaml:"version"`
	Providers   map[string]*Provider `yaml:"providers"`
	Model       string               `yaml:"model"`
	SmallModel  string               `yaml:"small_model,omitempty"`
	Agent       AgentCfg             `yaml:"agent"`
	Search      SearchCfg            `yaml:"search"`
	Fetch       FetchCfg             `yaml:"fetch"`
	Permissions PermissionsCfg       `yaml:"permissions"`
	Skills      SkillsCfg            `yaml:"skills"`
	MCP         MCPCfg               `yaml:"mcp"`
	Hooks       map[string][]Hook    `yaml:"hooks,omitempty"`
	UI          UICfg                `yaml:"ui"`
	SSH         SSHCfg               `yaml:"ssh"`
	Sessions    SessionsCfg          `yaml:"sessions"`

	path string `yaml:"-"`
}

type Provider struct {
	Type      string      `yaml:"type"` // openai | anthropic
	BaseURL   string      `yaml:"base_url"`
	APIKey    string      `yaml:"api_key,omitempty"`
	APIKeyEnv string      `yaml:"api_key_env,omitempty"`
	Models    []ModelSpec `yaml:"models"`

	Name string `yaml:"-"`
}

type ModelSpec struct {
	ID        string `yaml:"id"`
	Context   int    `yaml:"context"`
	MaxOutput int    `yaml:"max_output"`
	// Inputs declares accepted modalities, e.g. [text, images]. Models
	// without images never receive image parts.
	Inputs []string `yaml:"inputs,omitempty"`
	// ReasoningEffort: none|minimal|low|medium|high — sent as
	// reasoning_effort (OpenAI-style) or a thinking budget (Anthropic).
	ReasoningEffort string `yaml:"reasoning_effort,omitempty"`
}

// SupportsImages reports whether the model accepts image inputs.
func (m *ModelSpec) SupportsImages() bool {
	if m == nil {
		return false
	}
	for _, in := range m.Inputs {
		if strings.EqualFold(strings.TrimSpace(in), "images") || strings.EqualFold(strings.TrimSpace(in), "image") {
			return true
		}
	}
	return false
}

type AgentCfg struct {
	MaxTurnsPerTask       int  `yaml:"max_turns_per_task"`
	OutputCharLimit       int  `yaml:"output_char_limit"`
	BashTimeoutSeconds    int  `yaml:"bash_timeout_seconds"`
	BashMaxTimeoutSeconds int  `yaml:"bash_max_timeout_seconds"`
	AutoCompact           bool `yaml:"auto_compact"`
	CompactAtPercent      int  `yaml:"compact_at_percent"`
}

type SearchCfg struct {
	Provider   string `yaml:"provider"`
	MaxResults int    `yaml:"max_results"`
	Searxng    struct {
		BaseURL        string `yaml:"base_url"`
		Categories     string `yaml:"categories,omitempty"`
		Language       string `yaml:"language,omitempty"`
		SafeSearch     string `yaml:"safesearch,omitempty"`
		TimeoutSeconds int    `yaml:"timeout_seconds"`
	} `yaml:"searxng"`
}

type FetchCfg struct {
	MaxChars int `yaml:"max_chars"`
}

type PermissionsCfg struct {
	Mode  string   `yaml:"mode"`
	Allow []string `yaml:"allow,omitempty"`
	Ask   []string `yaml:"ask,omitempty"`
	Deny  []string `yaml:"deny,omitempty"`
}

type SkillsCfg struct {
	Paths           []string `yaml:"paths,omitempty"`
	ModelInvocation bool     `yaml:"model_invocation"`
}

type MCPCfg struct {
	Servers  map[string]*MCPServer `yaml:"servers,omitempty"`
	LazyLoad bool                  `yaml:"lazy_load"`
}

type MCPServer struct {
	Type     string            `yaml:"type"` // stdio | http
	Command  string            `yaml:"command,omitempty"`
	Args     []string          `yaml:"args,omitempty"`
	Env      map[string]string `yaml:"env,omitempty"`
	URL      string            `yaml:"url,omitempty"`
	Headers  map[string]string `yaml:"headers,omitempty"`
	Disabled bool              `yaml:"disabled,omitempty"`

	Name string `yaml:"-"`
}

type Hook struct {
	Matcher        string `yaml:"matcher,omitempty"`
	Command        string `yaml:"command"`
	TimeoutSeconds int    `yaml:"timeout_seconds,omitempty"`
}

type UICfg struct {
	Theme          string `yaml:"theme"`
	ShowTokenMeter bool   `yaml:"show_token_meter"`
	Mouse          bool   `yaml:"mouse"`
	// CollapseThinking / CollapseTools hide reasoning traces and tool
	// output by default; ctrl+t / ctrl+o toggle them at runtime.
	CollapseThinking bool `yaml:"collapse_thinking"`
	CollapseTools    bool `yaml:"collapse_tools"`
}

type SSHCfg struct {
	UseSSHConfig bool                `yaml:"use_ssh_config"`
	Hosts        map[string]*SSHHost `yaml:"hosts,omitempty"`
}

type SSHHost struct {
	Host       string `yaml:"host"`
	User       string `yaml:"user,omitempty"`
	Port       int    `yaml:"port,omitempty"`
	Identity   string `yaml:"identity,omitempty"`
	ProjectDir string `yaml:"project_dir,omitempty"`
}

type SessionsCfg struct {
	RetentionDays int    `yaml:"retention_days"`
	TitleMode     string `yaml:"title_mode"` // first_prompt | small_model
}

// Default returns a configuration that works out of the box with Ollama.
func Default() *Config {
	c := &Config{
		Version:   Version,
		Providers: map[string]*Provider{},
		Model:     "ollama/qwen3-coder:30b",
	}
	c.Providers["ollama"] = &Provider{
		Type: "openai", BaseURL: "http://localhost:11434/v1", APIKey: "unused",
		Name:   "ollama",
		Models: []ModelSpec{{ID: "qwen3-coder:30b", Context: 131072, MaxOutput: 16384}},
	}
	c.Agent = AgentCfg{
		MaxTurnsPerTask: 50, OutputCharLimit: 30000,
		BashTimeoutSeconds: 120, BashMaxTimeoutSeconds: 600,
		AutoCompact: true, CompactAtPercent: 85,
	}
	c.Search.Provider = "searxng"
	c.Search.MaxResults = 10
	c.Search.Searxng.BaseURL = "http://localhost:8888"
	c.Search.Searxng.SafeSearch = "moderate"
	c.Search.Searxng.TimeoutSeconds = 10
	c.Fetch.MaxChars = 50000
	c.Permissions.Mode = "manual"
	c.Skills.Paths = []string{".axolcode/skills", ".agents/skills", "~/.axolcode/skills"}
	c.Skills.ModelInvocation = true
	c.MCP.Servers = map[string]*MCPServer{}
	c.MCP.LazyLoad = true
	c.UI.Theme = "axolotl"
	c.UI.ShowTokenMeter = true
	c.SSH.UseSSHConfig = true
	c.SSH.Hosts = map[string]*SSHHost{}
	c.Sessions.RetentionDays = 90
	c.Sessions.TitleMode = "first_prompt"
	return c
}

// sampleFile is the commented starter config written on first launch.
const sampleFile = `# AxolCode configuration — https://github.com/larsn03/axolcode
version: 1

# Model providers. type: openai (any OpenAI-compatible server such as
# Ollama, llama.cpp llama-server, vLLM, LM Studio) or anthropic
# (any /v1/messages API). Reference models as "provider/model-id".
providers:
  ollama:
    type: openai
    base_url: http://localhost:11434/v1
    api_key: unused
    models:
      - { id: qwen3-coder:30b, context: 131072, max_output: 16384 }
      # optional per-model knobs:
      # reasoning_effort: none|minimal|low|medium|high (thinking control)
      # inputs: [text, images] (declared modalities; default is text only)
      # - { id: some-vl-model, context: 131072, inputs: [text, images], reasoning_effort: low }
  # llama:
  #   type: anthropic
  #   base_url: http://localhost:8080
  #   api_key_env: LLAMA_API_KEY
  #   models:
  #     - { id: glm-4.6, context: 200000, max_output: 32768 }

model: ollama/qwen3-coder:30b
small_model: ollama/qwen3-coder:30b   # used for compaction summaries

agent:
  max_turns_per_task: 50
  output_char_limit: 30000
  bash_timeout_seconds: 120
  bash_max_timeout_seconds: 600
  auto_compact: true
  compact_at_percent: 85

search:
  provider: searxng
  max_results: 10
  searxng:
    base_url: http://localhost:8888
    categories: general
    language: de
    safesearch: moderate
    timeout_seconds: 10

fetch:
  max_chars: 50000

permissions:
  mode: manual          # manual | accept_edits | plan | yolo
  allow: []
  ask: []
  deny: ["Bash(rm -rf *)"]

skills:
  paths: [".axolcode/skills", ".agents/skills", "~/.axolcode/skills"]
  model_invocation: true

mcp:
  lazy_load: true
  servers: {}
  #   pdf: { type: stdio, command: /usr/local/bin/mcp-pdf, args: ["--stdio"] }
  #   grid: { type: http, url: "http://localhost:3005/mcp" }

hooks:
  # pre_tool_use:
  #   - matcher: "Bash"
  #     command: "~/.axolcode/hooks/approve.sh"

ui:
  theme: axolotl        # axolotl | dark | light
  show_token_meter: true
  mouse: false
  collapse_thinking: false  # hide model reasoning traces by default (ctrl+t)
  collapse_tools: false     # hide tool output bodies by default (ctrl+o)

ssh:
  use_ssh_config: true
  hosts: {}
  #   lab: { host: 192.168.1.40, user: lars, project_dir: /home/lars/projects/api }

sessions:
  retention_days: 90    # 0 = keep forever
  title_mode: first_prompt   # first_prompt | small_model
`

// ExpandHome rewrites a leading ~ (or ~/) into the user's home directory.
// Config values like skill paths and MCP commands may use ~ for convenience.
func ExpandHome(s string) string {
	if s != "~" && !strings.HasPrefix(s, "~/") {
		return s
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return s
	}
	return filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(s, "~"), "/"))
}

// Home returns the state directory ($AXOLCODE_HOME or ~/.axolcode).
func Home() (string, error) {
	if h := os.Getenv("AXOLCODE_HOME"); h != "" {
		return h, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".axolcode"), nil
}

// EnsureHome creates the state tree and a starter config if absent. Returns
// createdConfig=true when the file was just written.
func EnsureHome() (dir string, created bool, err error) {
	dir, err = Home()
	if err != nil {
		return "", false, err
	}
	for _, sub := range []string{"", "sessions", "history", "logs", "cache", "skills"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return "", false, err
		}
	}
	cfgPath := filepath.Join(dir, "config.yaml")
	if _, err := os.Stat(cfgPath); os.IsNotExist(err) {
		if err := os.WriteFile(cfgPath, []byte(sampleFile), 0o644); err != nil {
			return "", false, err
		}
		return dir, true, nil
	}
	return dir, false, nil
}

// Load reads, overlays defaults and normalizes the config. If the file does
// not exist it returns defaults (after EnsureHome).
func Load() (*Config, error) {
	dir, _, err := EnsureHome()
	if err != nil {
		return nil, err
	}
	cfg := Default()
	c := &Config{Version: 0}
	data, err := os.ReadFile(filepath.Join(dir, "config.yaml"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err == nil {
		if uerr := yaml.Unmarshal(data, c); uerr != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Join(dir, "config.yaml"), uerr)
		}
	}
	overlay(cfg, c)
	cfg.path = filepath.Join(dir, "config.yaml")
	cfg.applyEnv()
	if perr := cfg.Validate(); perr != nil {
		return nil, perr
	}
	return cfg, nil
}

// overlay copies non-zero values from src into dst.
func overlay(dst, src *Config) {
	if len(src.Providers) > 0 {
		dst.Providers = src.Providers
	}
	if src.Model != "" {
		dst.Model = src.Model
	}
	if src.SmallModel != "" {
		dst.SmallModel = src.SmallModel
	}
	a, b := src.Agent, &dst.Agent
	if a.MaxTurnsPerTask != 0 {
		b.MaxTurnsPerTask = a.MaxTurnsPerTask
	}
	if a.OutputCharLimit != 0 {
		b.OutputCharLimit = a.OutputCharLimit
	}
	if a.BashTimeoutSeconds != 0 {
		b.BashTimeoutSeconds = a.BashTimeoutSeconds
	}
	if a.BashMaxTimeoutSeconds != 0 {
		b.BashMaxTimeoutSeconds = a.BashMaxTimeoutSeconds
	}
	if src.Agent.AutoCompact {
		b.AutoCompact = true
	}
	if a.CompactAtPercent != 0 {
		b.CompactAtPercent = a.CompactAtPercent
	}
	if src.Search.Searxng.BaseURL != "" {
		dst.Search = src.Search
	}
	if src.Fetch.MaxChars != 0 {
		dst.Fetch.MaxChars = src.Fetch.MaxChars
	}
	if src.Permissions.Mode != "" || len(src.Permissions.Allow) > 0 || len(src.Permissions.Deny) > 0 || len(src.Permissions.Ask) > 0 {
		dst.Permissions = src.Permissions
		if dst.Permissions.Mode == "" {
			dst.Permissions.Mode = "manual"
		}
	}
	if len(src.Skills.Paths) > 0 {
		dst.Skills = src.Skills
	}
	if len(src.MCP.Servers) > 0 {
		dst.MCP.Servers = src.MCP.Servers
		dst.MCP.LazyLoad = src.MCP.LazyLoad
	}
	if len(src.Hooks) > 0 {
		dst.Hooks = src.Hooks
	}
	if src.UI.Theme != "" {
		dst.UI = src.UI
	}
	if src.SSH.Hosts != nil {
		dst.SSH = src.SSH
	}
	if src.Sessions.RetentionDays != 0 || src.Sessions.TitleMode != "" {
		if src.Sessions.RetentionDays == 0 {
			dst.Sessions.RetentionDays = src.Sessions.RetentionDays
		}
		if src.Sessions.TitleMode != "" {
			dst.Sessions.TitleMode = src.Sessions.TitleMode
		}
	}
	dst.Version = src.Version
}

// applyEnv applies AXOL_* environment overrides.
func (c *Config) applyEnv() {
	if v := os.Getenv("AXOL_MODEL"); v != "" {
		c.Model = v
	}
	if v := os.Getenv("AXOL_SEARXNG_URL"); v != "" {
		c.Search.Searxng.BaseURL = v
	}
}

// Validate checks model references and provider shapes.
func (c *Config) Validate() error {
	for name, p := range c.Providers {
		p.Name = name
		switch p.Type {
		case "openai", "anthropic":
		case "":
			return fmt.Errorf("provider %q: type is required (openai or anthropic)", name)
		default:
			return fmt.Errorf("provider %q: unknown type %q (want openai or anthropic)", name, p.Type)
		}
		if p.BaseURL == "" {
			return fmt.Errorf("provider %q: base_url is required", name)
		}
		if len(p.Models) == 0 {
			return fmt.Errorf("provider %q: at least one model is required", name)
		}
		for i := range p.Models {
			if p.Models[i].Context <= 0 {
				p.Models[i].Context = 8192
			}
			if p.Models[i].MaxOutput <= 0 {
				p.Models[i].MaxOutput = 4096
			}
		}
	}
	if c.Providers == nil {
		c.Providers = map[string]*Provider{}
	}
	switch c.Permissions.Mode {
	case "manual", "accept_edits", "plan", "yolo":
	default:
		return fmt.Errorf("permissions.mode %q invalid (manual|accept_edits|plan|yolo)", c.Permissions.Mode)
	}
	if _, _, err := c.LookupModel(c.Model); err != nil {
		return fmt.Errorf("model: %w", err)
	}
	if c.SmallModel != "" {
		if _, _, err := c.LookupModel(c.SmallModel); err != nil {
			return fmt.Errorf("small_model: %w", err)
		}
	}
	return nil
}

// LookupModel resolves a "provider/model" reference to provider and model.
func (c *Config) LookupModel(ref string) (*Provider, *ModelSpec, error) {
	if ref == "" {
		return nil, nil, fmt.Errorf("no model configured")
	}
	provName, modelID := "", ref
	if i := strings.Index(ref, "/"); i > 0 {
		if _, ok := c.Providers[ref[:i]]; ok {
			provName, modelID = ref[:i], ref[i+1:]
		}
	}
	if provName == "" {
		if len(c.Providers) == 1 {
			for n := range c.Providers {
				provName = n
			}
		} else {
			return nil, nil, fmt.Errorf("model %q must be prefixed with a provider name", ref)
		}
	}
	p, ok := c.Providers[provName]
	if !ok {
		return nil, nil, fmt.Errorf("unknown provider %q (have: %s)", provName, strings.Join(c.ProviderNames(), ", "))
	}
	for i := range p.Models {
		if p.Models[i].ID == modelID {
			return p, &p.Models[i], nil
		}
	}
	return nil, nil, fmt.Errorf("model %q not found in provider %q", modelID, provName)
}

// ProviderNames returns sorted provider names.
func (c *Config) ProviderNames() []string {
	var out []string
	for n := range c.Providers {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// ModelRefs lists all "provider/model" references for the /model picker.
func (c *Config) ModelRefs() []string {
	var out []string
	for _, n := range c.ProviderNames() {
		for _, m := range c.Providers[n].Models {
			out = append(out, n+"/"+m.ID)
		}
	}
	return out
}

// APIKey resolves the key for a provider (literal or env var).
func (p *Provider) APIKeyResolved() string {
	if p.APIKey != "" {
		return p.APIKey
	}
	if p.APIKeyEnv != "" {
		return os.Getenv(p.APIKeyEnv)
	}
	return ""
}

// Path returns the config file path.
func (c *Config) Path() string { return c.path }

// Save rewrites the config file from the current struct. Comments added by
// the sample file are not preserved after programmatic saves.
func (c *Config) Save() error {
	if c.path == "" {
		return fmt.Errorf("config path unknown")
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

// AddAllowRule appends an allow permission rule and saves (if save).
func (c *Config) AddAllowRule(rule string) {
	for _, r := range c.Permissions.Allow {
		if r == rule {
			return
		}
	}
	c.Permissions.Allow = append(c.Permissions.Allow, rule)
	_ = c.Save()
}
