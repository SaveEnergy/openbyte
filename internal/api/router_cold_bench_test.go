package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func BenchmarkBuildAssetRelease(b *testing.B) {
	want := len(embeddedRelease().files)
	b.ReportAllocs()
	for b.Loop() {
		release := buildEmbeddedRelease()
		if len(release.files) != want {
			b.Fatal("incomplete embedded release")
		}
	}
}

// Construct fresh loaders to measure the first use of each stylesheet.
func BenchmarkEmbeddedThemeStylesheets(b *testing.B) {
	PrepareAssets()
	b.ReportAllocs()
	for b.Loop() {
		for _, name := range []string{"scenic", "nebelwald", "nebelwald-custom", "feldberg"} {
			if css, err := themeStylesheet(name)(true); err != nil || len(css) == 0 {
				b.Fatalf("loading %s: %v", name, err)
			}
		}
	}
}

// A fresh handler for every iteration measures populating the gzip cache
// across the public text assets, including the modules loaded by the worker.
func BenchmarkStaticColdGzip(b *testing.B) {
	var requests []*http.Request
	for name := range embeddedRelease().files {
		if !strings.HasSuffix(name, ".js") && !strings.HasSuffix(name, ".css") && !strings.HasSuffix(name, ".html") {
			continue
		}
		req := httptest.NewRequest(http.MethodGet, "/"+name, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		requests = append(requests, req)
	}
	b.ReportAllocs()
	for b.Loop() {
		h := newStaticAllowlistHandler(nil)
		for _, req := range requests {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
				b.Fatalf("gzip %s: %d", req.URL.Path, rec.Code)
			}
		}
	}
}

// Reset only the asset cache, keeping the compressor and response buffer reusable.
func BenchmarkEmbeddedColdConditional(b *testing.B) {
	asset := newStaticAllowlistHandler(nil).embedded[homeHTML]
	data := asset.content.identity.data
	for _, tc := range []struct{ name, header, value string }{
		{"unchanged", "If-None-Match", "*"},
		{"failed", "If-Match", `"old"`},
		{"full", "If-None-Match", `"old"`},
	} {
		b.Run(tc.name, func(b *testing.B) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Accept-Encoding", "gzip")
			req.Header.Set(tc.header, tc.value)
			var w benchJSONWriter
			b.ReportAllocs()
			for b.Loop() {
				clear(w.hdr)
				w.buf.Reset()
				asset.content = newCachedContent(data, true)
				asset.serve(&w, req, homeHTML, valueNoStore)
			}
			if (w.buf.Len() > 0) != (tc.name == "full") {
				b.Fatal("unexpected response body")
			}
		})
	}
}

// Run with -benchtime=1x in a fresh process to include cold writer allocation.
// The HTML request precedes the parallel requests for the release page assets.
func BenchmarkHomeGzipBurst(b *testing.B) {
	release := embeddedRelease()
	r := routerWithScenicCSS(b)
	theme := r.themes.active.Load()
	paths := []string{
		release.url("site.css"), release.url("openbyte.js"),
		release.url("state.js"), brandingCSSPath,
	}
	get := func(h http.Handler, path string) {
		rec := serveStaticRequest(h, http.MethodGet, path, "gzip", "")
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" || rec.Body.Len() == 0 {
			b.Errorf("expected gzip response for %s, got %d", path, rec.Code)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		snapshot := newThemeSnapshot(theme.theme, theme.logos, theme.css.identity.data)
		snapshot.preload = theme.preload
		r.themes.active.Store(snapshot)
		h := r.SetupRoutes()
		b.StartTimer()
		get(h, "/")
		var wg sync.WaitGroup
		for _, path := range paths {
			wg.Go(func() { get(h, path) })
		}
		wg.Wait()
	}
}

// Include opening and statting a real WEB_ROOT file on every request.
func BenchmarkWebRootResponse(b *testing.B) {
	const name = "openbyte.js"
	root := b.TempDir()
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, embeddedRelease().files[name], 0600); err != nil {
		b.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		b.Fatal(err)
	}
	mod := info.ModTime().UTC()
	date := mod.Format(http.TimeFormat)
	for _, tc := range []struct {
		name, encoding, header, value string
		status                        int
	}{
		{"unchanged", "gzip", "If-Modified-Since", date, http.StatusNotModified},
		{"unchangedIdentity", "identity", "If-Modified-Since", date, http.StatusNotModified},
		{"staleIdentity", "identity", "If-Modified-Since", mod.Add(-time.Hour).Format(http.TimeFormat), http.StatusOK},
		{"failed", "gzip", "If-Match", `"old"`, http.StatusPreconditionFailed},
		{"failedIdentity", "identity", "If-Match", `"old"`, http.StatusPreconditionFailed},
		{"wildcard", "gzip", "If-None-Match", "*", http.StatusNotModified},
		{"cached", "gzip", "", "", http.StatusOK},
		{"identity", "identity", "", "", http.StatusOK},
		{"range", "gzip", "Range", "bytes=0-4095", http.StatusPartialContent},
	} {
		b.Run(tc.name, func(b *testing.B) {
			h := newStaticAllowlistHandler(http.Dir(root))
			req := httptest.NewRequest(http.MethodGet, "/"+name, nil)
			req.Header.Set("Accept-Encoding", tc.encoding)
			if tc.header != "" {
				req.Header.Set(tc.header, tc.value)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				b.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			var w benchJSONWriter
			b.ReportAllocs()
			for b.Loop() {
				clear(w.hdr)
				w.buf.Reset()
				h.ServeHTTP(&w, req)
			}
			if (tc.status == http.StatusNotModified || tc.status == http.StatusPreconditionFailed) && h.webFiles[name].gzip.Load() != nil {
				b.Fatal("bodyless request populated the gzip cache")
			}
		})
	}
}

// Rotate through warmed, real files so parallel requests exercise cache hits
// for both the same file and different files.
func BenchmarkWebRootParallelGzip(b *testing.B) {
	root := b.TempDir()
	h := newStaticAllowlistHandler(http.Dir(root))
	var requests []*http.Request
	for _, name := range []string{"index.html", "openbyte.js", "state.js", "site.css"} {
		if err := os.WriteFile(filepath.Join(root, name), embeddedRelease().files[name], 0600); err != nil {
			b.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "/"+name, nil)
		req.Header.Set("Accept-Encoding", "gzip, deflate, br")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" || rec.Body.Len() == 0 {
			b.Fatalf("expected gzip response for %s", name)
		}
		requests = append(requests, req)
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		var w benchJSONWriter
		i := 0
		for pb.Next() {
			clear(w.hdr)
			w.buf.Reset()
			h.ServeHTTP(&w, requests[i])
			i = (i + 1) % len(requests)
		}
	})
}

// Exercise the real WEB_ROOT file reader on a cache miss. An in-memory
// reader would skip the os.File.WriteTo path that can allocate a copy buffer.
func BenchmarkWebRootColdGzip(b *testing.B) {
	const name = "openbyte.js"
	data := embeddedRelease().files[name]
	root := b.TempDir()
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		b.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		b.Fatal(err)
	}
	defer f.Close()
	h := newStaticAllowlistHandler(http.Dir(root))
	version := time.Unix(0, 0)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := f.Seek(0, 0); err != nil {
			b.Fatal(err)
		}
		version = version.Add(time.Second)
		if blob, err := h.webFiles[name].loadGzip(f, int64(len(data)), version); err != nil || blob == nil || len(blob.data) == 0 {
			b.Fatalf("empty or failed gzip for %s: %v", name, err)
		}
	}
}
