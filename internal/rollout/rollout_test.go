package rollout

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/byjackyoung/rollpin/internal/config"
	"github.com/byjackyoung/rollpin/internal/docker"
)

// fakeDockerRunner simulates docker compose + container lifecycle with
// controllable failure injection for rollout/rollback testing.
type fakeDockerRunner struct {
	mu              sync.Mutex
	validateErr     error
	pullErr         error
	upCalls         [][]string
	inspectCalls    int
	failHealthAfter int // if > 0, return unhealthy on inspect call >= this (before rollback)
	crashLoopAtCall int // if > 0, bump RestartCount on this inspect call (simulates stability window failure)
	logsText        string
	currentImage    string
	rolledBack      bool
}

func (f *fakeDockerRunner) ValidateCompose(_ context.Context, _ string) error {
	return f.validateErr
}

func (f *fakeDockerRunner) Pull(_ context.Context, _ string, _ ...string) error {
	return f.pullErr
}

func (f *fakeDockerRunner) Up(_ context.Context, composeFile string, services ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.upCalls = append(f.upCalls, append([]string(nil), services...))
	data, _ := os.ReadFile(composeFile)
	// Detect whether we rolled back to the original version.
	if strings.Contains(string(data), "v0.107.80") {
		f.rolledBack = true
		f.currentImage = "adguard/adguardhome:v0.107.80"
	} else {
		f.currentImage = "adguard/adguardhome:v0.107.81"
	}
	return nil
}

func (f *fakeDockerRunner) InspectService(_ context.Context, _ string, service string) (*docker.ContainerState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inspectCalls++

	// Before Up() is called, return old container state.
	if len(f.upCalls) == 0 {
		return &docker.ContainerState{
			ID:          "cid-old",
			Name:        service,
			Image:       "adguard/adguardhome:v0.107.80",
			ImageDigest: "sha256:oldoldold",
			Status:      "running",
			Health:      "healthy",
		}, nil
	}

	// After rollback Up(), container is back and healthy.
	if f.rolledBack {
		return &docker.ContainerState{
			ID:          "cid-restored",
			Name:        service,
			Image:       "adguard/adguardhome:v0.107.80",
			ImageDigest: "sha256:oldoldold",
			Status:      "running",
			Health:      "healthy",
		}, nil
	}

	// Simulated post-upgrade unhealthy container.
	if f.failHealthAfter > 0 && f.inspectCalls >= f.failHealthAfter {
		return &docker.ContainerState{
			ID:          "cid-new-bad",
			Name:        service,
			Image:       "adguard/adguardhome:v0.107.81",
			ImageDigest: "sha256:newnewnew",
			Status:      "running",
			Health:      "unhealthy",
		}, nil
	}

	// Simulated delayed crash-loop during stability window.
	restarts := 0
	if f.crashLoopAtCall > 0 && f.inspectCalls >= f.crashLoopAtCall {
		restarts = 2
	}

	return &docker.ContainerState{
		ID:           "cid-new",
		Name:         service,
		Image:        "adguard/adguardhome:v0.107.81",
		ImageDigest:  "sha256:newnewnew",
		Status:       "running",
		Health:       "healthy",
		RestartCount: restarts,
	}, nil
}

func (f *fakeDockerRunner) Logs(_ context.Context, _ string, _ int) (string, error) {
	return f.logsText, nil
}

type fakeHookRunner struct {
	err    error
	output string
	called bool
}

func (h *fakeHookRunner) Run(_ context.Context, _ string, _ time.Duration, _ map[string]string) (string, error) {
	h.called = true
	return h.output, h.err
}

type fakeGitManager struct {
	commitSHA string
	called    bool
}

func (g *fakeGitManager) CommitRollout(_ context.Context, _ []string, _, _, _, _, _ string) (string, error) {
	g.called = true
	return g.commitSHA, nil
}

const sampleAdguardCompose = `name: adguard

# Keep this comment verbatim
services:
  adguardhome:
    image: adguard/adguardhome:v0.107.80
    container_name: adguardhome
    restart: unless-stopped
`

func setupRolloutFixture(t *testing.T, extraChecks ...config.SmokeCheckConfig) (*config.Config, string) {
	t.Helper()
	dir := t.TempDir()
	projDir := filepath.Join(dir, "adguard")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	composePath := filepath.Join(projDir, "compose.yaml")
	if err := os.WriteFile(composePath, []byte(sampleAdguardCompose), 0o644); err != nil {
		t.Fatal(err)
	}

	abort := true
	cfg := config.DefaultConfig()
	cfg.Defaults.BackupHook = &config.HookConfig{
		Command:        "echo backup-ok",
		Timeout:        config.Duration{Duration: 5 * time.Second},
		AbortOnFailure: &abort,
	}
	cfg.Defaults.Health = config.HealthConfig{
		WaitTimeout:     config.Duration{Duration: 2 * time.Second},
		PollInterval:    config.Duration{Duration: 10 * time.Millisecond},
		StabilityWindow: config.Duration{Duration: 40 * time.Millisecond},
		Checks:          extraChecks,
	}
	cfg.Projects = []config.ProjectConfig{
		{Name: "adguard", Path: projDir},
	}
	return cfg, composePath
}

func TestRolloutEngine_SuccessAndGitCommit(t *testing.T) {
	cfg, composePath := setupRolloutFixture(t)
	dk := &fakeDockerRunner{}
	hk := &fakeHookRunner{output: "backup snapshot created"}
	gm := &fakeGitManager{commitSHA: "abc1234"}

	eng := NewEngine(cfg, dk, hk, gm)
	rec, err := eng.Execute(context.Background(), Request{
		Project:     "adguard",
		Service:     "adguardhome",
		TargetTag:   "v0.107.81",
		TriggeredBy: "cli",
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if rec.Outcome != OutcomeSucceeded {
		t.Fatalf("Outcome = %q, want succeeded", rec.Outcome)
	}
	if !hk.called || !gm.called || rec.GitCommit != "abc1234" {
		t.Fatalf("expected backup + git commit called: hook=%v git=%v sha=%q", hk.called, gm.called, rec.GitCommit)
	}
	if rec.PreviousDigest != "sha256:oldoldold" || rec.NewDigest != "sha256:newnewnew" {
		t.Fatalf("digests mismatch: prev=%q new=%q", rec.PreviousDigest, rec.NewDigest)
	}
	updated, _ := os.ReadFile(composePath)
	if !strings.Contains(string(updated), "adguard/adguardhome:v0.107.81") || !strings.Contains(string(updated), "# Keep this comment verbatim") {
		t.Fatalf("unexpected compose content:\n%s", string(updated))
	}
}

func TestRolloutEngine_BackupFailureAbortsBeforeMutation(t *testing.T) {
	cfg, composePath := setupRolloutFixture(t)
	dk := &fakeDockerRunner{}
	hk := &fakeHookRunner{err: errors.New("disk full"), output: "no space left"}

	eng := NewEngine(cfg, dk, hk, nil)
	rec, err := eng.Execute(context.Background(), Request{
		Project:   "adguard",
		Service:   "adguardhome",
		TargetTag: "v0.107.81",
	})
	if err == nil || rec.Outcome != OutcomeAborted {
		t.Fatalf("expected aborted rollout, got outcome=%q err=%v", rec.Outcome, err)
	}
	if len(dk.upCalls) != 0 {
		t.Fatalf("docker up must not run when backup fails")
	}
	after, _ := os.ReadFile(composePath)
	if string(after) != sampleAdguardCompose {
		t.Fatalf("compose file should remain untouched on backup abort")
	}
}

func TestRolloutEngine_ComposeValidateFailureRestoresVerbatim(t *testing.T) {
	cfg, composePath := setupRolloutFixture(t)
	dk := &fakeDockerRunner{validateErr: errors.New("invalid compose syntax")}
	hk := &fakeHookRunner{}

	eng := NewEngine(cfg, dk, hk, nil)
	rec, err := eng.Execute(context.Background(), Request{
		Project:   "adguard",
		Service:   "adguardhome",
		TargetTag: "v0.107.81",
	})
	if err == nil || rec.Outcome != OutcomeAborted {
		t.Fatalf("expected aborted rollout on validate failure, got %q err=%v", rec.Outcome, err)
	}
	after, _ := os.ReadFile(composePath)
	if string(after) != sampleAdguardCompose {
		t.Fatalf("compose file was not restored verbatim after validate failure")
	}
}

func TestRolloutEngine_UnhealthyTriggersAutoRollbackAndLogCapture(t *testing.T) {
	cfg, composePath := setupRolloutFixture(t)
	dk := &fakeDockerRunner{
		failHealthAfter: 2,
		logsText:        "FATAL: config schema mismatch in v0.107.81",
	}
	hk := &fakeHookRunner{}
	gm := &fakeGitManager{commitSHA: "should-not-commit"}

	eng := NewEngine(cfg, dk, hk, gm)
	rec, err := eng.Execute(context.Background(), Request{
		Project:   "adguard",
		Service:   "adguardhome",
		TargetTag: "v0.107.81",
	})
	if err == nil {
		t.Fatal("expected error from unhealthy container")
	}
	if rec.Outcome != OutcomeRolledBack {
		t.Fatalf("Outcome = %q, want rolled_back", rec.Outcome)
	}
	if !rec.RollbackVerified {
		t.Fatalf("expected RollbackVerified=true")
	}
	if !strings.Contains(rec.CapturedLogs, "FATAL: config schema mismatch") {
		t.Fatalf("expected captured logs, got %q", rec.CapturedLogs)
	}
	if gm.called {
		t.Fatalf("git commit must NOT run on rollback")
	}
	if len(dk.upCalls) != 2 {
		t.Fatalf("expected 2 docker up calls (upgrade + rollback), got %d", len(dk.upCalls))
	}
	after, _ := os.ReadFile(composePath)
	if string(after) != sampleAdguardCompose {
		t.Fatalf("compose file was not restored byte-for-byte after rollback!")
	}
}

func TestRolloutEngine_StabilityWindowCrashLoopAutoRollback(t *testing.T) {
	cfg, composePath := setupRolloutFixture(t)
	// Call 1 = pre-upgrade inspect, Call 2 = initial healthcheck (passes!), Call 3 = stability poll (restarts=2 -> FAIL!)
	dk := &fakeDockerRunner{
		crashLoopAtCall: 3,
		logsText:        "panic: runtime error during background sync",
	}
	eng := NewEngine(cfg, dk, &fakeHookRunner{}, nil)
	rec, err := eng.Execute(context.Background(), Request{
		Project:   "adguard",
		Service:   "adguardhome",
		TargetTag: "v0.107.81",
	})
	if err == nil || rec.Outcome != OutcomeRolledBack {
		t.Fatalf("expected auto-rollback on stability crash-loop, got outcome=%q err=%v", rec.Outcome, err)
	}
	if !strings.Contains(rec.FailureReason, "restarted during stability window") {
		t.Fatalf("unexpected failure reason: %q", rec.FailureReason)
	}
	after, _ := os.ReadFile(composePath)
	if string(after) != sampleAdguardCompose {
		t.Fatalf("compose file not restored after crash-loop rollback")
	}
}

func TestRolloutEngine_SmokeCheckFailureAutoRollback(t *testing.T) {
	badHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer badHTTP.Close()

	cfg, composePath := setupRolloutFixture(t, config.SmokeCheckConfig{
		Name:           "admin-ui",
		Type:           "http",
		URL:            badHTTP.URL,
		ExpectedStatus: 200,
		Timeout:        config.Duration{Duration: 2 * time.Second},
	})
	dk := &fakeDockerRunner{logsText: "http 500 upstream failure"}
	eng := NewEngine(cfg, dk, &fakeHookRunner{}, nil)

	rec, err := eng.Execute(context.Background(), Request{
		Project:   "adguard",
		Service:   "adguardhome",
		TargetTag: "v0.107.81",
	})
	if err == nil || rec.Outcome != OutcomeRolledBack {
		t.Fatalf("expected auto-rollback on HTTP smoke check failure, got outcome=%q err=%v", rec.Outcome, err)
	}
	after, _ := os.ReadFile(composePath)
	if string(after) != sampleAdguardCompose {
		t.Fatalf("compose file not restored after smoke check rollback")
	}
}

func TestRolloutEngine_ShellHookExpandsRuntimeVarsAfterConfigLoad(t *testing.T) {
	dir := t.TempDir()
	projDir := filepath.Join(dir, "adguard")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	composePath := filepath.Join(projDir, "compose.yaml")
	if err := os.WriteFile(composePath, []byte(sampleAdguardCompose), 0o644); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(dir, "rollpin.yaml")
	cfgYAML := `
defaults:
  policy: notify
  backup_hook:
    command: 'printf "%s|%s|%s|%s" "${ROLLPIN_PROJECT:-fallback}" "${ROLLPIN_SERVICE}" "${ROLLPIN_FROM_IMAGE}" "${ROLLPIN_TO_IMAGE}"'
    timeout: 5s
    abort_on_failure: true
  health:
    wait_timeout: 2s
    poll_interval: 10ms
    stability_window: 30ms
projects:
  - name: adguard
    path: ./adguard
`
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}

	dk := &fakeDockerRunner{}
	eng := NewEngine(cfg, dk, ShellHookRunner{}, nil)
	rec, err := eng.Execute(context.Background(), Request{
		Project:     "adguard",
		Service:     "adguardhome",
		TargetTag:   "v0.107.81",
		TriggeredBy: "test",
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if rec.Outcome != OutcomeSucceeded {
		t.Fatalf("Outcome = %q, want succeeded", rec.Outcome)
	}
	want := "adguard|adguardhome|adguard/adguardhome:v0.107.80|adguard/adguardhome:v0.107.81"
	if rec.BackupOutput != want {
		t.Fatalf("BackupOutput = %q, want %q", rec.BackupOutput, want)
	}
}
