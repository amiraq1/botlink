package server

import (
	"bytes"
	"compress/gzip"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/amiraq1/botlink/internal/store"
)

// newAssetServer builds a server whose dist holds a hashed JS asset (with a
// build-time gzip sibling), a font, a webp image and the SPA shell.
func openAssetStore(tb testing.TB) *store.Store {
	tb.Helper()
	st, err := store.Open(filepath.Join(tb.TempDir(), "test.db"), testEncryptionKey)
	if err != nil {
		tb.Fatalf("Open: %v", err)
	}
	tb.Cleanup(func() { _ = st.Close() })
	return st
}

func newAssetServer(t testing.TB) (*Server, []byte) {
	t.Helper()
	dist := filepath.Join(t.TempDir(), "dist")
	if err := os.MkdirAll(filepath.Join(dist, "assets", "fonts"), 0o755); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<!doctype html><title>app</title>"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	js := bytes.Repeat([]byte("export const value = 1;\n"), 200)
	if err := os.WriteFile(filepath.Join(dist, "assets", "app-abc123.js"), js, 0o644); err != nil {
		t.Fatalf("write js: %v", err)
	}
	var gzBody bytes.Buffer
	zw, err := gzip.NewWriterLevel(&gzBody, gzip.BestCompression)
	if err != nil {
		t.Fatalf("gzip writer: %v", err)
	}
	if _, err := zw.Write(js); err != nil {
		t.Fatalf("gz write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gz close: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dist, "assets", "app-abc123.js.gz"), gzBody.Bytes(), 0o644); err != nil {
		t.Fatalf("write js.gz: %v", err)
	}
	for name, body := range map[string]string{
		filepath.Join("assets", "fonts", "IBMPlexSansArabic-Arabic-400.woff2"): "fake-woff2",
		filepath.Join("assets", "shot.webp"):                                   "fake-webp",
	} {
		if err := os.WriteFile(filepath.Join(dist, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	s := newServerForDist(t, dist)
	return s, gzBody.Bytes()
}

func newServerForDist(tb testing.TB, dist string) *Server {
	tb.Helper()
	secret, err := GenerateEphemeralSecret()
	if err != nil {
		tb.Fatalf("GenerateEphemeralSecret: %v", err)
	}
	s := New(Config{
		FrontendDistDir: dist,
		AdminPassword:   "secret123",
		SessionSecret:   secret,
	}, openAssetStore(tb))
	tb.Cleanup(s.Close)
	return s
}

func get(t *testing.T, srv *Server, target string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

// A .woff2 or .webp must not fall back to application/octet-stream: with
// X-Content-Type-Options: nosniff the browser would refuse it. Go's mime table
// does not guarantee these types on hosts without /etc/mime.types.
func TestStaticPinsFontAndImageContentTypes(t *testing.T) {
	srv, _ := newAssetServer(t)
	cases := map[string]string{
		"/assets/fonts/IBMPlexSansArabic-Arabic-400.woff2": "font/woff2",
		"/assets/shot.webp":     "image/webp",
		"/assets/app-abc123.js": "text/javascript; charset=utf-8",
	}
	for target, want := range cases {
		rec := get(t, srv, target, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d", target, rec.Code)
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, want) {
			t.Errorf("GET %s Content-Type = %q; want %q", target, got, want)
		}
	}
}

// A client that accepts gzip gets the build-time sibling byte for byte, with
// the same cache policy as the plain asset, and conditional GETs answer 304.
func TestStaticServesPrecompressedGzipSibling(t *testing.T) {
	srv, gzBytes := newAssetServer(t)

	rec := get(t, srv, "/assets/app-abc123.js", map[string]string{"Accept-Encoding": "gzip, br"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q; want gzip", got)
	}
	if !bytes.Equal(rec.Body.Bytes(), gzBytes) {
		t.Fatalf("body is not the precompressed sibling (%d vs %d bytes)", rec.Body.Len(), len(gzBytes))
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Errorf("Cache-Control = %q; want immutable", got)
	}
	if got := rec.Header().Get("Vary"); !strings.Contains(got, "Accept-Encoding") {
		t.Errorf("Vary = %q; want Accept-Encoding", got)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag on a precompressed asset")
	}

	rec304 := get(t, srv, "/assets/app-abc123.js", map[string]string{
		"Accept-Encoding": "gzip",
		"If-None-Match":   etag,
	})
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("conditional GET status = %d; want 304", rec304.Code)
	}
	if rec304.Body.Len() != 0 {
		t.Fatalf("304 carried %d body bytes", rec304.Body.Len())
	}
}

// Regression: Go's ServeContent skips Content-Length when Content-Encoding is
// already set, so a gzip sibling larger than the middleware's copy buffer was
// declared as only the first buffered chunk and cut short. A browser then fails
// to decode the react chunk and renders a blank page.
func TestStaticServesPrecompressedSiblingLargerThanCopyBuffer(t *testing.T) {
	dist := filepath.Join(t.TempDir(), "dist")
	assets := filepath.Join(dist, "assets")
	if err := os.MkdirAll(assets, 0o755); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<!doctype html><title>app</title>"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	// Incompressible bytes keep the sibling itself above one copy buffer.
	raw := make([]byte, 512*1024)
	if _, err := rand.New(rand.NewSource(1)).Read(raw); err != nil {
		t.Fatalf("random body: %v", err)
	}
	plain := filepath.Join(assets, "react-big.js")
	if err := os.WriteFile(plain, raw, 0o644); err != nil {
		t.Fatalf("write js: %v", err)
	}
	gzBody := encodeGzipBytes(t, raw)
	if len(gzBody) <= 32*1024 {
		t.Fatalf("sibling is %d bytes; the test needs one larger than 32 KiB", len(gzBody))
	}
	if err := os.WriteFile(plain+".gz", gzBody, 0o644); err != nil {
		t.Fatalf("write js.gz: %v", err)
	}

	srv := newServerForDist(t, dist)
	rec := get(t, srv, "/assets/react-big.js", map[string]string{"Accept-Encoding": "gzip"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got, want := rec.Header().Get("Content-Length"), strconv.Itoa(len(gzBody)); got != want {
		t.Fatalf("Content-Length = %q; want %q", got, want)
	}
	if !bytes.Equal(rec.Body.Bytes(), gzBody) {
		t.Fatalf("body is %d bytes; want the %d-byte sibling", rec.Body.Len(), len(gzBody))
	}
	zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gzip read: %v", err)
	}
	if !bytes.Equal(out, raw) {
		t.Fatalf("decoded body is %d bytes; want %d", len(out), len(raw))
	}
}

// Without gzip the same URL serves the plain file, so caches keyed on Vary stay
// correct.
func TestStaticServesPlainAssetWithoutGzip(t *testing.T) {
	srv, _ := newAssetServer(t)
	rec := get(t, srv, "/assets/app-abc123.js", map[string]string{"Accept-Encoding": "identity"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("Content-Encoding = %q; want none", got)
	}
	if !strings.Contains(rec.Body.String(), "export const value = 1;") {
		t.Fatal("plain asset body was not served")
	}
}

// Range stays on the plain file: a byte range of the gzip stream would not mean
// what the client asked for.
func TestStaticRangeServesPlainFile(t *testing.T) {
	srv, _ := newAssetServer(t)
	rec := get(t, srv, "/assets/app-abc123.js", map[string]string{
		"Accept-Encoding": "gzip",
		"Range":           "bytes=0-5",
	})
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d; want 206", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("Content-Encoding = %q; want none for a range response", got)
	}
	if got := rec.Body.String(); got != "export" {
		t.Fatalf("range body = %q; want %q", got, "export")
	}
	if got := rec.Header().Get("Content-Range"); !strings.HasPrefix(got, "bytes 0-5/") {
		t.Fatalf("Content-Range = %q", got)
	}
}

// The SPA shell is no-cache but still revalidates with an ETag, so a returning
// visitor gets an empty 304 instead of 1.2 KB of HTML.
func TestStaticSPAFallbackETag304(t *testing.T) {
	srv, _ := newAssetServer(t)
	rec := get(t, srv, "/admin/g/7", map[string]string{"Accept-Encoding": "gzip"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q; want no-cache", got)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("SPA shell has no ETag")
	}
	rec304 := get(t, srv, "/admin/g/7", map[string]string{"If-None-Match": etag})
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("conditional SPA GET status = %d; want 304", rec304.Code)
	}
}

// encodeGzipBytes is shared with the benchmark below.
func encodeGzipBytes(tb testing.TB, raw []byte) []byte {
	tb.Helper()
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		tb.Fatalf("gzip writer: %v", err)
	}
	if _, err := zw.Write(raw); err != nil {
		tb.Fatalf("gz write: %v", err)
	}
	if err := zw.Close(); err != nil {
		tb.Fatalf("gz close: %v", err)
	}
	return buf.Bytes()
}

// BenchmarkStaticAssetPrecompressed compares serving a precompressed chunk with
// compressing it during the request.
func BenchmarkStaticAssetPrecompressed(b *testing.B) {
	srv, gzBytes := newAssetServer(b)
	handler := srv.Handler()
	b.ReportAllocs()
	b.ResetTimer()
	var total int64
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/assets/app-abc123.js", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d", rec.Code)
		}
		total += int64(rec.Body.Len())
	}
	b.ReportMetric(float64(total)/float64(b.N), "resp_bytes/op")
	if len(gzBytes) == 0 {
		b.Fatal("missing gzip sibling")
	}
}

// BenchmarkStaticAssetOnTheFly keeps the old path for comparison: no .gz
// sibling exists, so the gzip middleware compresses the chunk per request.
func BenchmarkStaticAssetOnTheFly(b *testing.B) {
	srv, _ := newAssetServer(b)
	dist := srv.cfg.FrontendDistDir
	raw, err := os.ReadFile(filepath.Join(dist, "assets", "app-abc123.js"))
	if err != nil {
		b.Fatal(err)
	}
	// A separate file so the precompressed sibling above is not picked up.
	if err := os.WriteFile(filepath.Join(dist, "assets", "plain-def456.js"), raw, 0o644); err != nil {
		b.Fatal(err)
	}
	// Remove any stale sibling from a previous build.
	_ = os.Remove(filepath.Join(dist, "assets", "plain-def456.js.gz"))
	handler := srv.Handler()
	b.ReportAllocs()
	b.ResetTimer()
	var total int64
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/assets/plain-def456.js", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d", rec.Code)
		}
		total += int64(rec.Body.Len())
	}
	b.ReportMetric(float64(total)/float64(b.N), "resp_bytes/op")
}
