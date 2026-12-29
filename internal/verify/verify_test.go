package verify

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/byjackyoung/rollpin/internal/config"
)

func TestRunSmokeChecks_HTTP_TCP_Prometheus(t *testing.T) {
	// Mock HTTP service.
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer httpSrv.Close()

	// Mock Prometheus API returning probe_success == 1.
	promSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("query") == "probe_fail" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "success",
				"data": map[string]any{
					"result": []map[string]any{
						{"value": []any{1700000000, "0"}},
					},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"result": []map[string]any{
					{"value": []any{1700000000, "1"}},
				},
			},
		})
	}))
	defer promSrv.Close()

	// Mock TCP listener.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()

	checks := []config.SmokeCheckConfig{
		{
			Name:           "app-http",
			Type:           "http",
			URL:            httpSrv.URL,
			ExpectedStatus: 200,
			BodyContains:   `"status":"ok"`,
			Timeout:        config.Duration{Duration: 2 * time.Second},
		},
		{
			Name:    "app-tcp",
			Type:    "tcp",
			Address: ln.Addr().String(),
			Timeout: config.Duration{Duration: 2 * time.Second},
		},
		{
			Name:    "blackbox-probe",
			Type:    "prometheus",
			URL:     promSrv.URL,
			Query:   `probe_success{instance="https://adguard.example"}`,
			Timeout: config.Duration{Duration: 2 * time.Second},
		},
	}

	results, err := RunSmokeChecks(context.Background(), checks)
	if err != nil {
		t.Fatalf("RunSmokeChecks failed: %v (results=%+v)", err, results)
	}
	if len(results) != 3 {
		t.Fatalf("got %d results, want 3", len(results))
	}

	// Verify failing Prometheus probe triggers an error.
	_, err = RunSingleCheck(context.Background(), config.SmokeCheckConfig{
		Name:    "failing-prom",
		Type:    "prometheus",
		URL:     promSrv.URL,
		Query:   "probe_fail",
		Timeout: config.Duration{Duration: 2 * time.Second},
	})
	if err == nil {
		t.Fatal("expected error for prometheus value 0, got nil")
	}
}
