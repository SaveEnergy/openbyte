package api_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/saveenergy/openbyte/internal/api"
	"github.com/saveenergy/openbyte/internal/config"
)

func TestResultsPageUsesStaticGzipHandler(t *testing.T) {
	store := newTestResultsStore(t)
	router := api.NewRouter(config.DefaultConfig(), store)

	h := router.SetupRoutes()

	req := httptest.NewRequest(http.MethodGet, exampleBaseURL+resultsPagePath, nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf(statusWantFmt, rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get(cacheControlKey); got != noStoreHeader {
		t.Fatalf(routerCacheControlFmt, got, noStoreHeader)
	}
	contentType := rec.Header().Get(routerContentTypeKey)
	if !strings.Contains(contentType, routerContentTypeHTML) {
		t.Fatalf(routerContentTypeWantFmt, contentType, routerContentTypeHTML)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("content-encoding = %q, want gzip", got)
	}
	if got := rec.Header().Get("Vary"); !strings.Contains(got, "Accept-Encoding") {
		t.Fatalf("vary = %q, want Accept-Encoding", got)
	}
	compressedLen := rec.Body.Len()
	gz, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatalf("open gzip response: %v", err)
	}
	decompressed, err := io.ReadAll(gz)
	if err != nil {
		t.Fatalf("read gzip response: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip response: %v", err)
	}
	if !strings.Contains(string(decompressed), "<!doctype html>") {
		t.Fatal("gzip response did not contain results HTML")
	}
	if strings.Contains(string(decompressed), "abc12345") {
		t.Fatal("result ID leaked into the reusable HTML body")
	}
	links := rec.Header().Values("Link")
	if len(links) != 2 || links[0] != "</api/v1"+resultsPagePath+">; rel=preload; as=fetch; crossorigin" {
		t.Fatalf("unexpected shared result preloads: %q", links)
	}
	staticLinks := strings.Split(links[1], ", ")
	if len(staticLinks) != 3 || staticLinks[1] != "</branding.css>; rel=preload; as=style" {
		t.Fatalf("unexpected static preloads: %q", staticLinks)
	}
	// Each hint must use the exact revision referenced by the document.
	for _, hint := range []struct{ link, file, rel string }{
		{staticLinks[0], "site.css", "preload; as=style"},
		{staticLinks[2], "results.js", "modulepreload"},
	} {
		target, rel, ok := strings.Cut(hint.link, ">; rel=")
		url := strings.TrimPrefix(target, "<")
		if !ok || rel != hint.rel || !strings.HasPrefix(url, "/assets/") ||
			!strings.HasSuffix(url, "/"+hint.file) || !bytes.Contains(decompressed, []byte(`"`+url+`"`)) {
			t.Fatalf("preload does not match shared result HTML: %q", hint.link)
		}
	}

	// A second ID changes only the fetch hint, preserving earlier middleware links.
	const prior = "</other.css>; rel=preload; as=style"
	const nextFetch = "</api/v1/results/ZyX98765>; rel=preload; as=fetch; crossorigin"
	next := httptest.NewRecorder()
	next.Header().Add("Link", prior)
	h.ServeHTTP(next, httptest.NewRequest(http.MethodGet, "/results/ZyX98765", nil))
	got := next.Header().Values("Link")
	if len(got) != 3 || got[0] != prior || got[1] != nextFetch || got[2] != links[1] {
		t.Fatalf("unexpected preloads for second ID: %q", got)
	}

	// A byte range addresses the original HTML even when the client accepts gzip.
	rangeReq := httptest.NewRequest(http.MethodGet, "/results/%61bc12345?source=share", nil)
	rangeReq.Header.Set("Accept-Encoding", "gzip")
	rangeReq.Header.Set("Range", "bytes=0-15")
	originalURL := rangeReq.URL.String()
	partial := httptest.NewRecorder()
	h.ServeHTTP(partial, rangeReq)
	if rangeReq.URL.String() != originalURL {
		t.Fatal("serving the result page changed the request URL")
	}
	if partial.Code != http.StatusPartialContent || !bytes.Equal(partial.Body.Bytes(), decompressed[:16]) ||
		partial.Header().Get("Link") != "" || partial.Header().Get("Content-Encoding") != "" ||
		partial.Header().Get(cacheControlKey) != noStoreHeader {
		t.Fatalf("unexpected result page range response: %d %v", partial.Code, partial.Header())
	}

	headReq := httptest.NewRequest(http.MethodHead, exampleBaseURL+resultsPagePath, nil)
	headReq.Header.Set("Accept-Encoding", "gzip")
	headRec := httptest.NewRecorder()
	h.ServeHTTP(headRec, headReq)
	if headRec.Code != http.StatusOK {
		t.Fatalf("HEAD "+statusWantFmt, headRec.Code, http.StatusOK)
	}
	if headRec.Body.Len() != 0 {
		t.Fatalf("HEAD body length = %d, want 0", headRec.Body.Len())
	}
	if headRec.Header().Get("Link") != "" {
		t.Fatal("HEAD must not trigger a result fetch")
	}
	if got, want := headRec.Header().Get("Content-Length"), strconv.Itoa(compressedLen); got != want {
		t.Fatalf("HEAD content-length = %q, want %q", got, want)
	}
	if got := headRec.Header().Get(cacheControlKey); got != noStoreHeader {
		t.Fatalf("HEAD "+routerCacheControlFmt, got, noStoreHeader)
	}
}

func TestResultsPageUsesCurrentWebRootFile(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WebRoot = t.TempDir()
	h := api.NewRouter(cfg, newTestResultsStore(t)).SetupRoutes()
	for _, html := range []string{"original page", "edited page"} {
		if err := os.WriteFile(filepath.Join(cfg.WebRoot, "results.html"), []byte(html), 0o600); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, resultsPagePath, nil))
		if rec.Code != http.StatusOK || rec.Body.String() != html || rec.Header().Get("Link") != "" ||
			rec.Header().Get(cacheControlKey) != noStoreHeader {
			t.Fatalf("expected current WEB_ROOT page %q without preload, got %d %v %q", html, rec.Code, rec.Header(), rec.Body.String())
		}
	}
}

func TestResultsPageRouteRejectsInvalidID(t *testing.T) {
	store := newTestResultsStore(t)
	router := api.NewRouter(config.DefaultConfig(), store)

	h := router.SetupRoutes()
	req := httptest.NewRequest(http.MethodGet, exampleBaseURL+"/results/not-valid-id", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf(statusWantFmt, rec.Code, http.StatusNotFound)
	}
	if rec.Header().Get("Link") != "" {
		t.Fatal("invalid result ID must not trigger a result fetch")
	}
}

func TestUnknownAPIRouteReturnsJSONNotFound(t *testing.T) {
	router := api.NewRouter(config.DefaultConfig(), nil)
	h := router.SetupRoutes()

	req := httptest.NewRequest(http.MethodGet, exampleBaseURL+apiUnknownPath, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf(statusWantFmt, rec.Code, http.StatusNotFound)
	}
	contentType := rec.Header().Get(routerContentTypeKey)
	if !strings.Contains(contentType, routerContentTypeJSON) {
		t.Fatalf(routerContentTypeWantFmt, contentType, routerContentTypeJSON)
	}
	if rec.Body.String() != `{"error":"not found"}` {
		t.Fatalf(routerBodyNotFoundFmt, rec.Body.String())
	}
}

func TestResultsRoutesAbsentWithoutStore(t *testing.T) {
	h := api.NewRouter(config.DefaultConfig(), nil).SetupRoutes()
	for _, test := range []struct {
		method string
		path   string
	}{
		{method: http.MethodPost, path: "/api/v1/results"},
		{method: http.MethodGet, path: "/api/v1/results/abc12345"},
		{method: http.MethodGet, path: resultsPagePath},
		{method: http.MethodHead, path: resultsPagePath},
	} {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(test.method, exampleBaseURL+test.path, nil))
			if rec.Code != http.StatusNotFound {
				t.Fatalf(statusWantFmt, rec.Code, http.StatusNotFound)
			}
		})
	}
}

func TestResultsAPIRoutesRateLimited(t *testing.T) {
	for _, test := range []struct {
		name        string
		method      string
		path        string
		body        string
		firstStatus int
	}{
		{name: "save", method: http.MethodPost, path: "/api/v1/results", body: `{}`, firstStatus: http.StatusCreated},
		{name: "get", method: http.MethodGet, path: "/api/v1/results/abc12345", firstStatus: http.StatusNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.GlobalRateLimit = 1
			cfg.RateLimitPerIP = 1
			h := api.NewRouter(cfg, newTestResultsStore(t)).SetupRoutes()

			request := func() *http.Request {
				req := httptest.NewRequest(test.method, exampleBaseURL+test.path, strings.NewReader(test.body))
				if test.method == http.MethodPost {
					req.Header.Set(routerContentTypeKey, routerContentTypeJSON)
				}
				return req
			}
			first := httptest.NewRecorder()
			h.ServeHTTP(first, request())
			if first.Code != test.firstStatus {
				t.Fatalf("first request "+statusWantFmt, first.Code, test.firstStatus)
			}

			second := httptest.NewRecorder()
			h.ServeHTTP(second, request())
			if second.Code != http.StatusTooManyRequests {
				t.Fatalf("second request "+statusWantFmt, second.Code, http.StatusTooManyRequests)
			}
			if got := second.Header().Get("Retry-After"); got != "60" {
				t.Fatalf("retry-after = %q, want 60", got)
			}
		})
	}
}

func TestResultsPageRouteRateLimited(t *testing.T) {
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

	req = httptest.NewRequest(http.MethodGet, exampleBaseURL+resultsPagePath, nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf(routerSecondResultsReq+statusWantFmt, rec.Code, http.StatusTooManyRequests)
	}
	if got := rec.Header().Get("Retry-After"); got != "60" {
		t.Fatalf("retry-after = %q, want 60", got)
	}
	if got := rec.Header().Get(routerContentTypeKey); !strings.Contains(got, routerContentTypeJSON) {
		t.Fatalf(routerContentTypeWantFmt, got, routerContentTypeJSON)
	}
	if rec.Body.String() != `{"error":"rate limit exceeded"}` {
		t.Fatalf("rate-limit body = %q, want JSON error", rec.Body.String())
	}
}
