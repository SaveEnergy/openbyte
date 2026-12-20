package api

import (
	"net/http"
	"testing"

	"github.com/saveenergy/openbyte/web"
)

func TestStaticHTMLCachePolicy(t *testing.T) {
	t.Parallel()
	for _, fs := range []http.FileSystem{nil, http.FS(web.Assets)} {
		h := newStaticAllowlistHandler(fs)
		for _, tc := range []struct {
			path   string
			status int
			cache  string
		}{
			{"/", 200, valueNoStore},
			{"/index.html", 200, valueNoStore},
			{"/privacy/", 200, valueNoStore},
			{"/privacy.html", 200, valueNoStore},
			{"/results", 200, valueNoStore},
			{"/results.html", 200, valueNoStore},
			{"/alias/%2e%2e/results", 200, valueNoStore},
			{"/%2e%2e/results", 404, valueNoStore},
			{"/%2f/results/", 404, valueNoStore},
			{"/missing.html", 404, valueNoStore},
			{"/foo.htm", 404, ""},
			{"/site.css", 200, ""},
		} {
			res := serveStaticRequest(h, http.MethodHead, tc.path, "", "")
			if got := res.Header().Get(headerCacheControl); res.Code != tc.status || got != tc.cache {
				t.Errorf("embedded=%t %s: got %d %q, want %d %q", fs == nil, tc.path, res.Code, got, tc.status, tc.cache)
			}
		}
	}
}

func TestIsAllowedStaticAssetRejectsUnbundledFiles(t *testing.T) {
	t.Parallel()

	if isAllowedStaticAsset("fonts/unbundled.woff2") {
		t.Fatal("expected unbundled font rejected")
	}
	if isAllowedStaticAsset("embed.go") {
		t.Fatal("expected source file rejected")
	}
}
