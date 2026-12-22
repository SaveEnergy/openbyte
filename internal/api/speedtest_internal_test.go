package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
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

type downloadEntropy struct{ read atomic.Int64 }

func (r *downloadEntropy) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0xa5
	}
	r.read.Add(int64(len(p)))
	return len(p), nil
}

func TestDownloadSourceReadyOnReturn(t *testing.T) {
	// Keep this test sequential. The entropy reader is process-wide.
	original := rand.Reader
	t.Cleanup(func() { rand.Reader = original })
	source := new(downloadEntropy)
	rand.Reader = source

	h := NewSpeedTestHandler(1, 60, 1, nil)
	if n := source.read.Load(); n != speedtestRandomSize {
		t.Fatalf("read %d random bytes, want %d", n, speedtestRandomSize)
	}
	if len(h.randomData) != speedtestRandomSize || bytes.Count(h.randomData, []byte{0xa5}) != speedtestRandomSize {
		t.Fatal("download source has gaps or unfinished reads")
	}

	// Server startup must finish its own payload before attaching the store.
	source.read.Store(0)
	cfg := config.DefaultConfig()
	finish := PrepareRouter(cfg)
	if n := source.read.Load(); n != speedtestRandomSize {
		t.Fatalf("router prepared %d random bytes, want %d", n, speedtestRandomSize)
	}
	data := finish(PrepareStoreHandlers(cfg, nil)).live.Load().speedtest.randomData
	if len(data) != speedtestRandomSize || &data[0] == &h.randomData[0] || source.read.Load() != speedtestRandomSize {
		t.Fatal("attaching the store must reuse the router's private download source")
	}
}

func assertSlotsEmpty(t *testing.T, s *transferSlots) {
	t.Helper()
	if n := s.active.Load(); n != 0 {
		t.Fatalf("%d active transfers after final release", n)
	}
	for i := range s.shards {
		c := &s.shards[i]
		if c.firstIP.IsValid() || c.firstCount != 0 || len(c.others) != 0 {
			t.Fatalf("client counts retained in shard %d", i)
		}
	}
}

// Exercise the overflow map regardless of the handler's randomized hash seed.
func collidingClient(t *testing.T, s *transferSlots, peer netip.Addr) netip.Addr {
	t.Helper()
	want := s.shard(peer)
	for i := range 1 << 16 {
		ip := netip.AddrFrom4([4]byte{10, 0, byte(i >> 8), byte(i)})
		if s.shard(ip) == want {
			return ip
		}
	}
	t.Fatal("no client found in the target shard")
	return netip.Addr{}
}

func TestTransferLimitsAcrossShards(t *testing.T) {
	const capacity = 11
	h := NewSpeedTestHandler(capacity, 60, 2, nil)
	for range 3 {
		start := make(chan struct{})
		admitted := make(chan netip.Addr, 64)
		var wg sync.WaitGroup
		for i := range cap(admitted) {
			ip := netip.AddrFrom4([4]byte{192, 0, 2, byte(i % 16)})
			wg.Go(func() {
				<-start
				if h.tryAcquireSpeedtestSlot(ip, false) {
					admitted <- ip
				}
			})
		}
		close(start)
		wg.Wait()
		close(admitted)
		if len(admitted) != capacity {
			t.Fatalf("admitted %d requests, want %d", len(admitted), capacity)
		}
		counts := make(map[netip.Addr]int)
		for ip := range admitted {
			counts[ip]++
			if counts[ip] > h.maxConcurrentPerIP {
				t.Fatalf("exceeded per-IP limit for %s", ip)
			}
			h.releaseSpeedtestSlot(ip, false)
		}
		assertSlotsEmpty(t, &h.uploads)
	}
}

func TestTransferLimitsSurviveClientTurnover(t *testing.T) {
	h := NewSpeedTestHandler(3, 60, 2, nil)
	second := netip.MustParseAddr("2001:db8::2")
	first := collidingClient(t, &h.uploads, second)
	upload := func(ip netip.Addr, want bool) {
		t.Helper()
		if got := h.tryAcquireSpeedtestSlot(ip, false); got != want {
			t.Fatalf("upload admitted for %s = %v, want %v", ip, got, want)
		}
	}

	upload(first, true)
	upload(second, true)
	upload(second, true)
	upload(first, false) // All three upload slots are occupied.
	if !h.tryAcquireSpeedtestSlot(second, true) {
		t.Fatal("a full upload direction blocked a download")
	}

	// The second IP must keep its count when the first IP leaves.
	h.releaseSpeedtestSlot(first, false)
	upload(second, false)
	h.releaseSpeedtestSlot(second, false)
	upload(second, true)
	upload(first, true)

	h.releaseSpeedtestSlot(second, true)
	h.releaseSpeedtestSlot(first, false)
	h.releaseSpeedtestSlot(second, false)
	h.releaseSpeedtestSlot(second, false)
	assertSlotsEmpty(t, &h.uploads)
	assertSlotsEmpty(t, &h.downloads)
}

func TestTransferLimitsForUnknownClients(t *testing.T) {
	h := NewSpeedTestHandler(4, 60, 1, nil)
	unknown := netip.Addr{}
	known := collidingClient(t, &h.uploads, unknown)
	if !h.tryAcquireSpeedtestSlot(known, false) || !h.tryAcquireSpeedtestSlot(unknown, false) {
		t.Fatal("expected separate slots for known and unknown clients")
	}
	h.releaseSpeedtestSlot(known, false)

	// The unknown client's count is still in the map. A vacant first
	// slot has the same zero address and must not absorb a second count.
	for _, tc := range []struct {
		remote string
		want   int
	}{
		{"invalid", http.StatusServiceUnavailable},
		{"[fe80::1%zone]:80", http.StatusServiceUnavailable},
		{"[::]:80", http.StatusOK},
		{"0.0.0.0:80", http.StatusOK},
	} {
		req := httptest.NewRequest(http.MethodPost, testPathAPIUpload, nil)
		req.RemoteAddr = tc.remote
		w := httptest.NewRecorder()
		h.Upload(w, req)
		if w.Code != tc.want {
			t.Errorf("upload from %q got %d, want %d", tc.remote, w.Code, tc.want)
		}
	}
	h.releaseSpeedtestSlot(unknown, false)
	assertSlotsEmpty(t, &h.uploads)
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

type steppedTransfer struct {
	*httptest.ResponseRecorder
	delays    []time.Duration
	deadlines []time.Time
}

func (s *steppedTransfer) SetReadDeadline(d time.Time) error {
	s.deadlines = append(s.deadlines, d)
	return nil
}

func (s *steppedTransfer) SetWriteDeadline(d time.Time) error {
	return s.SetReadDeadline(d)
}

func (s *steppedTransfer) Read(p []byte) (int, error) {
	if len(s.delays) == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	time.Sleep(s.delays[0])
	s.delays = s.delays[1:]
	return 1, nil
}

func (s *steppedTransfer) Write(p []byte) (int, error) {
	return s.Read(p)
}

func TestTransferDeadlineRefresh(t *testing.T) {
	for _, direction := range []string{"upload", "download"} {
		t.Run(direction, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				// Visit both sides of the first refresh, then hit the idle
				// cutoff for reads (3s) and writes (4s). Skip two refreshes
				// before landing exactly on the eight-second boundary.
				s := &steppedTransfer{ResponseRecorder: httptest.NewRecorder(), delays: []time.Duration{
					time.Second - 1, 1, time.Second, time.Second, time.Second, 3 * time.Second, time.Second, 1,
				}}
				const duration = 8 * time.Second
				want := []int{5, 6, 7, 8, 8, 8, 8}
				if direction == "upload" {
					req := httptest.NewRequest(http.MethodPost, testPathAPIUpload, s)
					n, failed := new(uploadBuffer).readUploadBody(req, http.NewResponseController(s), start.Add(duration), nil)
					if failed || n != 8 {
						t.Fatalf("read %d bytes, failed=%v", n, failed)
					}
				} else {
					req := httptest.NewRequest(http.MethodGet, "/api/v1/download", nil)
					streamDownload(s, req, []byte{1}, 1, duration)
					if !s.Flushed || len(s.delays) != 1 {
						t.Fatalf("flushed=%v, unused writes=%d", s.Flushed, len(s.delays))
					}
					want = []int{5, 6, 7, 8, 9, 9, 9} // Includes the final flush with close grace.
				}
				if len(s.deadlines) != len(want) {
					t.Fatalf("deadlines = %v, want offsets %v", s.deadlines, want)
				}
				for i, seconds := range want {
					if got := s.deadlines[i].Sub(start); got != time.Duration(seconds)*time.Second {
						t.Errorf("deadline %d = %v, want %ds", i, got, seconds)
					}
				}
			})
		})
	}
}

type uploadCloseFunc func()

func (f uploadCloseFunc) Close() error {
	f()
	return nil
}

func TestUploadTimerReuse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var timer uploadTimer
		closed := make(chan string, 2)
		timer.start(uploadCloseFunc(func() { closed <- "first" }), time.Now().Add(time.Second))
		if !timer.stop() || timer.body != nil {
			t.Fatal("stopped timer should be reusable without retaining the body")
		}

		// Hold the next Close open while the handler tries to stop its timer.
		release := make(chan struct{})
		defer close(release)
		timer.start(uploadCloseFunc(func() {
			closed <- "second"
			<-release
		}), time.Now().Add(2*time.Second))
		time.Sleep(time.Second)
		synctest.Wait()
		if len(closed) != 0 {
			t.Fatal("the first deadline closed an upload")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if len(closed) != 1 || <-closed != "second" {
			t.Fatal("the new deadline should close only the second body")
		}
		if timer.stop() || timer.body == nil {
			t.Fatal("an expired timer must stay with its running callback")
		}
	})
}

type uploadDeadlineWriter struct {
	*httptest.ResponseRecorder
	accept int
}

func (w *uploadDeadlineWriter) SetReadDeadline(time.Time) error {
	if w.accept == 0 {
		return http.ErrNotSupported
	}
	w.accept--
	return nil
}

func TestUploadCloseTimerFallback(t *testing.T) {
	for _, tc := range []struct {
		name   string
		server bool
		accept int
	}{
		{"standalone", false, 4},
		{"unsupported", true, 0},
		{"refresh fails", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := NewSpeedTestHandler(1, 10, 1, nil)
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				if tc.server {
					ctx = context.WithValue(ctx, http.ServerContextKey, &http.Server{})
				}
				body, writer := io.Pipe()
				defer writer.Close()
				// Pass two refresh points, then stall. A failed refresh
				// must still honor the original three-second deadline.
				go func() {
					for range 2 {
						time.Sleep(time.Second)
						_, _ = writer.Write([]byte{1})
					}
				}()
				req := httptest.NewRequestWithContext(ctx, http.MethodPost, testPathAPIUpload, body)
				w := &uploadDeadlineWriter{httptest.NewRecorder(), tc.accept}
				start := time.Now()
				h.Upload(w, req)
				if elapsed := time.Since(start); elapsed != 3*time.Second || w.Code != http.StatusInternalServerError {
					t.Fatalf("stalled upload ended after %v with status %d", elapsed, w.Code)
				}
				assertSlotsEmpty(t, &h.uploads)
			})
		})
	}
}

func TestServerUploadUsesReadDeadline(t *testing.T) {
	h := NewSpeedTestHandler(1, 10, 1, nil)
	h.uploadTimerPool.New = func() any {
		t.Fatal("allocated a backup timer despite a working server deadline")
		return nil
	}
	ctx := context.WithValue(t.Context(), http.ServerContextKey, &http.Server{})
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, testPathAPIUpload, bytes.NewBufferString("upload"))
	w := &uploadDeadlineWriter{httptest.NewRecorder(), 1}
	h.Upload(w, req)
	if w.Code != http.StatusOK || w.accept != 0 {
		t.Fatalf("status %d, unused read deadlines %d", w.Code, w.accept)
	}
}

func TestUploadCancellationDuringRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		body, writer := io.Pipe()
		defer body.Close()
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, testPathAPIUpload, body)
		go func() {
			// Cancel during the first read. A second read would see the error.
			synctest.Wait()
			cancel()
			_, _ = writer.Write([]byte("chunk"))
			_ = writer.CloseWithError(io.ErrUnexpectedEOF)
		}()
		n, failed := new(uploadBuffer).readUploadBody(req, nil, time.Now().Add(time.Minute), nil)
		if failed || n != 5 {
			t.Fatalf("read %d bytes, failed=%v, want only the in-flight chunk", n, failed)
		}
	})
}

type observedUploadReader struct {
	io.Reader
	chunk, largest int
}

func (r *observedUploadReader) Read(p []byte) (int, error) {
	r.largest = max(r.largest, len(p))
	return r.Reader.Read(p[:min(len(p), r.chunk)])
}

func TestUploadBufferBound(t *testing.T) {
	h := NewSpeedTestHandler(2, 60, 1, nil)
	const limit = 64 << 10
	for _, tt := range []struct {
		name          string
		size, chunk   int
		unknownLength bool
	}{
		{"probe", 4096, limit, false},
		{"slow stream", 2 << 20, 8192, true},
		{"bulk", 2 << 20, 1 << 20, false},
		{"chunked bulk", 2 << 20, 1 << 20, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body := &observedUploadReader{Reader: bytes.NewReader(make([]byte, tt.size)), chunk: tt.chunk}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/upload", body)
			if !tt.unknownLength {
				req.ContentLength = int64(tt.size)
			}
			rec := httptest.NewRecorder()
			h.Upload(rec, req)
			var ack struct{ Bytes int }
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &ack) != nil || ack.Bytes != tt.size {
				t.Fatalf("upload of %d bytes: status %d, response %s", tt.size, rec.Code, rec.Body.Bytes())
			}
			if body.largest > limit {
				t.Fatalf("largest upload buffer = %d, limit %d", body.largest, limit)
			}
		})
	}
}

type uploadResponseRecorder struct {
	*httptest.ResponseRecorder
	extraCapacity int
}

func (w *uploadResponseRecorder) Write(p []byte) (int, error) {
	w.extraCapacity = cap(p) - len(p)
	return w.ResponseRecorder.Write(p)
}

func TestUploadResponseEncoding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		buf := new(uploadBuffer)
		// The same buffer may contain a previous upload or a longer reply.
		copy(buf[:], bytes.Repeat([]byte{0xff}, 256))
		for _, tc := range []struct {
			bytes   int64
			elapsed time.Duration
		}{
			{64 << 20, 123456789 * time.Nanosecond},
			{4096, 43 * time.Microsecond},
			{1, 100 * time.Second}, // exponential notation
			{0, 0},
		} {
			w := &uploadResponseRecorder{ResponseRecorder: httptest.NewRecorder()}
			buf.writeUploadResponse(w, nil, tc.bytes, time.Now().Add(-tc.elapsed))
			elapsed := tc.elapsed
			if elapsed == 0 {
				elapsed = time.Millisecond
			}
			want, err := json.Marshal(struct {
				Bytes          int64   `json:"bytes"`
				DurationMS     int64   `json:"duration_ms"`
				ThroughputMbps float64 `json:"throughput_mbps"`
			}{tc.bytes, elapsed.Milliseconds(), float64(tc.bytes*8) / elapsed.Seconds() / 1_000_000})
			if err != nil {
				t.Fatal(err)
			}
			if w.Code != http.StatusOK || w.Header().Get(headerContentType) != contentTypeJSON ||
				w.extraCapacity != 0 || !bytes.Equal(w.Body.Bytes(), want) {
				t.Fatalf("status %d, spare capacity %d, got %q, want %q", w.Code, w.extraCapacity, w.Body.Bytes(), want)
			}
		}
	})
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
		h := NewSpeedTestHandler(1, tt.maxDurationSec, 1, nil)
		duration, _, errJSON := h.parseDownloadParams(req)
		if errJSON != nil {
			t.Fatalf("max %d: parseDownloadParams: %s", tt.maxDurationSec, errJSON)
		}
		if duration != tt.wantDuration {
			t.Fatalf("max %d: duration = %v, want %v", tt.maxDurationSec, duration, tt.wantDuration)
		}
	}
}

func checkDownloadQuery(t *testing.T, raw string) {
	t.Helper()
	u := &url.URL{RawQuery: raw}
	want := u.Query()
	duration, chunk := downloadQuery(u)
	if duration != want.Get("duration") || chunk != want.Get("chunk") {
		t.Fatalf("query %q: got duration=%q chunk=%q, want %v", raw, duration, chunk, want)
	}
}

func TestDownloadQueryParameterLimit(t *testing.T) {
	for _, limit := range []string{"1", "2", "3"} {
		t.Setenv("GODEBUG", "urlmaxqueryparams="+limit)
		checkDownloadQuery(t, "duration=3")
		checkDownloadQuery(t, "duration=3&chunk=65536")
	}
}

func FuzzDownloadQuery(f *testing.F) {
	for _, raw := range []string{
		"", "duration=3&chunk=1048576", "chunk=65536&duration=5", "chunk=262144",
		"duration=&chunk=", "duration=1&duration=2", "duration=3&chunk=65536&chunk=0",
		"duration=+2", "duration=%2B2&ch%75nk=65536", "duration=%zz&duration=1", "duration=1;chunk=2",
	} {
		f.Add(raw)
	}
	f.Fuzz(checkDownloadQuery)
}

func TestNewRouterDoesNotBroadenFractionalDurationLimit(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.MaxTestDuration = 500 * time.Millisecond

	router := NewRouter(cfg, nil)
	if got := router.live.Load().speedtest.maxDurationSec; got != 1 {
		t.Fatalf("max duration seconds = %d, want safe 1-second fallback", got)
	}
}

func TestNewRouterUsesExplicitTransferLimit(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.MaxConcurrentTransfers = 73

	router := NewRouter(cfg, nil)
	if got := router.live.Load().speedtest.maxConcurrent; got != 73 {
		t.Fatalf("max concurrent transfers = %d, want 73", got)
	}
}

func TestLiveLimitChangesKeepActiveTransfers(t *testing.T) {
	first := netip.MustParseAddr("192.0.2.1")
	second := netip.MustParseAddr("192.0.2.2")
	old := NewSpeedTestHandler(4, 300, 3, nil)
	for _, download := range []bool{false, true} {
		if !old.tryAcquireSpeedtestSlot(first, download) {
			t.Fatal("initial slot")
		}
		next := old.withLimits(2, 30, 1)
		if next.tryAcquireSpeedtestSlot(first, download) || !next.tryAcquireSpeedtestSlot(second, download) {
			t.Fatal("live per-IP limit did not account for existing transfer")
		}
		lowered := next.withLimits(1, 20, 2)
		next.releaseSpeedtestSlot(second, download)
		if lowered.tryAcquireSpeedtestSlot(second, download) {
			t.Fatal("global limit bypassed after reduction")
		}
		old.releaseSpeedtestSlot(first, download)
		if !lowered.tryAcquireSpeedtestSlot(first, download) {
			t.Fatal("existing slot not released")
		}
		lowered.releaseSpeedtestSlot(first, download)
	}
}
