package changelog

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/byjackyoung/rollpin/internal/version"
)

func TestGitHubFetcher_BreakingAndCVEExtraction(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/service/releases" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"tag_name":     "v2.0.0",
				"name":         "v2.0.0 Major Release",
				"html_url":     "https://github.com/acme/service/releases/tag/v2.0.0",
				"published_at": "2026-12-20T00:00:00Z",
				"body":         "## Breaking Changes\n- BREAKING CHANGE: legacy config v1 removed\n- Fixes CVE-2026-12345 and GHSA-abcd-efgh-ijkl",
			},
			{
				"tag_name":     "v1.5.1",
				"name":         "v1.5.1 Patch",
				"html_url":     "https://github.com/acme/service/releases/tag/v1.5.1",
				"published_at": "2026-12-10T00:00:00Z",
				"body":         "Security fix for auth bypass (CVE-2026-99999).",
			},
			{
				"tag_name":     "v1.5.0",
				"name":         "v1.5.0",
				"html_url":     "https://github.com/acme/service/releases/tag/v1.5.0",
				"published_at": "2026-12-01T00:00:00Z",
				"body":         "Baseline release",
			},
		})
	}))
	defer srv.Close()

	f := NewGitHubFetcher("")
	f.SetBaseURL(srv.URL)

	sum, err := f.Fetch(context.Background(), "acme/service", "v1.5.0", "v2.0.0")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(sum.Releases) != 2 {
		t.Fatalf("got %d releases, want 2 (v2.0.0 and v1.5.1)", len(sum.Releases))
	}
	if !sum.HasBreakingChanges || len(sum.BreakingHighlights) == 0 {
		t.Fatalf("expected breaking changes detected: %+v", sum)
	}
	if !sum.HasSecurityFix || len(sum.SecurityAdvisories) != 3 {
		t.Fatalf("expected 3 advisories, got %+v", sum.SecurityAdvisories)
	}
}

func TestDiscoverGitHubRepo(t *testing.T) {
	ref, _ := version.ParseImageRef("ghcr.io/goauthentik/server:2026.11.0")
	if got := DiscoverGitHubRepo("", ref, map[string]string{
		"org.opencontainers.image.source": "https://github.com/goauthentik/authentik.git",
	}); got != "goauthentik/authentik" {
		t.Fatalf("got %q, want goauthentik/authentik", got)
	}
	ref2, _ := version.ParseImageRef("adguard/adguardhome:v0.107.80")
	if got := DiscoverGitHubRepo("", ref2, nil); got != "AdguardTeam/AdGuardHome" {
		t.Fatalf("got %q, want AdguardTeam/AdGuardHome", got)
	}
}
