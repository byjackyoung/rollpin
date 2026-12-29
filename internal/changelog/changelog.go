package changelog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/byjackyoung/rollpin/internal/version"
)

// ReleaseNote captures one upstream release between current and candidate versions.
type ReleaseNote struct {
	Tag         string `json:"tag"`
	Name        string `json:"name,omitempty"`
	URL         string `json:"url,omitempty"`
	PublishedAt string `json:"published_at,omitempty"`
	Excerpt     string `json:"excerpt,omitempty"`
}

// Summary aggregates release notes plus detected breaking changes and CVEs.
type Summary struct {
	Repo               string        `json:"repo,omitempty"`
	CompareURL         string        `json:"compare_url,omitempty"`
	Releases           []ReleaseNote `json:"releases,omitempty"`
	HasBreakingChanges bool          `json:"has_breaking_changes"`
	BreakingHighlights []string      `json:"breaking_highlights,omitempty"`
	HasSecurityFix     bool          `json:"has_security_fix"`
	SecurityAdvisories []string      `json:"security_advisories,omitempty"`
}

// Fetcher retrieves upstream release notes for a container image update.
type Fetcher interface {
	Fetch(ctx context.Context, githubRepo, currentTag, targetTag string) (*Summary, error)
}

// GitHubFetcher queries the GitHub Releases API to summarize changes between
// two pinned versions and flag breaking changes or security advisories.
type GitHubFetcher struct {
	httpClient *http.Client
	baseURL    string
	token      string
}

// NewGitHubFetcher creates a GitHub release notes fetcher.
func NewGitHubFetcher(token string) *GitHubFetcher {
	return &GitHubFetcher{
		httpClient: &http.Client{Timeout: 12 * time.Second},
		baseURL:    "https://api.github.com",
		token:      token,
	}
}

// SetBaseURL overrides the GitHub API URL (used in tests).
func (f *GitHubFetcher) SetBaseURL(u string) {
	f.baseURL = strings.TrimRight(u, "/")
}

// DiscoverGitHubRepo infers "owner/repo" from explicit override, OCI image
// labels, or well-known registry/repository patterns.
func DiscoverGitHubRepo(explicit string, ref version.ImageRef, labels map[string]string) string {
	if explicit != "" {
		return cleanGitHubRepo(explicit)
	}
	for _, key := range []string{
		"org.opencontainers.image.source",
		"org.opencontainers.image.url",
		"org.label-schema.vcs-url",
	} {
		if repo := extractGitHubOwnerRepo(labels[key]); repo != "" {
			return repo
		}
	}
	// GHCR repositories map 1:1 to GitHub repos in most cases (ghcr.io/owner/repo).
	if ref.DisplayRegistry == "ghcr.io" {
		parts := strings.Split(ref.Repository, "/")
		if len(parts) >= 2 {
			return parts[0] + "/" + parts[1]
		}
	}
	// Well-known homelab upstream mappings when OCI source label is omitted.
	known := map[string]string{
		"docker.io/adguard/adguardhome":               "AdguardTeam/AdGuardHome",
		"docker.io/prom/prometheus":                   "prometheus/prometheus",
		"docker.io/prom/alertmanager":                 "prometheus/alertmanager",
		"docker.io/prom/node-exporter":                "prometheus/node_exporter",
		"docker.io/prom/blackbox-exporter":            "prometheus/blackbox_exporter",
		"docker.io/grafana/grafana":                   "grafana/grafana",
		"docker.io/qmcgaw/gluetun":                    "qdm12/gluetun",
		"docker.io/jc21/nginx-proxy-manager":          "NginxProxyManager/nginx-proxy-manager",
		"ghcr.io/goauthentik/server":                  "goauthentik/authentik",
		"ghcr.io/gethomepage/homepage":                "gethomepage/homepage",
		"ghcr.io/google/cadvisor":                     "google/cadvisor",
		"ghcr.io/flaresolverr/flaresolverr":           "FlareSolverr/FlareSolverr",
		"lscr.io/linuxserver/bazarr":                  "morpheus65535/bazarr",
		"lscr.io/linuxserver/radarr":                  "Radarr/Radarr",
		"lscr.io/linuxserver/sonarr":                  "Sonarr/Sonarr",
		"lscr.io/linuxserver/prowlarr":                "Prowlarr/Prowlarr",
		"lscr.io/linuxserver/jellyfin":                "jellyfin/jellyfin",
		"lscr.io/linuxserver/transmission":            "transmission/transmission",
		"quay.io/martinhelmich/prometheus-nginxlog-exporter": "martin-helmich/prometheus-nginxlog-exporter",
	}
	if repo, ok := known[ref.CanonicalRepo()]; ok {
		return repo
	}
	return ""
}

// Fetch retrieves releases between currentTag and targetTag (inclusive of targetTag)
// and scans release bodies for breaking changes and security/CVE advisories.
func (f *GitHubFetcher) Fetch(ctx context.Context, githubRepo, currentTag, targetTag string) (*Summary, error) {
	repo := cleanGitHubRepo(githubRepo)
	if repo == "" {
		return nil, nil
	}

	endpoint := fmt.Sprintf("%s/repos/%s/releases?per_page=30", f.baseURL, repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "rollpin/1.0")
	if f.token != "" {
		req.Header.Set("Authorization", "Bearer "+f.token)
	}

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github releases API returned HTTP %d for %s", resp.StatusCode, repo)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}

	var ghReleases []struct {
		TagName     string `json:"tag_name"`
		Name        string `json:"name"`
		HTMLURL     string `json:"html_url"`
		Body        string `json:"body"`
		PublishedAt string `json:"published_at"`
		Draft       bool   `json:"draft"`
		Prerelease  bool   `json:"prerelease"`
	}
	if err := json.Unmarshal(body, &ghReleases); err != nil {
		return nil, err
	}

	curVer := version.ParseTag(stripLSIOFlavor(currentTag))
	tgtVer := version.ParseTag(stripLSIOFlavor(targetTag))

	summary := &Summary{
		Repo: repo,
	}
	if currentTag != "" && targetTag != "" {
		summary.CompareURL = fmt.Sprintf("https://github.com/%s/compare/%s...%s", repo, stripLSIOFlavor(currentTag), stripLSIOFlavor(targetTag))
	}

	advisorySet := make(map[string]struct{})
	var matched []ReleaseNote

	for _, rel := range ghReleases {
		if rel.Draft || rel.Prerelease {
			continue
		}
		rv := version.ParseTag(rel.TagName)
		if curVer.Valid && tgtVer.Valid && rv.Valid {
			// Include releases strictly newer than current and <= target.
			if version.Compare(rv, curVer) <= 0 || version.Compare(rv, tgtVer) > 0 {
				continue
			}
		} else if rel.TagName != targetTag && rel.TagName != stripLSIOFlavor(targetTag) {
			continue
		}

		matched = append(matched, ReleaseNote{
			Tag:         rel.TagName,
			Name:        rel.Name,
			URL:         rel.HTMLURL,
			PublishedAt: rel.PublishedAt,
			Excerpt:     summarizeBody(rel.Body, 420),
		})

		analyzeReleaseBody(rel.Body, summary, advisorySet)
	}

	// Keep at most 5 most recent releases in the summary.
	if len(matched) > 5 {
		matched = matched[:5]
	}
	summary.Releases = matched

	for adv := range advisorySet {
		summary.SecurityAdvisories = append(summary.SecurityAdvisories, adv)
	}
	sort.Strings(summary.SecurityAdvisories)
	if len(summary.SecurityAdvisories) > 0 {
		summary.HasSecurityFix = true
	}

	return summary, nil
}

var (
	ghURLRe     = regexp.MustCompile(`(?i)github\.com[:/]([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)`)
	cveRe       = regexp.MustCompile(`CVE-\d{4}-\d{4,7}`)
	ghsaRe      = regexp.MustCompile(`GHSA-[a-z0-9]{4}-[a-z0-9]{4}-[a-z0-9]{4}`)
	breakingRe  = regexp.MustCompile(`(?i)\b(breaking[\s-]*change|breaking:|migration required|backwards?[- ]incompatible|removed support|dropped support|action required)\b`)
	securityRe  = regexp.MustCompile(`(?i)\b(security fix|security advisory|vulnerability|vulnerabilities|privilege escalation|remote code execution|xss|sql injection)\b`)
	lsioStripRe = regexp.MustCompile(`(?:-r\d+)?(?:-ls\d+)$`)
)

func extractGitHubOwnerRepo(raw string) string {
	if raw == "" {
		return ""
	}
	m := ghURLRe.FindStringSubmatch(raw)
	if len(m) < 2 {
		return ""
	}
	return cleanGitHubRepo(m[1])
}

func cleanGitHubRepo(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "https://github.com/")
	s = strings.TrimPrefix(s, "http://github.com/")
	s = strings.TrimSuffix(s, ".git")
	s = strings.Trim(s, "/")
	parts := strings.Split(s, "/")
	if len(parts) < 2 {
		return ""
	}
	return parts[0] + "/" + parts[1]
}

func stripLSIOFlavor(tag string) string {
	return lsioStripRe.ReplaceAllString(tag, "")
}

func analyzeReleaseBody(body string, summary *Summary, advisorySet map[string]struct{}) {
	for _, cve := range cveRe.FindAllString(body, -1) {
		advisorySet[cve] = struct{}{}
	}
	for _, ghsa := range ghsaRe.FindAllString(body, -1) {
		advisorySet[ghsa] = struct{}{}
	}
	if securityRe.MatchString(body) {
		summary.HasSecurityFix = true
	}

	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(strings.TrimLeft(line, "#*- "))
		if trimmed == "" {
			continue
		}
		if breakingRe.MatchString(trimmed) {
			summary.HasBreakingChanges = true
			if len(summary.BreakingHighlights) < 4 {
				if len(trimmed) > 160 {
					trimmed = trimmed[:157] + "..."
				}
				summary.BreakingHighlights = append(summary.BreakingHighlights, trimmed)
			}
		}
	}
}

func summarizeBody(body string, maxLen int) string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	var clean []string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "<!--") {
			continue
		}
		clean = append(clean, l)
		if len(clean) >= 6 {
			break
		}
	}
	joined := strings.Join(clean, "\n")
	if len(joined) > maxLen {
		return joined[:maxLen-3] + "..."
	}
	return joined
}
