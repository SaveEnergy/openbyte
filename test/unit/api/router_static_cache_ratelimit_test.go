package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/saveenergy/openbyte/internal/api"
	"github.com/saveenergy/openbyte/internal/config"
)

func TestStaticHTMLUsesNoStoreCacheControl(t *testing.T) {
	router := api.NewRouter(config.DefaultConfig(), nil)

	h := router.SetupRoutes()

	req := httptest.NewRequest(http.MethodGet, exampleBaseURL+"/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if got := rec.Header().Get(cacheControlKey); got != noStoreHeader {
		t.Fatalf(routerCacheRootFmt, got, noStoreHeader)
	}

	req = httptest.NewRequest(http.MethodGet, exampleBaseURL+"/results.html", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if got := rec.Header().Get(cacheControlKey); got != noStoreHeader {
		t.Fatalf(routerCacheHTMLFmt, got, noStoreHeader)
	}
}

func TestStaticJSDoesNotForceNoStore(t *testing.T) {
	router := api.NewRouter(config.DefaultConfig(), nil)

	h := router.SetupRoutes()
	req := httptest.NewRequest(http.MethodGet, exampleBaseURL+"/openbyte.js", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Header().Get(cacheControlKey) == noStoreHeader {
		t.Fatal(routerJSNoStoreErr)
	}
}

func TestSecurityHeadersMiddlewareSetsHeadersOnHTTP(t *testing.T) {
	h := api.SecurityHeadersMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("X-Content-Type-Options", "extra")
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, exampleBaseURL+"/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf(statusWantFmt, rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("appending to a different header changed the frame policy to %q", got)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Referrer-Policy") != "strict-origin-when-cross-origin" {
		t.Fatal("missing content type or referrer protection")
	}
	// A handler may edit a value in place. Responses must not share storage.
	rec.Header().Values("X-Frame-Options")[0] = "changed"
	other := httptest.NewRecorder()
	h.ServeHTTP(other, req)
	if other.Header().Get("X-Frame-Options") != "DENY" || rec.Header().Get("X-Frame-Options") != "changed" {
		t.Fatal("frame policy leaked across responses")
	}
	const wantHSTS = "max-age=31536000; includeSubDomains"
	if got := rec.Header().Get("Strict-Transport-Security"); got != wantHSTS {
		t.Fatalf("strict-transport-security = %q, want %q", got, wantHSTS)
	}

	csp := rec.Header().Get("Content-Security-Policy")
	if csp == "" {
		t.Fatal(routerCSPHeaderMissingErr)
	}
	if !strings.Contains(csp, "script-src 'self'") {
		t.Fatalf(routerCSPScriptSrcFmt, csp)
	}
	if !strings.Contains(csp, "worker-src 'self'") {
		t.Fatalf("csp missing worker-src self: %q", csp)
	}
	if !strings.Contains(csp, "connect-src 'self' https: http:") {
		t.Fatalf(routerCSPConnectSrcFmt, csp)
	}
	if strings.Contains(csp, "connect-src *") {
		t.Fatalf(routerCSPWildcardErrFmt, csp)
	}
}

func TestRateLimitSkipPaths(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.GlobalRateLimit = 1
	cfg.RateLimitPerIP = 1
	store := newTestResultsStore(t)
	router := api.NewRouter(cfg, store)
	h := router.SetupRoutes()

	req := httptest.NewRequest(http.MethodGet, exampleBaseURL+resultsPagePath, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf(routerFirstResultsReq+statusWantFmt, rec.Code, http.StatusOK)
	}

	req = httptest.NewRequest(http.MethodGet, exampleBaseURL+pingAPIPath, nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusTooManyRequests {
		t.Fatal(routerPingBypassErr)
	}

	req = httptest.NewRequest(http.MethodGet, exampleBaseURL+downloadAPIPath+"?duration=0", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusTooManyRequests {
		t.Fatal(routerDownloadBypassErr)
	}

	req = httptest.NewRequest(http.MethodPost, exampleBaseURL+uploadAPIPath, strings.NewReader("x"))
	req.Header.Set(routerContentTypeKey, routerOctetStreamType)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusTooManyRequests {
		t.Fatal(routerUploadBypassErr)
	}

}
