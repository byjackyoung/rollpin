package docker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIRunner_ComposeProfileFlagsAndRunningServices(t *testing.T) {
	dir := t.TempDir()
	logFile := filepath.Join(dir, "args.log")
	fakeDocker := filepath.Join(dir, "fake-docker")

	script := `#!/bin/sh
printf '%s\n' "$*" >> "` + logFile + `"
if [ "$1" = "compose" ] && [ "$2" = "--profile" ] && [ "$3" = "*" ]; then
  shift 5 # drop: compose --profile * -f <file>
  case "$1" in
    ps)
      if [ "$2" = "--status" ]; then
        printf "radarr\n\n  bazarr4k  \n"
        exit 0
      fi
      printf "cid123\n"
      exit 0
      ;;
    config|pull|up)
      exit 0
      ;;
  esac
fi
if [ "$1" = "inspect" ]; then
  printf '[{"Id":"cid123","Name":"/bazarr4k","Image":"sha256:abc","RestartCount":0,"Config":{"Image":"lscr.io/linuxserver/bazarr:v1.6.0"},"State":{"Status":"running","OOMKilled":false,"ExitCode":0}}]\n'
  exit 0
fi
if [ "$1" = "image" ] && [ "$2" = "inspect" ]; then
  printf '["lscr.io/linuxserver/bazarr@sha256:deadbeef"]\n'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(fakeDocker, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	composeFile := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(composeFile, []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := &CLIRunner{Binary: fakeDocker}
	ctx := context.Background()

	running, err := r.RunningServices(ctx, composeFile)
	if err != nil {
		t.Fatalf("RunningServices: %v", err)
	}
	if len(running) != 2 || !running["radarr"] || !running["bazarr4k"] {
		t.Fatalf("RunningServices = %v, want {radarr, bazarr4k}", running)
	}

	if err := r.ValidateCompose(ctx, composeFile); err != nil {
		t.Fatalf("ValidateCompose: %v", err)
	}
	if err := r.Pull(ctx, composeFile, "bazarr4k"); err != nil {
		t.Fatalf("Pull: %v", err)
	}
	if err := r.Up(ctx, composeFile, "bazarr4k"); err != nil {
		t.Fatalf("Up: %v", err)
	}
	st, err := r.InspectService(ctx, composeFile, "bazarr4k")
	if err != nil {
		t.Fatalf("InspectService: %v", err)
	}
	if st.ID != "cid123" || st.ImageDigest != "sha256:deadbeef" {
		t.Fatalf("InspectService state = %+v", st)
	}

	logged, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(logged)), "\n")
	wantPrefixes := []string{
		"compose --profile * -f " + composeFile + " ps --status running --services",
		"compose --profile * -f " + composeFile + " config --quiet",
		"compose --profile * -f " + composeFile + " pull bazarr4k",
		"compose --profile * -f " + composeFile + " up -d --no-deps bazarr4k",
		"compose --profile * -f " + composeFile + " ps -q bazarr4k",
	}
	for i, want := range wantPrefixes {
		if i >= len(lines) || lines[i] != want {
			t.Fatalf("invocation[%d] = %q, want %q\nall:\n%s", i, lines[i], want, string(logged))
		}
	}
}
