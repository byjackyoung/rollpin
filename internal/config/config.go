package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/byjackyoung/rollpin/internal/compose"
	"gopkg.in/yaml.v3"
)

// Policy defines how rollpin acts when an update is detected for a service.
type Policy string

const (
	PolicyNotify     Policy = "notify"      // Notify only; require explicit apply/approval
	PolicyAutoPatch  Policy = "auto-patch"  // Auto-apply patch & digest updates with rollback; notify on minor/major
	PolicyAutoMinor  Policy = "auto-minor"  // Auto-apply patch & minor updates with rollback; notify on major
	PolicyPin        Policy = "pin"         // Track status, never propose or auto-apply upgrades
)

// Duration wraps time.Duration for clean YAML unmarshaling (e.g. "30s", "6h").
type Duration struct {
	time.Duration
}

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.ScalarNode {
		return fmt.Errorf("duration must be a scalar string")
	}
	if strings.TrimSpace(value.Value) == "" {
		d.Duration = 0
		return nil
	}
	parsed, err := time.ParseDuration(value.Value)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", value.Value, err)
	}
	d.Duration = parsed
	return nil
}

func (d Duration) MarshalYAML() (any, error) {
	return d.Duration.String(), nil
}

// Config is the root schema for rollpin.yaml.
type Config struct {
	StateFile     string                    `yaml:"state_file"`
	ScanInterval  Duration                  `yaml:"scan_interval"`
	GitHubToken   string                    `yaml:"github_token,omitempty"`
	Defaults      ServiceDefaults           `yaml:"defaults"`
	Projects      []ProjectConfig           `yaml:"projects"`
	Registries    map[string]RegistryAuth   `yaml:"registries,omitempty"`
	Notifications NotificationConfig        `yaml:"notifications,omitempty"`
	Git           GitConfig                 `yaml:"git,omitempty"`
	Server        ServerConfig              `yaml:"server,omitempty"`
}

// ServiceDefaults defines global defaults inherited by all projects/services.
type ServiceDefaults struct {
	Policy            Policy       `yaml:"policy"`
	PinMajor          bool         `yaml:"pin_major,omitempty"`
	AllowPrerelease   bool         `yaml:"allow_prerelease,omitempty"`
	BackupHook        *HookConfig  `yaml:"backup_hook,omitempty"`
	Health            HealthConfig `yaml:"health"`
	RollbackLogLines  int          `yaml:"rollback_log_lines,omitempty"`
}

// HookConfig defines an external command hook (e.g., pre-upgrade backup script).
type HookConfig struct {
	Command        string   `yaml:"command"`
	Timeout        Duration `yaml:"timeout,omitempty"`
	AbortOnFailure *bool    `yaml:"abort_on_failure,omitempty"`
}

func (h *HookConfig) ShouldAbortOnFailure() bool {
	if h == nil || h.AbortOnFailure == nil {
		return true
	}
	return *h.AbortOnFailure
}

// HealthConfig configures layered post-deploy verification.
type HealthConfig struct {
	WaitTimeout     Duration          `yaml:"wait_timeout"`
	PollInterval    Duration          `yaml:"poll_interval"`
	StabilityWindow Duration          `yaml:"stability_window"`
	Checks          []SmokeCheckConfig `yaml:"checks,omitempty"`
}

// SmokeCheckConfig configures an HTTP, TCP, DNS, or Prometheus post-deploy check.
type SmokeCheckConfig struct {
	Name               string   `yaml:"name,omitempty"`
	Type               string   `yaml:"type"` // "http", "tcp", "dns", "prometheus"
	URL                string   `yaml:"url,omitempty"`
	ExpectedStatus     int      `yaml:"expected_status,omitempty"`
	BodyContains       string   `yaml:"body_contains,omitempty"`
	InsecureSkipVerify bool     `yaml:"insecure_skip_verify,omitempty"`
	Address            string   `yaml:"address,omitempty"` // host:port for tcp, or resolver host:port for dns
	Query              string   `yaml:"query,omitempty"`   // domain name for dns, or PromQL for prometheus
	Timeout            Duration `yaml:"timeout,omitempty"`
	Retries            int      `yaml:"retries,omitempty"`
}

// ProjectConfig configures one independent Docker Compose stack.
type ProjectConfig struct {
	Name     string                    `yaml:"name,omitempty"`
	Path     string                    `yaml:"path"`               // Directory or explicit compose file path
	EnvFile  string                    `yaml:"env_file,omitempty"` // Optional override for .env path
	Policy   Policy                    `yaml:"policy,omitempty"`
	Services map[string]ServiceOverride `yaml:"services,omitempty"`
}

// ServiceOverride overrides defaults for one specific service inside a project.
type ServiceOverride struct {
	Policy          Policy             `yaml:"policy,omitempty"`
	PinMajor        *bool              `yaml:"pin_major,omitempty"`
	AllowPrerelease *bool              `yaml:"allow_prerelease,omitempty"`
	IncludeRegex    string             `yaml:"include_regex,omitempty"`
	ExcludeRegex    string             `yaml:"exclude_regex,omitempty"`
	GitHubRepo      string             `yaml:"github_repo,omitempty"` // Explicit "owner/repo" for release notes
	RecreateWith    []string           `yaml:"recreate_with,omitempty"` // Coupled services to recreate after this one (e.g. transmission after gluetun)
	BackupHook      *HookConfig        `yaml:"backup_hook,omitempty"`
	WaitTimeout     *Duration          `yaml:"wait_timeout,omitempty"`
	StabilityWindow *Duration          `yaml:"stability_window,omitempty"`
	Checks          []SmokeCheckConfig `yaml:"checks,omitempty"`
}

// RegistryAuth configures optional credentials for a container registry host.
type RegistryAuth struct {
	Username string `yaml:"username,omitempty"`
	Password string `yaml:"password,omitempty"`
	Token    string `yaml:"token,omitempty"`
}

// NotificationConfig configures Discord and generic webhooks.
type NotificationConfig struct {
	Discord        *DiscordConfig        `yaml:"discord,omitempty"`
	GenericWebhook *GenericWebhookConfig `yaml:"webhook,omitempty"`
	OnScan         *bool                 `yaml:"on_scan,omitempty"`
	OnRollout      *bool                 `yaml:"on_rollout,omitempty"`
	OnRollback     *bool                 `yaml:"on_rollback,omitempty"`
}

type DiscordConfig struct {
	WebhookURL string `yaml:"webhook_url"`
	Username   string `yaml:"username,omitempty"`
}

type GenericWebhookConfig struct {
	URL     string            `yaml:"url"`
	Headers map[string]string `yaml:"headers,omitempty"`
}

// GitConfig enables optional automatic Git commits after verified rollouts.
type GitConfig struct {
	Enabled       bool   `yaml:"enabled"`
	RepoPath      string `yaml:"repo_path,omitempty"`
	AutoCommit    bool   `yaml:"auto_commit"`
	BranchPrefix  string `yaml:"branch_prefix,omitempty"`
	CommitPrefix  string `yaml:"commit_prefix,omitempty"`
}

// ServerConfig configures the HTTP API, Prometheus /metrics, and embedded Vue UI.
type ServerConfig struct {
	ListenAddr    string `yaml:"listen"`
	APIToken      string `yaml:"api_token,omitempty"`
	TrustedHeader string `yaml:"trusted_header,omitempty"` // e.g. "X-Authentik-Username" or "Remote-User"
	BasePath      string `yaml:"base_path,omitempty"`
}

// EffectiveServiceConfig holds the resolved settings for a specific project/service.
type EffectiveServiceConfig struct {
	Policy           Policy
	PinMajor         bool
	AllowPrerelease  bool
	IncludeRegex     string
	ExcludeRegex     string
	GitHubRepo       string
	RecreateWith     []string
	BackupHook       *HookConfig
	Health           HealthConfig
	RollbackLogLines int
}

// LoadOptions configures optional behavior when loading rollpin.yaml.
type LoadOptions struct {
	// EnvFile is an explicit dotenv file path (e.g. from --env-file).
	// When non-empty, missing or unreadable files return an error.
	// When empty, a sibling ".env" next to rollpin.yaml is auto-loaded if present
	// and readable, unless DisableAutoEnv is true.
	EnvFile        string
	DisableAutoEnv bool
}

// Load reads, expands environment variables in secret fields, applies defaults,
// and validates rollpin.yaml. If a sibling ".env" file exists next to path, it
// is loaded automatically without overwriting already-exported process env vars.
func Load(path string) (*Config, error) {
	return LoadWithOptions(path, LoadOptions{})
}

// LoadWithOptions loads rollpin.yaml with explicit options such as --env-file.
func LoadWithOptions(path string, opts LoadOptions) (*Config, error) {
	lookup, err := loadEnvLookup(path, opts)
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}

	// Parse YAML AST first and expand ${VAR} inside scalar values so secrets
	// containing quotes, newlines, or colons can never break YAML syntax or
	// inject keys, and shell variables inside backup_hook.command stay intact.
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	expandYAMLNode(&doc, "", lookup)

	var cfg Config
	if len(doc.Content) > 0 {
		if err := doc.Decode(&cfg); err != nil {
			return nil, fmt.Errorf("parse config %s: %w", path, err)
		}
	}

	cfg.applyDefaultsWithLookup(filepath.Dir(path), lookup)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// DefaultConfig returns a Config populated with safe defaults.
func DefaultConfig() *Config {
	cfg := &Config{}
	cfg.applyDefaults(".")
	return cfg
}

func (c *Config) applyDefaults(baseDir string) {
	c.applyDefaultsWithLookup(baseDir, os.LookupEnv)
}

func (c *Config) applyDefaultsWithLookup(baseDir string, lookup func(string) (string, bool)) {
	if c.StateFile == "" {
		c.StateFile = filepath.Join(baseDir, ".rollpin-state.json")
	}
	if c.ScanInterval.Duration == 0 {
		c.ScanInterval.Duration = 6 * time.Hour
	}
	if c.GitHubToken == "" {
		if v, ok := lookup("GITHUB_TOKEN"); ok {
			c.GitHubToken = v
		}
	}
	if c.Defaults.Policy == "" {
		c.Defaults.Policy = PolicyNotify
	}
	if c.Defaults.Health.WaitTimeout.Duration == 0 {
		c.Defaults.Health.WaitTimeout.Duration = 90 * time.Second
	}
	if c.Defaults.Health.PollInterval.Duration == 0 {
		c.Defaults.Health.PollInterval.Duration = 3 * time.Second
	}
	if c.Defaults.Health.StabilityWindow.Duration == 0 {
		c.Defaults.Health.StabilityWindow.Duration = 15 * time.Second
	}
	if c.Defaults.RollbackLogLines == 0 {
		c.Defaults.RollbackLogLines = 80
	}
	if c.Server.ListenAddr == "" {
		c.Server.ListenAddr = "127.0.0.1:8080"
	}
	if c.Server.APIToken == "" {
		if v, ok := lookup("ROLLPIN_API_TOKEN"); ok {
			c.Server.APIToken = v
		}
	}
	if c.Git.CommitPrefix == "" {
		c.Git.CommitPrefix = "chore(containers):"
	}
	// Resolve relative project paths against the config directory.
	for i := range c.Projects {
		if c.Projects[i].Path != "" && !filepath.IsAbs(c.Projects[i].Path) {
			c.Projects[i].Path = filepath.Join(baseDir, c.Projects[i].Path)
		}
	}
}

// Validate checks configuration correctness.
func (c *Config) Validate() error {
	if !isValidPolicy(c.Defaults.Policy) {
		return fmt.Errorf("invalid defaults.policy %q (must be notify, auto-patch, auto-minor, or pin)", c.Defaults.Policy)
	}
	if c.ScanInterval.Duration < 10*time.Second {
		return fmt.Errorf("scan_interval must be >= 10s (got %s)", c.ScanInterval.Duration)
	}
	seenNames := make(map[string]struct{})
	for i, p := range c.Projects {
		if p.Path == "" {
			return fmt.Errorf("projects[%d].path is required", i)
		}
		if p.Policy != "" && !isValidPolicy(p.Policy) {
			return fmt.Errorf("projects[%d].policy %q is invalid", i, p.Policy)
		}
		name := p.Name
		if name == "" {
			name = filepath.Base(p.Path)
		}
		if _, dup := seenNames[name]; dup {
			return fmt.Errorf("duplicate project name %q", name)
		}
		seenNames[name] = struct{}{}

		for svcName, ov := range p.Services {
			if ov.Policy != "" && !isValidPolicy(ov.Policy) {
				return fmt.Errorf("project %q service %q has invalid policy %q", name, svcName, ov.Policy)
			}
			for _, chk := range ov.Checks {
				if err := validateCheck(chk); err != nil {
					return fmt.Errorf("project %q service %q check: %w", name, svcName, err)
				}
			}
		}
	}
	for _, chk := range c.Defaults.Health.Checks {
		if err := validateCheck(chk); err != nil {
			return fmt.Errorf("defaults.health.checks: %w", err)
		}
	}
	return nil
}

func isValidPolicy(p Policy) bool {
	switch p {
	case PolicyNotify, PolicyAutoPatch, PolicyAutoMinor, PolicyPin:
		return true
	default:
		return false
	}
}

func validateCheck(chk SmokeCheckConfig) error {
	switch strings.ToLower(chk.Type) {
	case "http", "https":
		if chk.URL == "" {
			return fmt.Errorf("http check requires url")
		}
	case "tcp":
		if chk.Address == "" {
			return fmt.Errorf("tcp check requires address (host:port)")
		}
	case "dns":
		if chk.Query == "" {
			return fmt.Errorf("dns check requires query (domain)")
		}
	case "prometheus":
		if chk.URL == "" || chk.Query == "" {
			return fmt.Errorf("prometheus check requires url and query")
		}
	default:
		return fmt.Errorf("unsupported check type %q (expected http, tcp, dns, or prometheus)", chk.Type)
	}
	return nil
}

// EffectiveFor resolves merged defaults -> project -> service settings.
func (c *Config) EffectiveFor(projectName, serviceName string) EffectiveServiceConfig {
	eff := EffectiveServiceConfig{
		Policy:           c.Defaults.Policy,
		PinMajor:         c.Defaults.PinMajor,
		AllowPrerelease:  c.Defaults.AllowPrerelease,
		BackupHook:       c.Defaults.BackupHook,
		Health:           c.Defaults.Health,
		RollbackLogLines: c.Defaults.RollbackLogLines,
	}
	// Copy checks slice so overrides don't mutate defaults.
	if len(c.Defaults.Health.Checks) > 0 {
		eff.Health.Checks = append([]SmokeCheckConfig(nil), c.Defaults.Health.Checks...)
	}

	for _, p := range c.Projects {
		name := p.Name
		if name == "" {
			name = filepath.Base(p.Path)
		}
		if name != projectName {
			continue
		}
		if p.Policy != "" {
			eff.Policy = p.Policy
		}
		if ov, ok := p.Services[serviceName]; ok {
			if ov.Policy != "" {
				eff.Policy = ov.Policy
			}
			if ov.PinMajor != nil {
				eff.PinMajor = *ov.PinMajor
			}
			if ov.AllowPrerelease != nil {
				eff.AllowPrerelease = *ov.AllowPrerelease
			}
			if ov.IncludeRegex != "" {
				eff.IncludeRegex = ov.IncludeRegex
			}
			if ov.ExcludeRegex != "" {
				eff.ExcludeRegex = ov.ExcludeRegex
			}
			if ov.GitHubRepo != "" {
				eff.GitHubRepo = ov.GitHubRepo
			}
			if len(ov.RecreateWith) > 0 {
				eff.RecreateWith = append([]string(nil), ov.RecreateWith...)
			}
			if ov.BackupHook != nil {
				eff.BackupHook = ov.BackupHook
			}
			if ov.WaitTimeout != nil {
				eff.Health.WaitTimeout = *ov.WaitTimeout
			}
			if ov.StabilityWindow != nil {
				eff.Health.StabilityWindow = *ov.StabilityWindow
			}
			if len(ov.Checks) > 0 {
				eff.Health.Checks = append(eff.Health.Checks, ov.Checks...)
			}
		}
		break
	}

	return eff
}

// RunningServicesFunc reports the set of currently running service names for a
// Compose file (used by `rollpin init` to detect dormant profile-gated services).
type RunningServicesFunc func(composeFile string) (map[string]bool, error)

// ProfilePinInfo describes a profile-gated service auto-pinned during `rollpin init`.
type ProfilePinInfo struct {
	Profiles      []string
	StatusChecked bool // true when Docker runtime status was queried and confirmed not running
}

// DiscoverResult holds discovered Compose projects and metadata about
// profile-gated services automatically pinned during `rollpin init`.
type DiscoverResult struct {
	Projects    []ProjectConfig
	PinnedCount int
	// ProfilePins maps project name -> service name -> pin metadata for services
	// automatically pinned because they are profile-gated and not running.
	ProfilePins map[string]map[string]ProfilePinInfo
	// Warnings collects non-fatal discovery issues (e.g. Docker unavailable when
	// probing running services for Compose profiles).
	Warnings []string
}

// DiscoverProjects scans one or more root directories (up to 2 levels deep)
// for Compose stacks to help scaffold rollpin.yaml via `rollpin init`.
// Profile-gated services are pinned by default when runtime status is not queried.
func DiscoverProjects(roots []string) ([]ProjectConfig, error) {
	res, err := DiscoverProjectsWithStatus(roots, nil)
	if err != nil {
		return nil, err
	}
	return res.Projects, nil
}

// DiscoverProjectsWithStatus scans root directories for Compose stacks and
// automatically pins services gated behind Compose `profiles:` that are not
// currently running according to runningFn (or all profile-gated services when
// runningFn is nil or returns an error).
func DiscoverProjectsWithStatus(roots []string, runningFn RunningServicesFunc) (*DiscoverResult, error) {
	res := &DiscoverResult{
		ProfilePins: make(map[string]map[string]ProfilePinInfo),
	}
	seen := make(map[string]struct{})

	checkDir := func(dir string) {
		cf, err := compose.FindComposeFile(dir)
		if err != nil {
			return
		}
		absCompose, err := filepath.Abs(cf)
		if err != nil {
			return
		}
		absDir := filepath.Dir(absCompose)
		if _, ok := seen[absDir]; ok {
			return
		}
		seen[absDir] = struct{}{}

		pcfg := ProjectConfig{
			Name: filepath.Base(absDir),
			Path: absDir,
		}

		if proj, err := compose.LoadProject("", absCompose, ""); err == nil {
			if proj.Name != "" {
				pcfg.Name = proj.Name
			}
			var profiled []compose.ServiceSpec
			for _, svc := range proj.Services {
				if len(svc.Profiles) > 0 {
					profiled = append(profiled, svc)
				}
			}
			if len(profiled) > 0 {
				var running map[string]bool
				statusChecked := false
				if runningFn != nil {
					if r, rerr := runningFn(absCompose); rerr == nil {
						running = r
						statusChecked = true
					} else {
						res.Warnings = append(res.Warnings, fmt.Sprintf(
							"could not query running containers for %q (%v); pinning %d profile-gated service(s) conservatively",
							pcfg.Name, rerr, len(profiled),
						))
					}
				}
				for _, svc := range profiled {
					if running != nil && running[svc.Name] {
						continue
					}
					if pcfg.Services == nil {
						pcfg.Services = make(map[string]ServiceOverride)
					}
					pcfg.Services[svc.Name] = ServiceOverride{Policy: PolicyPin}
					if res.ProfilePins[pcfg.Name] == nil {
						res.ProfilePins[pcfg.Name] = make(map[string]ProfilePinInfo)
					}
					res.ProfilePins[pcfg.Name][svc.Name] = ProfilePinInfo{
						Profiles:      append([]string(nil), svc.Profiles...),
						StatusChecked: statusChecked,
					}
					res.PinnedCount++
				}
			}
		}

		res.Projects = append(res.Projects, pcfg)
	}

	for _, root := range roots {
		checkDir(root)
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			checkDir(filepath.Join(root, e.Name()))
		}
	}

	return res, nil
}

// RenderInitYAML marshals a scaffolded Config into 2-space indented YAML,
// annotating auto-pinned profile-gated services with comments noting their
// Compose profiles.
func RenderInitYAML(cfg *Config, profilePins map[string]map[string]ProfilePinInfo) ([]byte, error) {
	var root yaml.Node
	if err := root.Encode(cfg); err != nil {
		return nil, err
	}

	if len(profilePins) > 0 && root.Kind == yaml.MappingNode {
		if projsNode := yamlMapValue(&root, "projects"); projsNode != nil && projsNode.Kind == yaml.SequenceNode {
			for _, projNode := range projsNode.Content {
				if projNode.Kind != yaml.MappingNode {
					continue
				}
				nameNode := yamlMapValue(projNode, "name")
				if nameNode == nil {
					continue
				}
				svcPins := profilePins[nameNode.Value]
				if len(svcPins) == 0 {
					continue
				}
				svcsNode := yamlMapValue(projNode, "services")
				if svcsNode == nil || svcsNode.Kind != yaml.MappingNode {
					continue
				}
				for i := 0; i+1 < len(svcsNode.Content); i += 2 {
					svcKey := svcsNode.Content[i]
					if info, ok := svcPins[svcKey.Value]; ok && len(info.Profiles) > 0 {
						if info.StatusChecked {
							svcKey.HeadComment = fmt.Sprintf("Dormant Compose profile (%s) — auto-pinned", strings.Join(info.Profiles, ", "))
						} else {
							svcKey.HeadComment = fmt.Sprintf("Compose profile (%s) — auto-pinned (runtime status unavailable)", strings.Join(info.Profiles, ", "))
						}
					}
				}
			}
		}
	}

	var buf bytes.Buffer
	buf.WriteString("# rollpin configuration — safe pinned-container upgrade & auto-rollback manager\n")
	buf.WriteString("# Policies: notify (default) | auto-patch | auto-minor | pin\n\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&root); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func yamlMapValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

var envPlaceholderRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(?::-([^}]*))?\}`)

// runtimeHookVars are injected at rollout hook execution time by internal/rollout
// and must never be expanded or stripped when loading rollpin.yaml.
var runtimeHookVars = map[string]struct{}{
	"ROLLPIN_PROJECT":    {},
	"ROLLPIN_SERVICE":    {},
	"ROLLPIN_FROM_IMAGE": {},
	"ROLLPIN_TO_IMAGE":   {},
}

// expandEnvOnly expands ${VAR} and ${VAR:-default} references using process env,
// leaving literal $ signs and runtime ROLLPIN_* hook variables untouched.
func expandEnvOnly(s string) string {
	return expandEnvOnlyWithLookup(s, os.LookupEnv)
}

// expandYAMLNode walks a parsed YAML AST and expands ${VAR} placeholders inside
// string scalar values only, preserving YAML structure and leaving shell
// expressions in `backup_hook.command` untouched for hook execution time.
func expandYAMLNode(node *yaml.Node, parentKey string, lookup func(string) (string, bool)) {
	if node == nil {
		return
	}
	switch node.Kind {
	case yaml.DocumentNode:
		for _, child := range node.Content {
			expandYAMLNode(child, parentKey, lookup)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			k := node.Content[i]
			v := node.Content[i+1]
			// Never expand shell expressions inside backup_hook.command at config load time;
			// sh -c expands both runtime ROLLPIN_* vars and any shell vars when the hook runs.
			if parentKey == "backup_hook" && k.Value == "command" {
				continue
			}
			expandYAMLNode(v, k.Value, lookup)
		}
	case yaml.SequenceNode:
		for _, child := range node.Content {
			expandYAMLNode(child, parentKey, lookup)
		}
	case yaml.ScalarNode:
		if node.Tag == "!!str" || node.Tag == "" {
			if strings.Contains(node.Value, "${") {
				node.Value = expandEnvOnlyWithLookup(node.Value, lookup)
				node.Tag = "!!str"
			}
		}
	}
}

func expandEnvOnlyWithLookup(s string, lookup func(string) (string, bool)) string {
	return envPlaceholderRe.ReplaceAllStringFunc(s, func(match string) string {
		m := envPlaceholderRe.FindStringSubmatch(match)
		if len(m) < 2 {
			return match
		}
		if _, isRuntime := runtimeHookVars[m[1]]; isRuntime {
			return match
		}
		if val, ok := lookup(m[1]); ok && val != "" {
			return val
		}
		if len(m) >= 3 && strings.Contains(match, ":-") {
			return m[2]
		}
		return ""
	})
}
