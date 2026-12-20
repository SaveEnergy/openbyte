package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
