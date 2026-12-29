package gitops

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/byjackyoung/rollpin/internal/config"
)

// Manager handles optional Git hygiene (commit verified Compose updates).
type Manager interface {
	CommitRollout(ctx context.Context, files []string, project, service, fromImage, toImage, digest string) (string, error)
}

// CLIManager executes git commands against the configured repository.
type CLIManager struct {
	cfg config.GitConfig
}

// NewCLIManager creates a Git manager if Git integration is enabled.
func NewCLIManager(cfg config.GitConfig) *CLIManager {
	return &CLIManager{cfg: cfg}
}

// CommitRollout stages only the modified Compose/.env files and creates a
// clean commit documenting the verified upgrade and resolved image digest.
func (m *CLIManager) CommitRollout(ctx context.Context, files []string, project, service, fromImage, toImage, digest string) (string, error) {
	if !m.cfg.Enabled || !m.cfg.AutoCommit || len(files) == 0 {
		return "", nil
	}

	repoDir := m.cfg.RepoPath
	if repoDir == "" {
		repoDir = filepath.Dir(files[0])
	}

	// Verify inside a git repository and find its top-level root.
	rootOut, err := runGit(ctx, repoDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("not a git repository (%s): %w", repoDir, err)
	}
	repoRoot := strings.TrimSpace(rootOut)

	// Stage only the exact files modified by rollpin.
	relFiles := make([]string, 0, len(files))
	for _, f := range files {
		rel, err := filepath.Rel(repoRoot, f)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		relFiles = append(relFiles, rel)
	}
	if len(relFiles) == 0 {
		return "", nil
	}

	addArgs := append([]string{"add", "--"}, relFiles...)
	if _, err := runGit(ctx, repoRoot, addArgs...); err != nil {
		return "", fmt.Errorf("git add: %w", err)
	}

	// Check if there are actually staged changes.
	if _, err := runGit(ctx, repoRoot, "diff", "--cached", "--quiet"); err == nil {
		return "", nil
	}

	prefix := m.cfg.CommitPrefix
	if prefix == "" {
		prefix = "chore(containers):"
	}
	subject := fmt.Sprintf("%s bump %s/%s to %s", prefix, project, service, toImage)
	body := fmt.Sprintf("Previous: %s\nUpdated:  %s", fromImage, toImage)
	if digest != "" {
		body += fmt.Sprintf("\nDigest:   %s", digest)
	}
	body += "\nVerified: rollpin post-deploy checks passed"

	if _, err := runGit(ctx, repoRoot, "commit", "-m", subject, "-m", body); err != nil {
		return "", fmt.Errorf("git commit: %w", err)
	}

	sha, err := runGit(ctx, repoRoot, "rev-parse", "--short", "HEAD")
	if err != nil {
		return "", nil
	}
	return strings.TrimSpace(sha), nil
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
