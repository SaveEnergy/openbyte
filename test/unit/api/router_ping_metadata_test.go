package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/saveenergy/openbyte/internal/api"
	"github.com/saveenergy/openbyte/internal/config"
)

func TestPingBootstrapIncludesServerName(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ServerName = "Frankfurt 10G"
	handler := api.NewRouter(cfg, nil).SetupRoutes()

	req := httptest.NewRequest(http.MethodGet, pingAPIPath+"?meta=1", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf(statusWantFmt, rec.Code, http.StatusOK)
	}
	var response map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("decode ping metadata: %v", err)
	}
	if len(response) != 2 {
		t.Fatalf("metadata ping fields = %v, want client_ip and server_name", response)
	}
	if got := response["client_ip"]; got != "192.0.2.1" {
		t.Fatalf("client_ip = %v, want 192.0.2.1", got)
	}
	if got := response["server_name"]; got != "Frankfurt 10G" {
		t.Fatalf("server_name = %v, want Frankfurt 10G", got)
	}
}

type interleavedPingWriter struct {
	*httptest.ResponseRecorder
	handler http.Handler
}

func (w interleavedPingWriter) Write(body []byte) (int, error) {
	// Complete a different ping while the first response still needs its bytes.
	w.handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, pingAPIPath, nil))
	return w.ResponseRecorder.Write(body)
}

func TestPingJSONMatchesStandardEncoder(t *testing.T) {
	const name = "München \"West\"\n<edge> & \\test\u2028\xff"
	const fullIPv6 = "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff"
	cfg := config.DefaultConfig()
	cfg.ServerName = "  " + name + "  "
	cfg.TrustProxyHeaders = true
	cfg.TrustedProxyCIDRs = []string{trustedLoopbackCIDR, trustedPrivateCIDR}
	handler := api.NewRouter(cfg, nil).SetupRoutes()

	for _, tc := range []struct {
		query, forwarded, wantIP, wantName string
	}{
		{"meta=1", fullIPv6, fullIPv6, name},
		{"meta=1", "203.0.113.1, 2001:0db8::1, 10.1.1.1", "2001:db8::1", name},
		{"m%65ta=%31", "::ffff:192.0.2.3", "192.0.2.3", name},
		{"x=1&meta=1&meta=0", "10.1.1.1", clientLoopbackIP, name},
		{"meta=0&meta=1", "192.0.2.3", "192.0.2.3", ""},
		{"meta=1%zz", "invalid", clientLoopbackIP, ""},
	} {
		req := httptest.NewRequest(http.MethodGet, pingAPIPath+"?"+tc.query, nil)
		req.RemoteAddr = localhostWithPort
		req.Header.Set(headerForwardedFor, tc.forwarded)
		req.Header.Set(headerRealIP, realIPHeaderValue)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(interleavedPingWriter{rec, handler}, req)

		want, err := json.Marshal(struct {
			ClientIP   string `json:"client_ip"`
			ServerName string `json:"server_name,omitempty"`
		}{tc.wantIP, tc.wantName})
		if err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), want) {
			t.Errorf("%s: got %d %q, want 200 %q", tc.query, rec.Code, rec.Body.Bytes(), want)
		}
	}
}

func TestPlainPing(t *testing.T) {
	handler := api.NewRouter(config.DefaultConfig(), nil).SetupRoutes()
	for _, tt := range []struct {
		remoteAddr string
		wantIP     string
	}{
		{"203.0.113.10:12345", "203.0.113.10"},
		{"[::ffff:203.0.113.10]:12345", "203.0.113.10"},
		{"203.0.113.010:12345", "unknown"},
		{"203.0.113.10\":12345", "unknown"},
		{"[2001:db8::1]:4242", "2001:db8::1"},
		{"[fe80::1%eth0]:80", "unknown"},
		{"invalid", "unknown"},
	} {
		t.Run(tt.wantIP, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, pingAPIPath, nil)
			req.RemoteAddr = tt.remoteAddr
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf(statusWantFmt, rec.Code, http.StatusOK)
			}
			if got := rec.Header().Get(routerContentTypeKey); got != routerContentTypeJSON {
				t.Fatalf(routerContentTypeWantFmt, got, routerContentTypeJSON)
			}
			if got := rec.Header().Get(cacheControlKey); got != noStoreHeader {
				t.Fatalf(routerCacheControlFmt, got, noStoreHeader)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Fatalf("allow origin = %q, want empty without Origin request header", got)
			}
			var response map[string]any
			if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
				t.Fatalf("decode ping: %v", err)
			}
			if len(response) != 1 || response["client_ip"] != tt.wantIP {
				t.Fatalf("plain ping = %v, want only client_ip %q", response, tt.wantIP)
			}
		})
	}
}

func TestCrossOriginAccessIsLimitedToPing(t *testing.T) {
	handler := api.NewRouter(config.DefaultConfig(), nil).SetupRoutes()
	tests := []struct {
		path       string
		wantStatus int
		wantOrigin string
	}{
		{path: pingAPIPath, wantStatus: http.StatusOK, wantOrigin: "*"},
		{path: healthRoutePath, wantStatus: http.StatusOK},
		{path: apiUnknownPath, wantStatus: http.StatusNotFound},
	}

	for _, tt := range tests {
		req := httptest.NewRequest(http.MethodGet, tt.path, nil)
		req.Header.Set("Origin", "https://example.com")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != tt.wantStatus {
			t.Errorf("%s: status = %d, want %d", tt.path, rec.Code, tt.wantStatus)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != tt.wantOrigin {
			t.Errorf("%s: Access-Control-Allow-Origin = %q, want %q", tt.path, got, tt.wantOrigin)
		}
		if tt.path == pingAPIPath {
			h := rec.Header()
			h.Add(cacheControlKey, "private")
			h.Add(routerContentTypeKey, "extra")
			if h.Get(routerContentTypeKey) != routerContentTypeJSON || h.Get("Access-Control-Allow-Origin") != "*" {
				t.Fatal("appending a ping header corrupted another field")
			}
		}
	}
}

func TestVersionEndpointIsRemoved(t *testing.T) {
	handler := api.NewRouter(config.DefaultConfig(), nil).SetupRoutes()
	req := httptest.NewRequest(http.MethodGet, versionAPIPath, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf(statusWantFmt, rec.Code, http.StatusNotFound)
	}
}

func TestPingDoesNotReadUnexpectedBody(t *testing.T) {
	handler := api.NewRouter(config.DefaultConfig(), nil).SetupRoutes()
	tb := &trackingUploadBody{data: bytes.Repeat([]byte("x"), 1024)}
	req := httptest.NewRequest(http.MethodGet, pingAPIPath, nil)
	req.Body = tb
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf(statusWantFmt, rec.Code, http.StatusOK)
	}
	if tb.reads != 0 {
		t.Fatalf("request body reads = %d, want 0", tb.reads)
	}
	if tb.closed {
		t.Fatal("expected the server to own request body cleanup")
	}
}
