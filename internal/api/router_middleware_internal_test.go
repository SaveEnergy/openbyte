package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/saveenergy/openbyte/internal/config"
)

const testPathAPIUpload = "/api/v1/upload"

type deadlineResponseWriter struct {
	header        http.Header
	readDeadline  time.Time
	writeDeadline time.Time
}

func (w *deadlineResponseWriter) Header() http.Header {
	return w.header
}

func (w *deadlineResponseWriter) Write(body []byte) (int, error) {
	return len(body), nil
}

func (w *deadlineResponseWriter) WriteHeader(int) {}

func (w *deadlineResponseWriter) SetReadDeadline(deadline time.Time) error {
	w.readDeadline = deadline
	return nil
}

func (w *deadlineResponseWriter) SetWriteDeadline(deadline time.Time) error {
	w.writeDeadline = deadline
	return nil
}

func TestLoggingMiddlewarePreservesResponseControllerDeadlines(t *testing.T) {
	readDeadline := time.Date(2026, 7, 15, 8, 0, 0, 0, time.UTC)
	writeDeadline := readDeadline.Add(time.Second)
	underlying := &deadlineResponseWriter{header: make(http.Header)}

	handler := (&Router{}).LoggingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		controller := http.NewResponseController(w)
		if err := controller.SetReadDeadline(readDeadline); err != nil {
			t.Fatalf("SetReadDeadline: %v", err)
		}
		if err := controller.SetWriteDeadline(writeDeadline); err != nil {
			t.Fatalf("SetWriteDeadline: %v", err)
		}
	}))
	handler.ServeHTTP(underlying, httptest.NewRequest(http.MethodGet, "/api/v1/download", nil))

	if !underlying.readDeadline.Equal(readDeadline) {
		t.Fatalf("read deadline = %v, want %v", underlying.readDeadline, readDeadline)
	}
	if !underlying.writeDeadline.Equal(writeDeadline) {
		t.Fatalf("write deadline = %v, want %v", underlying.writeDeadline, writeDeadline)
	}
}

func useAccessLogger(t testing.TB, h slog.Handler) {
	t.Helper()
	// SetDefault also redirects the standard logger and changes its flags.
	old, output, flags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		slog.SetDefault(old)
		log.SetOutput(output)
		log.SetFlags(flags)
	})
	slog.SetDefault(slog.New(h))
}

func TestDefaultAccessLogOutput(t *testing.T) {
	var out bytes.Buffer
	old := log.Writer()
	t.Cleanup(func() { log.SetOutput(old) })
	log.SetOutput(&out)
	synctest.Test(t, func(t *testing.T) {
		var code int
		h := (&Router{}).LoggingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			time.Sleep(1234567 * time.Microsecond)
			w.WriteHeader(code)
		}))
		for _, tc := range []struct {
			method, path string
			status       int
			want         string
		}{
			{http.MethodGet, "/api/v1/download", 200, "method=GET path=/api/v1/download status=200"},
			{http.MethodHead, "/api/v1/download", 200, "method=HEAD path=/api/v1/download status=200"},
			{http.MethodGet, "/api/v1/download", 400, "method=GET path=/api/v1/download status=400"},
			{http.MethodGet, "/api/v1/download", 503, "method=GET path=/api/v1/download status=503"},
			{http.MethodPost, testPathAPIUpload, 200, "method=POST path=/api/v1/upload status=200"},
			{http.MethodPost, testPathAPIUpload, 500, "method=POST path=/api/v1/upload status=500"},
			{http.MethodPost, testPathAPIUpload, 503, "method=POST path=/api/v1/upload status=503"},
			{http.MethodPost, testPathAPIUpload, 429, "method=POST path=/api/v1/upload status=429"},
			{http.MethodPost, "/api/v1/results", 201, "method=POST path=/api/v1/results status=201"},
			{http.MethodPost, "/api/v1/results", 400, "method=POST path=/api/v1/results status=400"},
			{http.MethodPost, "/api/v1/results", 429, "method=POST path=/api/v1/results status=429"},
			{http.MethodGet, "/api/v1/results/ABcd1234", 200, "method=GET path=/api/v1/results/ABcd1234 status=200"},
			{http.MethodGet, "/api/v1/results/a%0Ab%22%20c", 400, `method=GET path="/api/v1/results/a\nb\" c" status=400`},
			{http.MethodGet, themeAPI, 401, "method=GET path=/api/v1/admin/theme status=401"},
			{http.MethodPost, themeAPI + "/preview", 200, "method=POST path=/api/v1/admin/theme/preview status=200"},
		} {
			out.Reset()
			code = tc.status
			req := httptest.NewRequest(tc.method, tc.path+"?private=1", nil)
			h.ServeHTTP(httptest.NewRecorder(), req)
			want := "INFO HTTP request " + tc.want + " duration_ms=1234.567 ip=192.0.2.1\n"
			if !strings.HasSuffix(out.String(), want) {
				t.Fatalf("access log %q, want suffix %q", out.String(), want)
			}
		}
	})
}

func TestAccessLogAtCompletion(t *testing.T) {
	var out bytes.Buffer
	var level slog.LevelVar
	useAccessLogger(t, slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: &level, AddSource: true}))
	synctest.Test(t, func(t *testing.T) {
		r := &Router{clientIPResolver: NewClientIPResolver(nil)}
		h := r.LoggingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			level.Set(slog.LevelInfo)
			if req.Method == http.MethodPost {
				w.WriteHeader(http.StatusServiceUnavailable)
			} else if req.URL.Path == "/api/v1/download" {
				r.clientIPResolver.resolveForTransfer(w, req, true)
				// The log must use the address from admission.
				req.RemoteAddr = "192.0.2.99:8080"
			}
			time.Sleep(1234567 * time.Nanosecond)
		}))
		for _, tc := range []struct {
			method, path, ip string
			status           int
		}{
			// Alternate a resolved IP, an upload error and an implicit 200.
			{http.MethodGet, "/api/v1/download", "192.0.2.1", http.StatusOK},
			{http.MethodGet, "/api/v1/download", "2001:db8::1", http.StatusOK},
			{http.MethodPost, testPathAPIUpload, "192.0.2.2", http.StatusServiceUnavailable},
			{http.MethodGet, "/api/v1/other", "192.0.2.3", http.StatusOK},
		} {
			level.Set(slog.LevelWarn)
			out.Reset()
			req := httptest.NewRequest(tc.method, tc.path+"?private=1", nil)
			req.RemoteAddr = netip.AddrPortFrom(netip.MustParseAddr(tc.ip), 8080).String()
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			var fields map[string]any
			if err := json.Unmarshal(out.Bytes(), &fields); err != nil {
				t.Fatal(err)
			}
			source, _ := fields["source"].(map[string]any)
			file, _ := source["file"].(string)
			if fields["time"] != time.Now().Format(time.RFC3339Nano) {
				t.Fatalf("missing or incorrect completion time in %s", out.Bytes())
			}
			if !strings.HasSuffix(file, "router_middleware_logging.go") {
				t.Fatalf("missing access log source in %s", out.Bytes())
			}
			if rec.Code != tc.status || fields["status"] != float64(tc.status) ||
				fields["level"] != "INFO" || fields["msg"] != "HTTP request" ||
				fields["method"] != tc.method || fields["path"] != tc.path ||
				fields["ip"] != tc.ip || fields["duration_ms"] != 1.234 {
				t.Fatalf("status %d, log %s", rec.Code, out.Bytes())
			}
		}
	})
}

func TestRateLimitedAccessLogIP(t *testing.T) {
	var out bytes.Buffer
	useAccessLogger(t, slog.NewJSONHandler(&out, nil))
	cfg := &config.Config{
		TrustProxyHeaders: true, TrustedProxyCIDRs: []string{"192.0.2.0/24"},
		RateLimitPerIP: 1, GlobalRateLimit: 2,
	}
	r := &Router{clientIPResolver: NewClientIPResolver(cfg), limiter: NewRateLimiter(cfg)}
	limited := r.applyRateLimit(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	direct := &Router{clientIPResolver: NewClientIPResolver(nil)}
	for _, tc := range []struct {
		logger            *Router
		forwarded, wantIP string
		status            int
	}{
		{r, "198.51.100.1, 203.0.113.1, 192.0.2.2", "203.0.113.1", http.StatusNoContent},
		{r, "198.51.100.2, ::ffff:203.0.113.1", "203.0.113.1", http.StatusTooManyRequests},
		// The outer logger has its own proxy trust policy.
		{direct, "203.0.113.2", "192.0.2.1", http.StatusNoContent},
		{r, "203.0.113.2", "203.0.113.2", http.StatusTooManyRequests},
		// Global rejection still logs the current request's resolved address.
		{r, "2001:DB8::3, 192.0.2.3", "2001:db8::3", http.StatusTooManyRequests},
	} {
		out.Reset()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/results/ABC12345", nil)
		req.RemoteAddr = "192.0.2.1:8080"
		req.Header.Set("X-Forwarded-For", tc.forwarded)
		rec := httptest.NewRecorder()
		tc.logger.LoggingMiddleware(limited).ServeHTTP(rec, req)
		var entry struct {
			IP     string
			Status int
		}
		if err := json.Unmarshal(out.Bytes(), &entry); err != nil {
			t.Fatal(err)
		}
		if rec.Code != tc.status || entry.Status != tc.status || entry.IP != tc.wantIP {
			t.Errorf("forwarded %q: status %d, log %s", tc.forwarded, rec.Code, out.Bytes())
		}
	}
}

func TestRateLimitGlobalRefillBoundary(t *testing.T) {
	for _, tc := range []struct {
		rate int
		wait time.Duration
	}{
		{120, time.Second},
		{10, 6 * time.Second},
		{7, time.Minute/7 + time.Nanosecond},
	} {
		synctest.Test(t, func(t *testing.T) {
			cfg := &config.Config{RateLimitPerIP: tc.rate, GlobalRateLimit: tc.rate}
			r := &Router{limiter: NewRateLimiter(cfg), clientIPResolver: NewClientIPResolver(cfg)}
			h := r.applyRateLimit(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})
			req := httptest.NewRequest(http.MethodGet, "/results/ABC12345", nil)
			check := func(want int) {
				t.Helper()
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != want {
					t.Fatalf("rate %d: status %d, want %d", tc.rate, rec.Code, want)
				}
			}
			// The refill clock starts before the last token is spent.
			time.Sleep(500 * time.Millisecond)
			for range tc.rate {
				check(http.StatusNoContent)
			}
			req.RemoteAddr = "198.51.100.2:80"
			check(http.StatusTooManyRequests)
			time.Sleep(tc.wait - 500*time.Millisecond - time.Nanosecond)
			check(http.StatusTooManyRequests)
			time.Sleep(time.Nanosecond)
			check(http.StatusNoContent)
		})
	}
}

func TestUploadAccessLogIP(t *testing.T) {
	var out bytes.Buffer
	useAccessLogger(t, slog.NewJSONHandler(&out, nil))
	proxy := NewClientIPResolver(&config.Config{
		TrustProxyHeaders: true, TrustedProxyCIDRs: []string{"192.0.2.0/24"},
	})
	direct := NewClientIPResolver(nil)
	h := NewSpeedTestHandler(1, 60, 1, proxy)
	client := netip.MustParseAddr("198.51.100.1")
	if !h.tryAcquireSpeedtestSlot(client, false) {
		t.Fatal("failed to fill the upload slot")
	}
	defer h.releaseSpeedtestSlot(client, false)

	for _, tc := range []struct {
		logger          *ClientIPResolver
		forwarded, want string
	}{
		{proxy, "198.51.100.1, 2001:DB8::9, 192.0.2.2", "2001:db8::9"},
		{direct, "198.51.100.2", "192.0.2.1"},
		{proxy, "::ffff:198.51.100.3", "198.51.100.3"},
	} {
		out.Reset()
		r := &Router{clientIPResolver: tc.logger}
		req := httptest.NewRequest(http.MethodPost, testPathAPIUpload, nil)
		req.RemoteAddr = "192.0.2.1:8080"
		req.Header.Set("X-Forwarded-For", tc.forwarded)
		rec := httptest.NewRecorder()
		r.LoggingMiddleware(http.HandlerFunc(h.Upload)).ServeHTTP(rec, req)
		var entry struct {
			IP     string
			Status int
		}
		if err := json.Unmarshal(out.Bytes(), &entry); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusServiceUnavailable || entry.Status != rec.Code || entry.IP != tc.want {
			t.Errorf("forwarded %q: status %d, log %s", tc.forwarded, rec.Code, out.Bytes())
		}
	}
}

func TestRateLimitDoesNotRetainProxyHeader(t *testing.T) {
	const client = "2001:db8::1"
	chain := strings.Repeat("unknown, ", 1000) + client + ", 192.0.2.2"
	cfg := &config.Config{
		TrustProxyHeaders: true, TrustedProxyCIDRs: []string{"192.0.2.0/24"},
		RateLimitPerIP: 1, GlobalRateLimit: 10,
	}
	r := &Router{clientIPResolver: NewClientIPResolver(cfg), limiter: NewRateLimiter(cfg)}
	check := func(source, ip string) {
		t.Helper()
		base, ptr := reflect.ValueOf(chain).Pointer(), reflect.ValueOf(ip).Pointer()
		if ip != client || (ptr >= base && ptr < base+uintptr(len(chain))) {
			t.Fatalf("%s must keep only the selected client address, got %q", source, ip)
		}
	}
	var logged string
	useAccessLogger(t, slog.NewTextHandler(io.Discard, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == "ip" {
				logged = a.Value.String()
			}
			return a
		},
	}))
	handler := r.LoggingMiddleware(r.applyRateLimit(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/results/ABC12345", nil)
	req.RemoteAddr = "192.0.2.1:8080"
	req.Header.Set("X-Forwarded-For", chain)
	for _, want := range []int{http.StatusNoContent, http.StatusTooManyRequests, http.StatusTooManyRequests} {
		logged = ""
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("status = %d, want %d", rec.Code, want)
		}
		check("log", logged)
	}
	denials := r.limiter.denials.Load()
	if len(r.limiter.ipLimits) != 1 || denials == nil {
		t.Fatal("expected a client bucket and a cached denial")
	}
	for ip := range r.limiter.ipLimits {
		check("bucket", ip)
	}
	check("denial", denials.first.ip)
}

func TestForwardedLiteralRequiresWholeHeader(t *testing.T) {
	resolver := NewClientIPResolver(&config.Config{
		TrustProxyHeaders: true, TrustedProxyCIDRs: []string{"192.0.2.0/24"},
	})
	const client = "198.51.100.1"
	for _, header := range []string{"X-Forwarded-For", "X-Real-IP"} {
		values := []string{client, " " + client, client + ":80", "[" + client + "]", "::ffff:" + client}
		if header == "X-Forwarded-For" {
			values = append(values, client+", 192.0.2.2", strings.Repeat("unknown,", 1000)+client)
		}
		for _, value := range values {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set(header, value)
			ip, literal := resolver.addrFromRequest(req)
			want := ""
			if value == client {
				want = client
			}
			if ip.String() != client || literal != want {
				t.Errorf("%s %.40q resolved to %v, literal %q, want %s and %q", header, value, ip, literal, client, want)
			}
		}
	}
}

func TestCanonicalClientIPv6(t *testing.T) {
	resolver := NewClientIPResolver(&config.Config{
		TrustProxyHeaders: true, TrustedProxyCIDRs: []string{"127.0.0.0/8", "10.0.0.0/8"},
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/ping", nil)
	router := &Router{clientIPResolver: resolver}
	for _, text := range []string{
		"::", "::1", "2001:db8::1", "2001:DB8::A", "2001:0db8::01",
		"1:2:3:4:5:6:7::", "::1:2:3:4:5:6:7", "1:2:3::4:5:6:7",
		"1:2:3:0:5:6:7:8", "1:2:3:0:0:6:7:8", "1:0:0:4::7:8",
		"2001:db8:0::1", "2001:db8::0:1", "2001:db8::192.0.2.1",
		"::ffff:192.0.2.1", "::ffff:c000:201",
	} {
		want := netip.MustParseAddr(text).Unmap().String()
		req.RemoteAddr = "[" + text + "]:443"
		req.Header.Del("X-Forwarded-For")
		if got := resolver.FromRequest(req); got != want {
			t.Errorf("socket %q resolved to %q, want %q", text, got, want)
		}
		req.RemoteAddr = "127.0.0.1:8080"
		for _, header := range []string{text, "198.51.100.5, " + text + ", 10.1.1.1"} {
			req.Header.Set("X-Forwarded-For", header)
			if got := resolver.FromRequest(req); got != want {
				t.Errorf("header %q resolved to %q, want %q", header, got, want)
			}
			if got := string(router.appendPingJSON(nil, req)); got != pingPrefix+want+`"}` {
				t.Errorf("header %q produced ping %q, want IP %q", header, got, want)
			}
			if _, literal := resolver.addrFromRequest(req); literal != "" && literal != header {
				t.Errorf("transfer retained %q from %q", literal, header)
			}
		}
	}
}

func BenchmarkClientIPResolver(b *testing.B) {
	resolver := NewClientIPResolver(&config.Config{
		TrustProxyHeaders: true, TrustedProxyCIDRs: []string{"127.0.0.0/8", "10.0.0.0/8", "2001:db8:ffff::/48"},
	})
	for _, tc := range []struct{ name, remote, forwarded, want string }{
		{"direct", "[2001:db8::1]:443", "", "2001:db8::1"},
		{"singleIPv4", "127.0.0.1:8080", "203.0.113.10", "203.0.113.10"},
		{"singleIPv6", "127.0.0.1:8080", "2001:db8::1", "2001:db8::1"},
		{"chain", "127.0.0.1:8080", "198.51.100.5, 2001:db8::1, 10.1.1.1", "2001:db8::1"},
		{"trustedIPv6", "[2001:db8:ffff::1]:443",
			"198.51.100.5, 2001:db8::1, 2001:db8:ffff:2:a12f:bad:1000:1234, 2001:db8:ffff::3, " +
				"2001:db8:ffff:4:b123:abcd:9876:1234, 2001:db8:ffff::5", "2001:db8::1"},
		{"expanded", "127.0.0.1:8080", "2001:0db8:0:0:0:0:0:1", "2001:db8::1"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/ping", nil)
			req.RemoteAddr = tc.remote
			if tc.forwarded != "" {
				req.Header.Set("X-Forwarded-For", tc.forwarded)
			}
			var got string
			b.ReportAllocs()
			for b.Loop() {
				got = resolver.FromRequest(req)
			}
			if got != tc.want {
				b.Fatalf("resolved %q, want %q", got, tc.want)
			}
		})
	}
}

func BenchmarkRateLimitProxyChain(b *testing.B) {
	for _, client := range []string{"203.0.113.1", "2001:db8::1"} {
		b.Run(client, func(b *testing.B) {
			cfg := &config.Config{
				TrustProxyHeaders: true, TrustedProxyCIDRs: []string{"192.0.2.0/24"},
				RateLimitPerIP: 1_000_000_000, GlobalRateLimit: 1_000_000_000,
			}
			resolver, limiter := NewClientIPResolver(cfg), NewRateLimiter(cfg)
			req := httptest.NewRequest(http.MethodGet, "/results/ABC12345", nil)
			req.RemoteAddr = "192.0.2.1:8080"
			req.Header.Set("X-Forwarded-For", "198.51.100.1, "+client+", 192.0.2.2")
			w := httptest.NewRecorder()
			if !limiter.allowRequest(resolver, w, req) || limiter.ipLimits[client] == nil {
				b.Fatal("failed to seed client bucket")
			}
			b.ReportAllocs()
			for b.Loop() {
				if !limiter.allowRequest(resolver, w, req) {
					b.Fatal("unexpected rejection")
				}
			}
		})
	}
}

func BenchmarkRateLimitProxyClients(b *testing.B) {
	for _, tc := range []struct {
		name    string
		clients []string
	}{
		{"IPv4", []string{"203.0.113.1"}},
		{"IPv6", []string{"2001:db8::1"}},
		{"Pair", []string{"203.0.113.1", "2001:db8::1"}},
		{"Four", []string{"203.0.113.1", "2001:db8::1", "203.0.113.2", "2001:db8::2"}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cfg := &config.Config{
				TrustProxyHeaders: true, TrustedProxyCIDRs: []string{"192.0.2.0/24"},
				RateLimitPerIP: 1_000_000_000, GlobalRateLimit: 1_000_000_000,
			}
			resolver, limiter := NewClientIPResolver(cfg), NewRateLimiter(cfg)
			for _, ip := range tc.clients {
				if !limiter.Allow(ip) {
					b.Fatal("failed to seed client bucket")
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				req := httptest.NewRequest(http.MethodGet, "/results/ABC12345", nil)
				req.RemoteAddr = "192.0.2.1:8080"
				xff := []string{""}
				req.Header["X-Forwarded-For"] = xff
				w := httptest.NewRecorder()
				i := 0
				for pb.Next() {
					xff[0] = tc.clients[i]
					i = (i + 1) % len(tc.clients)
					if !limiter.allowRequest(resolver, w, req) {
						b.Error("unexpected rejection")
						return
					}
				}
			})
			if len(limiter.ipLimits) != len(tc.clients) {
				b.Fatal("unexpected client count")
			}
		})
	}
}

func BenchmarkRateLimitedAccessLog(b *testing.B) {
	useAccessLogger(b, slog.NewTextHandler(io.Discard, nil))
	for _, tc := range []struct{ name, remote, forwarded string }{
		{"direct", "198.51.100.1:80", ""},
		{"singleIPv4", "192.0.2.1:80", "198.51.100.1"},
		{"proxy", "192.0.2.1:80", "198.51.100.1, 2001:db8::1, 192.0.2.2"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cfg := &config.Config{
				TrustProxyHeaders: tc.forwarded != "", TrustedProxyCIDRs: []string{"192.0.2.0/24"},
				RateLimitPerIP: 100_000_000, GlobalRateLimit: 100_000_000,
			}
			r := &Router{clientIPResolver: NewClientIPResolver(cfg), limiter: NewRateLimiter(cfg)}
			served := 0
			h := r.LoggingMiddleware(r.applyRateLimit(func(w http.ResponseWriter, _ *http.Request) {
				served++
				w.WriteHeader(http.StatusOK)
			}))
			req := httptest.NewRequest(http.MethodGet, "/api/v1/results/ABC12345", nil)
			req.RemoteAddr = tc.remote
			req.Header.Set("X-Forwarded-For", tc.forwarded)
			w := &deadlineResponseWriter{header: make(http.Header)}
			b.ReportAllocs()
			for b.Loop() {
				h.ServeHTTP(w, req)
			}
			if served != b.N {
				b.Fatalf("served %d of %d requests", served, b.N)
			}
		})
	}
}

func BenchmarkRateLimitRejection(b *testing.B) {
	cfg := &config.Config{
		TrustProxyHeaders: true, TrustedProxyCIDRs: []string{"192.0.2.0/24"},
		RateLimitPerIP: 1, GlobalRateLimit: 1,
	}
	r := &Router{limiter: NewRateLimiter(cfg), clientIPResolver: NewClientIPResolver(cfg)}
	r.limiter.globalLastRefill = time.Now().Add(time.Hour)
	r.limiter.Allow("198.51.100.1")
	h := r.applyRateLimit(func(http.ResponseWriter, *http.Request) {
		b.Fatal("unexpected admission")
	})
	req := httptest.NewRequest(http.MethodGet, "/results/ABC12345", nil)
	req.RemoteAddr = "192.0.2.1:80"
	req.Header.Set("X-Forwarded-For", "198.51.100.1, 2001:db8::1, 192.0.2.2")
	var w benchJSONWriter
	b.ReportAllocs()
	for b.Loop() {
		clear(w.hdr)
		w.buf.Reset()
		h.ServeHTTP(&w, req)
	}
	if !bytes.Equal(w.buf.Bytes(), rateLimitJSON) || w.hdr.Get(headerRetryAfter) != retryAfterSec {
		b.Fatal("missing rate limit response")
	}
}

func BenchmarkDefaultDownloadLog(b *testing.B) {
	benchmarkDefaultAccessLog(b, http.MethodGet, "/api/v1/download", http.StatusOK)
}

func BenchmarkDefaultResultLog(b *testing.B) {
	b.Run("get", func(b *testing.B) {
		benchmarkDefaultAccessLog(b, http.MethodGet, "/api/v1/results/ABcd1234", http.StatusOK)
	})
	b.Run("save", func(b *testing.B) {
		benchmarkDefaultAccessLog(b, http.MethodPost, "/api/v1/results", http.StatusCreated)
	})
}

func benchmarkDefaultAccessLog(b *testing.B, method, path string, status int) {
	old := log.Writer()
	b.Cleanup(func() { log.SetOutput(old) })
	// Exercise the standard logger's formatting even with output discarded.
	log.SetOutput(struct{ io.Writer }{io.Discard})
	h := (&Router{}).LoggingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
	}))
	req := httptest.NewRequest(method, path, nil)
	w := &deadlineResponseWriter{header: make(http.Header)}
	b.ReportAllocs()
	for b.Loop() {
		h.ServeHTTP(w, req)
	}
}

func BenchmarkLoggingMiddleware(b *testing.B) {
	for _, tc := range []struct {
		name, method, path string
		handler            slog.Handler
	}{
		{"text", http.MethodGet, "/api/v1/download", slog.NewTextHandler(io.Discard, nil)},
		{"disabled", http.MethodGet, "/api/v1/download", slog.DiscardHandler},
		{"quietUpload", http.MethodPost, testPathAPIUpload, slog.NewTextHandler(io.Discard, nil)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			useAccessLogger(b, tc.handler)
			h := (&Router{}).LoggingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))
			req := httptest.NewRequest(tc.method, tc.path, nil)
			w := &deadlineResponseWriter{header: make(http.Header)}
			b.ReportAllocs()
			for b.Loop() {
				h.ServeHTTP(w, req)
			}
		})
	}
}

func TestShouldSkipRequestLog(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{path: "/api/v1/ping", want: true},
		{path: "/ping", want: true},
		{path: "/api/v1/download", want: false},
		{path: testPathAPIUpload, want: false},
		{path: "/api/v1/results/abc12345", want: false},
		{path: "/api/v1/ping/extra", want: false},
		{path: "ping", want: false},
		{path: "", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := shouldSkipRequestLog(tt.path); got != tt.want {
				t.Fatalf("shouldSkipRequestLog(%q) = %t, want %t", tt.path, got, tt.want)
			}
		})
	}
}

func TestAccessLogPolicy(t *testing.T) {
	var out bytes.Buffer
	useAccessLogger(t, slog.NewJSONHandler(&out, nil))
	tests := []struct {
		name     string
		path     string
		status   int
		duration time.Duration
		want     bool
	}{
		{name: "ping stays skipped", path: "/api/v1/ping", status: http.StatusOK, duration: 10 * time.Millisecond, want: false},
		{name: "non-API stays skipped", path: "/index.html", status: http.StatusOK, want: false},
		{name: "download logs", path: "/api/v1/download", status: http.StatusOK, duration: 10 * time.Millisecond, want: true},
		{name: "upload success stays quiet", path: testPathAPIUpload, status: http.StatusOK, duration: 10 * time.Millisecond, want: false},
		{name: "upload failure logs", path: testPathAPIUpload, status: http.StatusServiceUnavailable, duration: 10 * time.Millisecond, want: true},
		{name: "upload at threshold logs", path: testPathAPIUpload, status: http.StatusOK, duration: uploadRequestLogMinDuration, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				out.Reset()
				h := (&Router{}).LoggingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					time.Sleep(tt.duration)
					w.WriteHeader(tt.status)
				}))
				h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, tt.path, nil))
				if got := out.Len() > 0; got != tt.want {
					t.Fatalf("logged %t, want %t, output %q", got, tt.want, out.String())
				}
			})
		})
	}
}
