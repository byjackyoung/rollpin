package config

import (
	"os"
	"path/filepath"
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
