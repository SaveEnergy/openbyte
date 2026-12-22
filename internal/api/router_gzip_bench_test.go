package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/saveenergy/openbyte/internal/config"
	"github.com/saveenergy/openbyte/internal/results"
)

func BenchmarkAcceptEncoding(b *testing.B) {
	for _, tc := range []struct {
		name  string
		lines []string
		gzip  bool
	}{
		{"absent", nil, false},
		{"browser", []string{"gzip, deflate, br, zstd"}, true},
		{"fraction", []string{"gzip;q=0.125"}, true},
		{"zero", []string{"gzip;q=0.000"}, false},
		{"weighted", []string{"br;q=1.0, gzip;q=0.8, *;q=0.2"}, true},
		{"wildcard", []string{"br, *;q=0.2"}, true},
		{"separate", []string{"br, deflate", "gzip"}, true},
		{"refused", []string{"gzip, deflate, br", "gzip;q=0", "*;q=1"}, false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			h := make(http.Header)
			for _, line := range tc.lines {
				h.Add("Accept-Encoding", line)
			}
			b.ReportAllocs()
			for b.Loop() {
				if requestAcceptsGzip(h) != tc.gzip {
					b.Fatal("incorrect gzip selection")
				}
			}
		})
	}
}

// BenchmarkStaticCachedGzipSmallAsset serves a precompressed static-sized payload.
func BenchmarkStaticCachedGzipSmallAsset(b *testing.B) {
	payload := bytes.Repeat([]byte("x"), 8192)
	webFS := http.FS(fstest.MapFS{
		"openbyte.js": &fstest.MapFile{Data: payload, ModTime: time.Unix(1, 0)},
	})
	h := newStaticAllowlistHandler(webFS)
	warmReq := httptest.NewRequest(http.MethodGet, "/openbyte.js", nil)
	warmReq.Header.Set("Accept-Encoding", "gzip")
	h.ServeHTTP(httptest.NewRecorder(), warmReq)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		req := httptest.NewRequest(http.MethodGet, "/openbyte.js", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			b.Fatalf("code=%d", w.Code)
		}
	}
}

// BenchmarkEmbeddedAsset measures the warm production path. Reuse the
// request and response buffer so the harness doesn't allocate the payload.
func BenchmarkEmbeddedAsset(b *testing.B) {
	h := newStaticAllowlistHandler(nil)
	url := embeddedRelease().url
	for _, asset := range []struct{ name, path string }{
		{"home", "/"},
		{"site.css", url("site.css")},
		{"openbyte.js", url("openbyte.js")},
		{"dm-sans-latin.woff2", url("fonts/dm-sans-latin.woff2")},
		{"nebelwald.webp", url("themes/nebelwald.webp")},
	} {
		b.Run(asset.name, func(b *testing.B) {
			req := httptest.NewRequest(http.MethodGet, asset.path, nil)
			req.Header.Set("Accept-Encoding", "gzip, deflate, br, zstd")
			var w benchJSONWriter
			h.ServeHTTP(&w, req)
			b.SetBytes(int64(w.buf.Len()))
			b.ReportAllocs()
			for b.Loop() {
				clear(w.hdr)
				w.buf.Reset()
				h.ServeHTTP(&w, req)
			}
		})
	}
}

// Include the versioned route and reuse the output buffer across requests.
func BenchmarkEmbeddedRange(b *testing.B) {
	h := NewRouter(nil, nil).SetupRoutes()
	for _, tc := range []struct{ name, file, span string }{
		{"script", "openbyte.js", "bytes=10-1033"},
		{"font", "fonts/dm-sans-latin.woff2", "bytes=4096-"},
		{"artwork", "themes/nebelwald.webp", "bytes=16384-49151"},
		{"suffix", "themes/feldberg.webp", "bytes=-65536"},
		{"clippedEnd", "openbyte.js", "bytes=0-65535"},
		{"clippedSuffix", "fonts/dm-sans-latin.woff2", "bytes=-65536"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			req := httptest.NewRequest(http.MethodGet, embeddedRelease().url(tc.file), nil)
			req.Header.Set("Accept-Encoding", "gzip, deflate, br, zstd")
			req.Header.Set("Range", tc.span)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusPartialContent || rec.Header().Get("Content-Encoding") != "" {
				b.Fatalf("status = %d, headers = %v", rec.Code, rec.Header())
			}
			var w benchJSONWriter
			w.buf.Grow(rec.Body.Len())
			b.SetBytes(int64(rec.Body.Len()))
			b.ReportAllocs()
			for b.Loop() {
				clear(w.hdr)
				w.buf.Reset()
				h.ServeHTTP(&w, req)
			}
			if !bytes.Equal(w.buf.Bytes(), rec.Body.Bytes()) {
				b.Fatal("range contents changed")
			}
		})
	}
}

// Compare conditional full responses with the 304 and 412 paths.
func BenchmarkEmbeddedConditional(b *testing.B) {
	h := NewRouter(nil, nil).SetupRoutes()
	for _, tc := range []struct {
		name, header, value string
		status              int
	}{
		{"date", "If-Modified-Since", "Sun, 06 Nov 1994 08:49:37 GMT", http.StatusOK},
		{"stale", "If-None-Match", `"old"`, http.StatusOK},
		{"exists", "If-Match", "*", http.StatusOK},
		{"unchanged", "If-None-Match", "*", http.StatusNotModified},
		{"failed", "If-Match", `"old"`, http.StatusPreconditionFailed},
	} {
		b.Run(tc.name, func(b *testing.B) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Accept-Encoding", "gzip")
			req.Header.Set(tc.header, tc.value)
			warm := httptest.NewRecorder()
			h.ServeHTTP(warm, req)
			if warm.Code != tc.status {
				b.Fatalf("status = %d, want %d", warm.Code, tc.status)
			}
			var w benchJSONWriter
			h.ServeHTTP(&w, req)
			b.ReportAllocs()
			for b.Loop() {
				clear(w.hdr)
				w.buf.Reset()
				h.ServeHTTP(&w, req)
			}
		})
	}
}

// Both middleware fields must grow to include the home page's own values.
func BenchmarkEmbeddedConditionalHeaders(b *testing.B) {
	h := NewRouter(nil, nil).SetupRoutes()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("If-None-Match", `W/"current"`)
	serve := func(w http.ResponseWriter) {
		hdr := w.Header()
		hdr.Set("ETag", `"current"`)
		hdr.Add("Link", "</other.css>; rel=preload; as=style")
		hdr.Add("Vary", "Origin")
		h.ServeHTTP(w, req)
	}
	rec := httptest.NewRecorder()
	serve(rec)
	if rec.Code != http.StatusNotModified || len(rec.Header()["Link"]) < 2 || len(rec.Header()["Vary"]) != 2 {
		b.Fatalf("status = %d, headers = %v", rec.Code, rec.Header())
	}
	var w benchJSONWriter
	b.ReportAllocs()
	for b.Loop() {
		clear(w.hdr)
		serve(&w)
	}
}

// Simulate middleware appending three values to each field before a full GET.
func BenchmarkEmbeddedFullHeaders(b *testing.B) {
	h := NewRouter(nil, nil).SetupRoutes()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	var w benchJSONWriter
	serve := func() {
		clear(w.hdr)
		w.buf.Reset()
		hdr := w.Header()
		hdr.Add("Link", "</a.css>; rel=preload; as=style")
		hdr.Add("Link", "</b.css>; rel=preload; as=style")
		hdr.Add("Link", "</c.css>; rel=preload; as=style")
		hdr.Add("Vary", "Origin")
		hdr.Add("Vary", "Accept-Language")
		hdr.Add("Vary", "X-Tenant")
		h.ServeHTTP(&w, req)
	}
	serve()
	b.ReportAllocs()
	for b.Loop() {
		serve()
	}
	if w.buf.Len() == 0 || w.hdr.Get("Content-Encoding") != "gzip" || len(w.hdr["Link"]) < 4 || len(w.hdr["Vary"]) != 4 {
		b.Fatalf("unexpected full response: %v", w.hdr)
	}
}

// Simulate middleware supplying a current ETag that differs from the client's.
func BenchmarkEmbeddedConditionalBody(b *testing.B) {
	release := embeddedRelease()
	h := NewRouter(nil, nil).SetupRoutes()
	for _, tc := range []struct{ name, path, encoding string }{
		{"home", "/", "gzip"},
		{"script", release.url("openbyte.js"), "gzip"},
		{"styles", release.url("site.css"), "gzip"},
		{"identity", release.url("openbyte.js"), "identity"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set("Accept-Encoding", tc.encoding)
			req.Header.Set("If-None-Match", `"old"`)
			rec := httptest.NewRecorder()
			rec.Header().Set("ETag", `"current"`)
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || rec.Body.Len() == 0 || (rec.Header().Get("Content-Encoding") == "gzip") != (tc.encoding == "gzip") {
				b.Fatalf("status = %d, headers = %v", rec.Code, rec.Header())
			}
			var w benchJSONWriter
			w.buf.Grow(rec.Body.Len())
			b.ReportAllocs()
			for b.Loop() {
				clear(w.hdr)
				w.buf.Reset()
				w.Header().Set("ETag", `"current"`)
				h.ServeHTTP(&w, req)
			}
			if !bytes.Equal(w.buf.Bytes(), rec.Body.Bytes()) {
				b.Fatal("response changed")
			}
		})
	}
}

// A repeat visit still fetches the HTML, live theme and metadata ping.
// Run all three through the full middleware stack with warm server caches.
func BenchmarkReturningVisit(b *testing.B) {
	benchmarkPageRequests(b, []string{"/", brandingCSSPath, "/api/v1/ping?meta=1"}, valueNoStore)
}

func BenchmarkPrivacyPage(b *testing.B) {
	benchmarkPageRequests(b, []string{privacyPath}, valueNoStore)
}

func BenchmarkLegalRedirect(b *testing.B) {
	cfg := config.DefaultConfig()
	cfg.PrivacyURL = "https://legal.example.org/notice?source=openbyte&form=privacy"
	cfg.ImpressumURL = "https://legal.example.org/impressum"
	h := NewRouter(cfg, nil).SetupRoutes()
	for _, path := range []string{privacyPath, impressumPath} {
		b.Run(path[1:], func(b *testing.B) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			var w benchJSONWriter
			h.ServeHTTP(&w, req)
			b.ReportAllocs()
			for b.Loop() {
				clear(w.hdr)
				w.buf.Reset()
				h.ServeHTTP(&w, req)
			}
			if w.hdr.Get("Location") == "" || w.buf.Len() == 0 || w.hdr.Get(headerCacheControl) != valueNoStore {
				b.Fatalf("expected a redirect, got %v", w.hdr)
			}
		})
	}
}

// Measure the shared HTML route, including the limiter and fetch preload.
// The browser retrieves the result data in a separate API request.
func BenchmarkSharedResultPage(b *testing.B) {
	store, err := results.New(filepath.Join(b.TempDir(), "results.db"), 10)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(store.Close)
	cfg := config.DefaultConfig()
	// Keep the real limiter in the benchmark without timing 429 responses.
	cfg.GlobalRateLimit, cfg.RateLimitPerIP = 100_000_000, 100_000_000
	h := NewRouter(cfg, store).SetupRoutes()
	req := httptest.NewRequest(http.MethodGet, "/results/abc12345", nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Encoding", "gzip, deflate, br, zstd")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Sec-Fetch-Dest", "document")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	var w benchJSONWriter
	h.ServeHTTP(&w, req)
	b.ReportAllocs()
	for b.Loop() {
		clear(w.hdr)
		w.buf.Reset()
		h.ServeHTTP(&w, req)
	}
	if w.buf.Len() == 0 || w.hdr.Get("Link") == "" || w.hdr.Get("Content-Encoding") != "gzip" {
		b.Fatalf("expected a gzip page with a result preload, got %v", w.hdr)
	}
}

// Exercise the full router for a mix of versioned text, font and image assets.
func BenchmarkVersionedAssets(b *testing.B) {
	url := embeddedRelease().url
	benchmarkPageRequests(b, []string{
		url("site.css"), url("openbyte.js"), url("state.js"),
		url("fonts/dm-sans-latin.woff2"), url("fonts/jetbrains-mono-latin.woff2"),
		url("themes/nebelwald.webp"), url("themes/mist.webp"), url("themes/fir.svg"),
	}, "public, max-age=31536000, immutable")
}

func BenchmarkUnversionedAssets(b *testing.B) {
	benchmarkPageRequests(b, []string{
		"/site.css", "/openbyte.js", "/state.js", "/favicon.svg", "/fonts/dm-sans-latin.woff2",
	}, "")
}

func benchmarkPageRequests(b *testing.B, paths []string, cacheControl string) {
	b.Helper()
	h := NewRouter(nil, nil).SetupRoutes()
	var requests []*http.Request
	var w benchJSONWriter
	for _, path := range paths {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept-Encoding", "gzip, deflate, br, zstd")
		requests = append(requests, req)
		clear(w.hdr)
		w.buf.Reset()
		h.ServeHTTP(&w, req)
		// Classic serves an empty stylesheet until branding is configured.
		if (w.buf.Len() == 0) != (path == brandingCSSPath) || w.hdr.Get(headerCacheControl) != cacheControl {
			b.Fatalf("unexpected response for %s: %d bytes, headers %v", path, w.buf.Len(), w.hdr)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, req := range requests {
			clear(w.hdr)
			w.buf.Reset()
			h.ServeHTTP(&w, req)
		}
	}
}
