package api

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

// Include random payload generation, which must finish before the first download.
func BenchmarkNewSpeedTestHandler(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		h := NewSpeedTestHandler(200, 300, 64, nil)
		if len(h.randomData) != speedtestRandomSize {
			b.Fatal("incomplete download source")
		}
	}
}

// BenchmarkUploadHandler includes slot accounting, request deadlines and teardown.
func BenchmarkUploadHandler(b *testing.B) {
	for _, size := range []struct {
		name   string
		bytes  int
		remote string
	}{
		{"4KiB", 4 << 10, "192.0.2.1:1234"},
		{"4KiBClients", 4 << 10, ""}, // One address per parallel worker.
		{"4KiBIPv6", 4 << 10, "[2001:db8::1]:1234"},
		{"64KiB", 64 << 10, "192.0.2.1:1234"},
		{"8MiB", 8 << 20, "192.0.2.1:1234"},
	} {
		b.Run(size.name, func(b *testing.B) {
			handler := NewSpeedTestHandler(200, 300, 64, nil)
			var worker atomic.Uint32
			data := make([]byte, size.bytes)
			b.SetBytes(int64(size.bytes))
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				req := httptest.NewRequest(http.MethodPost, "/api/v1/upload", nil)
				req.RemoteAddr = size.remote
				if req.RemoteAddr == "" {
					id := worker.Add(1)
					ip := netip.AddrFrom4([4]byte{10, byte(id >> 16), byte(id >> 8), byte(id)})
					req.RemoteAddr = netip.AddrPortFrom(ip, 1234).String()
				}
				for pb.Next() {
					req.Body = io.NopCloser(bytes.NewReader(data))
					req.ContentLength = int64(len(data))
					w := httptest.NewRecorder()
					handler.Upload(w, req)
					if w.Code != http.StatusOK {
						b.Errorf("upload status = %d", w.Code)
					}
				}
			})
		})
	}
}

// Exercise the server deadline path without socket I/O. Give every upload
// its own cancellation context so per-request allocations remain visible.
func BenchmarkUploadServerDeadline(b *testing.B) {
	h := NewSpeedTestHandler(200, 300, 64, nil)
	ctx := context.WithValue(b.Context(), http.ServerContextKey, &http.Server{})
	data := make([]byte, 4096)
	body := bytes.NewReader(data)
	req := httptest.NewRequest(http.MethodPost, testPathAPIUpload, body)
	b.ReportAllocs()
	for b.Loop() {
		body.Reset(data)
		w := &uploadDeadlineWriter{httptest.NewRecorder(), 1}
		requestCtx, cancel := context.WithCancel(ctx)
		h.Upload(w, req.WithContext(requestCtx))
		cancel()
		if w.Code != http.StatusOK || w.accept != 0 || body.Len() != 0 {
			b.Fatal("upload did not complete with a read deadline")
		}
	}
}

// Isolate admission and the 503 response from upload body cleanup and logging.
func BenchmarkTransferAtCapacity(b *testing.B) {
	h := NewSpeedTestHandler(1, 300, 1, nil)
	for _, tc := range []struct {
		method, path string
		serve        http.HandlerFunc
	}{
		{http.MethodGet, "/api/v1/download", h.Download},
		{http.MethodPost, "/api/v1/upload", h.Upload},
	} {
		b.Run(tc.method, func(b *testing.B) {
			download := tc.method == http.MethodGet
			client := netip.MustParseAddr("198.51.100.1")
			if !h.tryAcquireSpeedtestSlot(client, download) {
				b.Fatal("failed to fill the transfer slot")
			}
			defer h.releaseSpeedtestSlot(client, download)
			req := httptest.NewRequest(tc.method, tc.path, nil)
			var w benchJSONWriter
			b.ReportAllocs()
			for b.Loop() {
				clear(w.hdr)
				w.buf.Reset()
				tc.serve(&w, req)
			}
			if !bytes.Contains(w.buf.Bytes(), []byte("too many concurrent")) {
				b.Fatalf("unexpected limit response %q", w.buf.Bytes())
			}
		})
	}
}

func BenchmarkTransferError(b *testing.B) {
	h := NewSpeedTestHandler(1, 300, 1, nil)
	for _, tc := range []struct {
		name  string
		req   *http.Request
		serve http.HandlerFunc
		want  string
	}{
		{"Duration", httptest.NewRequest(http.MethodGet, "/api/v1/download?duration=301", nil), h.Download, `{"error":"duration must be 1-300"}`},
		{"Chunk", httptest.NewRequest(http.MethodGet, "/api/v1/download?chunk=1", nil), h.Download, `{"error":"chunk must be 65536-4194304"}`},
		{"Upload", httptest.NewRequest(http.MethodPost, testPathAPIUpload, iotest.ErrReader(io.ErrUnexpectedEOF)), h.Upload, `{"error":"upload failed"}`},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var w benchJSONWriter
			b.ReportAllocs()
			for b.Loop() {
				clear(w.hdr)
				w.buf.Reset()
				tc.serve(&w, tc.req)
			}
			if got := w.buf.String(); got != tc.want {
				b.Fatalf("body = %q, want %q", got, tc.want)
			}
		})
	}
}

func BenchmarkDownloadParams(b *testing.B) {
	h := NewSpeedTestHandler(1, 300, 1, nil)
	for _, tc := range []struct{ name, query string }{
		{"Browser", "duration=3&chunk=1048576"},
		{"Encoded", "duration=%33&chunk=1048576"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/download?"+tc.query, nil)
			b.ReportAllocs()
			for b.Loop() {
				d, chunk, errJSON := h.parseDownloadParams(req)
				if errJSON != nil || d != 3*time.Second || chunk != 1048576 {
					b.Fatalf("duration %v chunk %d error %s", d, chunk, errJSON)
				}
			}
		})
	}
}

// BenchmarkWriteChunkFromSource mirrors HTTP /download chunking (speedtest_download.go) without timers or flushing.
func BenchmarkWriteChunkFromSource(b *testing.B) {
	source := make([]byte, 1024*1024)
	chunkSize := 256 * 1024
	offset := 0
	var w benchJSONWriter

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := writeChunkFromSource(&w, source, chunkSize, &offset); err != nil {
			b.Fatal(err)
		}
		w.buf.Reset()
	}
}

// BenchmarkReadUploadBody drains a fixed-size body through the speedtest upload read loop (buffer pool + Read).
func BenchmarkReadUploadBody(b *testing.B) {
	const bodySize = 4 * 1024 * 1024
	data := make([]byte, bodySize)
	handler := NewSpeedTestHandler(200, 300, 64, nil)
	deadline := time.Now().Add(24 * time.Hour)
	for _, tc := range []struct {
		name string
		size int
	}{{"4KiB", 4 << 10}, {"16KiB", 16 << 10}, {"64KiB", 64 << 10}} {
		b.Run(tc.name, func(b *testing.B) {
			body := bytes.NewReader(data)
			reader := &observedUploadReader{Reader: body, chunk: tc.size}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/upload", reader)
			b.SetBytes(bodySize)
			b.ReportAllocs()
			for b.Loop() {
				body.Reset(data)
				buf := handler.uploadBufPool.Get().(*uploadBuffer)
				n, failed := buf.readUploadBody(req, nil, deadline, nil)
				handler.uploadBufPool.Put(buf)
				if failed || n != bodySize {
					b.Fatalf("readUploadBody: n=%d failed=%v", n, failed)
				}
			}
		})
	}
}

// BenchmarkWriteUploadResponse measures JSON encoding + headers for POST /upload completion.
func BenchmarkWriteUploadResponse(b *testing.B) {
	start := time.Now().Add(-2 * time.Second)
	const totalBytes = 8 * 1024 * 1024
	buf := new(uploadBuffer)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		w := httptest.NewRecorder()
		ctrl := http.NewResponseController(w)
		buf.writeUploadResponse(w, ctrl, totalBytes, start)
	}
}
