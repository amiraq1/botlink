package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newStaticServer creates a server whose frontend dist holds index.html and a
// single hashed asset, plus a secret file that lives *outside* the dist dir.
func newStaticServer(t *testing.T) (srv *Server, secret string) {
	t.Helper()
	st := openTestStore(t)
	root := t.TempDir()
	dist := filepath.Join(root, "dist")
	if err := os.MkdirAll(filepath.Join(dist, "assets"), 0o755); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<!doctype html><title>app</title>"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dist, "assets", "app-abc123.js"), []byte("console.log(1)"), 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}
	secret = "TOP-SECRET-OUTSIDE-DIST"
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte(secret), 0o600); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	secretBytes, err := GenerateEphemeralSecret()
	if err != nil {
		t.Fatalf("GenerateEphemeralSecret: %v", err)
	}
	s := New(Config{
		FrontendDistDir: dist,
		AdminPassword:   "secret123",
		SessionSecret:   secretBytes,
	}, st)
	t.Cleanup(s.Close)
	return s, secret
}

// A request whose path resolves outside the dist directory (via ".." segments,
// backslash separators or an absolute segment) must never serve a file that is
// not under dist.
func TestStaticRejectsTraversal(t *testing.T) {
	srv, secret := newStaticServer(t)
	targets := []string{
		"/../secret.txt",
		"/..%2fsecret.txt",
		"/./../secret.txt",
		"/..\\secret.txt",
		"/%2e%2e/secret.txt",
	}
	for _, target := range targets {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		// Set the path directly: httptest.NewRequest would otherwise
		// normalise some escaped forms while parsing.
		req.URL.Path = target
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if strings.Contains(rec.Body.String(), secret) {
			t.Fatalf("GET %q served a file outside the dist directory (status %d)", target, rec.Code)
		}
	}
}

// A missing hashed asset must not be answered with the SPA index and a
// year-long immutable cache header, otherwise the shell is cached under an
// asset URL and a later deploy of that asset stays stale.
func TestStaticMissingAssetNotCachedAsImmutable(t *testing.T) {
	srv, _ := newStaticServer(t)
	req := httptest.NewRequest(http.MethodGet, "/assets/missing-deadbeef.js", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if got := rec.Header().Get("Cache-Control"); strings.Contains(got, "immutable") {
		t.Fatalf("missing asset served with Cache-Control %q; want no immutable caching", got)
	}
	if strings.Contains(rec.Body.String(), "<!doctype html>") {
		t.Fatalf("missing asset was answered with the SPA index instead of %d", http.StatusNotFound)
	}
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing asset status = %d, want 404", rec.Code)
	}
}

// A real asset still gets the immutable header, and unknown app routes still
// fall back to index.html with no caching.
func TestStaticServesAssetAndSPAFallback(t *testing.T) {
	srv, _ := newStaticServer(t)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/app-abc123.js", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "console.log") {
		t.Fatalf("asset: status %d body %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Fatalf("asset Cache-Control = %q, want immutable", got)
	}

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/groups/7", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<!doctype html>") {
		t.Fatalf("SPA fallback: status %d body %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); strings.Contains(got, "immutable") {
		t.Fatalf("SPA fallback Cache-Control = %q, want no immutable caching", got)
	}
}
