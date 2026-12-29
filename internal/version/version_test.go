package version

import "testing"

func TestParseImageRef(t *testing.T) {
	tests := []struct {
		raw          string
		wantRegistry string
		wantDisplay  string
		wantRepo     string
		wantTag      string
		wantDigest   string
		wantDigOnly  bool
		newTag       string
		wantFormatted string
	}{
		{
			raw:           "adguard/adguardhome:v0.107.80",
			wantRegistry:  "registry-1.docker.io",
			wantDisplay:   "docker.io",
			wantRepo:      "adguard/adguardhome",
			wantTag:       "v0.107.80",
			newTag:        "v0.107.81",
			wantFormatted: "adguard/adguardhome:v0.107.81",
		},
		{
			raw:           "postgres:16.16-alpine",
			wantRegistry:  "registry-1.docker.io",
			wantDisplay:   "docker.io",
			wantRepo:      "library/postgres",
			wantTag:       "16.16-alpine",
			newTag:        "16.17-alpine",
			wantFormatted: "postgres:16.17-alpine",
		},
		{
			raw:           "docker.io/library/postgres:16.16-alpine",
			wantRegistry:  "registry-1.docker.io",
			wantDisplay:   "docker.io",
			wantRepo:      "library/postgres",
			wantTag:       "16.16-alpine",
			newTag:        "16.17-alpine",
			wantFormatted: "docker.io/library/postgres:16.17-alpine",
		},
		{
			raw:           "ghcr.io/goauthentik/server:2026.11.0",
			wantRegistry:  "ghcr.io",
			wantDisplay:   "ghcr.io",
			wantRepo:      "goauthentik/server",
			wantTag:       "2026.11.0",
			newTag:        "2026.11.2",
			wantFormatted: "ghcr.io/goauthentik/server:2026.11.2",
		},
		{
			raw:           "lscr.io/linuxserver/bazarr:v1.6.0-ls361",
			wantRegistry:  "lscr.io",
			wantDisplay:   "lscr.io",
			wantRepo:      "linuxserver/bazarr",
			wantTag:       "v1.6.0-ls361",
			newTag:        "v1.6.0-ls365",
			wantFormatted: "lscr.io/linuxserver/bazarr:v1.6.0-ls365",
		},
		{
			raw:          "nvcr.io/nvidia/k8s/dcgm-exporter@sha256:613ab03c11d442fd960ff515f547e9921537454a712d08160bc8f677f89f1c35",
			wantRegistry: "nvcr.io",
			wantDisplay:  "nvcr.io",
			wantRepo:     "nvidia/k8s/dcgm-exporter",
			wantDigest:   "sha256:613ab03c11d442fd960ff515f547e9921537454a712d08160bc8f677f89f1c35",
			wantDigOnly:  true,
		},
	}

	for _, tc := range tests {
		ref, err := ParseImageRef(tc.raw)
		if err != nil {
			t.Fatalf("ParseImageRef(%q) unexpected error: %v", tc.raw, err)
		}
		if ref.Registry != tc.wantRegistry || ref.DisplayRegistry != tc.wantDisplay || ref.Repository != tc.wantRepo {
			t.Errorf("ParseImageRef(%q) = (%s, %s, %s), want (%s, %s, %s)",
				tc.raw, ref.Registry, ref.DisplayRegistry, ref.Repository, tc.wantRegistry, tc.wantDisplay, tc.wantRepo)
		}
		if ref.Tag != tc.wantTag || ref.Digest != tc.wantDigest || ref.IsDigestOnly != tc.wantDigOnly {
			t.Errorf("ParseImageRef(%q) tag/digest mismatch: got tag=%q digest=%q digOnly=%v",
				tc.raw, ref.Tag, ref.Digest, ref.IsDigestOnly)
		}
		if tc.newTag != "" {
			if got := ref.FormatWithTag(tc.newTag, ""); got != tc.wantFormatted {
				t.Errorf("FormatWithTag(%q) = %q, want %q", tc.newTag, got, tc.wantFormatted)
			}
		}
	}
}

func TestSelectCandidates_RealHomelabPatterns(t *testing.T) {
	t.Run("postgres alpine variant lock and major pin", func(t *testing.T) {
		tags := []string{
			"latest", "16-alpine", "16.15-alpine", "16.16-alpine",
			"16.17-bookworm", "16.17-alpine", "16.18-alpine-rc1",
			"17.0-alpine", "17.2-alpine",
		}
		res, err := SelectCandidates("16.16-alpine", tags, DefaultSelectOptions())
		if err != nil {
			t.Fatal(err)
		}
		if res.Latest == nil || res.Latest.Tag != "17.2-alpine" || res.Latest.Severity != SeverityMajor {
			t.Fatalf("got latest=%+v, want 17.2-alpine (major)", res.Latest)
		}
		if res.LatestMinor == nil || res.LatestMinor.Tag != "16.17-alpine" {
			t.Fatalf("got latest_minor=%+v, want 16.17-alpine", res.LatestMinor)
		}

		// With PinMajor enabled, major 17.x is excluded.
		pinnedOpts := DefaultSelectOptions()
		pinnedOpts.PinMajor = true
		pinnedRes, err := SelectCandidates("16.16-alpine", tags, pinnedOpts)
		if err != nil {
			t.Fatal(err)
		}
		if pinnedRes.Latest == nil || pinnedRes.Latest.Tag != "16.17-alpine" {
			t.Fatalf("pinned latest=%+v, want 16.17-alpine", pinnedRes.Latest)
		}
	})

	t.Run("adguard semver with v prefix", func(t *testing.T) {
		tags := []string{
			"latest", "beta", "0.107.85", "v0.107.79", "v0.107.80",
			"v0.107.81", "v0.107.82-b.1", "v0.108.0", "v0.107.81-arm64",
		}
		res, err := SelectCandidates("v0.107.80", tags, DefaultSelectOptions())
		if err != nil {
			t.Fatal(err)
		}
		if res.LatestPatch == nil || res.LatestPatch.Tag != "v0.107.81" {
			t.Fatalf("got latest_patch=%+v, want v0.107.81", res.LatestPatch)
		}
		if res.LatestMinor == nil || res.LatestMinor.Tag != "v0.108.0" {
			t.Fatalf("got latest_minor=%+v, want v0.108.0", res.LatestMinor)
		}
	})

	t.Run("authentik CalVer", func(t *testing.T) {
		tags := []string{"2026.11.0", "2026.11.1", "2026.11.2", "2026.12.0", "2027.1.0"}
		res, err := SelectCandidates("2026.11.0", tags, DefaultSelectOptions())
		if err != nil {
			t.Fatal(err)
		}
		if res.LatestPatch == nil || res.LatestPatch.Tag != "2026.11.2" {
			t.Fatalf("got latest_patch=%+v, want 2026.11.2", res.LatestPatch)
		}
		if res.LatestMinor == nil || res.LatestMinor.Tag != "2026.12.0" {
			t.Fatalf("got latest_minor=%+v, want 2026.12.0", res.LatestMinor)
		}
		if res.LatestMajor == nil || res.LatestMajor.Tag != "2027.1.0" {
			t.Fatalf("got latest_major=%+v, want 2027.1.0", res.LatestMajor)
		}
	})

	t.Run("linuxserver bazarr, jellyfin, transmission, radarr", func(t *testing.T) {
		// Bazarr: v1.6.0-ls361 -> v1.6.0-ls365 (patch) and v1.6.1-ls366 (patch)
		res, err := SelectCandidates("v1.6.0-ls361", []string{
			"latest", "v1.6.0", "v1.6.0-ls360", "v1.6.0-ls361", "v1.6.0-ls365", "v1.6.1-ls366",
		}, DefaultSelectOptions())
		if err != nil {
			t.Fatal(err)
		}
		if res.Latest == nil || res.Latest.Tag != "v1.6.1-ls366" || res.Latest.Severity != SeverityPatch {
			t.Fatalf("bazarr latest=%+v", res.Latest)
		}

		// Jellyfin OS-variant LSIO: 12.0ubu2604-ls48 -> 12.0ubu2604-ls52 (matches flavor, ignores ubu2404)
		jRes, err := SelectCandidates("12.0ubu2604-ls48", []string{
			"12.0ubu2404-ls99", "12.0ubu2604-ls48", "12.0ubu2604-ls52",
		}, DefaultSelectOptions())
		if err != nil {
			t.Fatal(err)
		}
		if jRes.Latest == nil || jRes.Latest.Tag != "12.0ubu2604-ls52" || jRes.Latest.Severity != SeverityPatch {
			t.Fatalf("jellyfin latest=%+v", jRes.Latest)
		}

		// Transmission Alpine pkg rev + LSIO: 4.1.3-r0-ls359 -> 4.1.3-r1-ls360 -> 4.1.4-r0-ls362
		tRes, err := SelectCandidates("4.1.3-r0-ls359", []string{
			"4.1.3-r0-ls359", "4.1.3-r1-ls360", "4.1.4-r0-ls362",
		}, DefaultSelectOptions())
		if err != nil {
			t.Fatal(err)
		}
		if tRes.Latest == nil || tRes.Latest.Tag != "4.1.4-r0-ls362" || tRes.Latest.Severity != SeverityPatch {
			t.Fatalf("transmission latest=%+v", tRes.Latest)
		}

		// Radarr 4-part version + LSIO: 6.3.0.10514-ls314 -> 6.3.0.10520-ls315 (patch)
		rRes, err := SelectCandidates("6.3.0.10514-ls314", []string{
			"6.3.0.10514-ls314", "6.3.0.10520-ls315", "6.4.0.10600-ls320",
		}, DefaultSelectOptions())
		if err != nil {
			t.Fatal(err)
		}
		if rRes.LatestPatch == nil || rRes.LatestPatch.Tag != "6.3.0.10520-ls315" {
			t.Fatalf("radarr latest_patch=%+v", rRes.LatestPatch)
		}
		if rRes.LatestMinor == nil || rRes.LatestMinor.Tag != "6.4.0.10600-ls320" {
			t.Fatalf("radarr latest_minor=%+v", rRes.LatestMinor)
		}
	})
}
