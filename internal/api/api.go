package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/byjackyoung/rollpin/internal/config"
	"github.com/byjackyoung/rollpin/internal/metrics"
	"github.com/byjackyoung/rollpin/internal/notify"
	"github.com/byjackyoung/rollpin/internal/rollout"
	"github.com/byjackyoung/rollpin/internal/scanner"
	"github.com/byjackyoung/rollpin/internal/state"
)

// Server wires the HTTP API, Prometheus /metrics, and embedded Vue 3 approval UI.
type Server struct {
	cfg      *config.Config
	scanner  *scanner.Scanner
	engine   *rollout.Engine
	store    *state.Store
	metrics  *metrics.Collector
	notifier notify.Notifier
	uiFS     fs.FS

	scanning atomic.Bool

	bgMu     sync.Mutex
	bgClosed bool
	bgCtx    context.Context
	bgCancel context.CancelFunc
	bgWg     sync.WaitGroup
}

// NewServer constructs an HTTP Server. uiFS may be nil when running API-only.
func NewServer(
	cfg *config.Config,
	sc *scanner.Scanner,
	eng *rollout.Engine,
	store *state.Store,
	mc *metrics.Collector,
	not notify.Notifier,
	uiFS fs.FS,
) *Server {
	bgCtx, bgCancel := context.WithCancel(context.Background())
	return &Server{
		cfg:      cfg,
		scanner:  sc,
		engine:   eng,
		store:    store,
		metrics:  mc,
		notifier: not,
		uiFS:     uiFS,
		bgCtx:    bgCtx,
		bgCancel: bgCancel,
	}
}

// Close cancels and waits for any background post-rollout refresh tasks to finish.
func (s *Server) Close() {
	s.bgMu.Lock()
	s.bgClosed = true
	s.bgCancel()
	s.bgMu.Unlock()
	s.bgWg.Wait()
}

func (s *Server) triggerBackgroundScan() {
	s.bgMu.Lock()
	if s.bgClosed {
		s.bgMu.Unlock()
		return
	}
	s.bgWg.Add(1)
	s.bgMu.Unlock()

	go func() {
		defer s.bgWg.Done()
		if !s.scanning.CompareAndSwap(false, true) {
			return
		}
		defer s.scanning.Store(false)
		ctx, cancel := context.WithTimeout(s.bgCtx, 2*time.Minute)
		defer cancel()
		if rep, err := s.scanner.ScanAll(ctx, scanner.Options{FetchChangelogs: true}); err == nil && s.bgCtx.Err() == nil {
			_ = s.store.SetLastScan(rep)
			if s.metrics != nil {
				s.metrics.RecordScan(rep)
			}
		}
	}()
}

// Handler returns the complete http.Handler (routes + auth middleware + SPA).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Public operational endpoints.
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	if s.metrics != nil {
		mux.Handle("GET /metrics", s.metrics.Handler())
	}

	// API v1 endpoints (protected by optional API token / trusted proxy header).
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("GET /api/v1/overview", s.handleOverview)
	apiMux.HandleFunc("GET /api/v1/services", s.handleServices)
	apiMux.HandleFunc("POST /api/v1/scan", s.handleScan)
	apiMux.HandleFunc("GET /api/v1/diff", s.handleDiff)
	apiMux.HandleFunc("POST /api/v1/rollout", s.handleRollout)
	apiMux.HandleFunc("POST /api/v1/rollback", s.handleRollback)
	apiMux.HandleFunc("POST /api/v1/dismiss", s.handleDismiss)
	apiMux.HandleFunc("GET /api/v1/history", s.handleHistory)

	mux.Handle("/api/", s.authMiddleware(apiMux))

	// Embedded Vue 3 SPA fallback.
	if s.uiFS != nil {
		mux.Handle("/", s.spaHandler())
	} else {
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]string{
				"service": "rollpin",
				"status":  "ok",
				"docs":    "/api/v1/overview",
			})
		})
	}

	return mux
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := s.cfg.Server.APIToken
		trustedHeader := s.cfg.Server.TrustedHeader

		if token == "" && trustedHeader == "" {
			next.ServeHTTP(w, r)
			return
		}

		// Allow trusted forward-auth proxy header (e.g. Authentik / NPM).
		if trustedHeader != "" && strings.TrimSpace(r.Header.Get(trustedHeader)) != "" {
			next.ServeHTTP(w, r)
			return
		}

		// Allow Bearer token auth.
		if token != "" {
			authz := r.Header.Get("Authorization")
			const prefix = "Bearer "
			if strings.HasPrefix(authz, prefix) {
				got := authz[len(prefix):]
				if subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1 {
					next.ServeHTTP(w, r)
					return
				}
			}
		}

		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
	})
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"scanning": s.scanning.Load(),
	})
}

func (s *Server) handleOverview(w http.ResponseWriter, _ *http.Request) {
	report := s.store.LastScan()
	history := s.store.History(20)
	dismissed := s.store.DismissedMap()

	succeeded, rolledBack := 0, 0
	for _, h := range s.store.History(0) {
		switch h.Outcome {
		case rollout.OutcomeSucceeded:
			succeeded++
		case rollout.OutcomeRolledBack:
			rolledBack++
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"scanning":           s.scanning.Load(),
		"scan_interval":      s.cfg.ScanInterval.Duration.String(),
		"default_policy":     s.cfg.Defaults.Policy,
		"git_enabled":        s.cfg.Git.Enabled,
		"report":             report,
		"dismissed":          dismissed,
		"recent_history":     history,
		"rollouts_succeeded": succeeded,
		"rollouts_rolledback": rolledBack,
	})
}

func (s *Server) handleServices(w http.ResponseWriter, _ *http.Request) {
	report := s.store.LastScan()
	if report == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"services":  []scanner.ServiceStatus{},
			"dismissed": s.store.DismissedMap(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"scanned_at": report.ScannedAt,
		"services":   report.Services,
		"dismissed":  s.store.DismissedMap(),
	})
}

func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	if !s.scanning.CompareAndSwap(false, true) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "scan already in progress"})
		return
	}
	defer s.scanning.Store(false)

	var body struct {
		Changelogs *bool `json:"changelogs"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	fetchChangelogs := true
	if body.Changelogs != nil {
		fetchChangelogs = *body.Changelogs
	}

	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()

	report, err := s.scanner.ScanAll(ctx, scanner.Options{FetchChangelogs: fetchChangelogs})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	_ = s.store.SetLastScan(report)
	if s.metrics != nil {
		s.metrics.RecordScan(report)
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleDiff(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	project := q.Get("project")
	service := q.Get("service")
	tag := q.Get("tag")
	image := q.Get("image")
	if project == "" || service == "" || (tag == "" && image == "") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "project, service, and tag (or image) query params are required"})
		return
	}

	patch, err := s.engine.PreviewDiff(project, service, image, tag)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, patch)
}

func (s *Server) handleRollout(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Project     string `json:"project"`
		Service     string `json:"service"`
		TargetTag   string `json:"target_tag"`
		TargetImage string `json:"target_image"`
		DryRun      bool   `json:"dry_run"`
		SkipBackup  bool   `json:"skip_backup"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if body.Project == "" || body.Service == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "project and service are required"})
		return
	}

	// If target_tag was omitted, look up the latest candidate from the last scan.
	if body.TargetTag == "" && body.TargetImage == "" {
		if rep := s.store.LastScan(); rep != nil {
			for _, svc := range rep.Services {
				if svc.Project == body.Project && svc.Service == body.Service && svc.CandidateTag != "" {
					body.TargetTag = svc.CandidateTag
					break
				}
			}
		}
	}
	if body.TargetTag == "" && body.TargetImage == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no target_tag specified and no scanned candidate found"})
		return
	}

	triggeredBy := "ui"
	if s.cfg.Server.TrustedHeader != "" {
		if user := strings.TrimSpace(r.Header.Get(s.cfg.Server.TrustedHeader)); user != "" {
			triggeredBy = "ui:" + user
		}
	}

	rec, execErr := s.engine.Execute(r.Context(), rollout.Request{
		Project:     body.Project,
		Service:     body.Service,
		TargetTag:   body.TargetTag,
		TargetImage: body.TargetImage,
		DryRun:      body.DryRun,
		SkipBackup:  body.SkipBackup,
		TriggeredBy: triggeredBy,
	})

	if !body.DryRun && rec != nil {
		_ = s.store.AppendRollout(*rec)
		if s.metrics != nil {
			s.metrics.RecordRollout(rec)
		}
		if s.notifier != nil {
			_ = s.notifier.NotifyRollout(r.Context(), rec)
		}
		// Refresh scan state in background after a succeeded rollout so UI reflects the new pin.
		if rec.Outcome == rollout.OutcomeSucceeded {
			s.triggerBackgroundScan()
		}
	}

	status := http.StatusOK
	if execErr != nil && rec != nil && rec.Outcome == rollout.OutcomeAborted {
		status = http.StatusUnprocessableEntity
	}
	writeJSON(w, status, rec)
}

func (s *Server) handleRollback(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Project    string `json:"project"`
		Service    string `json:"service"`
		TargetImage string `json:"target_image,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	target := body.TargetImage
	if target == "" {
		prev, ok := s.store.LastGoodImage(body.Project, body.Service)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no previous good rollout image found in history"})
			return
		}
		target = prev
	}

	rec, _ := s.engine.Execute(r.Context(), rollout.Request{
		Project:     body.Project,
		Service:     body.Service,
		TargetImage: target,
		SkipBackup:  true,
		TriggeredBy: "manual-rollback",
	})
	if rec != nil {
		_ = s.store.AppendRollout(*rec)
		if s.metrics != nil {
			s.metrics.RecordRollout(rec)
		}
		if s.notifier != nil {
			_ = s.notifier.NotifyRollout(r.Context(), rec)
		}
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleDismiss(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Project string `json:"project"`
		Service string `json:"service"`
		Tag     string `json:"tag"` // empty string clears dismissal
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Project == "" || body.Service == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "project and service are required"})
		return
	}
	id := body.Project + "/" + body.Service
	if err := s.store.Dismiss(id, body.Tag); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "dismissed_tag": body.Tag})
}

func (s *Server) handleHistory(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"history": s.store.History(100),
	})
}

func (s *Server) spaHandler() http.Handler {
	fileServer := http.FileServer(http.FS(s.uiFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if clean == "" {
			clean = "index.html"
		}
		if f, err := s.uiFS.Open(clean); err == nil {
			_ = f.Close()
			fileServer.ServeHTTP(w, r)
			return
		}
		// Fallback to index.html for Vue Router / SPA routes.
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		fileServer.ServeHTTP(w, r2)
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
