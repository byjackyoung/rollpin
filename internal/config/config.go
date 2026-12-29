package config

import (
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

// Load reads, expands environment variables in secret fields, applies defaults,
// and validates rollpin.yaml.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}

	expanded := expandEnvOnly(string(data))
	var cfg Config
	if err := yaml.Unmarshal([]byte(expanded), &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}

	cfg.applyDefaults(filepath.Dir(path))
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
	if c.StateFile == "" {
		c.StateFile = filepath.Join(baseDir, ".rollpin-state.json")
	}
	if c.ScanInterval.Duration == 0 {
		c.ScanInterval.Duration = 6 * time.Hour
	}
	if c.GitHubToken == "" {
		c.GitHubToken = os.Getenv("GITHUB_TOKEN")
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
		c.Server.APIToken = os.Getenv("ROLLPIN_API_TOKEN")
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

// DiscoverProjects scans one or more root directories (up to 2 levels deep)
// for Compose stacks to help scaffold rollpin.yaml via `rollpin init`.
func DiscoverProjects(roots []string) ([]ProjectConfig, error) {
	var projects []ProjectConfig
	seen := make(map[string]struct{})

	checkDir := func(dir string) {
		cf, err := compose.FindComposeFile(dir)
		if err != nil {
			return
		}
		absDir, err := filepath.Abs(filepath.Dir(cf))
		if err != nil {
			return
		}
		if _, ok := seen[absDir]; ok {
			return
		}
		seen[absDir] = struct{}{}
		projects = append(projects, ProjectConfig{
			Name: filepath.Base(absDir),
			Path: absDir,
		})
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

	return projects, nil
}

var envPlaceholderRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(?::-([^}]*))?\}`)

// expandEnvOnly expands ${VAR} and ${VAR:-default} references using process env,
// leaving literal $ signs untouched (e.g. regexes).
func expandEnvOnly(s string) string {
	return envPlaceholderRe.ReplaceAllStringFunc(s, func(match string) string {
		m := envPlaceholderRe.FindStringSubmatch(match)
		if len(m) < 2 {
			return match
		}
		if val, ok := os.LookupEnv(m[1]); ok && val != "" {
			return val
		}
		if len(m) >= 3 && strings.Contains(match, ":-") {
			return m[2]
		}
		return ""
	})
}
