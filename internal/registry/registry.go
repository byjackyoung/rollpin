package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/byjackyoung/rollpin/internal/config"
	"github.com/byjackyoung/rollpin/internal/version"
)

// Client abstracts OCI Distribution Spec v2 registry operations for scanning
// and digest verification.
type Client interface {
	ListTags(ctx context.Context, ref version.ImageRef) ([]string, error)
	ResolveDigest(ctx context.Context, ref version.ImageRef, tagOrDigest string) (string, error)
	ImageLabels(ctx context.Context, ref version.ImageRef, tagOrDigest string) (map[string]string, error)
}

const (
	acceptManifests = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"
	maxTagPages     = 10
)

// HTTPClient is a pure-Go OCI Distribution v2 client supporting Docker Hub,
// GHCR, LSIO, Quay, NVCR, and private registries with Bearer or Basic auth.
type HTTPClient struct {
	httpClient *http.Client
	auth       map[string]config.RegistryAuth
	scheme     string // "https" default; overridable to "http" in tests

	mu     sync.RWMutex
	tokens map[string]cachedToken
}

type cachedToken struct {
	token   string
	expires time.Time
}

// NewHTTPClient creates an OCI v2 HTTP client.
func NewHTTPClient(auth map[string]config.RegistryAuth) *HTTPClient {
	return &HTTPClient{
		httpClient: &http.Client{Timeout: 25 * time.Second},
		auth:       auth,
		scheme:     "https",
		tokens:     make(map[string]cachedToken),
	}
}

// SetScheme overrides the default "https" scheme (used for local mock registries).
func (c *HTTPClient) SetScheme(scheme string) {
	c.scheme = scheme
}

// SetHTTPClient allows supplying a custom http.Client (e.g. for tests).
func (c *HTTPClient) SetHTTPClient(hc *http.Client) {
	c.httpClient = hc
}

// ListTags queries /v2/<repository>/tags/list with pagination support.
func (c *HTTPClient) ListTags(ctx context.Context, ref version.ImageRef) ([]string, error) {
	nextURL := fmt.Sprintf("%s://%s/v2/%s/tags/list?n=1000", c.scheme, ref.Registry, ref.Repository)
	var allTags []string

	for page := 0; page < maxTagPages && nextURL != ""; page++ {
		resp, err := c.doOCIRequest(ctx, http.MethodGet, nextURL, ref, "")
		if err != nil {
			return nil, fmt.Errorf("list tags for %s: %w", ref.CanonicalRepo(), err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read tags response for %s: %w", ref.CanonicalRepo(), readErr)
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("registry %s returned HTTP %d listing tags for %s", ref.Registry, resp.StatusCode, ref.Repository)
		}

		var payload struct {
			Tags []string `json:"tags"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, fmt.Errorf("decode tags JSON for %s: %w", ref.CanonicalRepo(), err)
		}
		allTags = append(allTags, payload.Tags...)

		nextURL = parseNextLink(resp.Header.Get("Link"), nextURL)
	}

	return allTags, nil
}

// ResolveDigest returns the canonical sha256 manifest digest for tagOrDigest.
func (c *HTTPClient) ResolveDigest(ctx context.Context, ref version.ImageRef, tagOrDigest string) (string, error) {
	if tagOrDigest == "" {
		tagOrDigest = ref.Tag
		if tagOrDigest == "" {
			tagOrDigest = ref.Digest
		}
	}
	endpoint := fmt.Sprintf("%s://%s/v2/%s/manifests/%s", c.scheme, ref.Registry, ref.Repository, url.PathEscape(tagOrDigest))

	// Try HEAD first (counts less against Docker Hub pull limits).
	resp, err := c.doOCIRequest(ctx, http.MethodHead, endpoint, ref, acceptManifests)
	if err == nil {
		digest := resp.Header.Get("Docker-Content-Digest")
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK && digest != "" {
			return digest, nil
		}
	}

	// Fall back to GET manifest and compute sha256 if header is missing.
	resp, err = c.doOCIRequest(ctx, http.MethodGet, endpoint, ref, acceptManifests)
	if err != nil {
		return "", fmt.Errorf("resolve digest %s:%s: %w", ref.CanonicalRepo(), tagOrDigest, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("registry %s returned HTTP %d resolving %s:%s", ref.Registry, resp.StatusCode, ref.Repository, tagOrDigest)
	}
	if d := resp.Header.Get("Docker-Content-Digest"); d != "" {
		return d, nil
	}
	sum := sha256.Sum256(body)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// ImageLabels fetches OCI image labels (e.g. org.opencontainers.image.source)
// from the manifest annotations or image config blob.
func (c *HTTPClient) ImageLabels(ctx context.Context, ref version.ImageRef, tagOrDigest string) (map[string]string, error) {
	if tagOrDigest == "" {
		tagOrDigest = ref.Tag
		if tagOrDigest == "" {
			tagOrDigest = ref.Digest
		}
	}

	labels := make(map[string]string)
	endpoint := fmt.Sprintf("%s://%s/v2/%s/manifests/%s", c.scheme, ref.Registry, ref.Repository, url.PathEscape(tagOrDigest))
	resp, err := c.doOCIRequest(ctx, http.MethodGet, endpoint, ref, acceptManifests)
	if err != nil {
		return labels, err
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK {
		return labels, err
	}

	var manifest struct {
		Annotations map[string]string `json:"annotations"`
		Manifests   []struct {
			Digest   string `json:"digest"`
			Platform struct {
				OS           string `json:"os"`
				Architecture string `json:"architecture"`
			} `json:"platform"`
		} `json:"manifests"`
		Config struct {
			Digest string `json:"digest"`
		} `json:"config"`
	}
	if err := json.Unmarshal(body, &manifest); err != nil {
		return labels, nil
	}
	for k, v := range manifest.Annotations {
		labels[k] = v
	}

	configDigest := manifest.Config.Digest
	// If this is a multi-arch manifest list/index, resolve a concrete linux manifest.
	if configDigest == "" && len(manifest.Manifests) > 0 {
		chosen := manifest.Manifests[0].Digest
		for _, m := range manifest.Manifests {
			if m.Platform.OS == "linux" && m.Platform.Architecture == "amd64" {
				chosen = m.Digest
				break
			}
		}
		if chosen != "" {
			subURL := fmt.Sprintf("%s://%s/v2/%s/manifests/%s", c.scheme, ref.Registry, ref.Repository, url.PathEscape(chosen))
			subResp, err := c.doOCIRequest(ctx, http.MethodGet, subURL, ref, acceptManifests)
			if err == nil {
				subBody, _ := io.ReadAll(io.LimitReader(subResp.Body, 4<<20))
				subResp.Body.Close()
				if subResp.StatusCode == http.StatusOK {
					var sub struct {
						Annotations map[string]string `json:"annotations"`
						Config      struct {
							Digest string `json:"digest"`
						} `json:"config"`
					}
					if json.Unmarshal(subBody, &sub) == nil {
						for k, v := range sub.Annotations {
							if _, exists := labels[k]; !exists {
								labels[k] = v
							}
						}
						configDigest = sub.Config.Digest
					}
				}
			}
		}
	}

	if configDigest != "" {
		blobURL := fmt.Sprintf("%s://%s/v2/%s/blobs/%s", c.scheme, ref.Registry, ref.Repository, url.PathEscape(configDigest))
		blobResp, err := c.doOCIRequest(ctx, http.MethodGet, blobURL, ref, "application/vnd.oci.image.config.v1+json, application/vnd.docker.container.image.v1+json")
		if err == nil {
			blobBody, _ := io.ReadAll(io.LimitReader(blobResp.Body, 2<<20))
			blobResp.Body.Close()
			if blobResp.StatusCode == http.StatusOK {
				var cfg struct {
					Config struct {
						Labels map[string]string `json:"Labels"`
					} `json:"config"`
				}
				if json.Unmarshal(blobBody, &cfg) == nil {
					for k, v := range cfg.Config.Labels {
						labels[k] = v
					}
				}
			}
		}
	}

	return labels, nil
}

func (c *HTTPClient) doOCIRequest(ctx context.Context, method, endpoint string, ref version.ImageRef, accept string) (*http.Response, error) {
	cacheKey := ref.Registry + "/" + ref.Repository
	tok := c.getCachedToken(cacheKey)

	resp, err := c.executeRequest(ctx, method, endpoint, ref, accept, tok)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusUnauthorized {
		return resp, nil
	}

	wwwAuth := resp.Header.Get("WWW-Authenticate")
	resp.Body.Close()

	if !strings.HasPrefix(strings.ToLower(wwwAuth), "bearer ") {
		return nil, fmt.Errorf("unauthorized (401) from %s without Bearer challenge", ref.Registry)
	}

	newTok, ttl, err := c.fetchBearerToken(ctx, wwwAuth, ref)
	if err != nil {
		return nil, fmt.Errorf("authenticate with %s: %w", ref.Registry, err)
	}
	c.setCachedToken(cacheKey, newTok, ttl)
	return c.executeRequest(ctx, method, endpoint, ref, accept, newTok)
}

func (c *HTTPClient) executeRequest(ctx context.Context, method, endpoint string, ref version.ImageRef, accept, bearerToken string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "rollpin/1.0")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	} else if creds, ok := c.lookupAuth(ref); ok {
		if creds.Token != "" {
			req.Header.Set("Authorization", "Bearer "+creds.Token)
		} else if creds.Username != "" {
			req.SetBasicAuth(creds.Username, creds.Password)
		}
	}
	return c.httpClient.Do(req)
}

func (c *HTTPClient) fetchBearerToken(ctx context.Context, wwwAuth string, ref version.ImageRef) (string, time.Duration, error) {
	params := parseBearerParams(wwwAuth)
	realm := params["realm"]
	if realm == "" {
		return "", 0, fmt.Errorf("missing realm in WWW-Authenticate header")
	}

	u, err := url.Parse(realm)
	if err != nil {
		return "", 0, err
	}
	q := u.Query()
	if svc := params["service"]; svc != "" {
		q.Set("service", svc)
	}
	if scope := params["scope"]; scope != "" {
		q.Set("scope", scope)
	} else {
		q.Set("scope", fmt.Sprintf("repository:%s:pull", ref.Repository))
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "rollpin/1.0")
	if creds, ok := c.lookupAuth(ref); ok && creds.Username != "" {
		req.SetBasicAuth(creds.Username, creds.Password)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("token endpoint returned HTTP %d", resp.StatusCode)
	}

	var tokResp struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tokResp); err != nil {
		return "", 0, err
	}
	tok := tokResp.Token
	if tok == "" {
		tok = tokResp.AccessToken
	}
	if tok == "" {
		return "", 0, fmt.Errorf("empty token in auth response")
	}
	ttl := 4 * time.Minute
	if tokResp.ExpiresIn > 30 {
		ttl = time.Duration(tokResp.ExpiresIn-15) * time.Second
	}
	return tok, ttl, nil
}

func (c *HTTPClient) lookupAuth(ref version.ImageRef) (config.RegistryAuth, bool) {
	if len(c.auth) == 0 {
		return config.RegistryAuth{}, false
	}
	if a, ok := c.auth[ref.DisplayRegistry]; ok {
		return a, true
	}
	if a, ok := c.auth[ref.Registry]; ok {
		return a, true
	}
	return config.RegistryAuth{}, false
}

func (c *HTTPClient) getCachedToken(key string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	ct, ok := c.tokens[key]
	if !ok || time.Now().After(ct.expires) {
		return ""
	}
	return ct.token
}

func (c *HTTPClient) setCachedToken(key, token string, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tokens[key] = cachedToken{
		token:   token,
		expires: time.Now().Add(ttl),
	}
}

var bearerParamRe = regexp.MustCompile(`([a-zA-Z0-9_]+)="([^"]*)"`)

func parseBearerParams(header string) map[string]string {
	out := make(map[string]string)
	for _, m := range bearerParamRe.FindAllStringSubmatch(header, -1) {
		out[strings.ToLower(m[1])] = m[2]
	}
	return out
}

var linkNextRe = regexp.MustCompile(`<([^>]+)>\s*;\s*rel="?next"?`)

func parseNextLink(linkHeader, currentURL string) string {
	if linkHeader == "" {
		return ""
	}
	m := linkNextRe.FindStringSubmatch(linkHeader)
	if len(m) < 2 {
		return ""
	}
	nextRef, err := url.Parse(m[1])
	if err != nil {
		return ""
	}
	base, err := url.Parse(currentURL)
	if err != nil {
		return m[1]
	}
	return base.ResolveReference(nextRef).String()
}
