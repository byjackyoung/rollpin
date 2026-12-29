package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// ContainerState describes the live runtime state of a Compose service container.
type ContainerState struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Image        string `json:"image"`
	ImageDigest  string `json:"image_digest"`
	Status       string `json:"status"`        // running, exited, restarting, dead, created
	Health       string `json:"health"`        // healthy, unhealthy, starting, or "" if no HEALTHCHECK
	RestartCount int    `json:"restart_count"`
	OOMKilled    bool   `json:"oom_killed"`
	ExitCode     int    `json:"exit_code"`
}

// Runner abstracts Docker & Docker Compose CLI operations so the rollout
// engine can be deterministically tested with failure injection.
type Runner interface {
	ValidateCompose(ctx context.Context, composeFile string) error
	Pull(ctx context.Context, composeFile string, services ...string) error
	Up(ctx context.Context, composeFile string, services ...string) error
	InspectService(ctx context.Context, composeFile, service string) (*ContainerState, error)
	Logs(ctx context.Context, containerID string, tailLines int) (string, error)
}

// CLIRunner executes real `docker` and `docker compose` commands.
type CLIRunner struct {
	Binary string // Defaults to "docker"
}

// NewCLIRunner returns a Runner backed by the local Docker CLI.
func NewCLIRunner() *CLIRunner {
	return &CLIRunner{Binary: "docker"}
}

func (r *CLIRunner) bin() string {
	if r.Binary == "" {
		return "docker"
	}
	return r.Binary
}

func (r *CLIRunner) run(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, r.bin(), args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		errOut := strings.TrimSpace(stderr.String())
		if errOut == "" {
			errOut = strings.TrimSpace(stdout.String())
		}
		return stdout.String(), fmt.Errorf("docker %s: %w: %s", strings.Join(args, " "), err, errOut)
	}
	return stdout.String(), nil
}

func (r *CLIRunner) ValidateCompose(ctx context.Context, composeFile string) error {
	_, err := r.run(ctx, filepath.Dir(composeFile), "compose", "--profile", "*", "-f", composeFile, "config", "--quiet")
	return err
}

func (r *CLIRunner) Pull(ctx context.Context, composeFile string, services ...string) error {
	args := append([]string{"compose", "--profile", "*", "-f", composeFile, "pull"}, services...)
	_, err := r.run(ctx, filepath.Dir(composeFile), args...)
	return err
}

func (r *CLIRunner) Up(ctx context.Context, composeFile string, services ...string) error {
	args := append([]string{"compose", "--profile", "*", "-f", composeFile, "up", "-d", "--no-deps"}, services...)
	_, err := r.run(ctx, filepath.Dir(composeFile), args...)
	return err
}

func (r *CLIRunner) InspectService(ctx context.Context, composeFile, service string) (*ContainerState, error) {
	out, err := r.run(ctx, filepath.Dir(composeFile), "compose", "--profile", "*", "-f", composeFile, "ps", "-q", service)
	if err != nil {
		return nil, err
	}
	lines := strings.Fields(strings.TrimSpace(out))
	if len(lines) == 0 {
		return nil, fmt.Errorf("no container found for service %q", service)
	}
	containerID := lines[0]

	raw, err := r.run(ctx, "", "inspect", containerID)
	if err != nil {
		return nil, err
	}

	var inspected []struct {
		ID           string `json:"Id"`
		Name         string `json:"Name"`
		Image        string `json:"Image"`
		RestartCount int    `json:"RestartCount"`
		Config       struct {
			Image string `json:"Image"`
		} `json:"Config"`
		State struct {
			Status    string `json:"Status"`
			OOMKilled bool   `json:"OOMKilled"`
			ExitCode  int    `json:"ExitCode"`
			Health    *struct {
				Status string `json:"Status"`
			} `json:"Health"`
		} `json:"State"`
	}
	if err := json.Unmarshal([]byte(raw), &inspected); err != nil || len(inspected) == 0 {
		return nil, fmt.Errorf("parse docker inspect output: %w", err)
	}

	item := inspected[0]
	st := &ContainerState{
		ID:           item.ID,
		Name:         strings.TrimPrefix(item.Name, "/"),
		Image:        item.Config.Image,
		ImageDigest:  item.Image,
		Status:       item.State.Status,
		RestartCount: item.RestartCount,
		OOMKilled:    item.State.OOMKilled,
		ExitCode:     item.State.ExitCode,
	}
	if item.State.Health != nil {
		st.Health = item.State.Health.Status
	}

	// Try to resolve canonical RepoDigest for deterministic rollback tracking.
	if imgRaw, err := r.run(ctx, "", "image", "inspect", item.Image, "--format", "{{json .RepoDigests}}"); err == nil {
		var repoDigests []string
		if json.Unmarshal([]byte(strings.TrimSpace(imgRaw)), &repoDigests) == nil && len(repoDigests) > 0 {
			if _, dig, ok := strings.Cut(repoDigests[0], "@"); ok {
				st.ImageDigest = dig
			}
		}
	}

	return st, nil
}

func (r *CLIRunner) Logs(ctx context.Context, containerID string, tailLines int) (string, error) {
	if tailLines <= 0 {
		tailLines = 80
	}
	cmd := exec.CommandContext(ctx, r.bin(), "logs", "--tail", strconv.Itoa(tailLines), containerID)
	var combined bytes.Buffer
	cmd.Stdout = &combined
	cmd.Stderr = &combined
	err := cmd.Run()
	return combined.String(), err
}

// RunningServices returns the set of service names currently running in composeFile,
// including services defined under optional Compose profiles.
func (r *CLIRunner) RunningServices(ctx context.Context, composeFile string) (map[string]bool, error) {
	out, err := r.run(ctx, filepath.Dir(composeFile), "compose", "--profile", "*", "-f", composeFile, "ps", "--status", "running", "--services")
	if err != nil {
		return nil, err
	}
	running := make(map[string]bool)
	for _, line := range strings.Split(out, "\n") {
		if name := strings.TrimSpace(line); name != "" {
			running[name] = true
		}
	}
	return running, nil
}
