package version

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Severity classifies the semver/revision magnitude of an image update.
type Severity string

const (
	SeverityNone   Severity = "none"
	SeverityDigest Severity = "digest"
	SeverityPatch  Severity = "patch"
	SeverityMinor  Severity = "minor"
	SeverityMajor  Severity = "major"
)

// SeverityRank returns an ordering value (higher means more impactful).
func (s Severity) Rank() int {
	switch s {
	case SeverityDigest:
		return 1
	case SeverityPatch:
		return 2
	case SeverityMinor:
		return 3
	case SeverityMajor:
		return 4
	default:
		return 0
	}
}

// ImageRef represents a parsed OCI container image reference while preserving
// enough metadata to format updated tags/digests in the author's original style.
type ImageRef struct {
	Raw              string `json:"raw"`
	Registry         string `json:"registry"`          // Normalized registry host (e.g. "registry-1.docker.io", "ghcr.io")
	DisplayRegistry  string `json:"display_registry"`  // Human/canonical registry ("docker.io", "ghcr.io", etc.)
	Repository       string `json:"repository"`        // Normalized repository ("library/postgres", "adguard/adguardhome")
	OriginalRepoPart string `json:"original_repo"`     // Exact prefix before :tag or @digest as written in Compose
	Tag              string `json:"tag,omitempty"`     // Tag without leading ':'
	Digest           string `json:"digest,omitempty"`  // Digest including "sha256:..."
	IsDigestOnly     bool   `json:"is_digest_only"`    // True when pinned purely by @sha256:... without a tag
}

// ParseImageRef parses an OCI image reference such as:
//   - adguard/adguardhome:v0.107.80
//   - docker.io/library/postgres:16.16-alpine
//   - ghcr.io/goauthentik/server:2026.11.0
//   - lscr.io/linuxserver/bazarr:v1.6.0-ls361
//   - nvcr.io/nvidia/k8s/dcgm-exporter@sha256:613ab03...
//   - nginx:1.27.3@sha256:abcdef...
func ParseImageRef(raw string) (ImageRef, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ImageRef{}, fmt.Errorf("empty image reference")
	}

	ref := ImageRef{Raw: trimmed}
	work := trimmed

	// Extract @digest if present.
	if idx := strings.Index(work, "@"); idx >= 0 {
		ref.Digest = work[idx+1:]
		if !strings.HasPrefix(ref.Digest, "sha256:") && !strings.HasPrefix(ref.Digest, "sha512:") {
			return ImageRef{}, fmt.Errorf("invalid digest in %q", raw)
		}
		work = work[:idx]
	}

	// Extract :tag if present (must appear after last '/').
	lastSlash := strings.LastIndex(work, "/")
	lastColon := strings.LastIndex(work, ":")
	if lastColon > lastSlash {
		ref.Tag = work[lastColon+1:]
		work = work[:lastColon]
	}

	if work == "" {
		return ImageRef{}, fmt.Errorf("missing repository in %q", raw)
	}

	ref.OriginalRepoPart = work
	ref.IsDigestOnly = ref.Tag == "" && ref.Digest != ""

	// Split registry vs repository following Docker's canonical rules.
	parts := strings.SplitN(work, "/", 2)
	if len(parts) == 1 {
		ref.DisplayRegistry = "docker.io"
		ref.Registry = "registry-1.docker.io"
		ref.Repository = "library/" + parts[0]
	} else {
		first := parts[0]
		if strings.Contains(first, ".") || strings.Contains(first, ":") || first == "localhost" {
			if first == "docker.io" || first == "index.docker.io" || first == "registry-1.docker.io" {
				ref.DisplayRegistry = "docker.io"
				ref.Registry = "registry-1.docker.io"
				repo := parts[1]
				if !strings.Contains(repo, "/") {
					repo = "library/" + repo
				}
				ref.Repository = repo
			} else {
				ref.DisplayRegistry = first
				ref.Registry = first
				ref.Repository = parts[1]
			}
		} else {
			ref.DisplayRegistry = "docker.io"
			ref.Registry = "registry-1.docker.io"
			ref.Repository = work
		}
	}

	return ref, nil
}

// FormatWithTag returns an updated image reference preserving the original
// registry/repository formatting. If a digest was also attached, it can be
// replaced by newDigest (or stripped if newDigest is empty).
func (r ImageRef) FormatWithTag(newTag, newDigest string) string {
	out := r.OriginalRepoPart
	if newTag != "" {
		out += ":" + newTag
	}
	if newDigest != "" {
		out += "@" + newDigest
	}
	return out
}

// FormatWithDigest returns a digest-pinned image reference preserving the
// original repository formatting (and tag, if originally present).
func (r ImageRef) FormatWithDigest(newDigest string) string {
	out := r.OriginalRepoPart
	if r.Tag != "" {
		out += ":" + r.Tag
	}
	if newDigest != "" {
		out += "@" + newDigest
	}
	return out
}

// CanonicalRepo returns "<display_registry>/<repository>".
func (r ImageRef) CanonicalRepo() string {
	return r.DisplayRegistry + "/" + r.Repository
}

// ParsedTag represents a structured container version tag supporting:
//   - Standard SemVer: v0.107.80, 13.3.2, 2.17.1
//   - Variant-suffixed SemVer: 16.16-alpine, 3.12-slim
//   - CalVer: 2026.11.0
//   - 4-part versions (*arr apps): 2.5.2.5491-ls157, 6.3.0.10514-ls314
//   - LinuxServer.io revisions & Alpine pkg revisions: v1.6.0-ls361, 12.0ubu2604-ls48, 4.1.3-r0-ls359
type ParsedTag struct {
	Raw        string `json:"raw"`
	Prefix     string `json:"prefix"`      // "v" or ""
	Components []int  `json:"components"`  // e.g. [16, 16] or [2, 5, 2, 5491]
	Flavor     string `json:"flavor"`      // Variant/OS suffix, e.g. "-alpine", "ubu2604"
	PkgRev     int    `json:"pkg_rev"`     // Optional Alpine package revision (-r0 -> 0), -1 if absent
	LSRev      int    `json:"ls_rev"`      // Optional LinuxServer build revision (-ls361 -> 361), -1 if absent
	PreRelease string `json:"pre_release"` // e.g. "rc.1", "beta1"
	IsCalVer   bool   `json:"is_calver"`
	Valid      bool   `json:"valid"`
}

var (
	// Matches leading optional 'v' + 2 to 4 numeric dot-separated version parts + optional remainder.
	tagCoreRe    = regexp.MustCompile(`^(v?)(\d+(?:\.\d+){1,3})(.*)$`)
	lsRevRe      = regexp.MustCompile(`-ls(\d+)$`)
	pkgRevRe     = regexp.MustCompile(`-r(\d+)$`)
	preReleaseRe = regexp.MustCompile(`(?i)(?:^|[-._])(alpha|beta|rc|dev|nightly|canary|preview|pre|snapshot|next|test|edge)(?:[-._]?\d*)?(?:$|[-._])`)
	archNoiseRe  = regexp.MustCompile(`(?i)(?:^|[-._])(amd64|arm64|arm64v8|arm32v7|armhf|armv7|i386|386|s390x|ppc64le|riscv64|windows|nanoserver|ltsc\d+)(?:$|[-._])`)
	nonVersionRe = regexp.MustCompile(`^(?i)(latest|stable|edge|nightly|beta|alpha|dev|develop|main|master|testing|canary|alpine|bookworm|bullseye|ubuntu|debian|slim|version-.*)$`)
)

// ParseTag parses a container image tag into a structured ParsedTag.
func ParseTag(raw string) ParsedTag {
	pt := ParsedTag{
		Raw:    raw,
		PkgRev: -1,
		LSRev:  -1,
	}
	if raw == "" || nonVersionRe.MatchString(raw) {
		return pt
	}

	m := tagCoreRe.FindStringSubmatch(raw)
	if m == nil {
		return pt
	}

	prefix := m[1]
	numPart := m[2]
	rest := m[3]

	// Reject tags with obvious architecture suffixes unless needed; Wait—allow caller's flavor check
	// to handle normal flavors, but ignore sha/commit-only suffixes like 1.2.3-g1a2b3c4d?
	parts := strings.Split(numPart, ".")
	comps := make([]int, 0, len(parts))
	for _, p := range parts {
		// Reject absurdly long numbers (e.g. timestamps like 20261229010203) in first component.
		if len(p) > 8 {
			return pt
		}
		v, err := strconv.Atoi(p)
		if err != nil {
			return pt
		}
		comps = append(comps, v)
	}

	pt.Prefix = prefix
	pt.Components = comps
	if len(comps) >= 2 && comps[0] >= 2000 && comps[0] <= 2199 && comps[1] >= 1 && comps[1] <= 12 {
		pt.IsCalVer = true
	}

	// Parse trailing -ls<N> (LinuxServer.io build revision).
	if lm := lsRevRe.FindStringSubmatchIndex(rest); lm != nil {
		if rev, err := strconv.Atoi(rest[lm[2]:lm[3]]); err == nil {
			pt.LSRev = rev
			rest = rest[:lm[0]]
		}
	}

	// Parse trailing -r<N> (Alpine package revision, e.g. 4.1.3-r0-ls359).
	if rm := pkgRevRe.FindStringSubmatchIndex(rest); rm != nil {
		if rev, err := strconv.Atoi(rest[rm[2]:rm[3]]); err == nil {
			pt.PkgRev = rev
			rest = rest[:rm[0]]
		}
	}

	// Detect pre-release markers in remainder.
	if pm := preReleaseRe.FindStringSubmatch(rest); pm != nil {
		pt.PreRelease = strings.TrimLeft(rest, "-._")
	} else {
		pt.Flavor = rest
	}

	pt.Valid = true
	return pt
}

// Compare compares two ParsedTags (-1 if a < b, 0 if equal, +1 if a > b).
func Compare(a, b ParsedTag) int {
	maxLen := len(a.Components)
	if len(b.Components) > maxLen {
		maxLen = len(b.Components)
	}
	for i := 0; i < maxLen; i++ {
		av, bv := 0, 0
		if i < len(a.Components) {
			av = a.Components[i]
		}
		if i < len(b.Components) {
			bv = b.Components[i]
		}
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
	}
	// Release > PreRelease for the same numeric version.
	if a.PreRelease != "" && b.PreRelease == "" {
		return -1
	}
	if a.PreRelease == "" && b.PreRelease != "" {
		return 1
	}
	if a.PreRelease != b.PreRelease {
		if a.PreRelease < b.PreRelease {
			return -1
		}
		return 1
	}
	// Compare Alpine package revision (-rN).
	if a.PkgRev != b.PkgRev {
		if a.PkgRev < b.PkgRev {
			return -1
		}
		return 1
	}
	// Compare LinuxServer build revision (-lsN).
	if a.LSRev != b.LSRev {
		if a.LSRev < b.LSRev {
			return -1
		}
		return 1
	}
	return 0
}

// ClassifyUpdate determines whether candidate is strictly newer than current
// and classifies the update severity.
func ClassifyUpdate(current, candidate ParsedTag) (Severity, bool) {
	if !current.Valid || !candidate.Valid {
		return SeverityNone, false
	}
	if Compare(current, candidate) >= 0 {
		return SeverityNone, false
	}

	c0, k0 := compAt(current.Components, 0), compAt(candidate.Components, 0)
	c1, k1 := compAt(current.Components, 1), compAt(candidate.Components, 1)
	c2, k2 := compAt(current.Components, 2), compAt(candidate.Components, 2)

	if current.IsCalVer {
		// CalVer (YYYY.MM.PATCH): year bump = major, month bump = minor, patch/rev = patch.
		if k0 > c0 {
			return SeverityMajor, true
		}
		if k1 > c1 {
			return SeverityMinor, true
		}
		return SeverityPatch, true
	}

	if k0 > c0 {
		return SeverityMajor, true
	}
	if k1 > c1 {
		// Pre-1.0 semver convention: 0.x -> 0.y is still treated as minor unless 0.0.x,
		// matching how homelab services like AdGuard v0.107.80 -> v0.108.0 work.
		return SeverityMinor, true
	}
	if k2 > c2 {
		return SeverityPatch, true
	}
	// 4th component (e.g. Radarr/Sonarr/Prowlarr build number), -rN, or -lsN bump -> patch.
	return SeverityPatch, true
}

func compAt(c []int, idx int) int {
	if idx < len(c) {
		return c[idx]
	}
	return 0
}

// SelectOptions controls how available registry tags are filtered for a pinned service.
type SelectOptions struct {
	AllowPrerelease bool
	PinMajor        bool
	MatchPrefix     bool // Default true: v1.2.3 only matches v* tags
	MatchFlavor     bool // Default true: 16.16-alpine only matches *-alpine tags
	IncludeRegex    string
	ExcludeRegex    string
}

// DefaultSelectOptions returns safe defaults for pinned production containers.
func DefaultSelectOptions() SelectOptions {
	return SelectOptions{
		AllowPrerelease: false,
		PinMajor:        false,
		MatchPrefix:     true,
		MatchFlavor:     true,
	}
}

// Candidate represents a newer tag that matched all compatibility constraints.
type Candidate struct {
	Tag      string    `json:"tag"`
	Parsed   ParsedTag `json:"-"`
	Severity Severity  `json:"severity"`
}

// SelectionResult summarizes the best available update overall as well as
// the best available update within each severity tier (e.g. latest patch even
// when a newer major exists).
type SelectionResult struct {
	Current     ParsedTag   `json:"current"`
	Latest      *Candidate  `json:"latest,omitempty"`
	LatestPatch *Candidate  `json:"latest_patch,omitempty"`
	LatestMinor *Candidate  `json:"latest_minor,omitempty"`
	LatestMajor *Candidate  `json:"latest_major,omitempty"`
	All         []Candidate `json:"all,omitempty"`
}

// SelectCandidates filters availableTags against currentTag and returns
// compatible newer versions sorted ascending (oldest -> newest).
func SelectCandidates(currentTag string, availableTags []string, opts SelectOptions) (SelectionResult, error) {
	cur := ParseTag(currentTag)
	res := SelectionResult{Current: cur}
	if !cur.Valid {
		return res, nil
	}

	var incRe, excRe *regexp.Regexp
	var err error
	if opts.IncludeRegex != "" {
		incRe, err = regexp.Compile(opts.IncludeRegex)
		if err != nil {
			return res, fmt.Errorf("invalid include_regex %q: %w", opts.IncludeRegex, err)
		}
	}
	if opts.ExcludeRegex != "" {
		excRe, err = regexp.Compile(opts.ExcludeRegex)
		if err != nil {
			return res, fmt.Errorf("invalid exclude_regex %q: %w", opts.ExcludeRegex, err)
		}
	}

	allowPre := opts.AllowPrerelease || cur.PreRelease != ""
	curHasArch := archNoiseRe.MatchString(cur.Raw)
	seen := make(map[string]struct{}, len(availableTags))
	var candidates []Candidate

	for _, rawTag := range availableTags {
		if rawTag == "" || rawTag == currentTag {
			continue
		}
		if _, dup := seen[rawTag]; dup {
			continue
		}
		seen[rawTag] = struct{}{}

		if incRe != nil && !incRe.MatchString(rawTag) {
			continue
		}
		if excRe != nil && excRe.MatchString(rawTag) {
			continue
		}

		// Skip architecture-specific tags if the current tag doesn't include an arch suffix.
		if !curHasArch && archNoiseRe.MatchString(rawTag) {
			continue
		}

		cand := ParseTag(rawTag)
		if !cand.Valid {
			continue
		}

		// Match tag shape conventions so we never jump from 16.16-alpine to 16.17-bookworm,
		// or from v1.6.0-ls361 to a non-LSIO tag, or from 16.16 (2-part) to 16.16.0 (unless same shape?
		// Allow 2-part -> 2-part or 3-part if same flavor, e.g. postgres 16.16-alpine -> 16.17-alpine).
		if opts.MatchPrefix && cur.Prefix != cand.Prefix {
			continue
		}
		if opts.MatchFlavor && cur.Flavor != cand.Flavor {
			continue
		}
		// If current uses LinuxServer -lsN convention, require candidate to also be an -lsN tag
		// (and vice versa).
		if (cur.LSRev >= 0) != (cand.LSRev >= 0) {
			continue
		}
		// If current uses Alpine -rN convention, require candidate to match.
		if (cur.PkgRev >= 0) != (cand.PkgRev >= 0) {
			continue
		}
		// Require same component count when 4-part (*arr) vs 3-part, or 2-part vs 3-part
		// (prevents postgres:16.16-alpine matching 16.16.0-alpine or jellyfin:12.0ubu2604-ls48 matching 12.0.1ubu2604-ls49?
		// Actually jellyfin might bump 12.0 -> 12.1 or 12.0.1, whereas postgres 16-alpine (1 comp, rejected) vs 16.16-alpine (2 comp).
		// Rejecting 1-component tags already prevents floating major tags like "16-alpine"!).
		if !allowPre && cand.PreRelease != "" {
			continue
		}

		sev, newer := ClassifyUpdate(cur, cand)
		if !newer {
			continue
		}
		if opts.PinMajor && sev == SeverityMajor {
			continue
		}

		candidates = append(candidates, Candidate{
			Tag:      rawTag,
			Parsed:   cand,
			Severity: sev,
		})
	}

	sort.Slice(candidates, func(i, j int) bool {
		return Compare(candidates[i].Parsed, candidates[j].Parsed) < 0
	})

	res.All = candidates
	for i := range candidates {
		c := candidates[i]
		cp := c
		res.Latest = &cp
		switch c.Severity {
		case SeverityPatch:
			res.LatestPatch = &cp
		case SeverityMinor:
			res.LatestMinor = &cp
		case SeverityMajor:
			res.LatestMajor = &cp
		}
	}

	return res, nil
}
