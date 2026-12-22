package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/saveenergy/openbyte/web"
)

func contentRevision(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:web.RevisionBytes])
}

func TestConcurrentAssetPreparation(t *testing.T) {
	var wg sync.WaitGroup
	wg.Go(PrepareAssets)
	for range 4 {
		wg.Go(func() {
			h := newStaticAllowlistHandler(nil)
			sheet := h.embedded["site.css"]
			page := h.embedded[homeHTML].content.identity.data
			css := sheet.content.identity.data
			if len(css) == 0 || sheet.revision != contentRevision(css) ||
				!bytes.Contains(page, []byte("/assets/"+sheet.revision+"/site.css")) {
				t.Error("page and stylesheet must come from the same complete release")
			}
		})
	}
	wg.Wait()
}

func prepareSourceRelease(source fs.FS) *assetRelease {
	files := web.ReadAssets(source)
	return buildAssetRelease(files, web.Prepare(files))
}

func TestEmbeddedAssetRevisionsMatchContent(t *testing.T) {
	want := prepareSourceRelease(web.Assets)
	got := embeddedRelease()
	if len(got.files) != len(want.files) {
		t.Fatalf("release contains %d files, want %d", len(got.files), len(want.files))
	}
	for name, data := range want.files {
		if actual, ok := got.files[name]; !ok || !bytes.Equal(actual, data) {
			t.Errorf("release content differs for %s", name)
		}
	}
	for name, revision := range want.revisions {
		if got.revisions[name] != revision {
			t.Errorf("%s revision = %q, want %q", name, got.revisions[name], revision)
		}
	}
	for _, name := range []string{"release_files.go", "release_files.go.txt", "revisions.json"} {
		if _, ok := got.files[name]; ok {
			t.Errorf("build metadata %s must not be a public asset", name)
		}
	}
}

func TestAssetManifestCannotAddRoutes(t *testing.T) {
	files := map[string][]byte{"index.html": {}, "main.js": {}, "site.css": {}}
	rev := contentRevision(nil)
	for name, revisions := range map[string]web.Revisions{
		"empty":     {},
		"private":   {"main.js": rev, "site.css": rev, "admin/editor.js": rev},
		"page":      {"main.js": rev, "site.css": rev, "index.html": rev},
		"missing":   {"main.js": rev},
		"malformed": {"main.js": "{revision}", "site.css": rev},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("invalid build metadata accepted")
				}
			}()
			buildAssetRelease(files, revisions)
		})
	}
}

func TestAssetReleaseTracksDependencies(t *testing.T) {
	files := fstest.MapFS{
		"index.html":        {Data: []byte(`<script src="main.js"></script><link rel="modulepreload" href="/dep.js"><link href="/site.css"><link href="/fonts/a.woff2"><link href="/branding.css">`)},
		"main.js":           {Data: []byte(`import "./dep.js"; new Worker(new URL("./worker.js", import.meta.url))`)},
		"dep.js":            {Data: []byte("first")},
		"worker.js":         {Data: []byte("self.onmessage = run")},
		"results.js":        {Data: []byte(web.StandaloneBundlePrefix + "showResult()")},
		"privacy.js":        {Data: []byte(web.StandaloneBundlePrefix + "initPreferences()")},
		"site.css":          {Data: []byte(`@import "base.css";`)},
		"base.css":          {Data: []byte(`@font-face {src: url("fonts/a.woff2")}`)},
		"fonts/a.woff2":     {Data: []byte("font")},
		"themes/bloom.webp": {Data: []byte("art")},
	}
	names := slices.Sorted(maps.Keys(files))
	before := prepareSourceRelease(files)
	if string(before.files["results.js"]) != "showResult()" || before.revisions["results.js"] != contentRevision([]byte("showResult()")) {
		t.Fatal("standalone revisions must cover exactly the delivered script")
	}
	shared := []string{"dep.js", "main.js", "worker.js"}
	for _, change := range []struct {
		file        string
		invalidates []string
	}{
		{"dep.js", shared},
		{"main.js", shared},
		{"worker.js", shared},
		{"results.js", []string{"results.js"}},
		{"privacy.js", []string{"privacy.js"}},
		{"base.css", []string{"base.css", "site.css"}},
		{"fonts/a.woff2", []string{"fonts/a.woff2", "base.css", "site.css"}},
		{"themes/bloom.webp", []string{"themes/bloom.webp"}},
	} {
		t.Run(change.file, func(t *testing.T) {
			data := files[change.file].Data
			files[change.file].Data = append(data, '!')
			after := prepareSourceRelease(files)
			files[change.file].Data = data
			for _, name := range names {
				if name == "index.html" {
					continue
				}
				if !validRevision(after.revisions[name]) {
					t.Errorf("missing valid revision for %s", name)
				}
				if (after.revisions[name] != before.revisions[name]) != slices.Contains(change.invalidates, name) {
					t.Errorf("unexpected cache invalidation for %s after changing %s", name, change.file)
				}
			}
			for _, name := range shared {
				if after.revisions[name] != after.revisions["main.js"] {
					t.Errorf("relative reference to %s must share the main script prefix", name)
				}
			}
			page := string(after.files["index.html"])
			for _, name := range []string{"main.js", "dep.js", "site.css", "fonts/a.woff2"} {
				if !strings.Contains(page, after.url(name)) {
					t.Fatalf("missing %q in %s", after.url(name), page)
				}
			}
			if !strings.Contains(string(after.files["site.css"]), after.url("fonts/a.woff2")) {
				t.Fatal("font preload and CSS URLs disagree")
			}
		})
	}
}

func TestEmbeddedCSSURLs(t *testing.T) {
	release := embeddedRelease()
	// esbuild removes quotes when it can. Both spellings must match the
	// preload, and unknown or query-qualified paths must remain unchanged.
	for _, file := range []string{"fonts/dm-sans-latin.woff2", "themes/orbit.webp"} {
		want := `url("` + release.url(file) + `")`
		for _, path := range []string{file, "/" + file} {
			for _, ref := range []string{`url("` + path + `")`, "url(" + path + ")"} {
				if got := string(release.rewriteCSS([]byte(ref))); got != want {
					t.Errorf("%s became %s, want %s", ref, got, want)
				}
			}
		}
	}
	const other = `url(/themes/orbit.webp?v=2),url(/themes/unknown.webp),url(site.css),url(/openbyte.js),url(data:image/svg+xml,...)`
	if got := string(release.rewriteCSS([]byte(other))); got != other {
		t.Errorf("unexpected rewritten URLs: %s", got)
	}

	// A closing parenthesis in a filename isn't the end of the reference.
	// Unknown paths between matches must survive the rewrite byte for byte.
	const name = "themes/hill(2).svg"
	revisions := web.Revisions{name: contentRevision([]byte("hill"))}
	input := `a{background:url("/themes/hill(2).svg"),` + other + `,url(themes/hill(2).svg)}`
	link := `url("` + revisions.URL(name) + `")`
	want := `a{background:` + link + "," + other + "," + link + "}"
	got := revisions.RewriteCSS([]byte(input))
	if string(got) != want || string(revisions.RewriteCSS(got)) != want {
		t.Errorf("mixed stylesheet rewrite = %q, want %q", got, want)
	}
}

func TestEmbeddedStylesheet(t *testing.T) {
	release := embeddedRelease()
	h := newStaticAllowlistHandler(nil)
	path := release.url("site.css")
	rec := serveStaticRequest(h, "GET", path, "gzip", "")
	if !strings.Contains(rec.Header().Get(headerCacheControl), "immutable") {
		t.Fatal("embedded stylesheet must be immutable")
	}
	css := gunzipBody(t, rec.Body.Bytes())
	if bytes.Contains(css, []byte("@import")) {
		t.Fatal("embedded styles still require a second round of requests")
	}
	for name := range release.revisions {
		if strings.HasSuffix(name, ".woff2") && !bytes.Contains(css, []byte(release.url(name))) {
			t.Errorf("embedded stylesheet missing versioned URL for %s", name)
		}
	}
	for _, file := range []string{"base.css", "preferences.css", "speed.css", "speed-results.css", "results.css", "toast.css", "legal.css", "motion.css"} {
		source, err := web.Assets.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		source = release.rewriteCSS(source)
		var found bool
		_, css, found = bytes.Cut(css, source)
		if !found {
			t.Fatalf("%s missing or out of cascade order", file)
		}
	}
	// WEB_ROOT serves the operator's original sources, even in a bundled binary.
	dev := newStaticAllowlistHandler(http.FS(fstest.MapFS{"site.css": {Data: []byte(`@import "base.css";`)}}))
	if !strings.Contains(serveStaticRequest(dev, "GET", "/site.css", "", "").Body.String(), `@import "base.css";`) {
		t.Fatal("development should serve the editable stylesheet imports")
	}
}

func TestEmbeddedAssetRelease(t *testing.T) {
	release := embeddedRelease()
	h := NewRouter(nil, nil).SetupRoutes()
	url := release.url
	for page, script := range map[string]string{
		"/": "openbyte.js", "/results.html": "results.js", "/privacy": "privacy.js",
	} {
		rec := serveStaticRequest(h, "GET", page, "gzip", "")
		html := string(gunzipBody(t, rec.Body.Bytes()))
		if rec.Header().Get(headerCacheControl) != valueNoStore || !strings.Contains(html, `src="`+url(script)+`"`) ||
			!strings.Contains(html, url("site.css")) || !strings.Contains(html, url("fonts/dm-sans-latin.woff2")) ||
			!strings.Contains(html, `href="/branding.css"`) {
			t.Fatalf("incorrect asset links or caching on %s", page)
		}
	}
	for _, file := range []string{"openbyte.js", "speedtest-worker.js", "speedtest-http-upload.js", "speed.css", "fonts/dm-sans-latin.woff2", "themes/orbit.webp", "themes/bloom-marks.svg"} {
		data, err := web.Assets.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		rec := serveStaticRequest(h, "GET", url(file), "gzip", "")
		if !strings.Contains(rec.Header().Get(headerCacheControl), "immutable") {
			t.Errorf("missing immutable cache header for %s", file)
		}
		plain := serveStaticRequest(h, "GET", "/"+file, "gzip", "")
		wantCache := ""
		if strings.HasPrefix(file, "themes/") {
			wantCache = "public, max-age=86400"
		}
		if plain.Code != http.StatusOK || plain.Header().Get(headerCacheControl) != wantCache ||
			plain.Header().Get("Content-Encoding") != rec.Header().Get("Content-Encoding") ||
			!bytes.Equal(plain.Body.Bytes(), rec.Body.Bytes()) {
			t.Errorf("incorrect unversioned response for %s: %d %v", file, plain.Code, plain.Header())
		}
		body := rec.Body.Bytes()
		if rec.Header().Get("Content-Encoding") == "gzip" {
			body = gunzipBody(t, body)
		}
		if !bytes.Equal(body, data) {
			t.Errorf("incorrect versioned response for %s", file)
		}
		ranged := serveStaticRequest(h, "GET", url(file), "gzip", "bytes=0-5")
		if ranged.Code != 206 || !bytes.Equal(ranged.Body.Bytes(), data[:6]) {
			t.Errorf("%s range differs from original", file)
		}
	}
	// A stale revision can be absent from this release or still valid for a
	// different file. Both must serve the current bytes without caching them.
	for _, file := range []string{"speedtest-worker.js", "results.js", "privacy.js", "themes/orbit.webp", "fonts/dm-sans-latin.woff2"} {
		current := serveStaticRequest(h, "GET", url(file), "gzip", "")
		for _, revision := range []string{strings.Repeat("0", 24), release.revisions["site.css"]} {
			stale := serveStaticRequest(h, "GET", "/assets/"+revision+"/"+file, "gzip", "")
			if stale.Code != http.StatusOK || stale.Header().Get(headerCacheControl) != valueNoStore ||
				stale.Header().Get("Content-Encoding") != current.Header().Get("Content-Encoding") ||
				!bytes.Equal(stale.Body.Bytes(), current.Body.Bytes()) {
				t.Fatalf("stale revision %s for %s must stay usable and uncached", revision, file)
			}
		}
	}
	for _, invalid := range []string{"short", strings.Repeat("g", 24)} {
		if rec := serveStaticRequest(h, "GET", "/assets/"+invalid+"/site.css", "", ""); rec.Code != 404 {
			t.Errorf("malformed asset revision %q returned %d", invalid, rec.Code)
		}
	}
	head := serveStaticRequest(h, "HEAD", url("site.css"), "gzip", "")
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Encoding") != "gzip" ||
		!strings.Contains(head.Header().Get(headerCacheControl), "immutable") {
		t.Fatal("versioned HEAD should return the cached representation's headers only")
	}
	// ServeMux decodes the wildcard as one segment. The original handler
	// cleans the decoded path, which here resolves to unversioned /site.css.
	alias := serveStaticRequest(h, "GET", "/assets/%2e%2e/site.css", "", "")
	plain := serveStaticRequest(h, "GET", "/site.css", "", "")
	if alias.Code != http.StatusOK || alias.Header().Get(headerCacheControl) != plain.Header().Get(headerCacheControl) ||
		!bytes.Equal(alias.Body.Bytes(), plain.Body.Bytes()) {
		t.Fatal("escaped parent segment changed the unversioned stylesheet response")
	}
	for _, name := range []string{"privacy.html", "index.html", "admin/editor.js", "branding.css", "private.js", "themes/design.css"} {
		if rec := serveStaticRequest(h, "GET", "/assets/"+release.revisions["openbyte.js"]+"/"+name, "", ""); rec.Code != 404 {
			t.Errorf("unexpected versioned access to %q", name)
		}
	}
	router := NewRouter(nil, nil)
	router.webFS = http.FS(fstest.MapFS{"index.html": {Data: []byte(`<link href="site.css">`)}})
	dev := router.SetupRoutes()
	rec := serveStaticRequest(dev, "GET", "/", "", "")
	if rec.Code != http.StatusOK || rec.Body.String() != `<link href="site.css">` || serveStaticRequest(dev, "GET", url("site.css"), "", "").Code != 404 {
		t.Fatal("WEB_ROOT must not use immutable links")
	}
}

func TestEmbeddedHomePreloads(t *testing.T) {
	h := NewRouter(nil, nil).SetupRoutes()
	url := embeddedRelease().url
	want := strings.Join([]string{
		"<" + url("site.css") + ">; rel=preload; as=style",
		"</branding.css>; rel=preload; as=style",
		"<" + url("openbyte.js") + ">; rel=modulepreload",
		"<" + url("state.js") + ">; rel=modulepreload",
		"</api/v1/ping?meta=1>; rel=preload; as=fetch; crossorigin",
	}, ", ")
	for _, path := range []string{"/", "/index.html?maxStreams=1"} {
		rec := serveStaticRequest(h, "GET", path, "gzip", "")
		links := rec.Header().Values("Link")
		if len(links) == 0 || links[0] != want {
			t.Fatalf("%s must advertise startup resources before artwork, got %q", path, links)
		}
		links[0] = "changed"
		rec.Header().Add("Link", "extra")
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
			t.Errorf("appending Link changed Content-Type to %q", got)
		}
	}
	for _, tc := range []struct{ status, linkCap, varyCap int }{
		{http.StatusOK, 1, 1},
		{http.StatusOK, 4, 1},
		{http.StatusOK, 1, 4},
		{http.StatusOK, 4, 4},
		{http.StatusNotModified, 1, 1},
		{http.StatusNotModified, 4, 1},
		{http.StatusPreconditionFailed, 1, 4},
		{http.StatusPreconditionFailed, 4, 4},
	} {
		status := tc.status
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		if status != http.StatusOK {
			req.Header.Set("If-None-Match", "*")
		}
		if status == http.StatusPreconditionFailed {
			// A failed If-Match takes precedence over If-None-Match.
			req.Header.Set("If-Match", `"old"`)
		}
		rec := httptest.NewRecorder()
		const prior = "</other.css>; rel=preload; as=style"
		rec.Header()["Link"] = make([]string, 0, tc.linkCap)
		rec.Header()["Vary"] = make([]string, 0, tc.varyCap)
		rec.Header().Add("Link", prior)
		rec.Header().Add("Vary", "Origin")
		h.ServeHTTP(rec, req)
		links := rec.Header().Values("Link")
		if rec.Code != status || rec.Header().Get(headerCacheControl) != valueNoStore ||
			(status != http.StatusOK && rec.Body.Len() != 0) ||
			len(links) < 2 || links[0] != prior || links[1] != want ||
			!slices.Equal(rec.Header().Values("Vary"), []string{"Origin", "Accept-Encoding"}) {
			t.Errorf("expected %d with middleware headers and preloads, got %d %v", status, rec.Code, rec.Header())
		}
		before := rec.Header().Clone()
		for _, key := range []string{"Link", "Vary"} {
			rec.Header().Add(key, "extra")
			before.Add(key, "extra")
		}
		for key, values := range before {
			if !slices.Equal(rec.Header()[key], values) {
				t.Errorf("appending headers for %+v corrupted %s: %v", tc, key, rec.Header())
			}
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Range", "bytes=0-5")
	req.Header.Set("If-None-Match", "*")
	rec := httptest.NewRecorder()
	rec.Header().Add("Link", "</other.css>")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified || !slices.Equal(rec.Header()["Link"], []string{"</other.css>"}) {
		t.Errorf("conditional range must keep only the middleware link, got %d %v", rec.Code, rec.Header())
	}
	dev := NewRouter(nil, nil)
	dev.webFS = http.FS(web.Assets)
	for _, tc := range []struct {
		handler                 http.Handler
		method, path, byteRange string
	}{
		{h, "HEAD", "/", ""},
		{h, "GET", "/index.html", "bytes=0-5"},
		{h, "GET", "/%2F", ""},
		{h, "GET", "/privacy", ""},
		{dev.SetupRoutes(), "GET", "/", ""},
	} {
		rec := serveStaticRequest(tc.handler, tc.method, tc.path, "gzip", tc.byteRange)
		if links := rec.Header().Values("Link"); len(links) > 0 {
			t.Errorf("unexpected preload for %s %s: %q", tc.method, tc.path, links)
		}
	}
}
