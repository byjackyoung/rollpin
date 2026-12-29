package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/byjackyoung/rollpin/internal/config"
	"github.com/byjackyoung/rollpin/internal/rollout"
	"github.com/byjackyoung/rollpin/internal/scanner"
	"github.com/byjackyoung/rollpin/internal/version"
)

// Notifier delivers update alerts and rollout/rollback outcome reports.
type Notifier interface {
	NotifyUpdates(ctx context.Context, updates []scanner.ServiceStatus) error
	NotifyRollout(ctx context.Context, rec *rollout.Record) error
}

// Dispatcher fans notifications out to configured Discord and generic webhooks.
type Dispatcher struct {
	cfg        config.NotificationConfig
	httpClient *http.Client
}

// NewDispatcher creates a webhook notification dispatcher.
func NewDispatcher(cfg config.NotificationConfig) *Dispatcher {
	return &Dispatcher{
		cfg:        cfg,
		httpClient: &http.Client{Timeout: 12 * time.Second},
	}
}

func boolDefaultTrue(b *bool) bool {
	if b == nil {
		return true
	}
	return *b
}

// NotifyUpdates sends a summary of newly discovered container updates.
func (d *Dispatcher) NotifyUpdates(ctx context.Context, updates []scanner.ServiceStatus) error {
	if len(updates) == 0 || !boolDefaultTrue(d.cfg.OnScan) {
		return nil
	}

	var errs []string
	if d.cfg.Discord != nil && d.cfg.Discord.WebhookURL != "" {
		if err := d.sendDiscordUpdates(ctx, updates); err != nil {
			errs = append(errs, "discord: "+err.Error())
		}
	}
	if d.cfg.GenericWebhook != nil && d.cfg.GenericWebhook.URL != "" {
		if err := d.sendGeneric(ctx, "updates_available", updates); err != nil {
			errs = append(errs, "webhook: "+err.Error())
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

// NotifyRollout sends an outcome notification for a completed rollout or rollback.
func (d *Dispatcher) NotifyRollout(ctx context.Context, rec *rollout.Record) error {
	if rec == nil || rec.Outcome == rollout.OutcomeDryRun {
		return nil
	}
	isRollback := rec.Outcome == rollout.OutcomeRolledBack || rec.Outcome == rollout.OutcomeFailed
	if isRollback && !boolDefaultTrue(d.cfg.OnRollback) {
		return nil
	}
	if !isRollback && !boolDefaultTrue(d.cfg.OnRollout) {
		return nil
	}

	var errs []string
	if d.cfg.Discord != nil && d.cfg.Discord.WebhookURL != "" {
		if err := d.sendDiscordRollout(ctx, rec); err != nil {
			errs = append(errs, "discord: "+err.Error())
		}
	}
	if d.cfg.GenericWebhook != nil && d.cfg.GenericWebhook.URL != "" {
		event := "rollout_" + string(rec.Outcome)
		if err := d.sendGeneric(ctx, event, rec); err != nil {
			errs = append(errs, "webhook: "+err.Error())
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

type discordPayload struct {
	Username string         `json:"username,omitempty"`
	Embeds   []discordEmbed `json:"embeds"`
}

type discordEmbed struct {
	Title       string              `json:"title"`
	Description string              `json:"description,omitempty"`
	Color       int                 `json:"color"`
	Fields      []discordEmbedField `json:"fields,omitempty"`
	Timestamp   string              `json:"timestamp,omitempty"`
	Footer      *discordFooter      `json:"footer,omitempty"`
}

type discordEmbedField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

type discordFooter struct {
	Text string `json:"text"`
}

func (d *Dispatcher) sendDiscordUpdates(ctx context.Context, updates []scanner.ServiceStatus) error {
	maxSev := version.SeverityPatch
	fields := make([]discordEmbedField, 0, len(updates))

	for i, u := range updates {
		if i >= 12 {
			fields = append(fields, discordEmbedField{
				Name:  "Additional Updates",
				Value: fmt.Sprintf("+%d more services have updates available.", len(updates)-12),
			})
			break
		}
		if u.Severity.Rank() > maxSev.Rank() {
			maxSev = u.Severity
		}
		var flags []string
		flags = append(flags, strings.ToUpper(string(u.Severity)))
		if u.Changelog != nil && u.Changelog.HasSecurityFix {
			if len(u.Changelog.SecurityAdvisories) > 0 {
				flags = append(flags, "SECURITY: "+strings.Join(u.Changelog.SecurityAdvisories, ", "))
			} else {
				flags = append(flags, "SECURITY FIX")
			}
		}
		if u.Changelog != nil && u.Changelog.HasBreakingChanges {
			flags = append(flags, "BREAKING")
		}
		val := fmt.Sprintf("`%s` → `%s` (%s)", u.CurrentTag, u.CandidateTag, strings.Join(flags, " • "))
		if u.Changelog != nil && u.Changelog.CompareURL != "" {
			val += fmt.Sprintf("\n[Compare releases](%s)", u.Changelog.CompareURL)
		}
		fields = append(fields, discordEmbedField{
			Name:  u.ID,
			Value: val,
		})
	}

	color := 0x3B82F6 // blue (patch)
	switch maxSev {
	case version.SeverityMinor:
		color = 0xF59E0B // amber
	case version.SeverityMajor:
		color = 0xEF4444 // red
	}

	username := d.cfg.Discord.Username
	if username == "" {
		username = "rollpin"
	}

	payload := discordPayload{
		Username: username,
		Embeds: []discordEmbed{
			{
				Title:       fmt.Sprintf("Container Updates Available (%d)", len(updates)),
				Description: "Pinned Compose services with newer upstream releases:",
				Color:       color,
				Fields:      fields,
				Timestamp:   time.Now().UTC().Format(time.RFC3339),
				Footer:      &discordFooter{Text: "rollpin • safe pinned-container manager"},
			},
		},
	}
	return d.postJSON(ctx, d.cfg.Discord.WebhookURL, payload, nil)
}

func (d *Dispatcher) sendDiscordRollout(ctx context.Context, rec *rollout.Record) error {
	color := 0x10B981 // emerald green
	title := fmt.Sprintf("Rollout Succeeded: %s/%s", rec.Project, rec.Service)
	switch rec.Outcome {
	case rollout.OutcomeRolledBack:
		color = 0xEF4444 // red
		title = fmt.Sprintf("Auto-Rollback Triggered: %s/%s", rec.Project, rec.Service)
	case rollout.OutcomeFailed:
		color = 0x991B1B // dark red
		title = fmt.Sprintf("Rollout Failed: %s/%s", rec.Project, rec.Service)
	case rollout.OutcomeAborted:
		color = 0xF59E0B // amber
		title = fmt.Sprintf("Rollout Aborted: %s/%s", rec.Project, rec.Service)
	}

	fields := []discordEmbedField{
		{Name: "Upgrade", Value: fmt.Sprintf("`%s`\n→ `%s`", rec.FromImage, rec.ToImage)},
		{Name: "Duration", Value: fmt.Sprintf("%dms", rec.DurationMs), Inline: true},
		{Name: "Triggered By", Value: rec.TriggeredBy, Inline: true},
	}
	if rec.GitCommit != "" {
		fields = append(fields, discordEmbedField{Name: "Git Commit", Value: "`" + rec.GitCommit + "`", Inline: true})
	}
	if rec.FailureReason != "" {
		fields = append(fields, discordEmbedField{Name: "Failure Reason", Value: truncate(rec.FailureReason, 900)})
	}
	if rec.Outcome == rollout.OutcomeRolledBack {
		status := "Verified healthy on previous pin"
		if !rec.RollbackVerified {
			status = "Rollback applied; manual health check recommended"
		}
		fields = append(fields, discordEmbedField{Name: "Rollback Status", Value: status})
	}
	if rec.CapturedLogs != "" {
		fields = append(fields, discordEmbedField{
			Name:  "Captured Container Logs",
			Value: "```\n" + truncate(rec.CapturedLogs, 900) + "\n```",
		})
	}

	username := d.cfg.Discord.Username
	if username == "" {
		username = "rollpin"
	}

	payload := discordPayload{
		Username: username,
		Embeds: []discordEmbed{
			{
				Title:     title,
				Color:     color,
				Fields:    fields,
				Timestamp: rec.FinishedAt.UTC().Format(time.RFC3339),
				Footer:    &discordFooter{Text: "rollpin • " + rec.ID},
			},
		},
	}
	return d.postJSON(ctx, d.cfg.Discord.WebhookURL, payload, nil)
}

func (d *Dispatcher) sendGeneric(ctx context.Context, event string, data any) error {
	envelope := map[string]any{
		"event":     event,
		"timestamp": time.Now().UTC().Format(time.RFC3339),
		"payload":   data,
	}
	return d.postJSON(ctx, d.cfg.GenericWebhook.URL, envelope, d.cfg.GenericWebhook.Headers)
}

func (d *Dispatcher) postJSON(ctx context.Context, endpoint string, payload any, headers map[string]string) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "rollpin/1.0")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("webhook returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}
