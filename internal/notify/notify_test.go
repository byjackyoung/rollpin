package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/byjackyoung/rollpin/internal/changelog"
	"github.com/byjackyoung/rollpin/internal/config"
	"github.com/byjackyoung/rollpin/internal/rollout"
	"github.com/byjackyoung/rollpin/internal/scanner"
	"github.com/byjackyoung/rollpin/internal/version"
)

func TestDispatcher_DiscordAndGenericWebhook(t *testing.T) {
	var discordBody string
	discordSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		raw, _ := json.Marshal(payload)
		discordBody = string(raw)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer discordSrv.Close()

	var genericEvent string
	genericSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		genericEvent, _ = payload["event"].(string)
		w.WriteHeader(http.StatusOK)
	}))
	defer genericSrv.Close()

	d := NewDispatcher(config.NotificationConfig{
		Discord:        &config.DiscordConfig{WebhookURL: discordSrv.URL},
		GenericWebhook: &config.GenericWebhookConfig{URL: genericSrv.URL},
	})

	err := d.NotifyUpdates(context.Background(), []scanner.ServiceStatus{
		{
			ID:           "adguard/adguardhome",
			CurrentTag:   "v0.107.80",
			CandidateTag: "v0.107.81",
			Severity:     version.SeverityPatch,
			Changelog: &changelog.Summary{
				HasSecurityFix:     true,
				SecurityAdvisories: []string{"CVE-2026-1234"},
			},
		},
	})
	if err != nil {
		t.Fatalf("NotifyUpdates: %v", err)
	}
	if !strings.Contains(discordBody, "CVE-2026-1234") || genericEvent != "updates_available" {
		t.Fatalf("unexpected payloads: discord=%s generic=%s", discordBody, genericEvent)
	}

	err = d.NotifyRollout(context.Background(), &rollout.Record{
		ID:               "rp-123",
		Project:          "adguard",
		Service:          "adguardhome",
		FromImage:        "adguard/adguardhome:v0.107.80",
		ToImage:          "adguard/adguardhome:v0.107.81",
		Outcome:          rollout.OutcomeRolledBack,
		FailureReason:    "unhealthy after 60s",
		CapturedLogs:     "fatal config parse error",
		RollbackVerified: true,
		FinishedAt:       time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("NotifyRollout: %v", err)
	}
	if !strings.Contains(discordBody, "Auto-Rollback Triggered") || !strings.Contains(discordBody, "fatal config parse error") {
		t.Fatalf("unexpected rollback embed: %s", discordBody)
	}
	if genericEvent != "rollout_rolled_back" {
		t.Fatalf("genericEvent = %q, want rollout_rolled_back", genericEvent)
	}
}
