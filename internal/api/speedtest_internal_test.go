package api

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/saveenergy/openbyte/internal/config"
)

func TestNewSpeedTestHandlerNormalizesImmutablePolicy(t *testing.T) {
	handler := NewSpeedTestHandler(2, 60, -1, nil)

	if handler.maxConcurrentPerIP != 0 {
		t.Fatalf("max concurrent per IP = %d, want 0", handler.maxConcurrentPerIP)
	}
	if handler.clientIPResolver == nil {
		t.Fatal("expected default client IP resolver")
	}
}

func TestUploadReadDeadline(t *testing.T) {
	start := time.Date(2026, 2, 15, 7, 0, 0, 0, time.UTC)

	if got := uploadReadDeadline(start, 60); !got.Equal(start.Add(60 * time.Second)) {
		t.Fatalf("deadline = %v, want %v", got, start.Add(60*time.Second))
	}

	if got := uploadReadDeadline(start, 0); !got.Equal(start.Add(300 * time.Second)) {
		t.Fatalf("default deadline = %v, want %v", got, start.Add(300*time.Second))
	}
}

type observedUploadReader struct {
	io.Reader
	chunk, first, largest int
}

func (r *observedUploadReader) Read(p []byte) (int, error) {
	if r.first == 0 {
		r.first = len(p)
	}
	r.largest = max(r.largest, len(p))
	return r.Reader.Read(p[:min(len(p), r.chunk)])
}

func TestUploadBufferGrowth(t *testing.T) {
	h := NewSpeedTestHandler(2, 60, 1, nil)
	const small, large = 64 << 10, 1 << 20
	for _, tt := range []struct {
		name                     string
		size, chunk, wantLargest int
		unknownLength            bool
	}{
		{"probe", small, small, small, false},
		{"one more read", 2 * small, small, small, false},
		{"slow stream", 2 * large, 8192, small, true},
		{"bulk", 2 * large, large, large, false},
		{"chunked bulk", 2 * large, large, large, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body := &observedUploadReader{Reader: bytes.NewReader(make([]byte, tt.size)), chunk: tt.chunk}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/upload", body)
			if !tt.unknownLength {
				req.ContentLength = int64(tt.size)
			}
			n, failed := h.readUploadBody(req, nil, time.Now().Add(time.Second))
			if failed || n != int64(tt.size) {
				t.Fatalf("read %d of %d bytes, failed=%v", n, tt.size, failed)
			}
			if body.first != small || body.largest != tt.wantLargest {
				t.Fatalf("first/largest buffers = %d/%d, want %d/%d", body.first, body.largest, small, tt.wantLargest)
			}
		})
	}
}

func TestParseDownloadParamsBoundsDefaultByConfiguredMaximum(t *testing.T) {
	tests := []struct {
		maxDurationSec int
		wantDuration   time.Duration
	}{
		{maxDurationSec: 1, wantDuration: time.Second},
		{maxDurationSec: 5, wantDuration: 5 * time.Second},
		{maxDurationSec: 10, wantDuration: 10 * time.Second},
		{maxDurationSec: 300, wantDuration: 10 * time.Second},
	}

	for _, tt := range tests {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/download", nil)
		duration, _, err := parseDownloadParams(req, tt.maxDurationSec)
		if err != nil {
			t.Fatalf("max %d: parseDownloadParams: %v", tt.maxDurationSec, err)
		}
		if duration != tt.wantDuration {
			t.Fatalf("max %d: duration = %v, want %v", tt.maxDurationSec, duration, tt.wantDuration)
		}
	}
}

func TestNewRouterDoesNotBroadenFractionalDurationLimit(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.MaxTestDuration = 500 * time.Millisecond

	router := NewRouter(cfg, nil)
	if got := router.speedtest.maxDurationSec; got != 1 {
		t.Fatalf("max duration seconds = %d, want safe 1-second fallback", got)
	}
}

func TestNewRouterUsesExplicitTransferLimit(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.MaxConcurrentTransfers = 73

	router := NewRouter(cfg, nil)
	if got := router.speedtest.maxConcurrent; got != 73 {
		t.Fatalf("max concurrent transfers = %d, want 73", got)
	}
}
