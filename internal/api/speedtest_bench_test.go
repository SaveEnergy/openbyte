package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// BenchmarkLoopbackUpload includes socket reads and the net/http protocol
// stacks. In-memory readers alone hide the cost of smaller read buffers.
func BenchmarkLoopbackUpload(b *testing.B) {
	for _, protocol := range []string{"http1", "h2"} {
		b.Run(protocol, func(b *testing.B) {
			router := NewRouter(nil, nil)
			server := httptest.NewUnstartedServer(router.SetupRoutes())
			server.EnableHTTP2 = protocol == "h2"
			if server.EnableHTTP2 {
				server.StartTLS()
			} else {
				server.Start()
			}
			defer server.Close()
			client := server.Client()
			url := server.URL + "/api/v1/upload"
			body := bytes.Repeat(router.speedtest.randomData, 2)
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					res, err := client.Post(url, contentTypeOctetStream, bytes.NewReader(body))
					if err != nil {
						b.Error(err)
						return
					}
					data, err := io.ReadAll(res.Body)
					res.Body.Close()
					var reply uploadResponse
					if err != nil || res.StatusCode != http.StatusOK || (res.ProtoMajor == 2) != server.EnableHTTP2 ||
						json.Unmarshal(data, &reply) != nil || reply.Bytes != int64(len(body)) {
						b.Errorf("unexpected upload response: %s %s %q (read error %v)", res.Proto, res.Status, data, err)
						return
					}
				}
			})
		})
	}
}

// BenchmarkUploadHandler includes slot accounting, request deadlines and teardown.
func BenchmarkUploadHandler(b *testing.B) {
	for _, size := range []struct {
		name  string
		bytes int
	}{{"64KiB", 64 << 10}, {"8MiB", 8 << 20}} {
		b.Run(size.name, func(b *testing.B) {
			handler := NewSpeedTestHandler(200, 300, 64, nil)
			data := make([]byte, size.bytes)
			b.SetBytes(int64(size.bytes))
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				req := httptest.NewRequest(http.MethodPost, "/api/v1/upload", nil)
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
	body := bytes.NewReader(data)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/upload", body)
	deadline := time.Now().Add(24 * time.Hour)

	b.SetBytes(bodySize)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		body.Reset(data)
		n, failed := handler.readUploadBody(req, nil, deadline)
		if failed || n != bodySize {
			b.Fatalf("readUploadBody: n=%d failed=%v", n, failed)
		}
	}
}

// BenchmarkWriteUploadResponse measures JSON encoding + headers for POST /upload completion.
func BenchmarkWriteUploadResponse(b *testing.B) {
	start := time.Now().Add(-2 * time.Second)
	const totalBytes = 8 * 1024 * 1024

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		w := httptest.NewRecorder()
		ctrl := http.NewResponseController(w)
		writeUploadResponse(w, ctrl, totalBytes, start)
	}
}
