<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/logo-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/logo.svg">
    <img alt="rollpin" src="docs/logo.svg" height="56">
  </picture>
</p>

**Watchtower for people who actually pin versions and version-control their Docker Compose stacks.**

`rollpin` is a safe, single-binary **pinned-container upgrade & auto-rollback manager** for multi-project Docker Compose hosts. Instead of blindly pulling `:latest`, it scans your pinned Compose files across OCI registries, highlights breaking changes and CVEs from GitHub Releases, edits YAML/`.env` files **byte-exact without breaking comments or anchors**, executes staged rollouts with layered post-deploy verification, and **automatically rolls back** (with captured container logs) if anything breaks.

---

## Why `rollpin`?

Blind auto-updaters are dangerous for stateful and infrastructure-critical stacks (Postgres, Authentik, Nginx Proxy Manager, AdGuard Home, VPN gateways). Pinning explicit tags and digests keeps production predictable, but manually tracking releases across 8+ independent Compose files, reading changelogs, running backups, upgrading one service, verifying health, and rolling back failures is tedious toil.

`rollpin` bridges that gap:

- **Safe by default:** Notify-only globally with explicit approval via CLI or the embedded mobile-friendly Vue 3 Web UI, plus opt-in per-service `auto-patch` / `auto-minor` policies with full rollback protection.
- **Format-preserving YAML & `.env` edits:** Uses `yaml.v3` AST line tracking for surgical in-place replacements — YAML anchors (`&common`), merge keys (`<<: *common`), blank lines, quoting styles, and inline comments survive **byte-for-byte**.
- **Real-world container tag intelligence:** Understands standard SemVer (`v0.107.80`, `13.3.2`), variant-locked tags (`postgres:16.16-alpine` never jumps to `-bookworm`), CalVer (`2026.11.0`), 4-part `*arr` versions, LinuxServer.io revisions (`v1.6.0-ls361`, `12.0ubu2604-ls48`, `4.1.3-r0-ls359`), `${VAR:-default}` shared variables (`server` + `worker` rolled together), and `@sha256:...` digest-only pins.
- **Staged rollout + layered verification + automatic rollback:**
  1. Snapshot previous Compose/`.env` bytes & running container digest
  2. Run pre-upgrade backup hook (abort cleanly on failure)
  3. Patch target pin & validate via `docker compose config --quiet`
  4. Pull candidate image *before* touching running containers
  5. Recreate only the target service (and coupled dependents via `recreate_with`)
  6. Verify: Docker `HEALTHCHECK` -> HTTP / TCP / DNS / Prometheus (Blackbox) smoke checks -> **startup stability window** (catches delayed crash-loops & OOM kills)
  7. On any failure: capture failing container logs, restore original files verbatim, recreate previous pinned container, verify rollback health, and alert Discord/webhooks
  8. On success: optionally commit the verified Compose diff to Git with old/new tags and digest

---

## Architecture

```mermaid
flowchart LR
    C["Compose Stacks\n(YAML + .env)"] --> S["Multi-Project\nScanner"]
    R["OCI Registries\n(Docker Hub, GHCR, LSIO, Quay, NVCR)"] --> S
    G["GitHub Releases\n(Breaking / CVE Parser)"] --> S
    S --> ST["Atomic State Store\n& Prometheus /metrics"]
    S --> N["Discord & Generic\nWebhooks"]
    UI["Embedded Vue 3 UI\n& CLI (diff / apply)"] --> E["Staged Rollout &\nAuto-Rollback Engine"]
    S -. "opt-in auto-patch" .-> E
    E --> B["Backup Hook"]
    E --> D["Docker Compose\n(validate -> pull -> up)"]
    D --> V["Layered Verifier\n(Health + HTTP/TCP/DNS/Prom + Stability)"]
    V -- "PASS" --> GIT["Optional Git Commit"]
    V -- "FAIL" --> RB["Capture Logs &\nAuto-Rollback"]
    RB --> N
```

---

## Quick Start

### 1. Build from source (Go 1.26+ & Node 22+)

```bash
make build
./bin/rollpin version
```

#### Build a static native Linux binary via Docker (no local Go or Node required)

On Linux Docker hosts without Go 1.26 or Node 22 installed locally, use the BuildKit `binary` export target to produce `./bin/rollpin` directly with no leftover containers or images:

```bash
make build-docker-bin
# Equivalent command:
# DOCKER_BUILDKIT=1 docker build --target binary --output type=local,dest=bin .
./bin/rollpin version
```

Or build the multi-stage container image:

```bash
make docker
```

### 2. Discover your Compose stacks & generate `rollpin.yaml`

```bash
rollpin init /srv/homelab/docker /srv/homelab/media-stack
rollpin validate --config rollpin.yaml
```

`rollpin init` inspects Compose `profiles:` definitions and automatically pins (`policy: pin`, with a comment noting the profile) any profile-gated services that are not currently running, preventing update noise from dormant optional services.

#### Secrets & `.env` loading

Secret placeholders such as `${ROLLPIN_API_TOKEN}`, `${DISCORD_WEBHOOK_URL}`, and `${GITHUB_TOKEN}` in `rollpin.yaml` are expanded from process environment variables first, falling back automatically to a sibling `.env` file next to `rollpin.yaml` when present (or an explicit `--env-file /path/to/.env` / `ROLLPIN_ENV_FILE`). Already-exported process environment variables always take precedence over `.env`.

Runtime backup hook variables (`${ROLLPIN_PROJECT}`, `${ROLLPIN_SERVICE}`, `${ROLLPIN_FROM_IMAGE}`, `${ROLLPIN_TO_IMAGE}`) are preserved during config loading and injected when the hook runs.

See [`examples/rollpin.homelab.yaml`](examples/rollpin.homelab.yaml) for a complete, production-style multi-project configuration with backup hooks, DNS/HTTP/Prometheus smoke checks, coupled services, Authentik forward-auth, Discord webhooks, and Git auto-commit.

### 3. Scan, preview diffs, and roll out safely

```bash
# Scan all pinned Compose stacks across registries + GitHub release notes
rollpin scan --config rollpin.yaml

# Preview the exact byte-preserving YAML/.env diff before touching anything
rollpin diff adguard/adguardhome

# Run a staged rollout with backup hook, verification, and automatic rollback
rollpin apply adguard/adguardhome --dry-run
rollpin apply adguard/adguardhome

# Roll back manually to the previous verified pin at any time
rollpin rollback adguard/adguardhome

# View rollout & rollback audit history
rollpin history
```

### 4. Run the daemon, Prometheus `/metrics`, and Approval UI

```bash
rollpin serve --config rollpin.yaml --listen 127.0.0.1:8080
```

- **Approval Web UI:** `http://127.0.0.1:8080/` (mobile-friendly Vue 3 + TypeScript dashboard embedded directly inside the Go binary)
- **Prometheus Metrics:** `http://127.0.0.1:8080/metrics`
- **Healthcheck:** `http://127.0.0.1:8080/healthz`

Auth supports either `Authorization: Bearer <ROLLPIN_API_TOKEN>` or a trusted reverse-proxy header (e.g., `X-Authentik-Username` / `Remote-User` behind Nginx Proxy Manager + Authentik).

---

## Production Native Deployment (systemd, sudoers, NPM + Authentik)

Ready-to-adapt deployment templates live under `examples/`:

- [`examples/rollpin.service`](examples/rollpin.service) — Native systemd unit (`User=rollpin`, `Group=docker`, `EnvironmentFile=`)
- [`examples/sudoers-rollpin-backup`](examples/sudoers-rollpin-backup) — Narrow `NOPASSWD` sudoers drop-in for `0700 root:root` backup scripts
- [`examples/npm-authentik-advanced.conf`](examples/npm-authentik-advanced.conf) — Nginx Proxy Manager `advanced_config` for Authentik forward-auth

Key production host notes:

1. **Systemd + `sudo` backup hooks:** If `backup_hook.command` invokes `sudo -n /usr/local/sbin/homelab-backup.sh` for a `0700 root:root` script, do **not** set `NoNewPrivileges=true` in `rollpin.service` — `NoNewPrivileges` blocks `sudo`'s setuid elevation.
2. **Nginx Proxy Manager + Authentik `X-Authentik-Username` header:** NPM's generated `location /` includes `proxy_set_header` directives, which in Nginx silently wipe any `proxy_set_header` placed at `server` level. Place `proxy_set_header X-Authentik-Username $authentik_username;` inside an explicit `location /api/` block *after* `include conf.d/include/proxy.conf;` while stripping untrusted client `X-Authentik-*` headers (see [`examples/npm-authentik-advanced.conf`](examples/npm-authentik-advanced.conf)).
3. **Bind to the Docker proxy bridge gateway:** For native systemd installs behind containerized NPM and Prometheus, set `server.listen` to the Docker bridge gateway IP (e.g. `172.19.0.1:8080`) instead of `0.0.0.0:8080` so containers can reach `rollpin` directly without exposing a LAN port. **Security note:** `server.trusted_header` trusts any client able to connect to `server.listen` — if untrusted containers share that bridge, restrict access to your reverse proxy (via a dedicated bridge or host firewall rule) or omit `trusted_header` and rely on `api_token`.
4. **Snapshot-based homelab repos:** If your live Compose directories are not direct Git working trees, set `git.enabled: false` in `rollpin.yaml`.

---

## Rollout Policies

Set globally under `defaults.policy` and override per project or per service:

| Policy | Behavior |
| --- | --- |
| `notify` *(default)* | Scan, classify updates, send Discord/webhook alerts; wait for explicit CLI or UI approval |
| `auto-patch` | Automatically roll out patch/revision updates (e.g. `v1.6.0-ls361 -> v1.6.0-ls365`, `v0.107.80 -> v0.107.81`) with full verification & auto-rollback; notify on minor/major |
| `auto-minor` | Automatically roll out patch & minor updates with verification & auto-rollback; notify on major |
| `pin` | Track service inventory without proposing or executing upgrades |

Add `pin_major: true` on stateful services (such as PostgreSQL) to never propose cross-major upgrades like `16.x -> 17.x`.

---

## Prometheus Metrics

`GET /metrics` exposes:

- `rollpin_tracked_services` — total pinned Compose services tracked
- `rollpin_outdated_services{project,service,severity}` — outdated services by semver severity (`patch`, `minor`, `major`, `digest`)
- `rollpin_service_up_to_date{project,service}` — `1` if current, `0` if an update is available
- `rollpin_pending_approvals` — outdated services awaiting manual approval
- `rollpin_last_scan_timestamp_seconds` / `rollpin_last_scan_duration_seconds` / `rollpin_last_scan_success`
- `rollpin_rollouts_total{project,service,outcome}` — rollout outcomes (`succeeded`, `rolled_back`, `aborted`, `failed`)
- `rollpin_rollout_duration_seconds{project,service,outcome}` — rollout latency histogram

---

## Container Image (GHCR)

Multi-architecture container images (`linux/amd64`, `linux/arm64`) are built and published automatically to GitHub Container Registry via [`.github/workflows/publish.yml`](.github/workflows/publish.yml):

```bash
docker pull ghcr.io/byjackyoung/rollpin:v0.1.0
```

### Available Tags

| Tag | Published On | Description |
| --- | --- | --- |
| `vX.Y.Z` (e.g. `v0.1.0`) | SemVer tag push (`v*.*.*`) | Immutable release tag — **recommended for pinning** in Compose files |
| `vX.Y` (e.g. `v0.1`) | Stable SemVer tag push | Latest patch release within a minor series (skipped for prereleases like `v0.1.0-rc.1`) |
| `sha-<short>` (e.g. `sha-fbe7119`) | `main` & tag pushes | Immutable commit-pinned image |
| `main` | Push to `main` | Rolling image built from the `main` branch |
| `latest` | Stable SemVer tag push | Latest stable release (never updated by prereleases or `main` pushes) |

Tagged `v*.*.*` releases also attach prebuilt static Linux binaries (`rollpin-linux-amd64`, `rollpin-linux-arm64`) and `checksums.txt` to the corresponding GitHub Release for native systemd deployments.

### Homelab Compose Deployment

See [`examples/compose.yaml`](examples/compose.yaml) for a ready-to-use Compose stack pulling from `ghcr.io/byjackyoung/rollpin:<pinned-tag>` with `/var/run/docker.sock`, persistent state volume, healthcheck, and matching host-path mounts (mount your managed Compose directories at the **exact same path** inside the container, e.g. `/srv/homelab:/srv/homelab`, so relative bind mounts resolve identically on the host Docker daemon).

### GHCR Package Visibility & Authentication

Newly published GHCR packages default to **private** on GitHub:

- **Public pull (no login needed on homelab hosts):** After the first publish, make the package public once in GitHub under **Packages → `rollpin` → Package settings → Danger Zone → Change visibility → Public**.
- **Private pull:** Authenticate each Docker host with a GitHub Personal Access Token (classic) carrying the `read:packages` scope:

```bash
echo "$GHCR_READ_PACKAGES_TOKEN" | docker login ghcr.io -u byjackyoung --password-stdin
```

---

## Testing

The test suite includes a mock OCI Distribution v2 registry (Bearer auth + pagination + manifest digests + OCI labels), YAML round-trip preservation tests with anchors/merge keys/comments/`.env`, GitHub Releases breaking-change/CVE extraction tests, HTTP/TCP/Prometheus smoke check tests, and failure-injection rollout/auto-rollback integration tests:

```bash
go vet ./...
go test -race -cover ./...
cd web && npm run typecheck
```

---

## License

MIT — see [LICENSE](LICENSE).
