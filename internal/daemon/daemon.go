package daemon

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/byjackyoung/rollpin/internal/api"
	"github.com/byjackyoung/rollpin/internal/config"
	"github.com/byjackyoung/rollpin/internal/metrics"
	"github.com/byjackyoung/rollpin/internal/notify"
	"github.com/byjackyoung/rollpin/internal/rollout"
	"github.com/byjackyoung/rollpin/internal/scanner"
	"github.com/byjackyoung/rollpin/internal/state"
)

// Daemon coordinates scheduled scanning, opt-in auto-patch rollouts with
// auto-rollback, notifications, Prometheus metrics, and the HTTP/Vue UI server.
type Daemon struct {
	cfg      *config.Config
	scanner  *scanner.Scanner
	engine   *rollout.Engine
	store    *state.Store
	metrics  *metrics.Collector
	notifier notify.Notifier
	uiFS     fs.FS
	logger   *slog.Logger
}

// New creates a Daemon instance.
func New(
	cfg *config.Config,
	sc *scanner.Scanner,
	eng *rollout.Engine,
	store *state.Store,
	mc *metrics.Collector,
	not notify.Notifier,
	uiFS fs.FS,
	logger *slog.Logger,
) *Daemon {
	if logger == nil {
		logger = slog.Default()
	}
	return &Daemon{
		cfg:      cfg,
		scanner:  sc,
		engine:   eng,
		store:    store,
		metrics:  mc,
		notifier: not,
		uiFS:     uiFS,
		logger:   logger,
	}
}

// Run starts the HTTP server and background scan/auto-rollout scheduler until ctx is cancelled.
func (d *Daemon) Run(ctx context.Context) error {
	// Seed Prometheus gauges from any persisted previous scan immediately on startup.
	if prev := d.store.LastScan(); prev != nil && d.metrics != nil {
		d.metrics.RecordScan(prev)
	}

	apiSrv := api.NewServer(d.cfg, d.scanner, d.engine, d.store, d.metrics, d.notifier, d.uiFS)
	httpSrv := &http.Server{
		Addr:              d.cfg.Server.ListenAddr,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		d.logger.Info("rollpin HTTP server listening", "addr", d.cfg.Server.ListenAddr)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	// Run an initial scan shortly after boot, then on the configured interval.
	go d.schedulerLoop(ctx)

	select {
	case <-ctx.Done():
		d.logger.Info("shutting down rollpin daemon")
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
		apiSrv.Close()
		return nil
	case err := <-errCh:
		apiSrv.Close()
		return err
	}
}

func (d *Daemon) schedulerLoop(ctx context.Context) {
	d.RunCycle(ctx)

	ticker := time.NewTicker(d.cfg.ScanInterval.Duration)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.RunCycle(ctx)
		}
	}
}

// RunCycle performs one scan, sends deduplicated update notifications, and
// executes any opt-in auto-apply rollouts (with auto-rollback on failure).
func (d *Daemon) RunCycle(ctx context.Context) {
	d.logger.Info("starting scheduled registry scan")
	rep, err := d.scanner.ScanAll(ctx, scanner.Options{FetchChangelogs: true})
	if err != nil {
		d.logger.Error("scan failed", "err", err)
		return
	}

	if err := d.store.SetLastScan(rep); err != nil {
		d.logger.Warn("failed to persist scan state", "err", err)
	}
	if d.metrics != nil {
		d.metrics.RecordScan(rep)
	}

	d.logger.Info("scan completed",
		"total_services", rep.TotalServices,
		"outdated", rep.OutdatedCount,
		"errors", rep.ErrorCount,
		"duration_ms", rep.DurationMs,
	)

	// Collect updates not yet announced to Discord/webhooks.
	var newUpdates []scanner.ServiceStatus
	var autoCandidates []scanner.ServiceStatus
	for _, svc := range rep.Services {
		if !svc.HasUpdate || svc.Error != "" {
			continue
		}
		if svc.AutoApplyEligible && svc.AutoApplyTag != "" {
			autoCandidates = append(autoCandidates, svc)
			continue
		}
		if d.store.ShouldNotify(svc.ID, svc.CandidateTag) {
			newUpdates = append(newUpdates, svc)
		}
	}

	if len(newUpdates) > 0 && d.notifier != nil {
		if err := d.notifier.NotifyUpdates(ctx, newUpdates); err != nil {
			d.logger.Warn("failed to send update notifications", "err", err)
		} else {
			for _, u := range newUpdates {
				_ = d.store.MarkNotified(u.ID, u.CandidateTag)
			}
		}
	}

	// Execute opt-in auto-patch/auto-minor rollouts sequentially per service.
	rolledAny := false
	for _, cand := range autoCandidates {
		if ctx.Err() != nil {
			return
		}
		d.logger.Info("executing auto-apply rollout",
			"service", cand.ID,
			"from", cand.CurrentTag,
			"to", cand.AutoApplyTag,
			"policy", cand.Policy,
		)
		rec, err := d.engine.Execute(ctx, rollout.Request{
			Project:     cand.Project,
			Service:     cand.Service,
			TargetTag:   cand.AutoApplyTag,
			TriggeredBy: fmt.Sprintf("daemon:%s", cand.Policy),
		})
		if rec != nil {
			_ = d.store.AppendRollout(*rec)
			if d.metrics != nil {
				d.metrics.RecordRollout(rec)
			}
			if d.notifier != nil {
				if nerr := d.notifier.NotifyRollout(ctx, rec); nerr != nil {
					d.logger.Warn("failed to send rollout notification", "err", nerr)
				}
			}
			if rec.Outcome == rollout.OutcomeSucceeded {
				rolledAny = true
			}
		}
		if err != nil {
			d.logger.Warn("auto-apply rollout did not succeed", "service", cand.ID, "err", err)
		}
	}

	// Re-scan quietly if any auto-rollout succeeded so gauges & UI stay fresh.
	if rolledAny && ctx.Err() == nil {
		if refreshed, err := d.scanner.ScanAll(ctx, scanner.Options{FetchChangelogs: true}); err == nil {
			_ = d.store.SetLastScan(refreshed)
			if d.metrics != nil {
				d.metrics.RecordScan(refreshed)
			}
		}
	}
}
