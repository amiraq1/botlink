package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// staticContentTypes pins the response type for the assets the frontend ships.
// Go's mime package only guarantees a small built-in table, so on hosts without
// /etc/mime.types (notably Windows) a .woff2 would otherwise go out as
// application/octet-stream and `X-Content-Type-Options: nosniff` would make the
// browser refuse the font.
var staticContentTypes = map[string]string{
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".html":  "text/html; charset=utf-8",
	".json":  "application/json",
	".svg":   "image/svg+xml",
	".woff2": "font/woff2",
	".woff":  "font/woff",
	".ttf":   "font/ttf",
	".webp":  "image/webp",
	".ico":   "image/x-icon",
}

func staticContentType(name string) string {
	return staticContentTypes[strings.ToLower(filepath.Ext(name))]
}

// precompressedExts mirrors scripts/precompress.mjs: these assets get a
// `<name>.gz` sibling written at build time.
var precompressedExts = map[string]bool{
	".js":   true,
	".mjs":  true,
	".css":  true,
	".html": true,
	".svg":  true,
	".json": true,
	".txt":  true,
}

// addVary appends a Vary token only when it is not already present, so the
// gzip middleware and the static handler do not emit the header twice.
func addVary(h http.Header, value string) {
	for _, existing := range h.Values("Vary") {
		for _, part := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(part), value) {
				return
			}
		}
	}
	h.Add("Vary", value)
}

func acceptsGzip(r *http.Request) bool {
	for _, enc := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		name := strings.TrimSpace(strings.SplitN(enc, ";", 2)[0])
		if strings.EqualFold(name, "gzip") {
			return true
		}
	}
	return false
}

// staticETag is a stat-derived validator. Asset names are content-hashed, so a
// size+mtime pair is enough to answer If-None-Match with an empty 304, and it
// differs between the plain and the gzip variant because they are distinct
// files.
func staticETag(info os.FileInfo) string {
	return fmt.Sprintf(`"%x-%x"`, info.Size(), info.ModTime().UnixNano())
}

// serveStaticFile writes one file from the dist directory. When a build-time
// gzip sibling exists and the client accepts gzip, the sibling is served with
// Content-Encoding: gzip so the server never compresses the same chunk twice.
// Range requests keep reading the plain file so partial content stays aligned
// with the bytes the client asked for.
func serveStaticFile(w http.ResponseWriter, r *http.Request, file string, info os.FileInfo) {
	h := w.Header()
	if ct := staticContentType(file); ct != "" {
		h.Set("Content-Type", ct)
	}
	if precompressedExts[strings.ToLower(filepath.Ext(file))] {
		addVary(h, "Accept-Encoding")
		if r.Method == http.MethodGet && r.Header.Get("Range") == "" && acceptsGzip(r) {
			gzPath := file + ".gz"
			if gzInfo, err := os.Stat(gzPath); err == nil && !gzInfo.IsDir() &&
				!gzInfo.ModTime().Before(info.ModTime()) {
				h.Set("Content-Encoding", "gzip")
				h.Set("ETag", staticETag(gzInfo))
				// http.ServeContent deliberately leaves Content-Length unset
				// when Content-Encoding is already set, assuming an on-the-fly
				// compressor owns the body. The gzip middleware then declares
				// only its first buffered chunk as the body length, which
				// truncates any sibling larger than that buffer.
				h.Set("Content-Length", strconv.FormatInt(gzInfo.Size(), 10))
				http.ServeFile(w, r, gzPath)
				return
			}
		}
	}
	h.Set("ETag", staticETag(info))
	http.ServeFile(w, r, file)
}
