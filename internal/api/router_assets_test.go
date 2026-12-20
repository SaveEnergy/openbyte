package api

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/saveenergy/openbyte/web"
)

func TestAssetReleaseTracksDependencies(t *testing.T) {
	files := fstest.MapFS{
		"index.html": {Data: []byte(`<script src="main.js"></script><link rel="modulepreload" href="/dep.js"><link href="/site.css"><link href="/branding.css">`)},
		"main.js":    {Data: []byte(`import "./dep.js"`)},
		"dep.js":     {Data: []byte("first")},
		"site.css":   {Data: []byte("body {}")},
	}
	names := []string{"dep.js", "index.html", "main.js", "site.css"}
	first := buildAssetRelease(files, names)
	files["dep.js"].Data = []byte("other")
	second := buildAssetRelease(files, names)
	if first.revision == second.revision {
		t.Fatal("a change to a transitive import must invalidate the entry point")
	}
	for _, release := range []assetRelease{first, second} {
		prefix := "/assets/" + release.revision + "/"
		page := string(release.files["index.html"])
		for _, url := range []string{prefix + "main.js", prefix + "dep.js", prefix + "site.css", `href="/branding.css"`} {
			if !strings.Contains(page, url) {
				t.Fatalf("missing %q in %s", url, page)
			}
		}
	}
}

func TestEmbeddedStylesheet(t *testing.T) {
	h := newStaticAllowlistHandler(nil)
	path := "/assets/" + embeddedRelease.revision + "/site.css"
	rec := serveStaticRequest(h, "GET", path, "gzip", "")
	css := gunzipBody(t, rec.Body.Bytes())
	if bytes.Contains(css, []byte("@import")) {
		t.Fatal("embedded styles still require a second round of requests")
	}
	for _, file := range []string{"base.css", "preferences.css", "speed.css", "speed-results.css", "results.css", "toast.css", "legal.css", "motion.css"} {
		source, err := web.Assets.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var found bool
		_, css, found = bytes.Cut(css, source)
		if !found {
			t.Fatalf("%s missing or out of cascade order", file)
		}
	}
	dev := newStaticAllowlistHandler(http.FS(web.Assets))
	if !strings.Contains(serveStaticRequest(dev, "GET", "/site.css", "", "").Body.String(), `@import "base.css";`) {
		t.Fatal("development should serve the editable stylesheet imports")
	}
}

func TestEmbeddedAssetRelease(t *testing.T) {
	h := staticCacheMiddleware(newStaticAllowlistHandler(nil))
	prefix := "/assets/" + embeddedRelease.revision + "/"
	for page, script := range map[string]string{
		"/": "openbyte.js", "/results.html": "results.js", "/privacy": "preferences.js",
	} {
		rec := serveStaticRequest(h, "GET", page, "gzip", "")
		html := string(gunzipBody(t, rec.Body.Bytes()))
		if rec.Header().Get(headerCacheControl) != valueNoStore || !strings.Contains(html, `src="`+prefix+script+`"`) ||
			!strings.Contains(html, prefix+"site.css") || !strings.Contains(html, prefix+"fonts/dm-sans-latin.woff2") ||
			!strings.Contains(html, `href="/branding.css"`) {
			t.Fatalf("incorrect asset links or caching on %s", page)
		}
	}
	for _, file := range []string{"openbyte.js", "speedtest-worker.js", "speedtest-http-upload.js", "base.css", "fonts/dm-sans-latin.woff2"} {
		data, err := web.Assets.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		rec := serveStaticRequest(h, "GET", prefix+file, "gzip", "")
		if !strings.Contains(rec.Header().Get(headerCacheControl), "immutable") {
			t.Errorf("missing immutable cache header for %s", file)
		}
		body := rec.Body.Bytes()
		if rec.Header().Get("Content-Encoding") == "gzip" {
			body = gunzipBody(t, body)
		}
		if !bytes.Equal(body, data) {
			t.Errorf("incorrect versioned response for %s", file)
		}
		ranged := serveStaticRequest(h, "GET", prefix+file, "gzip", "bytes=0-5")
		if ranged.Code != 206 || !bytes.Equal(ranged.Body.Bytes(), data[:6]) {
			t.Errorf("%s range differs from original", file)
		}
	}
	stale := serveStaticRequest(h, "GET", "/assets/"+strings.Repeat("0", 24)+"/speedtest-worker.js", "", "")
	if stale.Code != 200 || stale.Header().Get(headerCacheControl) != valueNoStore {
		t.Fatal("pre-deployment tab cannot fetch a worker safely")
	}
	for _, name := range []string{"privacy.html", "index.html", "admin/editor.js", "branding.css", "private.js", "themes/scenic.css"} {
		if rec := serveStaticRequest(h, "GET", prefix+name, "", ""); rec.Code != 404 {
			t.Errorf("unexpected versioned access to %q", name)
		}
	}
	dev := newStaticAllowlistHandler(http.FS(web.Assets))
	rec := serveStaticRequest(dev, "GET", "/", "", "")
	if strings.Contains(rec.Body.String(), prefix) || serveStaticRequest(dev, "GET", prefix+"site.css", "", "").Code != 404 {
		t.Fatal("WEB_ROOT must not use immutable links")
	}
}
