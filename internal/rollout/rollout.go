package rollout

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/byjackyoung/rollpin/internal/compose"
	"github.com/byjackyoung/rollpin/internal/config"
	"github.com/byjackyoung/rollpin/internal/docker"
	"github.com/byjackyoung/rollpin/internal/gitops"
	"github.com/byjackyoung/rollpin/internal/verify"
	"github.com/byjackyoung/rollpin/internal/version"
)

// Outcome describes the terminal result of a staged rollout.
type Outcome string

const (
	OutcomeSucceeded  Outcome = "succeeded"
	OutcomeRolledBack Outcome = "rolled_back"
	OutcomeAborted    Outcome = "aborted"
	OutcomeFailed     Outcome = "failed"
	OutcomeDryRun     Outcome = "dry_run"
)

// HookRunner executes shell hooks (e.g. pre-upgrade backup script).
type HookRunner interface {
	Run(ctx context.Context, command string, timeout time.Duration, env map[string]string) (string, error)
}

// ShellHookRunner runs hook commands via `sh -c`.
type ShellHookRunner struct{}

func (ShellHookRunner) Run(ctx context.Context, command string, timeout time.Duration, env map[string]string) (string, error) {
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	hctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(hctx, "sh", "-c", command)
	cmd.Env = append(cmd.Environ(), formatEnv(env)...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return strings.TrimSpace(out.String()), err
}

func formatEnv(m map[string]string) []string {
	res := make([]string, 0, len(m))
	for k, v := range m {
		res = append(res, k+"="+v)
	}
	return res
}

// Request specifies a targeted container upgrade rollout.
type Request struct {
	Project     string
	Service     string
	TargetTag   string // Optional tag (e.g. "v0.107.81"); if TargetImage is empty, formatted from current ref
	TargetImage string // Optional full image reference
	DryRun      bool
	SkipBackup  bool
	TriggeredBy string // "cli", "daemon", "ui", "api"
}

// Record is the complete audit trail of a rollout or rollback execution.
type Record struct {
	ID               string               `json:"id"`
	Project          string               `json:"project"`
	Service          string               `json:"service"`
	AffectedServices []string             `json:"affected_services"`
	FromImage        string               `json:"from_image"`
	ToImage          string               `json:"to_image"`
	PreviousDigest   string               `json:"previous_digest,omitempty"`
	NewDigest        string               `json:"new_digest,omitempty"`
	Outcome          Outcome              `json:"outcome"`
	FailureReason    string               `json:"failure_reason,omitempty"`
	BackupOutput     string               `json:"backup_output,omitempty"`
	CapturedLogs     string               `json:"captured_logs,omitempty"`
	RollbackVerified bool                 `json:"rollback_verified,omitempty"`
	Checks           []verify.CheckResult `json:"checks,omitempty"`
	UnifiedDiff      string               `json:"unified_diff,omitempty"`
	GitCommit        string               `json:"git_commit,omitempty"`
	TriggeredBy      string               `json:"triggered_by"`
	StartedAt        time.Time            `json:"started_at"`
	FinishedAt       time.Time            `json:"finished_at"`
	DurationMs       int64                `json:"duration_ms"`
}

// Engine orchestrates safe staged upgrades with layered post-deploy
// verification and automatic rollback on failure.
type Engine struct {
	cfg    *config.Config
	docker docker.Runner
	hooks  HookRunner
	git    gitops.Manager

	lockMu       sync.Mutex
	projectLocks map[string]*sync.Mutex
}

// NewEngine creates a rollout Engine.
func NewEngine(cfg *config.Config, runner docker.Runner, hooks HookRunner, gitMgr gitops.Manager) *Engine {
	if hooks == nil {
		hooks = ShellHookRunner{}
	}
	return &Engine{
		cfg:          cfg,
		docker:       runner,
		hooks:        hooks,
		git:          gitMgr,
		projectLocks: make(map[string]*sync.Mutex),
	}
}

func (e *Engine) lockProject(project string) func() {
	e.lockMu.Lock()
	mu, ok := e.projectLocks[project]
	if !ok {
		mu = &sync.Mutex{}
		e.projectLocks[project] = mu
	}
	e.lockMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// Execute runs the full staged rollout pipeline for a single service (plus any
// coupled services sharing a tag variable or configured in `recreate_with`).
func (e *Engine) Execute(ctx context.Context, req Request) (*Record, error) {
	unlock := e.lockProject(req.Project)
	defer unlock()

	start := time.Now().UTC()
	rec := &Record{
		ID:          newID(),
		Project:     req.Project,
		Service:     req.Service,
		TriggeredBy: req.TriggeredBy,
		StartedAt:   start,
	}
	if rec.TriggeredBy == "" {
		rec.TriggeredBy = "manual"
	}
	finish := func(outcome Outcome, err error) (*Record, error) {
		rec.Outcome = outcome
		rec.FinishedAt = time.Now().UTC()
		rec.DurationMs = rec.FinishedAt.Sub(rec.StartedAt).Milliseconds()
		if err != nil && rec.FailureReason == "" {
			rec.FailureReason = err.Error()
		}
		return rec, err
	}

	// 1. Load project and compute surgical YAML/.env patch.
	proj, err := e.loadProject(req.Project)
	if err != nil {
		return finish(OutcomeAborted, err)
	}
	svc, ok := proj.ServiceByName(req.Service)
	if !ok {
		return finish(OutcomeAborted, fmt.Errorf("service %q not found in project %q", req.Service, req.Project))
	}
	eff := e.cfg.EffectiveFor(proj.Name, svc.Name)

	targetImage, targetTag, err := resolveTarget(svc.ResolvedImage, req.TargetImage, req.TargetTag)
	if err != nil {
		return finish(OutcomeAborted, err)
	}

	rec.FromImage = svc.ResolvedImage
	rec.ToImage = targetImage

	patch, err := compose.PlanImageUpdate(proj, svc.Name, targetImage, targetTag)
	if err != nil {
		return finish(OutcomeAborted, fmt.Errorf("plan compose update: %w", err))
	}

	// Combine services affected by shared tag var + explicitly configured recreate_with dependents.
	affected := uniqueStrings(append(append([]string(nil), patch.AffectedServices...), eff.RecreateWith...))
	rec.AffectedServices = affected
	rec.UnifiedDiff = combineDiffs(patch)

	// 2. Capture previous running container digest before mutating anything.
	if prevState, err := e.docker.InspectService(ctx, proj.ComposeFile, svc.Name); err == nil && prevState != nil {
		rec.PreviousDigest = prevState.ImageDigest
	}

	if req.DryRun {
		return finish(OutcomeDryRun, nil)
	}

	// 3. Pre-upgrade backup hook (abort cleanly before touching Compose files if it fails).
	if eff.BackupHook != nil && eff.BackupHook.Command != "" && !req.SkipBackup {
		hookEnv := map[string]string{
			"ROLLPIN_PROJECT":    proj.Name,
			"ROLLPIN_SERVICE":    svc.Name,
			"ROLLPIN_FROM_IMAGE": rec.FromImage,
			"ROLLPIN_TO_IMAGE":   rec.ToImage,
		}
		out, err := e.hooks.Run(ctx, eff.BackupHook.Command, eff.BackupHook.Timeout.Duration, hookEnv)
		rec.BackupOutput = out
		if err != nil && eff.BackupHook.ShouldAbortOnFailure() {
			return finish(OutcomeAborted, fmt.Errorf("pre-upgrade backup hook failed: %w", err))
		}
	}

	// 4. Write surgical YAML/.env patch and validate via `docker compose config --quiet`.
	if err := compose.ApplyPatch(patch); err != nil {
		return finish(OutcomeAborted, fmt.Errorf("apply compose patch: %w", err))
	}

	if err := e.docker.ValidateCompose(ctx, proj.ComposeFile); err != nil {
		_ = compose.RestorePatch(patch)
		return finish(OutcomeAborted, fmt.Errorf("compose config validation failed (reverted): %w", err))
	}

	// 5. Pull candidate image(s) BEFORE recreating running containers!
	// If pull fails (network error, nonexistent tag, auth error), restore Compose files and abort safely.
	if err := e.docker.Pull(ctx, proj.ComposeFile, patch.AffectedServices...); err != nil {
		_ = compose.RestorePatch(patch)
		return finish(OutcomeAborted, fmt.Errorf("image pull failed (reverted): %w", err))
	}

	// 6. Recreate ONLY the target service(s) and configured dependents.
	if err := e.docker.Up(ctx, proj.ComposeFile, affected...); err != nil {
		return e.performRollback(ctx, proj, patch, affected, eff, rec, fmt.Errorf("docker compose up failed: %w", err))
	}

	// 7. Layered post-deploy verification:
	//    (a) Docker running + HEALTHCHECK for each affected service
	baselineRestarts := make(map[string]int, len(affected))
	for _, sname := range affected {
		st, chkRes, err := verify.WaitForContainerHealth(
			ctx, e.docker, proj.ComposeFile, sname,
			eff.Health.WaitTimeout.Duration,
			eff.Health.PollInterval.Duration,
		)
		rec.Checks = append(rec.Checks, chkRes)
		if err != nil {
			return e.performRollback(ctx, proj, patch, affected, eff, rec, err)
		}
		if st != nil {
			baselineRestarts[sname] = st.RestartCount
			if sname == svc.Name {
				rec.NewDigest = st.ImageDigest
			}
		}
	}

	//    (b) Configured HTTP / TCP / DNS / Prometheus smoke checks
	if len(eff.Health.Checks) > 0 {
		smokeResults, err := verify.RunSmokeChecks(ctx, eff.Health.Checks)
		rec.Checks = append(rec.Checks, smokeResults...)
		if err != nil {
			return e.performRollback(ctx, proj, patch, affected, eff, rec, fmt.Errorf("smoke check failed: %w", err))
		}
	}

	//    (c) Startup stability window (catches delayed crash-loops & OOM kills)
	for _, sname := range affected {
		stabRes, err := verify.WaitStabilityWindow(
			ctx, e.docker, proj.ComposeFile, sname,
			baselineRestarts[sname],
			eff.Health.StabilityWindow.Duration,
			eff.Health.PollInterval.Duration,
		)
		rec.Checks = append(rec.Checks, stabRes)
		if err != nil {
			return e.performRollback(ctx, proj, patch, affected, eff, rec, err)
		}
	}

	// 8. Optional Git auto-commit after all checks pass.
	if e.git != nil {
		changedPaths := make([]string, 0, len(patch.Files))
		for _, f := range patch.Files {
			changedPaths = append(changedPaths, f.Path)
		}
		if sha, err := e.git.CommitRollout(ctx, changedPaths, proj.Name, svc.Name, rec.FromImage, rec.ToImage, rec.NewDigest); err == nil {
			rec.GitCommit = sha
		}
	}

	return finish(OutcomeSucceeded, nil)
}

func (e *Engine) performRollback(
	ctx context.Context,
	proj *compose.Project,
	patch *compose.PatchResult,
	affected []string,
	eff config.EffectiveServiceConfig,
	rec *Record,
	cause error,
) (*Record, error) {
	rec.FailureReason = cause.Error()

	// Capture container logs from the failing container(s) BEFORE rolling back!
	var logBuf strings.Builder
	for _, sname := range affected {
		if st, err := e.docker.InspectService(ctx, proj.ComposeFile, sname); err == nil && st != nil && st.ID != "" {
			if logs, lerr := e.docker.Logs(ctx, st.ID, eff.RollbackLogLines); lerr == nil && strings.TrimSpace(logs) != "" {
				fmt.Fprintf(&logBuf, "=== %s (%s) ===\n%s\n", sname, st.Name, strings.TrimSpace(logs))
			}
		}
	}
	rec.CapturedLogs = strings.TrimSpace(logBuf.String())

	// Restore previous Compose/.env files byte-for-byte.
	if err := compose.RestorePatch(patch); err != nil {
		rec.Outcome = OutcomeFailed
		rec.FinishedAt = time.Now().UTC()
		rec.DurationMs = rec.FinishedAt.Sub(rec.StartedAt).Milliseconds()
		return rec, fmt.Errorf("verification failed (%v) AND rollback file restore failed: %w", cause, err)
	}

	// Recreate previous pinned container(s).
	if err := e.docker.Up(ctx, proj.ComposeFile, affected...); err != nil {
		rec.Outcome = OutcomeFailed
		rec.FinishedAt = time.Now().UTC()
		rec.DurationMs = rec.FinishedAt.Sub(rec.StartedAt).Milliseconds()
		return rec, fmt.Errorf("verification failed (%v) AND rollback docker compose up failed: %w", cause, err)
	}

	// Verify the rolled-back service came back up healthy.
	allHealthy := true
	for _, sname := range affected {
		if _, _, err := verify.WaitForContainerHealth(
			ctx, e.docker, proj.ComposeFile, sname,
			eff.Health.WaitTimeout.Duration,
			eff.Health.PollInterval.Duration,
		); err != nil {
			allHealthy = false
		}
	}
	rec.RollbackVerified = allHealthy
	rec.Outcome = OutcomeRolledBack
	rec.FinishedAt = time.Now().UTC()
	rec.DurationMs = rec.FinishedAt.Sub(rec.StartedAt).Milliseconds()
	return rec, cause
}

// PreviewDiff computes the exact unified diff and affected services without modifying files.
func (e *Engine) PreviewDiff(projectName, serviceName, targetImage, targetTag string) (*compose.PatchResult, error) {
	proj, err := e.loadProject(projectName)
	if err != nil {
		return nil, err
	}
	svc, ok := proj.ServiceByName(serviceName)
	if !ok {
		return nil, fmt.Errorf("service %q not found in project %q", serviceName, projectName)
	}
	resolvedImg, resolvedTag, err := resolveTarget(svc.ResolvedImage, targetImage, targetTag)
	if err != nil {
		return nil, err
	}
	return compose.PlanImageUpdate(proj, serviceName, resolvedImg, resolvedTag)
}

func (e *Engine) loadProject(projectName string) (*compose.Project, error) {
	for _, pcfg := range e.cfg.Projects {
		proj, err := compose.LoadProject(pcfg.Name, pcfg.Path, pcfg.EnvFile)
		if err != nil {
			continue
		}
		if proj.Name == projectName || pcfg.Name == projectName {
			return proj, nil
		}
	}
	return nil, fmt.Errorf("project %q not found in config", projectName)
}

func resolveTarget(currentImage, targetImage, targetTag string) (string, string, error) {
	curRef, err := version.ParseImageRef(currentImage)
	if err != nil {
		return "", "", err
	}
	if targetImage != "" {
		tRef, err := version.ParseImageRef(targetImage)
		if err != nil {
			return "", "", fmt.Errorf("invalid target image %q: %w", targetImage, err)
		}
		return targetImage, tRef.Tag, nil
	}
	if targetTag == "" {
		return "", "", fmt.Errorf("target tag or image is required")
	}
	return curRef.FormatWithTag(targetTag, ""), targetTag, nil
}

func combineDiffs(pr *compose.PatchResult) string {
	parts := make([]string, 0, len(pr.Files))
	for _, f := range pr.Files {
		if f.UnifiedDiff != "" {
			parts = append(parts, f.UnifiedDiff)
		}
	}
	return strings.Join(parts, "\n")
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "rp-" + hex.EncodeToString(b)
}
