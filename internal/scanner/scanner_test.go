package scanner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/byjackyoung/rollpin/internal/changelog"
	"github.com/byjackyoung/rollpin/internal/config"
	"github.com/byjackyoung/rollpin/internal/version"
)

type mockRegistry struct {
	tags    map[string][]string
	digests map[string]string
}

func (m *mockRegistry) ListTags(_ context.Context, ref version.ImageRef) ([]string, error) {
	return m.tags[ref.CanonicalRepo()], nil
}

func (m *mockRegistry) ResolveDigest(_ context.Context, ref version.ImageRef, tagOrDigest string) (string, error) {
	if d, ok := m.digests[ref.CanonicalRepo()+":"+tagOrDigest]; ok {
		return d, nil
	}
	return "sha256:0000000000000000000000000000000000000000000000000000000000000000", nil
}

func (m *mockRegistry) ImageLabels(_ context.Context, _ version.ImageRef, _ string) (map[string]string, error) {
	return nil, nil
}

type mockChangelog struct{}

func (mockChangelog) Fetch(_ context.Context, repo, _, _ string) (*changelog.Summary, error) {
	return &changelog.Summary{Repo: repo, HasSecurityFix: true}, nil
}

func TestScanner_MultiProjectPoliciesAndDigestPins(t *testing.T) {
	dir := t.TempDir()
	promDir := filepath.Join(dir, "prometheus")
	mediaDir := filepath.Join(dir, "media-stack")
	_ = os.MkdirAll(promDir, 0o755)
	_ = os.MkdirAll(mediaDir, 0o755)

	_ = os.WriteFile(filepath.Join(promDir, "docker-compose.yml"), []byte(`name: prometheus
services:
  prometheus:
    image: prom/prometheus:v3.16.0
  dcgm:
    image: nvcr.io/nvidia/k8s/dcgm-exporter@sha256:613ab03c11d442fd960ff515f547e9921537454a712d08160bc8f677f89f1c35
`), 0o644)

	_ = os.WriteFile(filepath.Join(mediaDir, "compose.yaml"), []byte(`name: media-stack
services:
  bazarr:
    image: lscr.io/linuxserver/bazarr:v1.6.0-ls361
`), 0o644)

	cfg := config.DefaultConfig()
	cfg.Projects = []config.ProjectConfig{
		{Name: "prometheus", Path: promDir},
		{
			Name: "media-stack",
			Path: mediaDir,
			Services: map[string]config.ServiceOverride{
				"bazarr": {Policy: config.PolicyAutoPatch},
			},
		},
	}

	reg := &mockRegistry{
		tags: map[string][]string{
			"docker.io/prom/prometheus":  {"v3.16.0", "v3.16.1", "v4.0.0"},
			"lscr.io/linuxserver/bazarr": {"v1.6.0-ls361", "v1.6.0-ls365", "v1.7.0-ls370"},
		},
		digests: map[string]string{},
	}

	sc := New(cfg, reg, mockChangelog{})
	rep, err := sc.ScanAll(context.Background(), Options{FetchChangelogs: true})
	if err != nil {
		t.Fatalf("ScanAll: %v", err)
	}
	if rep.TotalServices != 3 || rep.OutdatedCount != 2 || rep.ErrorCount != 0 {
		t.Fatalf("unexpected counts: %+v", rep)
	}

	byID := map[string]ServiceStatus{}
	for _, s := range rep.Services {
		byID[s.ID] = s
	}

	prom := byID["prometheus/prometheus"]
	if prom.CandidateTag != "v4.0.0" || prom.Severity != version.SeverityMajor || prom.AutoApplyEligible {
		t.Fatalf("unexpected prometheus status: %+v", prom)
	}
	if prom.Changelog == nil || !prom.Changelog.HasSecurityFix {
		t.Fatalf("expected changelog populated on prometheus")
	}

	dcgm := byID["prometheus/dcgm"]
	if !dcgm.IsDigestOnly || dcgm.HasUpdate || dcgm.Error != "" {
		t.Fatalf("unexpected dcgm digest-only status: %+v", dcgm)
	}

	bazarr := byID["media-stack/bazarr"]
	if !bazarr.AutoApplyEligible || bazarr.AutoApplyTag != "v1.6.0-ls365" || bazarr.CandidateTag != "v1.7.0-ls370" {
		t.Fatalf("unexpected bazarr auto-patch status: %+v", bazarr)
	}
}

func TestScanner_SurfacesComposeProfiles(t *testing.T) {
	dir := t.TempDir()
	mediaDir := filepath.Join(dir, "media-stack")
	_ = os.MkdirAll(mediaDir, 0o755)
	_ = os.WriteFile(filepath.Join(mediaDir, "compose.yaml"), []byte(`name: media-stack
services:
  radarr4k:
    image: lscr.io/linuxserver/radarr:5.20.0-ls1
    profiles: ["4k"]
`), 0o644)

	cfg := config.DefaultConfig()
	cfg.Projects = []config.ProjectConfig{
		{
			Name: "media-stack",
			Path: mediaDir,
			Services: map[string]config.ServiceOverride{
				"radarr4k": {Policy: config.PolicyPin},
			},
		},
	}

	sc := New(cfg, &mockRegistry{}, nil)
	rep, err := sc.ScanAll(context.Background(), Options{FetchChangelogs: false})
	if err != nil {
		t.Fatalf("ScanAll: %v", err)
	}
	if len(rep.Services) != 1 {
		t.Fatalf("got %d services, want 1", len(rep.Services))
	}
	svc := rep.Services[0]
	if svc.Policy != config.PolicyPin {
		t.Fatalf("policy = %q, want pin", svc.Policy)
	}
	if len(svc.Profiles) != 1 || svc.Profiles[0] != "4k" {
		t.Fatalf("profiles = %v, want [4k]", svc.Profiles)
	}
}
