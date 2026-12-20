package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A fresh handler for every iteration measures populating the gzip cache
// across the public text assets, including the modules loaded by the worker.
func BenchmarkStaticColdGzip(b *testing.B) {
	var requests []*http.Request
	for name := range embeddedRelease.files {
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

// Exercise the real WEB_ROOT file reader on a cache miss. An in-memory
// reader would skip the os.File.WriteTo path that can allocate a copy buffer.
func BenchmarkWebRootColdGzip(b *testing.B) {
	const name = "openbyte.js"
	data := embeddedRelease.files[name]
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
		if blob, err := h.gzipAsset(f, name, int64(len(data)), version); err != nil || len(blob) == 0 {
			b.Fatalf("gzip %s: %v, %d bytes", name, err, len(blob))
		}
	}
}
