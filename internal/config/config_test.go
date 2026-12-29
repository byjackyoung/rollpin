package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadAndEffectiveFor(t *testing.T) {
	t.Setenv("TEST_DISCORD_WEBHOOK", "https://discord.example/webhook/secret")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "rollpin.yaml")

	yamlData := `
scan_interval: 4h
defaults:
  policy: notify
  health:
    wait_timeout: 60s
    stability_window: 20s
notifications:
  discord:
    webhook_url: "${TEST_DISCORD_WEBHOOK}"
projects:
  - name: media-stack
    path: ./media-stack
    services:
      bazarr:
        policy: auto-patch
      gluetun:
        policy: notify
        recreate_with: [transmission]
        checks:
          - name: dns-probe
            type: dns
            address: 127.0.0.1:53
            query: example.com
`
	if err := os.WriteFile(cfgPath, []byte(yamlData), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Notifications.Discord == nil || cfg.Notifications.Discord.WebhookURL != "https://discord.example/webhook/secret" {
		t.Fatalf("discord env expansion failed: %+v", cfg.Notifications.Discord)
	}
	if cfg.ScanInterval.Duration != 4*time.Hour {
		t.Fatalf("scan_interval = %v", cfg.ScanInterval.Duration)
	}

	bazarr := cfg.EffectiveFor("media-stack", "bazarr")
	if bazarr.Policy != PolicyAutoPatch {
		t.Fatalf("bazarr policy = %q, want auto-patch", bazarr.Policy)
	}
	gluetun := cfg.EffectiveFor("media-stack", "gluetun")
	if gluetun.Policy != PolicyNotify || len(gluetun.RecreateWith) != 1 || gluetun.RecreateWith[0] != "transmission" {
		t.Fatalf("gluetun effective = %+v", gluetun)
	}
	if len(gluetun.Health.Checks) != 1 || gluetun.Health.Checks[0].Type != "dns" {
		t.Fatalf("gluetun checks = %+v", gluetun.Health.Checks)
	}
	radarr := cfg.EffectiveFor("media-stack", "radarr")
	if radarr.Policy != PolicyNotify {
		t.Fatalf("radarr inherited policy = %q, want notify", radarr.Policy)
	}
}

func TestLoad_PreservesRuntimeHookVars(t *testing.T) {
	t.Setenv("ROLLPIN_API_TOKEN", "secret-api-token")
	t.Setenv("ROLLPIN_PROJECT", "should-not-bake-in")
	t.Setenv("DISCORD_WEBHOOK_URL", "https://discord.example/hook")

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "rollpin.yaml")
	yamlData := `
defaults:
  policy: notify
  backup_hook:
    command: "/usr/local/sbin/homelab-backup.sh --service ${ROLLPIN_PROJECT}/${ROLLPIN_SERVICE} --from ${ROLLPIN_FROM_IMAGE} --to ${ROLLPIN_TO_IMAGE}"
    timeout: 5m
notifications:
  discord:
    webhook_url: "${DISCORD_WEBHOOK_URL}"
server:
  api_token: "${ROLLPIN_API_TOKEN}"
projects:
  - name: adguard
    path: ./adguard
`
	if err := os.WriteFile(cfgPath, []byte(yamlData), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	wantCmd := "/usr/local/sbin/homelab-backup.sh --service ${ROLLPIN_PROJECT}/${ROLLPIN_SERVICE} --from ${ROLLPIN_FROM_IMAGE} --to ${ROLLPIN_TO_IMAGE}"
	if cfg.Defaults.BackupHook == nil || cfg.Defaults.BackupHook.Command != wantCmd {
		t.Fatalf("backup_hook.command = %q, want %q", cfg.Defaults.BackupHook.Command, wantCmd)
	}
	if cfg.Server.APIToken != "secret-api-token" {
		t.Fatalf("server.api_token = %q, want secret-api-token", cfg.Server.APIToken)
	}
	if cfg.Notifications.Discord == nil || cfg.Notifications.Discord.WebhookURL != "https://discord.example/hook" {
		t.Fatalf("discord webhook = %+v", cfg.Notifications.Discord)
	}
}

func TestLoad_AutoSiblingEnvAndPrecedence(t *testing.T) {
	// Process env must win over .env file values.
	t.Setenv("GITHUB_TOKEN", "proc-gh-token")
	// Ensure ROLLPIN_API_TOKEN and DISCORD_WEBHOOK_URL are unset in process env for this test.
	t.Setenv("ROLLPIN_API_TOKEN", "")
	if err := os.Unsetenv("ROLLPIN_API_TOKEN"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DISCORD_WEBHOOK_URL", "")
	if err := os.Unsetenv("DISCORD_WEBHOOK_URL"); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	envData := `
# Comment line
  # Indented comment
GITHUB_TOKEN=file-gh-token
export ROLLPIN_API_TOKEN="quoted=api=token" # inline comment
DISCORD_WEBHOOK_URL='https://discord.example/single#frag' # trailing comment
UNQUOTED_WITH_COMMENT=hello-world # trailing comment
MALFORMED_LINE_WITHOUT_EQUALS
123INVALID=skipme
`
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(envData), 0o600); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(dir, "rollpin.yaml")
	yamlData := `
github_token: "${GITHUB_TOKEN}"
notifications:
  discord:
    webhook_url: "${DISCORD_WEBHOOK_URL}"
server:
  listen: 127.0.0.1:8080
  api_token: "${ROLLPIN_API_TOKEN}"
projects:
  - name: app
    path: ./app
`
	if err := os.WriteFile(cfgPath, []byte(yamlData), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.GitHubToken != "proc-gh-token" {
		t.Fatalf("GitHubToken = %q, want proc-gh-token (process env must win)", cfg.GitHubToken)
	}
	if cfg.Server.APIToken != "quoted=api=token" {
		t.Fatalf("APIToken = %q, want quoted=api=token", cfg.Server.APIToken)
	}
	if cfg.Notifications.Discord == nil || cfg.Notifications.Discord.WebhookURL != "https://discord.example/single#frag" {
		t.Fatalf("Discord.WebhookURL = %+v", cfg.Notifications.Discord)
	}

	// Verify ParseEnvFile directly on inline comments & malformed lines.
	parsed, err := ParseEnvFile(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatalf("ParseEnvFile: %v", err)
	}
	if parsed["UNQUOTED_WITH_COMMENT"] != "hello-world" {
		t.Fatalf("UNQUOTED_WITH_COMMENT = %q, want hello-world", parsed["UNQUOTED_WITH_COMMENT"])
	}
	if _, exists := parsed["123INVALID"]; exists {
		t.Fatalf("invalid env key should be skipped")
	}
}

func TestLoadWithOptions_ExplicitEnvFileAndMissingError(t *testing.T) {
	t.Setenv("ROLLPIN_API_TOKEN", "")
	if err := os.Unsetenv("ROLLPIN_API_TOKEN"); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	// Put a sibling .env with one value and an explicit custom .env with another.
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("ROLLPIN_API_TOKEN=from-sibling\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	customEnv := filepath.Join(dir, "prod.env")
	if err := os.WriteFile(customEnv, []byte("ROLLPIN_API_TOKEN=\"from-explicit\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(dir, "rollpin.yaml")
	yamlData := `
projects:
  - name: app
    path: ./app
`
	if err := os.WriteFile(cfgPath, []byte(yamlData), 0o644); err != nil {
		t.Fatal(err)
	}

	// Explicit --env-file should be used (including default fallback for ROLLPIN_API_TOKEN).
	cfg, err := LoadWithOptions(cfgPath, LoadOptions{EnvFile: customEnv})
	if err != nil {
		t.Fatalf("LoadWithOptions explicit: %v", err)
	}
	if cfg.Server.APIToken != "from-explicit" {
		t.Fatalf("APIToken = %q, want from-explicit", cfg.Server.APIToken)
	}

	// Missing explicit --env-file must return an error.
	if _, err := LoadWithOptions(cfgPath, LoadOptions{EnvFile: filepath.Join(dir, "does-not-exist.env")}); err == nil {
		t.Fatalf("expected error for missing explicit env file")
	}
}

func TestDiscoverProjectsWithStatus_PinsDormantProfileServices(t *testing.T) {
	dir := t.TempDir()
	mediaDir := filepath.Join(dir, "media-stack")
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		t.Fatal(err)
	}

	composeYAML := `name: media-stack
services:
  radarr:
    image: lscr.io/linuxserver/radarr:5.20.0-ls1
  radarr4k:
    image: lscr.io/linuxserver/radarr:5.20.0-ls1
    profiles: ["4k"]
  sonarr4k:
    image: lscr.io/linuxserver/sonarr:4.0.14-ls275
    profiles:
      - 4k
      - optional
  bazarr4k:
    image: lscr.io/linuxserver/bazarr:v1.5.1-ls295
    profiles: ["4k"]
`
	if err := os.WriteFile(filepath.Join(mediaDir, "compose.yaml"), []byte(composeYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// Simulate bazarr4k running while radarr4k and sonarr4k are dormant.
	runningFn := func(_ string) (map[string]bool, error) {
		return map[string]bool{
			"radarr":   true,
			"bazarr4k": true,
		}, nil
	}

	disc, err := DiscoverProjectsWithStatus([]string{dir}, runningFn)
	if err != nil {
		t.Fatalf("DiscoverProjectsWithStatus: %v", err)
	}
	if len(disc.Projects) != 1 {
		t.Fatalf("got %d projects, want 1", len(disc.Projects))
	}
	if disc.PinnedCount != 2 {
		t.Fatalf("PinnedCount = %d, want 2 (radarr4k and sonarr4k)", disc.PinnedCount)
	}

	proj := disc.Projects[0]
	if proj.Services["radarr4k"].Policy != PolicyPin {
		t.Fatalf("radarr4k policy = %q, want pin", proj.Services["radarr4k"].Policy)
	}
	if proj.Services["sonarr4k"].Policy != PolicyPin {
		t.Fatalf("sonarr4k policy = %q, want pin", proj.Services["sonarr4k"].Policy)
	}
	if _, pinned := proj.Services["bazarr4k"]; pinned {
		t.Fatalf("running profile service bazarr4k should not be auto-pinned")
	}
	if _, pinned := proj.Services["radarr"]; pinned {
		t.Fatalf("normal service radarr should not be auto-pinned")
	}

	// Render YAML and verify comments + round-trip loading.
	cfg := DefaultConfig()
	cfg.StateFile = ".rollpin-state.json"
	cfg.Projects = disc.Projects
	rendered, err := RenderInitYAML(cfg, disc.ProfilePins)
	if err != nil {
		t.Fatalf("RenderInitYAML: %v", err)
	}
	yamlStr := string(rendered)
	if !containsAll(yamlStr, "Dormant Compose profile (4k)", "Dormant Compose profile (4k, optional)", "policy: pin") {
		t.Fatalf("rendered YAML missing profile annotations:\n%s", yamlStr)
	}

	outPath := filepath.Join(dir, "rollpin.yaml")
	if err := os.WriteFile(outPath, rendered, 0o644); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load(outPath)
	if err != nil {
		t.Fatalf("Load rendered init YAML: %v", err)
	}
	if reloaded.EffectiveFor("media-stack", "radarr4k").Policy != PolicyPin {
		t.Fatalf("reloaded radarr4k policy != pin")
	}
	if reloaded.EffectiveFor("media-stack", "bazarr4k").Policy != PolicyNotify {
		t.Fatalf("reloaded bazarr4k policy != notify")
	}
}

func TestLoad_SecretSpecialCharsAndHookShellVars(t *testing.T) {
	// Secret containing quotes, backslashes, colons, and newlines must never
	// break YAML syntax or inject unintended YAML keys.
	dir := t.TempDir()
	envData := "ROLLPIN_API_TOKEN=\"tok\\\"quote\\\\slash: val\\ninjected: true\"\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(envData), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ROLLPIN_API_TOKEN", "")
	if err := os.Unsetenv("ROLLPIN_API_TOKEN"); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(dir, "rollpin.yaml")
	yamlData := `
defaults:
  backup_hook:
    command: 'tar czf "${BACKUP_DIR:-/var/backups}/${ROLLPIN_PROJECT:-fallback}-${ROLLPIN_SERVICE}.tgz" /srv'
server:
  api_token: "${ROLLPIN_API_TOKEN}"
projects:
  - name: app
    path: ./app
`
	if err := os.WriteFile(cfgPath, []byte(yamlData), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load with special-char secret failed: %v", err)
	}
	wantToken := "tok\"quote\\slash: val\ninjected: true"
	if cfg.Server.APIToken != wantToken {
		t.Fatalf("APIToken = %q, want %q", cfg.Server.APIToken, wantToken)
	}
	wantCmd := `tar czf "${BACKUP_DIR:-/var/backups}/${ROLLPIN_PROJECT:-fallback}-${ROLLPIN_SERVICE}.tgz" /srv`
	if cfg.Defaults.BackupHook == nil || cfg.Defaults.BackupHook.Command != wantCmd {
		t.Fatalf("backup_hook.command = %q, want %q", cfg.Defaults.BackupHook.Command, wantCmd)
	}
}

func TestParseEnvFile_EdgeCasesAndPrecedence(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	// Include UTF-8 BOM + leading whitespace on line 1, empty value with inline comment,
	// literal '#' without space, double-quoted escapes, and unclosed quotes.
	envData := "\uFEFF  export BOM_KEY=bom-val\n" +
		"EMPTY_WITH_COMMENT= # optional placeholder\n" +
		"EMPTY_TAB_COMMENT=\t# tab placeholder\n" +
		"LITERAL_HASH=#not-a-comment\n" +
		"ESCAPED=\"a\\\"b\\\\c\\$d\\ne\"\n" +
		"UNCLOSED_DQ=\"still-here\n" +
		"UNCLOSED_SQ='also-here\n" +
		"OVERRIDE_EMPTY=from-file\n"
	if err := os.WriteFile(envPath, []byte(envData), 0o600); err != nil {
		t.Fatal(err)
	}

	parsed, err := ParseEnvFile(envPath)
	if err != nil {
		t.Fatalf("ParseEnvFile: %v", err)
	}
	checks := map[string]string{
		"BOM_KEY":            "bom-val",
		"EMPTY_WITH_COMMENT": "",
		"EMPTY_TAB_COMMENT":  "",
		"LITERAL_HASH":       "#not-a-comment",
		"ESCAPED":            "a\"b\\c$d\ne",
		"UNCLOSED_DQ":        "\"still-here",
		"UNCLOSED_SQ":        "'also-here",
	}
	for k, want := range checks {
		if got := parsed[k]; got != want {
			t.Errorf("parsed[%q] = %q, want %q", k, got, want)
		}
	}

	// Process env explicitly exported as empty string must take precedence over .env.
	t.Setenv("OVERRIDE_EMPTY", "")
	cfgPath := filepath.Join(dir, "rollpin.yaml")
	yamlData := `
server:
  api_token: "${OVERRIDE_EMPTY:-fallback-tok}"
projects:
  - name: app
    path: ./app
`
	if err := os.WriteFile(cfgPath, []byte(yamlData), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.APIToken != "fallback-tok" {
		t.Fatalf("APIToken = %q, want fallback-tok (empty exported process env must override .env)", cfg.Server.APIToken)
	}

	// DisableAutoEnv must skip sibling .env.
	t.Setenv("ROLLPIN_API_TOKEN", "")
	if err := os.Unsetenv("ROLLPIN_API_TOKEN"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envPath, []byte("ROLLPIN_API_TOKEN=secret-from-sibling\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg2, err := LoadWithOptions(cfgPath, LoadOptions{DisableAutoEnv: true})
	if err != nil {
		t.Fatalf("LoadWithOptions DisableAutoEnv: %v", err)
	}
	if cfg2.Server.APIToken == "secret-from-sibling" {
		t.Fatalf("DisableAutoEnv should not load sibling .env")
	}

	// Unreadable sibling .env should be skipped silently when running as non-root.
	if os.Geteuid() != 0 {
		if err := os.Chmod(envPath, 0o000); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(envPath, 0o600)
		if _, err := Load(cfgPath); err != nil {
			t.Fatalf("Load with unreadable sibling .env should succeed, got: %v", err)
		}
	}
}

func TestDiscoverProjectsWithStatus_NilAndErrorRunningFn(t *testing.T) {
	dir := t.TempDir()
	mediaDir := filepath.Join(dir, "media-stack")
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	composeYAML := `name: media-stack
services:
  radarr4k:
    image: lscr.io/linuxserver/radarr:5.20.0-ls1
    profiles: ["4k"]
`
	if err := os.WriteFile(filepath.Join(mediaDir, "compose.yaml"), []byte(composeYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// nil runningFn: pins conservatively without error/warning.
	discNil, err := DiscoverProjectsWithStatus([]string{dir}, nil)
	if err != nil {
		t.Fatalf("DiscoverProjectsWithStatus(nil): %v", err)
	}
	if discNil.PinnedCount != 1 || len(discNil.Warnings) != 0 {
		t.Fatalf("nil runningFn: pinned=%d warnings=%v", discNil.PinnedCount, discNil.Warnings)
	}

	// Erroring runningFn: pins conservatively, records warning, and annotates comment accordingly.
	discErr, err := DiscoverProjectsWithStatus([]string{dir}, func(_ string) (map[string]bool, error) {
		return nil, errors.New("docker daemon unavailable")
	})
	if err != nil {
		t.Fatalf("DiscoverProjectsWithStatus(err): %v", err)
	}
	if discErr.PinnedCount != 1 || len(discErr.Warnings) != 1 {
		t.Fatalf("err runningFn: pinned=%d warnings=%v", discErr.PinnedCount, discErr.Warnings)
	}
	if !strings.Contains(discErr.Warnings[0], "docker daemon unavailable") {
		t.Fatalf("unexpected warning: %q", discErr.Warnings[0])
	}

	cfg := DefaultConfig()
	cfg.Projects = discErr.Projects
	rendered, err := RenderInitYAML(cfg, discErr.ProfilePins)
	if err != nil {
		t.Fatalf("RenderInitYAML: %v", err)
	}
	if !strings.Contains(string(rendered), "runtime status unavailable") {
		t.Fatalf("expected runtime status unavailable comment, got:\n%s", string(rendered))
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}
