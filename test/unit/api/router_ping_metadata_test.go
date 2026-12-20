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

func TestPlainPing(t *testing.T) {
	handler := api.NewRouter(config.DefaultConfig(), nil).SetupRoutes()
	for _, tt := range []struct {
		remoteAddr string
		wantIP     string
	}{
		{"203.0.113.10:12345", "203.0.113.10"},
		{"[2001:db8::1]:4242", "2001:db8::1"},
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
