package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/saveenergy/openbyte/internal/results"
)

// benchJSONWriter is a minimal [http.ResponseWriter] for BenchmarkRespondJSON
// (avoids per-iteration [httptest.NewRecorder] allocations).
type benchJSONWriter struct {
	hdr http.Header
	buf bytes.Buffer
}

func (w *benchJSONWriter) Header() http.Header {
	if w.hdr == nil {
		w.hdr = make(http.Header)
	}
	return w.hdr
}

func (w *benchJSONWriter) WriteHeader(int) {}

func (w *benchJSONWriter) Write(b []byte) (int, error) {
	return w.buf.Write(b)
}

func BenchmarkRespondJSON(b *testing.B) {
	data := map[string]any{
		"version": "0.0.0+bench",
		"commit":  "deadbeef",
	}
	var w benchJSONWriter
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		w.buf.Reset()
		for k := range w.hdr {
			delete(w.hdr, k)
		}
		respondJSON(&w, data, 200)
	}
}

// Isolate the response after SQLite has assigned a share ID.
func BenchmarkCreatedResult(b *testing.B) {
	var w benchJSONWriter
	b.ReportAllocs()
	for b.Loop() {
		clear(w.hdr)
		w.buf.Reset()
		writeCreatedResult(&w, "0Az9Zab1")
	}
	if w.buf.String() != `{"id":"0Az9Zab1","url":"/results/0Az9Zab1"}` {
		b.Fatal("unexpected save response")
	}
}

// Invalid IDs are rejected before the SQLite lookup.
// Include SQLite on hits and misses with a cancellable request, without
// timing the router or writing an access log for every iteration.
func BenchmarkGetResult(b *testing.B) {
	for _, name := range []string{"hit", "miss", "invalid"} {
		b.Run(name, func(b *testing.B) {
			store, err := results.New(filepath.Join(b.TempDir(), "results.db"), 10)
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(store.Close)
			id, status := "notFound", http.StatusNotFound
			switch name {
			case "invalid":
				id, status = "short", http.StatusBadRequest
			case "hit":
				status = http.StatusOK
				id, err = store.Save(b.Context(), results.Result{
					DownloadMbps: 500.5, UploadMbps: 100.2, LatencyMs: 8.1, JitterMs: 0.5,
					LoadedLatencyMs: 15.3, BufferbloatGrade: "B", IPv4: "192.0.2.1",
					IPv6: "2001:db8::1", ServerName: "bench",
				})
				if err != nil {
					b.Fatal(err)
				}
			}
			h := newResultHandler(store)
			req := httptest.NewRequestWithContext(b.Context(), http.MethodGet, "/api/v1/results/"+id, nil)
			req.SetPathValue("id", id)
			rec := httptest.NewRecorder()
			h.get(rec, req)
			if rec.Code != status {
				b.Fatalf("status %d, want %d", rec.Code, status)
			}
			var w benchJSONWriter
			b.ReportAllocs()
			for b.Loop() {
				clear(w.hdr)
				w.buf.Reset()
				h.get(&w, req)
			}
			if !bytes.Equal(w.buf.Bytes(), rec.Body.Bytes()) {
				b.Fatal("result response changed during benchmark")
			}
		})
	}
}
