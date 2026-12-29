package scanner

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/byjackyoung/rollpin/internal/changelog"
	"github.com/byjackyoung/rollpin/internal/compose"
	"github.com/byjackyoung/rollpin/internal/config"
	"github.com/byjackyoung/rollpin/internal/registry"
	"github.com/byjackyoung/rollpin/internal/version"
)

// ServiceStatus captures the complete scan result for one pinned Compose service.
type ServiceStatus struct {
	ID                string             `json:"id"` // "<project>/<service>"
	Project           string             `json:"project"`
	Service           string             `json:"service"`
	ContainerName     string             `json:"container_name,omitempty"`
	ComposeFile       string             `json:"compose_file"`
	Profiles          []string           `json:"profiles,omitempty"`
	Policy            config.Policy      `json:"policy"`
	CurrentImage      string             `json:"current_image"`
	CurrentTag        string             `json:"current_tag,omitempty"`
	CurrentDigest     string             `json:"current_digest,omitempty"`
	IsDigestOnly      bool               `json:"is_digest_only"`
	Registry          string             `json:"registry"`
	Repository        string             `json:"repository"`
	HasUpdate         bool               `json:"has_update"`
	CandidateTag      string             `json:"candidate_tag,omitempty"`
	CandidateImage    string             `json:"candidate_image,omitempty"`
	CandidateDigest   string             `json:"candidate_digest,omitempty"`
	Severity          version.Severity   `json:"severity"`
	LatestPatchTag    string             `json:"latest_patch_tag,omitempty"`
	LatestMinorTag    string             `json:"latest_minor_tag,omitempty"`
	LatestMajorTag    string             `json:"latest_major_tag,omitempty"`
	AutoApplyEligible bool               `json:"auto_apply_eligible"`
	AutoApplyTag      string             `json:"auto_apply_tag,omitempty"`
	AutoApplyImage    string             `json:"auto_apply_image,omitempty"`
	CoupledServices   []string           `json:"coupled_services,omitempty"`
	Changelog         *changelog.Summary `json:"changelog,omitempty"`
	ScannedAt         time.Time          `json:"scanned_at"`
	Error             string             `json:"error,omitempty"`
}

// Report is the aggregated result of scanning all configured Compose projects.
type Report struct {
	ScannedAt       time.Time       `json:"scanned_at"`
	DurationMs      int64           `json:"duration_ms"`
	TotalServices   int             `json:"total_services"`
	OutdatedCount   int             `json:"outdated_count"`
	ErrorCount      int             `json:"error_count"`
	BySeverity      map[string]int  `json:"by_severity"`
	Services        []ServiceStatus `json:"services"`
}

// Options tunes scan behavior.
type Options struct {
	FetchChangelogs bool
	Concurrency     int
}

// Scanner scans multiple independent Compose stacks against OCI registries
// and GitHub Releases.
type Scanner struct {
	cfg       *config.Config
	registry  registry.Client
	changelog changelog.Fetcher
}

// New creates a Scanner.
func New(cfg *config.Config, reg registry.Client, cl changelog.Fetcher) *Scanner {
	return &Scanner{
		cfg:       cfg,
		registry:  reg,
		changelog: cl,
	}
}

// ScanAll scans every Compose project configured in cfg.
func (s *Scanner) ScanAll(ctx context.Context, opts Options) (*Report, error) {
	start := time.Now()
	if opts.Concurrency <= 0 {
		opts.Concurrency = 4
	}

	type workItem struct {
		project *compose.Project
		svc     compose.ServiceSpec
		index   int
	}

	var items []workItem
	for _, pcfg := range s.cfg.Projects {
		proj, err := compose.LoadProject(pcfg.Name, pcfg.Path, pcfg.EnvFile)
		if err != nil {
			items = append(items, workItem{
				project: &compose.Project{Name: pcfg.Name, ComposeFile: pcfg.Path},
				svc:     compose.ServiceSpec{Name: "_project_error", ResolvedImage: "", RawImage: err.Error()},
				index:   len(items),
			})
			continue
		}
		for _, svc := range proj.Services {
			items = append(items, workItem{
				project: proj,
				svc:     svc,
				index:   len(items),
			})
		}
	}

	results := make([]ServiceStatus, len(items))
	sem := make(chan struct{}, opts.Concurrency)
	var wg sync.WaitGroup

	for _, item := range items {
		it := item
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			if it.svc.Name == "_project_error" {
				results[it.index] = ServiceStatus{
					ID:          it.project.Name + "/_error",
					Project:     it.project.Name,
					Service:     "_error",
					ComposeFile: it.project.ComposeFile,
					Severity:    version.SeverityNone,
					ScannedAt:   time.Now().UTC(),
					Error:       it.svc.RawImage,
				}
				return
			}
			results[it.index] = s.scanOne(ctx, it.project, it.svc, opts.FetchChangelogs)
		}()
	}
	wg.Wait()

	rep := &Report{
		ScannedAt:     time.Now().UTC(),
		DurationMs:    time.Since(start).Milliseconds(),
		TotalServices: len(results),
		BySeverity: map[string]int{
			string(version.SeverityDigest): 0,
			string(version.SeverityPatch):  0,
			string(version.SeverityMinor):  0,
			string(version.SeverityMajor):  0,
		},
		Services: results,
	}

	for _, st := range results {
		if st.Error != "" {
			rep.ErrorCount++
		}
		if st.HasUpdate {
			rep.OutdatedCount++
			rep.BySeverity[string(st.Severity)]++
		}
	}

	return rep, nil
}

func (s *Scanner) scanOne(ctx context.Context, proj *compose.Project, svc compose.ServiceSpec, fetchChangelogs bool) ServiceStatus {
	eff := s.cfg.EffectiveFor(proj.Name, svc.Name)
	st := ServiceStatus{
		ID:              proj.Name + "/" + svc.Name,
		Project:         proj.Name,
		Service:         svc.Name,
		ContainerName:   svc.ContainerName,
		ComposeFile:     proj.ComposeFile,
		Profiles:        append([]string(nil), svc.Profiles...),
		Policy:          eff.Policy,
		CurrentImage:    svc.ResolvedImage,
		Severity:        version.SeverityNone,
		CoupledServices: proj.CoupledServices(svc.Name),
		ScannedAt:       time.Now().UTC(),
	}

	ref, err := version.ParseImageRef(svc.ResolvedImage)
	if err != nil {
		st.Error = fmt.Sprintf("parse image %q: %v", svc.ResolvedImage, err)
		return st
	}
	st.Registry = ref.DisplayRegistry
	st.Repository = ref.Repository
	st.CurrentTag = ref.Tag
	st.CurrentDigest = ref.Digest
	st.IsDigestOnly = ref.IsDigestOnly

	if eff.Policy == config.PolicyPin {
		return st
	}

	// Digest-only pin (e.g. nvcr.io/nvidia/k8s/dcgm-exporter@sha256:...).
	// Verify the pinned digest still exists in the registry without guessing a tag.
	if ref.IsDigestOnly {
		if _, err := s.registry.ResolveDigest(ctx, ref, ref.Digest); err != nil {
			st.Error = fmt.Sprintf("verify pinned digest: %v", err)
		}
		return st
	}

	// Tag-pinned image: query OCI registry tags & current digest.
	tags, err := s.registry.ListTags(ctx, ref)
	if err != nil {
		st.Error = err.Error()
		return st
	}

	if st.CurrentDigest == "" {
		if dig, err := s.registry.ResolveDigest(ctx, ref, ref.Tag); err == nil {
			st.CurrentDigest = dig
		}
	}

	selOpts := version.DefaultSelectOptions()
	selOpts.PinMajor = eff.PinMajor
	selOpts.AllowPrerelease = eff.AllowPrerelease
	selOpts.IncludeRegex = eff.IncludeRegex
	selOpts.ExcludeRegex = eff.ExcludeRegex

	sel, err := version.SelectCandidates(ref.Tag, tags, selOpts)
	if err != nil {
		st.Error = err.Error()
		return st
	}

	if sel.LatestPatch != nil {
		st.LatestPatchTag = sel.LatestPatch.Tag
	}
	if sel.LatestMinor != nil {
		st.LatestMinorTag = sel.LatestMinor.Tag
	}
	if sel.LatestMajor != nil {
		st.LatestMajorTag = sel.LatestMajor.Tag
	}

	if sel.Latest != nil {
		st.HasUpdate = true
		st.CandidateTag = sel.Latest.Tag
		st.Severity = sel.Latest.Severity
		candDigest := ""
		if dig, err := s.registry.ResolveDigest(ctx, ref, sel.Latest.Tag); err == nil {
			st.CandidateDigest = dig
			if ref.Digest != "" {
				candDigest = dig
			}
		}
		st.CandidateImage = ref.FormatWithTag(sel.Latest.Tag, candDigest)

		// Determine if an automatic rollout is permitted under the service's policy.
		switch eff.Policy {
		case config.PolicyAutoPatch:
			if sel.LatestPatch != nil {
				st.AutoApplyEligible = true
				st.AutoApplyTag = sel.LatestPatch.Tag
				st.AutoApplyImage = ref.FormatWithTag(sel.LatestPatch.Tag, "")
			}
		case config.PolicyAutoMinor:
			if sel.LatestMinor != nil {
				st.AutoApplyEligible = true
				st.AutoApplyTag = sel.LatestMinor.Tag
				st.AutoApplyImage = ref.FormatWithTag(sel.LatestMinor.Tag, "")
			} else if sel.LatestPatch != nil {
				st.AutoApplyEligible = true
				st.AutoApplyTag = sel.LatestPatch.Tag
				st.AutoApplyImage = ref.FormatWithTag(sel.LatestPatch.Tag, "")
			}
		}

		// Optionally fetch upstream GitHub release notes & CVE/breaking highlights.
		if fetchChangelogs && s.changelog != nil {
			labels, _ := s.registry.ImageLabels(ctx, ref, sel.Latest.Tag)
			ghRepo := changelog.DiscoverGitHubRepo(eff.GitHubRepo, ref, labels)
			if ghRepo != "" {
				if sum, err := s.changelog.Fetch(ctx, ghRepo, ref.Tag, sel.Latest.Tag); err == nil && sum != nil {
					st.Changelog = sum
				}
			}
		}
	}

	return st
}
