package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/byjackyoung/rollpin/internal/changelog"
	"github.com/byjackyoung/rollpin/internal/compose"
	"github.com/byjackyoung/rollpin/internal/config"
	"github.com/byjackyoung/rollpin/internal/daemon"
	"github.com/byjackyoung/rollpin/internal/docker"
	"github.com/byjackyoung/rollpin/internal/gitops"
	"github.com/byjackyoung/rollpin/internal/metrics"
	"github.com/byjackyoung/rollpin/internal/notify"
	"github.com/byjackyoung/rollpin/internal/registry"
	"github.com/byjackyoung/rollpin/internal/rollout"
	"github.com/byjackyoung/rollpin/internal/scanner"
	"github.com/byjackyoung/rollpin/internal/state"
	"github.com/byjackyoung/rollpin/web"
)

var (
	buildVersion = "dev"
	buildCommit  = "none"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cmd := os.Args[1]
	args := os.Args[2:]

	var err error
	switch cmd {
	case "scan":
		err = runScan(ctx, args)
	case "diff":
		err = runDiff(ctx, args)
	case "apply":
		err = runApply(ctx, args)
	case "rollback":
		err = runRollback(ctx, args)
	case "history":
		err = runHistory(args)
	case "serve":
		err = runServe(ctx, args)
	case "init":
		err = runInit(ctx, args)
	case "validate":
		err = runValidate(args)
	case "version", "-v", "--version":
		fmt.Printf("rollpin %s (commit %s)\n", buildVersion, buildCommit)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`rollpin — Safe Pinned-Container Upgrade & Auto-Rollback Manager

Usage:
  rollpin <command> [flags]

Commands:
  scan       Scan pinned Compose services against OCI registries & GitHub Releases
  diff       Preview exact format-preserving YAML/.env diff for a target update
  apply      Run staged rollout (backup -> validate -> pull -> recreate -> verify -> auto-rollback)
  rollback   Roll back a service to its last verified pinned image
  history    Inspect rollout & auto-rollback audit history
  serve      Run daemon with scheduler, Prometheus /metrics, REST API & embedded Vue 3 UI
  init       Auto-discover Compose stacks in directories and generate rollpin.yaml
  validate   Validate rollpin.yaml and all referenced Compose files
  version    Print rollpin version

Run 'rollpin <command> -h' for command-specific flags.`)
}

func runScan(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "Path to rollpin.yaml")
	envFile := fs.String("env-file", defaultEnvFile(), "Optional .env file for secret expansion (auto-loads sibling .env when omitted)")
	fetchLogs := fs.Bool("changelogs", true, "Fetch GitHub release notes and CVE/breaking change flags")
	asJSON := fs.Bool("json", false, "Output JSON report")
	sendNotify := fs.Bool("notify", false, "Send Discord/webhook notifications for new updates")
	_ = fs.Parse(args)

	cfg, err := loadConfig(*cfgPath, *envFile)
	if err != nil {
		return err
	}
	store, err := state.Open(cfg.StateFile)
	if err != nil {
		return err
	}

	sc := newScanner(cfg)
	rep, err := sc.ScanAll(ctx, scanner.Options{FetchChangelogs: *fetchLogs})
	if err != nil {
		return err
	}
	_ = store.SetLastScan(rep)

	if *sendNotify {
		disp := notify.NewDispatcher(cfg.Notifications)
		var fresh []scanner.ServiceStatus
		for _, svc := range rep.Services {
			if svc.HasUpdate && store.ShouldNotify(svc.ID, svc.CandidateTag) {
				fresh = append(fresh, svc)
			}
		}
		if len(fresh) > 0 {
			if err := disp.NotifyUpdates(ctx, fresh); err != nil {
				fmt.Fprintf(os.Stderr, "warning: notification error: %v\n", err)
			} else {
				for _, u := range fresh {
					_ = store.MarkNotified(u.ID, u.CandidateTag)
				}
			}
		}
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}

	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "SERVICE\tPOLICY\tCURRENT\tAVAILABLE\tSEVERITY\tFLAGS")
	for _, svc := range rep.Services {
		cur := svc.CurrentTag
		if cur == "" {
			if svc.IsDigestOnly {
				cur = "@sha256:" + shortDigest(svc.CurrentDigest)
			} else {
				cur = svc.CurrentImage
			}
		}
		avail := "-"
		sev := "current"
		var flags []string
		if svc.Error != "" {
			sev = "error"
			flags = append(flags, svc.Error)
		} else if svc.IsDigestOnly {
			sev = "digest-pin"
		} else if svc.HasUpdate {
			avail = svc.CandidateTag
			sev = string(svc.Severity)
			if svc.LatestPatchTag != "" && svc.LatestPatchTag != svc.CandidateTag {
				flags = append(flags, "patch:"+svc.LatestPatchTag)
			}
			if svc.Changelog != nil && svc.Changelog.HasSecurityFix {
				if len(svc.Changelog.SecurityAdvisories) > 0 {
					flags = append(flags, strings.Join(svc.Changelog.SecurityAdvisories, ","))
				} else {
					flags = append(flags, "SECURITY")
				}
			}
			if svc.Changelog != nil && svc.Changelog.HasBreakingChanges {
				flags = append(flags, "BREAKING")
			}
		}
		if len(svc.Profiles) > 0 {
			flags = append(flags, "profile:"+strings.Join(svc.Profiles, ","))
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", svc.ID, svc.Policy, cur, avail, sev, strings.Join(flags, " "))
	}
	_ = tw.Flush()
	fmt.Printf("\nScanned %d services in %dms (%d updates available, %d errors)\n",
		rep.TotalServices, rep.DurationMs, rep.OutdatedCount, rep.ErrorCount)
	return nil
}

func runDiff(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("diff", flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "Path to rollpin.yaml")
	envFile := fs.String("env-file", defaultEnvFile(), "Optional .env file for secret expansion (auto-loads sibling .env when omitted)")
	targetTag := fs.String("target", "", "Target tag (defaults to latest scanned candidate)")
	_ = fs.Parse(args)

	if fs.NArg() < 1 {
		return fmt.Errorf("usage: rollpin diff <project>/<service> [--target <tag>]")
	}
	project, service, err := splitTarget(fs.Arg(0))
	if err != nil {
		return err
	}

	cfg, err := loadConfig(*cfgPath, *envFile)
	if err != nil {
		return err
	}
	tag := *targetTag
	if tag == "" {
		tag, err = resolveCandidateTag(ctx, cfg, project, service)
		if err != nil {
			return err
		}
	}

	eng := newEngine(cfg)
	patch, err := eng.PreviewDiff(project, service, "", tag)
	if err != nil {
		return err
	}
	fmt.Printf("Service:  %s/%s\n", project, service)
	fmt.Printf("Affected: %s\n", strings.Join(patch.AffectedServices, ", "))
	fmt.Printf("Upgrade:  %s -> %s\n\n", patch.OldImage, patch.NewImage)
	for _, f := range patch.Files {
		fmt.Print(f.UnifiedDiff)
	}
	return nil
}

func runApply(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("apply", flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "Path to rollpin.yaml")
	envFile := fs.String("env-file", defaultEnvFile(), "Optional .env file for secret expansion (auto-loads sibling .env when omitted)")
	targetTag := fs.String("target", "", "Target tag (defaults to latest scanned candidate)")
	dryRun := fs.Bool("dry-run", false, "Preview diff and affected services without mutating files or containers")
	skipBackup := fs.Bool("skip-backup", false, "Skip configured pre-upgrade backup hook")
	autoYes := fs.Bool("yes", false, "Skip interactive confirmation prompt")
	allPatches := fs.Bool("all-patches", false, "Apply available patch updates for all services with a newer patch tag")
	_ = fs.Parse(args)

	cfg, err := loadConfig(*cfgPath, *envFile)
	if err != nil {
		return err
	}
	store, err := state.Open(cfg.StateFile)
	if err != nil {
		return err
	}
	eng := newEngine(cfg)
	disp := notify.NewDispatcher(cfg.Notifications)

	if *allPatches {
		sc := newScanner(cfg)
		rep, err := sc.ScanAll(ctx, scanner.Options{FetchChangelogs: false})
		if err != nil {
			return err
		}
		_ = store.SetLastScan(rep)

		applied := 0
		for _, svc := range rep.Services {
			if svc.LatestPatchTag == "" || svc.Policy == config.PolicyPin {
				continue
			}
			fmt.Printf("==> Applying patch %s: %s -> %s\n", svc.ID, svc.CurrentTag, svc.LatestPatchTag)
			rec, err := eng.Execute(ctx, rollout.Request{
				Project:     svc.Project,
				Service:     svc.Service,
				TargetTag:   svc.LatestPatchTag,
				DryRun:      *dryRun,
				SkipBackup:  *skipBackup,
				TriggeredBy: "cli:all-patches",
			})
			printRolloutRecord(rec)
			if !*dryRun && rec != nil {
				_ = store.AppendRollout(*rec)
				_ = disp.NotifyRollout(ctx, rec)
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "warning: %s did not succeed: %v\n", svc.ID, err)
			}
			applied++
		}
		if applied == 0 {
			fmt.Println("No patch updates available.")
		}
		return nil
	}

	if fs.NArg() < 1 {
		return fmt.Errorf("usage: rollpin apply <project>/<service> [--target <tag>] [--dry-run] [--yes]")
	}
	project, service, err := splitTarget(fs.Arg(0))
	if err != nil {
		return err
	}

	tag := *targetTag
	if tag == "" {
		tag, err = resolveCandidateTag(ctx, cfg, project, service)
		if err != nil {
			return err
		}
	}

	patch, err := eng.PreviewDiff(project, service, "", tag)
	if err != nil {
		return err
	}
	fmt.Printf("Planned rollout for %s/%s (affected: %s):\n", project, service, strings.Join(patch.AffectedServices, ", "))
	for _, f := range patch.Files {
		fmt.Print(f.UnifiedDiff)
	}

	if !*dryRun && !*autoYes {
		fmt.Print("\nProceed with staged rollout? [y/N]: ")
		ans, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		ans = strings.ToLower(strings.TrimSpace(ans))
		if ans != "y" && ans != "yes" {
			fmt.Println("Aborted.")
			return nil
		}
	}

	rec, execErr := eng.Execute(ctx, rollout.Request{
		Project:     project,
		Service:     service,
		TargetTag:   tag,
		DryRun:      *dryRun,
		SkipBackup:  *skipBackup,
		TriggeredBy: "cli",
	})
	printRolloutRecord(rec)
	if !*dryRun && rec != nil {
		_ = store.AppendRollout(*rec)
		_ = disp.NotifyRollout(ctx, rec)
	}
	return execErr
}

func runRollback(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("rollback", flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "Path to rollpin.yaml")
	envFile := fs.String("env-file", defaultEnvFile(), "Optional .env file for secret expansion (auto-loads sibling .env when omitted)")
	targetImage := fs.String("target", "", "Explicit image to roll back to (defaults to last succeeded rollout's previous image)")
	_ = fs.Parse(args)

	if fs.NArg() < 1 {
		return fmt.Errorf("usage: rollpin rollback <project>/<service> [--target <image>]")
	}
	project, service, err := splitTarget(fs.Arg(0))
	if err != nil {
		return err
	}

	cfg, err := loadConfig(*cfgPath, *envFile)
	if err != nil {
		return err
	}
	store, err := state.Open(cfg.StateFile)
	if err != nil {
		return err
	}

	target := *targetImage
	if target == "" {
		prev, ok := store.LastGoodImage(project, service)
		if !ok {
			return fmt.Errorf("no previous succeeded rollout found in history for %s/%s; pass --target <image>", project, service)
		}
		target = prev
	}

	eng := newEngine(cfg)
	disp := notify.NewDispatcher(cfg.Notifications)
	rec, execErr := eng.Execute(ctx, rollout.Request{
		Project:     project,
		Service:     service,
		TargetImage: target,
		SkipBackup:  true,
		TriggeredBy: "cli:rollback",
	})
	printRolloutRecord(rec)
	if rec != nil {
		_ = store.AppendRollout(*rec)
		_ = disp.NotifyRollout(ctx, rec)
	}
	return execErr
}

func runHistory(args []string) error {
	fs := flag.NewFlagSet("history", flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "Path to rollpin.yaml")
	envFile := fs.String("env-file", defaultEnvFile(), "Optional .env file for secret expansion (auto-loads sibling .env when omitted)")
	limit := fs.Int("limit", 25, "Maximum entries to display")
	asJSON := fs.Bool("json", false, "Output JSON")
	_ = fs.Parse(args)

	cfg, err := loadConfig(*cfgPath, *envFile)
	if err != nil {
		return err
	}
	store, err := state.Open(cfg.StateFile)
	if err != nil {
		return err
	}
	hist := store.History(*limit)
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(hist)
	}
	if len(hist) == 0 {
		fmt.Println("No rollout history recorded yet.")
		return nil
	}

	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "TIME\tSERVICE\tOUTCOME\tFROM -> TO\tDURATION\tBY")
	for _, h := range hist {
		fmt.Fprintf(tw, "%s\t%s/%s\t%s\t%s -> %s\t%dms\t%s\n",
			h.StartedAt.Format("2006-01-02 15:04"),
			h.Project, h.Service,
			h.Outcome,
			h.FromImage, h.ToImage,
			h.DurationMs,
			h.TriggeredBy,
		)
	}
	return tw.Flush()
}

func runServe(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "Path to rollpin.yaml")
	envFile := fs.String("env-file", defaultEnvFile(), "Optional .env file for secret expansion (auto-loads sibling .env when omitted)")
	listen := fs.String("listen", "", "Override server.listen address (e.g. 0.0.0.0:8080)")
	_ = fs.Parse(args)

	cfg, err := loadConfig(*cfgPath, *envFile)
	if err != nil {
		return err
	}
	if *listen != "" {
		cfg.Server.ListenAddr = *listen
	}
	store, err := state.Open(cfg.StateFile)
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	d := daemon.New(
		cfg,
		newScanner(cfg),
		newEngine(cfg),
		store,
		metrics.NewCollector(),
		notify.NewDispatcher(cfg.Notifications),
		web.DistFS(),
		logger,
	)
	return d.Run(ctx)
}

func runInit(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	output := fs.String("output", "rollpin.yaml", "Output config file path")
	_ = fs.Parse(args)

	dirs := fs.Args()
	if len(dirs) == 0 {
		dirs = []string{"."}
	}

	dk := docker.NewCLIRunner()
	runningFn := func(composeFile string) (map[string]bool, error) {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return dk.RunningServices(rctx, composeFile)
	}

	discovered, err := config.DiscoverProjectsWithStatus(dirs, runningFn)
	if err != nil {
		return err
	}
	for _, w := range discovered.Warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", w)
	}

	cfg := config.DefaultConfig()
	cfg.StateFile = ".rollpin-state.json"
	cfg.Projects = discovered.Projects

	raw, err := config.RenderInitYAML(cfg, discovered.ProfilePins)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*output, raw, 0o644); err != nil {
		return err
	}
	if discovered.PinnedCount > 0 {
		fmt.Printf("Wrote %s with %d discovered Compose project(s) (%d dormant profile-gated service(s) pinned).\n",
			*output, len(discovered.Projects), discovered.PinnedCount)
	} else {
		fmt.Printf("Wrote %s with %d discovered Compose project(s).\n", *output, len(discovered.Projects))
	}
	return nil
}

func runValidate(args []string) error {
	fs := flag.NewFlagSet("validate", flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "Path to rollpin.yaml")
	envFile := fs.String("env-file", defaultEnvFile(), "Optional .env file for secret expansion (auto-loads sibling .env when omitted)")
	_ = fs.Parse(args)

	cfg, err := loadConfig(*cfgPath, *envFile)
	if err != nil {
		return err
	}
	totalServices := 0
	for _, p := range cfg.Projects {
		proj, err := compose.LoadProject(p.Name, p.Path, p.EnvFile)
		if err != nil {
			return fmt.Errorf("project %q (%s): %w", p.Name, p.Path, err)
		}
		profiled := 0
		for _, svc := range proj.Services {
			if len(svc.Profiles) > 0 {
				profiled++
			}
		}
		totalServices += len(proj.Services)
		if profiled > 0 {
			fmt.Printf("OK  %-20s (%d services, %d profile-gated)  %s\n", proj.Name, len(proj.Services), profiled, proj.ComposeFile)
		} else {
			fmt.Printf("OK  %-20s (%d services)  %s\n", proj.Name, len(proj.Services), proj.ComposeFile)
		}
	}
	fmt.Printf("\nConfig valid: %d project(s), %d pinned service(s).\n", len(cfg.Projects), totalServices)
	return nil
}

func loadConfig(cfgPath, envFile string) (*config.Config, error) {
	return config.LoadWithOptions(cfgPath, config.LoadOptions{EnvFile: envFile})
}

func newScanner(cfg *config.Config) *scanner.Scanner {
	reg := registry.NewHTTPClient(cfg.Registries)
	cl := changelog.NewGitHubFetcher(cfg.GitHubToken)
	return scanner.New(cfg, reg, cl)
}

func newEngine(cfg *config.Config) *rollout.Engine {
	var gm gitops.Manager
	if cfg.Git.Enabled {
		gm = gitops.NewCLIManager(cfg.Git)
	}
	return rollout.NewEngine(cfg, docker.NewCLIRunner(), rollout.ShellHookRunner{}, gm)
}

func resolveCandidateTag(ctx context.Context, cfg *config.Config, project, service string) (string, error) {
	if store, err := state.Open(cfg.StateFile); err == nil {
		if rep := store.LastScan(); rep != nil {
			for _, svc := range rep.Services {
				if svc.Project == project && svc.Service == service && svc.CandidateTag != "" {
					return svc.CandidateTag, nil
				}
			}
		}
	}
	sc := newScanner(cfg)
	rep, err := sc.ScanAll(ctx, scanner.Options{FetchChangelogs: false})
	if err != nil {
		return "", err
	}
	for _, svc := range rep.Services {
		if svc.Project == project && svc.Service == service && svc.CandidateTag != "" {
			return svc.CandidateTag, nil
		}
	}
	return "", fmt.Errorf("no newer tag found for %s/%s; pass --target <tag> explicitly", project, service)
}

func splitTarget(spec string) (string, string, error) {
	proj, svc, ok := strings.Cut(spec, "/")
	if !ok || proj == "" || svc == "" {
		return "", "", fmt.Errorf("expected <project>/<service>, got %q", spec)
	}
	return proj, svc, nil
}

func defaultConfigPath() string {
	if env := os.Getenv("ROLLPIN_CONFIG"); env != "" {
		return env
	}
	return "rollpin.yaml"
}

func defaultEnvFile() string {
	return os.Getenv("ROLLPIN_ENV_FILE")
}

func shortDigest(d string) string {
	d = strings.TrimPrefix(d, "sha256:")
	if len(d) > 12 {
		return d[:12]
	}
	return d
}

func printRolloutRecord(rec *rollout.Record) {
	if rec == nil {
		return
	}
	fmt.Printf("\nOutcome:  %s (%dms)\n", rec.Outcome, rec.DurationMs)
	fmt.Printf("Upgrade:  %s -> %s\n", rec.FromImage, rec.ToImage)
	if rec.PreviousDigest != "" {
		fmt.Printf("Previous: %s\n", rec.PreviousDigest)
	}
	if rec.NewDigest != "" {
		fmt.Printf("New:      %s\n", rec.NewDigest)
	}
	if rec.GitCommit != "" {
		fmt.Printf("Git:      committed %s\n", rec.GitCommit)
	}
	for _, chk := range rec.Checks {
		status := "PASS"
		if !chk.Passed {
			status = "FAIL"
		}
		fmt.Printf("  [%s] %s (%s): %s\n", status, chk.Name, chk.Type, chk.Message)
	}
	if rec.FailureReason != "" {
		fmt.Printf("Reason:   %s\n", rec.FailureReason)
	}
	if rec.CapturedLogs != "" {
		fmt.Printf("\nCaptured Logs:\n%s\n", rec.CapturedLogs)
	}
}
