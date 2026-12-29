package registry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/byjackyoung/rollpin/internal/version"
)

func TestHTTPClient_MockOCIRegistry(t *testing.T) {
	const (
		validToken    = "mock-jwt-token-123"
		indexDigest   = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
		amd64Digest   = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
		configDigest  = "sha256:3333333333333333333333333333333333333333333333333333333333333333"
	)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      validToken,
				"expires_in": 300,
			})
			return
		}

		// Require Bearer auth on all /v2 endpoints.
		if r.Header.Get("Authorization") != "Bearer "+validToken {
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+srv.URL+`/token",service="mock-registry",scope="repository:acme/app:pull"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		switch r.URL.Path {
		case "/v2/acme/app/tags/list":
			if r.URL.Query().Get("last") == "" {
				w.Header().Set("Link", `</v2/acme/app/tags/list?last=v1.0.1&n=2>; rel="next"`)
				_ = json.NewEncoder(w).Encode(map[string]any{"tags": []string{"v1.0.0", "v1.0.1"}})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"tags": []string{"v1.0.2", "v1.1.0"}})
			}
		case "/v2/acme/app/manifests/v1.0.2":
			w.Header().Set("Docker-Content-Digest", indexDigest)
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusOK)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"manifests": []map[string]any{
					{
						"digest":   amd64Digest,
						"platform": map[string]string{"os": "linux", "architecture": "amd64"},
					},
				},
			})
		case "/v2/acme/app/manifests/" + amd64Digest:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"config": map[string]string{"digest": configDigest},
			})
		case "/v2/acme/app/blobs/" + configDigest:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"config": map[string]any{
					"Labels": map[string]string{
						"org.opencontainers.image.source": "https://github.com/acme/app",
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	host := strings.TrimPrefix(srv.URL, "http://")
	ref, err := version.ParseImageRef(host + "/acme/app:v1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	client := NewHTTPClient(nil)
	client.SetScheme("http")
	client.SetHTTPClient(srv.Client())

	ctx := context.Background()

	tags, err := client.ListTags(ctx, ref)
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	if len(tags) != 4 || tags[3] != "v1.1.0" {
		t.Fatalf("got tags %v, want 4 paginated tags ending in v1.1.0", tags)
	}

	digest, err := client.ResolveDigest(ctx, ref, "v1.0.2")
	if err != nil {
		t.Fatalf("ResolveDigest: %v", err)
	}
	if digest != indexDigest {
		t.Fatalf("digest = %q, want %q", digest, indexDigest)
	}

	labels, err := client.ImageLabels(ctx, ref, "v1.0.2")
	if err != nil {
		t.Fatalf("ImageLabels: %v", err)
	}
	if labels["org.opencontainers.image.source"] != "https://github.com/acme/app" {
		t.Fatalf("unexpected labels: %+v", labels)
	}
}
