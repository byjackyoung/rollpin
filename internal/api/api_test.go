package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/byjackyoung/rollpin/internal/config"
	"github.com/byjackyoung/rollpin/internal/docker"
	"github.com/byjackyoung/rollpin/internal/metrics"
	"github.com/byjackyoung/rollpin/internal/rollout"
	"github.com/byjackyoung/rollpin/internal/scanner"
	"github.com/byjackyoung/rollpin/internal/state"
	"github.com/byjackyoung/rollpin/internal/version"
)

type apiMockRegistry struct{}

func (apiMockRegistry) ListTags(_ context.Context, _ version.ImageRef) ([]string, error) {
	return []string{"v0.107.80", "v0.107.81"}, nil
}
func (apiMockRegistry) ResolveDigest(_ context.Context, _ version.ImageRef, _ string) (string, error) {
	return "sha256:aaaabbbbccccddddeeeeffff0000111122223333444455556666777788889999", nil
}
func (apiMockRegistry) ImageLabels(_ context.Context, _ version.ImageRef, _ string) (map[string]string, error) {
	return nil, nil
}

type apiMockDocker struct{}

func (apiMockDocker) ValidateCompose(_ context.Context, _ string) error { return nil }
func (apiMockDocker) Pull(_ context.Context, _ string, _ ...string) error { return nil }
func (apiMockDocker) Up(_ context.Context, _ string, _ ...string) error { return nil }
func (apiMockDocker) InspectService(_ context.Context, _ string, svc string) (*docker.ContainerState, error) {
	return &docker.ContainerState{ID: "cid", Name: svc, Status: "running", Health: "healthy", ImageDigest: "sha256:abc"}, nil
}
func (apiMockDocker) Logs(_ context.Context, _ string, _ int) (string, error) { return "", nil }

func TestAPI_AuthMetricsScanDiffAndRollout(t *testing.T) {
	dir := t.TempDir()
	projDir := filepath.Join(dir, "adguard")
	_ = os.MkdirAll(projDir, 0o755)
	_ = os.WriteFile(filepath.Join(projDir, "compose.yaml"), []byte("name: adguard\nservices:\n  adguardhome:\n    image: adguard/adguardhome:v0.107.80\n"), 0o644)

	cfg := config.DefaultConfig()
	cfg.StateFile = filepath.Join(dir, "state.json")
	cfg.Server.APIToken = "secret-token"
	cfg.Server.TrustedHeader = "X-Authentik-Username"
	cfg.Defaults.Health.StabilityWindow = config.Duration{Duration: 10 * time.Millisecond}
	cfg.Defaults.Health.PollInterval = config.Duration{Duration: 5 * time.Millisecond}
	cfg.Projects = []config.ProjectConfig{{Name: "adguard", Path: projDir}}

	store, err := state.Open(cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	sc := scanner.New(cfg, apiMockRegistry{}, nil)
	eng := rollout.NewEngine(cfg, apiMockDocker{}, nil, nil)
	mc := metrics.NewCollector()

	srv := NewServer(cfg, sc, eng, store, mc, nil, nil)
	t.Cleanup(srv.Close)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. /healthz is unauthenticated.
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("/healthz failed: status=%d err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()

	// 2. /api/v1/overview rejects unauthenticated requests when APIToken is configured.
	resp, _ = http.Get(ts.URL + "/api/v1/overview")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// 3. POST /api/v1/scan succeeds with Bearer token.
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/scan", bytes.NewBufferString(`{"changelogs":false}`))
	req.Header.Set("Authorization", "Bearer secret-token")
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/scan failed: status=%d err=%v", resp.StatusCode, err)
	}
	var scanRep scanner.Report
	_ = json.NewDecoder(resp.Body).Decode(&scanRep)
	resp.Body.Close()
	if scanRep.OutdatedCount != 1 {
		t.Fatalf("expected 1 outdated service, got %+v", scanRep)
	}

	// 4. GET /metrics exposes rollpin Prometheus gauges.
	resp, _ = http.Get(ts.URL + "/metrics")
	var mbuf bytes.Buffer
	_, _ = mbuf.ReadFrom(resp.Body)
	resp.Body.Close()
	if !strings.Contains(mbuf.String(), `rollpin_outdated_services{project="adguard",service="adguardhome",severity="patch"} 1`) {
		t.Fatalf("missing expected prometheus metric:\n%s", mbuf.String())
	}

	// 5. GET /api/v1/diff succeeds with Authentik trusted proxy header.
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/v1/diff?project=adguard&service=adguardhome&tag=v0.107.81", nil)
	req.Header.Set("X-Authentik-Username", "jack")
	resp, _ = http.DefaultClient.Do(req)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("diff status = %d, want 200", resp.StatusCode)
	}
	resp.Body.Close()

	// 6. POST /api/v1/rollout executes rollout and records history.
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/v1/rollout", bytes.NewBufferString(`{"project":"adguard","service":"adguardhome","target_tag":"v0.107.81"}`))
	req.Header.Set("X-Authentik-Username", "jack")
	resp, _ = http.DefaultClient.Do(req)
	var rec rollout.Record
	_ = json.NewDecoder(resp.Body).Decode(&rec)
	resp.Body.Close()
	if rec.Outcome != rollout.OutcomeSucceeded || rec.TriggeredBy != "ui:jack" {
		t.Fatalf("unexpected rollout record: %+v", rec)
	}
}
