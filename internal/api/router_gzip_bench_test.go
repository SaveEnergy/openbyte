package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"
)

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
	h := staticCacheMiddleware(newStaticAllowlistHandler(nil))
	prefix := "/assets/" + embeddedRelease.revision + "/"
	for _, asset := range []struct{ name, path string }{
		{"home", "/"},
		{"site.css", prefix + "site.css"},
		{"openbyte.js", prefix + "openbyte.js"},
		{"dm-sans-latin.woff2", prefix + "fonts/dm-sans-latin.woff2"},
		{"nebelwald.webp", "/themes/nebelwald.webp?dusk"},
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
