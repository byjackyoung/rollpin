package verify

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/byjackyoung/rollpin/internal/config"
	"github.com/byjackyoung/rollpin/internal/docker"
)

// CheckResult records the outcome of one post-deploy verification step.
type CheckResult struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Passed     bool   `json:"passed"`
	Message    string `json:"message"`
	DurationMs int64  `json:"duration_ms"`
}

// WaitForContainerHealth polls Docker container state until the container is
// running and (if configured) healthy, or fails on timeout/exit/unhealthy/OOM.
func WaitForContainerHealth(
	ctx context.Context,
	runner docker.Runner,
	composeFile, service string,
	waitTimeout, pollInterval time.Duration,
) (*docker.ContainerState, CheckResult, error) {
	start := time.Now()
	if waitTimeout <= 0 {
		waitTimeout = 60 * time.Second
	}
	if pollInterval <= 0 {
		pollInterval = 2 * time.Second
	}

	deadline := time.Now().Add(waitTimeout)
	var lastState *docker.ContainerState
	var lastErr error

	for {
		st, err := runner.InspectService(ctx, composeFile, service)
		if err == nil && st != nil {
			lastState = st
			lastErr = nil
			if st.OOMKilled {
				msg := fmt.Sprintf("container %s was OOMKilled", st.Name)
				return st, failResult("docker-health", "docker", msg, start), fmt.Errorf("%s", msg)
			}
			if st.Status == "exited" || st.Status == "dead" {
				msg := fmt.Sprintf("container %s %s with exit code %d", st.Name, st.Status, st.ExitCode)
				return st, failResult("docker-health", "docker", msg, start), fmt.Errorf("%s", msg)
			}
			if st.Health == "unhealthy" {
				msg := fmt.Sprintf("container %s reported unhealthy", st.Name)
				return st, failResult("docker-health", "docker", msg, start), fmt.Errorf("%s", msg)
			}
			if st.Status == "running" && (st.Health == "healthy" || st.Health == "") {
				msg := fmt.Sprintf("container %s running", st.Name)
				if st.Health == "healthy" {
					msg = fmt.Sprintf("container %s healthy", st.Name)
				}
				return st, CheckResult{
					Name:       "docker-health:" + service,
					Type:       "docker",
					Passed:     true,
					Message:    msg,
					DurationMs: time.Since(start).Milliseconds(),
				}, nil
			}
		} else {
			lastErr = err
		}

		if time.Now().After(deadline) {
			msg := fmt.Sprintf("timed out after %s waiting for %s to become healthy", waitTimeout, service)
			if lastState != nil {
				msg = fmt.Sprintf("%s (status=%s health=%s)", msg, lastState.Status, lastState.Health)
			} else if lastErr != nil {
				msg = fmt.Sprintf("%s (%v)", msg, lastErr)
			}
			return lastState, failResult("docker-health:"+service, "docker", msg, start), fmt.Errorf("%s", msg)
		}

		select {
		case <-ctx.Done():
			return lastState, failResult("docker-health:"+service, "docker", ctx.Err().Error(), start), ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

// WaitStabilityWindow observes the service over a stability window and fails
// if the container crashes, becomes unhealthy, gets OOM-killed, or increments
// its restart count (catching post-startup crash loops).
func WaitStabilityWindow(
	ctx context.Context,
	runner docker.Runner,
	composeFile, service string,
	baselineRestarts int,
	window, pollInterval time.Duration,
) (CheckResult, error) {
	start := time.Now()
	name := "stability-window:" + service
	if window <= 0 {
		return CheckResult{
			Name:    name,
			Type:    "stability",
			Passed:  true,
			Message: "stability window skipped (0s)",
		}, nil
	}
	if pollInterval <= 0 || pollInterval > window {
		pollInterval = window / 3
		if pollInterval < 10*time.Millisecond {
			pollInterval = 10 * time.Millisecond
		}
	}

	deadline := time.Now().Add(window)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		sleep := pollInterval
		if remaining < sleep {
			sleep = remaining
		}
		select {
		case <-ctx.Done():
			return failResult(name, "stability", ctx.Err().Error(), start), ctx.Err()
		case <-time.After(sleep):
		}

		st, err := runner.InspectService(ctx, composeFile, service)
		if err != nil {
			return failResult(name, "stability", err.Error(), start), err
		}
		if st.OOMKilled {
			msg := fmt.Sprintf("container %s OOMKilled during stability window", st.Name)
			return failResult(name, "stability", msg, start), fmt.Errorf("%s", msg)
		}
		if st.Status != "running" {
			msg := fmt.Sprintf("container %s transitioned to %s (exit=%d) during stability window", st.Name, st.Status, st.ExitCode)
			return failResult(name, "stability", msg, start), fmt.Errorf("%s", msg)
		}
		if st.Health == "unhealthy" {
			msg := fmt.Sprintf("container %s became unhealthy during stability window", st.Name)
			return failResult(name, "stability", msg, start), fmt.Errorf("%s", msg)
		}
		if st.RestartCount > baselineRestarts {
			msg := fmt.Sprintf("container %s restarted during stability window (restarts %d -> %d)", st.Name, baselineRestarts, st.RestartCount)
			return failResult(name, "stability", msg, start), fmt.Errorf("%s", msg)
		}
	}

	return CheckResult{
		Name:       name,
		Type:       "stability",
		Passed:     true,
		Message:    fmt.Sprintf("stable for %s with 0 restarts", window),
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

// RunSmokeChecks executes all configured HTTP, TCP, DNS, and Prometheus smoke checks.
func RunSmokeChecks(ctx context.Context, checks []config.SmokeCheckConfig) ([]CheckResult, error) {
	results := make([]CheckResult, 0, len(checks))
	for _, chk := range checks {
		res, err := RunSingleCheck(ctx, chk)
		results = append(results, res)
		if err != nil {
			return results, err
		}
	}
	return results, nil
}

// RunSingleCheck executes one smoke check with configured retries.
func RunSingleCheck(ctx context.Context, chk config.SmokeCheckConfig) (CheckResult, error) {
	start := time.Now()
	name := chk.Name
	if name == "" {
		name = chk.Type + "-check"
	}
	timeout := chk.Timeout.Duration
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	retries := chk.Retries
	if retries <= 0 {
		retries = 1
	}

	var lastErr error
	for attempt := 1; attempt <= retries; attempt++ {
		cctx, cancel := context.WithTimeout(ctx, timeout)
		switch strings.ToLower(chk.Type) {
		case "http", "https":
			lastErr = checkHTTP(cctx, chk)
		case "tcp":
			lastErr = checkTCP(cctx, chk)
		case "dns":
			lastErr = checkDNS(cctx, chk)
		case "prometheus":
			lastErr = checkPrometheus(cctx, chk)
		default:
			lastErr = fmt.Errorf("unsupported check type %q", chk.Type)
		}
		cancel()

		if lastErr == nil {
			return CheckResult{
				Name:       name,
				Type:       chk.Type,
				Passed:     true,
				Message:    "passed",
				DurationMs: time.Since(start).Milliseconds(),
			}, nil
		}
		if attempt < retries {
			select {
			case <-ctx.Done():
				return failResult(name, chk.Type, ctx.Err().Error(), start), ctx.Err()
			case <-time.After(1 * time.Second):
			}
		}
	}

	return failResult(name, chk.Type, lastErr.Error(), start), lastErr
}

func checkHTTP(ctx context.Context, chk config.SmokeCheckConfig) error {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if chk.InsecureSkipVerify {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicitly configured by user for local self-signed certs
	}
	client := &http.Client{Transport: tr}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, chk.URL, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("http GET %s: %w", chk.URL, err)
	}
	defer resp.Body.Close()

	if chk.ExpectedStatus > 0 {
		if resp.StatusCode != chk.ExpectedStatus {
			return fmt.Errorf("http %s returned status %d, want %d", chk.URL, resp.StatusCode, chk.ExpectedStatus)
		}
	} else if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return fmt.Errorf("http %s returned unhealthy status %d", chk.URL, resp.StatusCode)
	}

	if chk.BodyContains != "" {
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return err
		}
		if !strings.Contains(string(body), chk.BodyContains) {
			return fmt.Errorf("http %s response body missing %q", chk.URL, chk.BodyContains)
		}
	}
	return nil
}

func checkTCP(ctx context.Context, chk config.SmokeCheckConfig) error {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", chk.Address)
	if err != nil {
		return fmt.Errorf("tcp dial %s: %w", chk.Address, err)
	}
	_ = conn.Close()
	return nil
}

func checkDNS(ctx context.Context, chk config.SmokeCheckConfig) error {
	resolver := net.DefaultResolver
	if chk.Address != "" {
		addr := chk.Address
		if !strings.Contains(addr, ":") {
			addr += ":53"
		}
		resolver = &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, network, addr)
			},
		}
	}
	addrs, err := resolver.LookupHost(ctx, chk.Query)
	if err != nil {
		return fmt.Errorf("dns lookup %q via %q: %w", chk.Query, chk.Address, err)
	}
	if len(addrs) == 0 {
		return fmt.Errorf("dns lookup %q returned 0 records", chk.Query)
	}
	return nil
}

func checkPrometheus(ctx context.Context, chk config.SmokeCheckConfig) error {
	base := strings.TrimRight(chk.URL, "/")
	endpoint := base + "/api/v1/query?query=" + url.QueryEscape(chk.Query)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("prometheus query %q: %w", chk.Query, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("prometheus returned HTTP %d", resp.StatusCode)
	}

	var payload struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Value []any `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return fmt.Errorf("decode prometheus response: %w", err)
	}
	if payload.Status != "success" {
		return fmt.Errorf("prometheus query status=%q", payload.Status)
	}
	if len(payload.Data.Result) == 0 {
		return fmt.Errorf("prometheus query %q returned 0 series", chk.Query)
	}
	for _, series := range payload.Data.Result {
		if len(series.Value) < 2 {
			continue
		}
		valStr, ok := series.Value[1].(string)
		if !ok {
			continue
		}
		v, err := strconv.ParseFloat(valStr, 64)
		if err != nil || v <= 0 {
			return fmt.Errorf("prometheus query %q returned failing value %q", chk.Query, valStr)
		}
	}
	return nil
}

func failResult(name, checkType, msg string, start time.Time) CheckResult {
	return CheckResult{
		Name:       name,
		Type:       checkType,
		Passed:     false,
		Message:    msg,
		DurationMs: time.Since(start).Milliseconds(),
	}
}
