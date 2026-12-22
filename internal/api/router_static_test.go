package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"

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

func TestWebRootRejectsUnbundledFiles(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"fonts/unbundled.woff2": {Data: []byte("private font")},
		"embed.go":              {Data: []byte("private source")},
	}
	h := newStaticAllowlistHandler(http.FS(files))
	for name := range files {
		if got := serveStaticRequest(h, http.MethodGet, "/"+name, "", ""); got.Code != http.StatusNotFound {
			t.Errorf("%s returned %d, want 404", name, got.Code)
		}
	}
}

func TestWebRootDateChanges(t *testing.T) {
	const name = "openbyte.js"
	file := &fstest.MapFile{Data: []byte("current")}
	h := newStaticAllowlistHandler(http.FS(fstest.MapFS{name: file}))
	original := time.Unix(1_700_000_000, 0).UTC()

	for _, tc := range []struct{ field, value string }{
		{"If-Modified-Since", original.Format(http.TimeFormat)},
		{"If-None-Match", "*"},
		{"If-Match", `"old"`},
	} {
		req := httptest.NewRequest(http.MethodGet, "/"+name, nil)
		req.Header.Set(tc.field, tc.value)
		// Check a newer file, a rollback, and a file without a known date.
		for _, mod := range []time.Time{original, original.Add(time.Second), original.Add(time.Millisecond), original.Add(2 * time.Second), {}, time.Unix(0, 0)} {
			file.ModTime = mod
			got, want := httptest.NewRecorder(), httptest.NewRecorder()
			h.ServeHTTP(got, req)
			http.ServeContent(want, req, name, mod, bytes.NewReader(file.Data))
			if got.Code != want.Code || !bytes.Equal(got.Body.Bytes(), want.Body.Bytes()) ||
				got.Header().Get("Last-Modified") != want.Header().Get("Last-Modified") {
				t.Errorf("%s at %v returned %d %v, want %d %v", tc.field, mod, got.Code, got.Header(), want.Code, want.Header())
			}
		}
	}
}
