package metrics

import (
	"net/http"

	"github.com/byjackyoung/rollpin/internal/rollout"
	"github.com/byjackyoung/rollpin/internal/scanner"
	"github.com/byjackyoung/rollpin/internal/version"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Collector owns a dedicated Prometheus registry for rollpin operational metrics.
type Collector struct {
	reg *prometheus.Registry

	outdatedServices  *prometheus.GaugeVec
	serviceUpToDate   *prometheus.GaugeVec
	lastScanTimestamp prometheus.Gauge
	lastScanDuration  prometheus.Gauge
	lastScanSuccess   prometheus.Gauge
	pendingApprovals  prometheus.Gauge
	trackedServices   prometheus.Gauge
	rolloutsTotal     *prometheus.CounterVec
	rolloutDuration   *prometheus.HistogramVec
}

// NewCollector registers all rollpin Prometheus metrics on an isolated registry.
func NewCollector() *Collector {
	reg := prometheus.NewRegistry()
	c := &Collector{
		reg: reg,
		outdatedServices: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "rollpin_outdated_services",
			Help: "Pinned Compose services with an available update (1 = outdated, labeled by severity).",
		}, []string{"project", "service", "severity"}),
		serviceUpToDate: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "rollpin_service_up_to_date",
			Help: "Whether a tracked pinned Compose service is up to date (1 = current, 0 = outdated).",
		}, []string{"project", "service"}),
		lastScanTimestamp: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "rollpin_last_scan_timestamp_seconds",
			Help: "Unix timestamp of the last completed registry scan.",
		}),
		lastScanDuration: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "rollpin_last_scan_duration_seconds",
			Help: "Duration in seconds of the last registry scan.",
		}),
		lastScanSuccess: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "rollpin_last_scan_success",
			Help: "1 if the last scan completed with 0 errors, else 0.",
		}),
		pendingApprovals: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "rollpin_pending_approvals",
			Help: "Number of outdated services waiting for manual approval.",
		}),
		trackedServices: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "rollpin_tracked_services",
			Help: "Total number of pinned Compose services tracked by rollpin.",
		}),
		rolloutsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "rollpin_rollouts_total",
			Help: "Total number of staged rollouts by project, service, and terminal outcome.",
		}, []string{"project", "service", "outcome"}),
		rolloutDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "rollpin_rollout_duration_seconds",
			Help:    "Duration of staged rollout executions in seconds.",
			Buckets: []float64{1, 5, 15, 30, 60, 120, 300},
		}, []string{"project", "service", "outcome"}),
	}

	reg.MustRegister(
		c.outdatedServices,
		c.serviceUpToDate,
		c.lastScanTimestamp,
		c.lastScanDuration,
		c.lastScanSuccess,
		c.pendingApprovals,
		c.trackedServices,
		c.rolloutsTotal,
		c.rolloutDuration,
	)
	return c
}

// RecordScan updates Prometheus gauges from a completed scan report.
func (c *Collector) RecordScan(rep *scanner.Report) {
	if rep == nil {
		return
	}
	c.outdatedServices.Reset()
	c.serviceUpToDate.Reset()

	pending := 0
	severities := []version.Severity{
		version.SeverityDigest,
		version.SeverityPatch,
		version.SeverityMinor,
		version.SeverityMajor,
	}

	for _, svc := range rep.Services {
		if svc.HasUpdate {
			c.serviceUpToDate.WithLabelValues(svc.Project, svc.Service).Set(0)
			if !svc.AutoApplyEligible {
				pending++
			}
			for _, sev := range severities {
				val := 0.0
				if svc.Severity == sev {
					val = 1.0
				}
				c.outdatedServices.WithLabelValues(svc.Project, svc.Service, string(sev)).Set(val)
			}
		} else {
			c.serviceUpToDate.WithLabelValues(svc.Project, svc.Service).Set(1)
		}
	}

	c.trackedServices.Set(float64(rep.TotalServices))
	c.pendingApprovals.Set(float64(pending))
	c.lastScanTimestamp.Set(float64(rep.ScannedAt.Unix()))
	c.lastScanDuration.Set(float64(rep.DurationMs) / 1000.0)
	if rep.ErrorCount == 0 {
		c.lastScanSuccess.Set(1)
	} else {
		c.lastScanSuccess.Set(0)
	}
}

// RecordRollout increments rollout counters and observes rollout duration.
func (c *Collector) RecordRollout(rec *rollout.Record) {
	if rec == nil || rec.Outcome == rollout.OutcomeDryRun {
		return
	}
	c.rolloutsTotal.WithLabelValues(rec.Project, rec.Service, string(rec.Outcome)).Inc()
	c.rolloutDuration.WithLabelValues(rec.Project, rec.Service, string(rec.Outcome)).Observe(float64(rec.DurationMs) / 1000.0)
}

// Handler returns the HTTP handler for `/metrics`.
func (c *Collector) Handler() http.Handler {
	return promhttp.HandlerFor(c.reg, promhttp.HandlerOpts{})
}
