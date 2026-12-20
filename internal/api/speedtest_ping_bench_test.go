package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/saveenergy/openbyte/internal/config"
)

// Reuse the response buffer so httptest recorder allocations don't mask
// client address parsing, middleware, and JSON encoding on each ping.
func BenchmarkSpeedTestPing(b *testing.B) {
	for _, tc := range []struct {
		name, remote, wantIP     string
		proxy                    bool
		forwarded, realIP, query string
	}{
		{name: "IPv4", remote: "192.0.2.10:54321", wantIP: "192.0.2.10"},
		{name: "IPv6", remote: "[2001:db8::1]:54321", wantIP: "2001:db8::1"},
		{name: "Proxied", remote: "10.0.0.1:54321", proxy: true, forwarded: "203.0.113.1, 2001:db8::1, 10.1.1.1", wantIP: "2001:db8::1"},
		{name: "RealIP", remote: "10.0.0.1:54321", proxy: true, realIP: "203.0.113.1", wantIP: "203.0.113.1"},
		{name: "NoProxyHeaders", remote: "10.0.0.1:54321", proxy: true, wantIP: "10.0.0.1"},
		{name: "Metadata", remote: "192.0.2.10:54321", wantIP: "192.0.2.10", query: "meta=1"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cfg := config.DefaultConfig()
			cfg.TrustProxyHeaders = tc.proxy
			cfg.TrustedProxyCIDRs = []string{"10.0.0.0/8"}
			handler := NewRouter(cfg, nil).SetupRoutes()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/ping", nil)
			req.URL.RawQuery = tc.query
			req.RemoteAddr = tc.remote
			if tc.forwarded != "" {
				req.Header.Set("X-Forwarded-For", tc.forwarded)
			}
			if tc.realIP != "" {
				req.Header.Set("X-Real-IP", tc.realIP)
			}
			var w benchJSONWriter
			b.ReportAllocs()
			for b.Loop() {
				clear(w.hdr)
				w.buf.Reset()
				handler.ServeHTTP(&w, req)
			}
			var reply struct {
				ClientIP   string `json:"client_ip"`
				ServerName string `json:"server_name"`
			}
			wantName := ""
			if tc.query == "meta=1" {
				wantName = cfg.ServerName
			}
			if err := json.Unmarshal(w.buf.Bytes(), &reply); err != nil || reply.ClientIP != tc.wantIP || reply.ServerName != wantName {
				b.Fatalf("unexpected ping reply %q, want client IP %s", w.buf.Bytes(), tc.wantIP)
			}
		})
	}
}
