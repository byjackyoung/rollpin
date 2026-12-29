package compose

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const realisticMediaCompose = `name: media-stack

# Shared YAML anchors must survive every image update byte-for-byte!
x-common-environment: &common-environment
  PUID: "${PUID}"
  PGID: "${PGID}"
  TZ: "${TZ}"

services:
  jellyfin:
    image: lscr.io/linuxserver/jellyfin:12.0ubu2604-ls48 # pinned for GPU transcode stability
    container_name: jellyfin
    environment:
      <<: *common-environment
      NVIDIA_VISIBLE_DEVICES: "all"
    healthcheck:
      test: ["CMD-SHELL", "curl -fsS http://127.0.0.1:8096/health"]

  gluetun:
    image: "qmcgaw/gluetun:v3.41.3"
    container_name: gluetun

  transmission:
    image: lscr.io/linuxserver/transmission:4.1.3-r0-ls359
    container_name: transmission
    network_mode: service:gluetun
    depends_on:
      gluetun:
        condition: service_healthy
`

func TestYAMLPreservation_InlineAnchorsCommentsAndQuotes(t *testing.T) {
	dir := t.TempDir()
	composePath := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(composePath, []byte(realisticMediaCompose), 0o640); err != nil {
		t.Fatal(err)
	}

	proj, err := LoadProject("", dir, "")
	if err != nil {
		t.Fatalf("LoadProject: %v", err)
	}
	if proj.Name != "media-stack" {
		t.Fatalf("proj.Name = %q, want media-stack", proj.Name)
	}
	if len(proj.Services) != 3 {
		t.Fatalf("got %d services, want 3", len(proj.Services))
	}

	// Update jellyfin (has inline comment) and verify anchors, blank lines, quotes, and comments stay verbatim.
	patch, err := PlanImageUpdate(proj, "jellyfin", "lscr.io/linuxserver/jellyfin:12.0ubu2604-ls52", "12.0ubu2604-ls52")
	if err != nil {
		t.Fatalf("PlanImageUpdate: %v", err)
	}
	if err := ApplyPatch(patch); err != nil {
		t.Fatalf("ApplyPatch: %v", err)
	}

	updated, err := os.ReadFile(composePath)
	if err != nil {
		t.Fatal(err)
	}
	expected := strings.Replace(realisticMediaCompose,
		"lscr.io/linuxserver/jellyfin:12.0ubu2604-ls48",
		"lscr.io/linuxserver/jellyfin:12.0ubu2604-ls52",
		1,
	)
	if string(updated) != expected {
		t.Fatalf("compose file modified unexpectedly!\ngot:\n%s\nwant:\n%s", string(updated), expected)
	}

	// Verify file permissions preserved (0640).
	st, err := os.Stat(composePath)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o640 {
		t.Fatalf("file mode = %o, want 0640", st.Mode().Perm())
	}

	// Verify unified diff mentions only the one changed line.
	if !strings.Contains(patch.Files[0].UnifiedDiff, "-    image: lscr.io/linuxserver/jellyfin:12.0ubu2604-ls48") ||
		!strings.Contains(patch.Files[0].UnifiedDiff, "+    image: lscr.io/linuxserver/jellyfin:12.0ubu2604-ls52") {
		t.Fatalf("unexpected diff:\n%s", patch.Files[0].UnifiedDiff)
	}

	// RestorePatch must bring back the exact original bytes.
	if err := RestorePatch(patch); err != nil {
		t.Fatalf("RestorePatch: %v", err)
	}
	restored, err := os.ReadFile(composePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != realisticMediaCompose {
		t.Fatalf("restored content does not match original byte-for-byte")
	}
}

const authentikCompose = `services:
  postgresql:
    image: docker.io/library/postgres:16.16-alpine
    restart: unless-stopped
  server:
    image: ${AUTHENTIK_IMAGE:-ghcr.io/goauthentik/server}:${AUTHENTIK_TAG:-2026.11.0}
    command: server
  worker:
    image: ${AUTHENTIK_IMAGE:-ghcr.io/goauthentik/server}:${AUTHENTIK_TAG:-2026.11.0}
    command: worker
`

func TestComposeVarDefaultAndCoupledServices(t *testing.T) {
	dir := t.TempDir()
	composePath := filepath.Join(dir, "compose.yml")
	if err := os.WriteFile(composePath, []byte(authentikCompose), 0o644); err != nil {
		t.Fatal(err)
	}

	proj, err := LoadProject("authentik", dir, "")
	if err != nil {
		t.Fatalf("LoadProject: %v", err)
	}

	srv, ok := proj.ServiceByName("server")
	if !ok {
		t.Fatal("server not found")
	}
	if srv.ResolvedImage != "ghcr.io/goauthentik/server:2026.11.0" {
		t.Fatalf("ResolvedImage = %q", srv.ResolvedImage)
	}

	patch, err := PlanImageUpdate(proj, "server", "ghcr.io/goauthentik/server:2026.11.2", "2026.11.2")
	if err != nil {
		t.Fatalf("PlanImageUpdate: %v", err)
	}
	if len(patch.AffectedServices) != 2 {
		t.Fatalf("AffectedServices = %v, want [server worker]", patch.AffectedServices)
	}
	if err := ApplyPatch(patch); err != nil {
		t.Fatal(err)
	}

	gotBytes, _ := os.ReadFile(composePath)
	got := string(gotBytes)
	if strings.Count(got, "${AUTHENTIK_TAG:-2026.11.2}") != 2 {
		t.Fatalf("expected both server and worker defaults updated:\n%s", got)
	}
}

func TestDotEnvPinnedVariablePreservation(t *testing.T) {
	dir := t.TempDir()
	composePath := filepath.Join(dir, "compose.yml")
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(composePath, []byte(authentikCompose), 0o644); err != nil {
		t.Fatal(err)
	}
	envContent := "# Authentik runtime settings\nAUTHENTIK_TAG=2026.11.0 # current prod pin\nPG_PASS=supersecret\n"
	if err := os.WriteFile(envPath, []byte(envContent), 0o600); err != nil {
		t.Fatal(err)
	}

	proj, err := LoadProject("authentik", dir, "")
	if err != nil {
		t.Fatal(err)
	}
	patch, err := PlanImageUpdate(proj, "server", "ghcr.io/goauthentik/server:2026.11.2", "2026.11.2")
	if err != nil {
		t.Fatal(err)
	}
	if patch.Files[0].Path != envPath {
		t.Fatalf("expected patch on .env, got %s", patch.Files[0].Path)
	}
	if err := ApplyPatch(patch); err != nil {
		t.Fatal(err)
	}

	gotEnv, _ := os.ReadFile(envPath)
	wantEnv := "# Authentik runtime settings\nAUTHENTIK_TAG=2026.11.2 # current prod pin\nPG_PASS=supersecret\n"
	if string(gotEnv) != wantEnv {
		t.Fatalf("env mismatch:\ngot:\n%s\nwant:\n%s", string(gotEnv), wantEnv)
	}
}

func TestLoadProject_ParsesProfiles(t *testing.T) {
	dir := t.TempDir()
	composeYAML := `name: media-stack
x-4k-profiles: &fourk
  - 4k
  - optional
x-single-profile: &p1 "gpu"

services:
  radarr:
    image: lscr.io/linuxserver/radarr:5.20.0-ls1
  radarr4k:
    image: lscr.io/linuxserver/radarr:5.20.0-ls1
    profiles: ["4k"]
  sonarr4k:
    image: lscr.io/linuxserver/sonarr:4.0.14-ls275
    profiles: *fourk
  scalar_prof:
    image: alpine:3.21
    profiles: 4k
  empty_prof:
    image: alpine:3.21
    profiles: []
  alias_item:
    image: alpine:3.21
    profiles: [*p1]
`
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(composeYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	proj, err := LoadProject("", dir, "")
	if err != nil {
		t.Fatalf("LoadProject: %v", err)
	}

	radarr, ok := proj.ServiceByName("radarr")
	if !ok || len(radarr.Profiles) != 0 {
		t.Fatalf("radarr profiles = %v, want empty", radarr.Profiles)
	}
	radarr4k, ok := proj.ServiceByName("radarr4k")
	if !ok || len(radarr4k.Profiles) != 1 || radarr4k.Profiles[0] != "4k" {
		t.Fatalf("radarr4k profiles = %v, want [4k]", radarr4k.Profiles)
	}
	sonarr4k, ok := proj.ServiceByName("sonarr4k")
	if !ok || len(sonarr4k.Profiles) != 2 || sonarr4k.Profiles[0] != "4k" || sonarr4k.Profiles[1] != "optional" {
		t.Fatalf("sonarr4k profiles = %v, want [4k optional]", sonarr4k.Profiles)
	}
	scalarProf, ok := proj.ServiceByName("scalar_prof")
	if !ok || len(scalarProf.Profiles) != 1 || scalarProf.Profiles[0] != "4k" {
		t.Fatalf("scalar_prof profiles = %v, want [4k]", scalarProf.Profiles)
	}
	emptyProf, ok := proj.ServiceByName("empty_prof")
	if !ok || len(emptyProf.Profiles) != 0 {
		t.Fatalf("empty_prof profiles = %v, want empty", emptyProf.Profiles)
	}
	aliasItem, ok := proj.ServiceByName("alias_item")
	if !ok || len(aliasItem.Profiles) != 1 || aliasItem.Profiles[0] != "gpu" {
		t.Fatalf("alias_item profiles = %v, want [gpu]", aliasItem.Profiles)
	}
}
