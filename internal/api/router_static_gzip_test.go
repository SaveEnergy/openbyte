package api

import (
	"bytes"
	"compress/gzip"
	"io"
	"maps"
	"math/rand/v2"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"testing/iotest"
	"time"

	"github.com/saveenergy/openbyte/web"
)

func TestAcceptsGzip(t *testing.T) {
	t.Parallel()
	tests := []struct {
		header string
		want   bool
	}{
		{header: "gzip", want: true},
		{header: "gzip, deflate, br, zstd", want: true},
		{header: "gzip, deflate, gzip;q=0", want: false},
		{header: "gzip, *;q=0", want: true},
		{header: "gzip2, br", want: false},
		{header: "br, GZip", want: true},
		{header: "gzip; q=0.5", want: true},
		{header: "gzip;q=0.00", want: false},
		{header: "gzip;q=0.000", want: false},
		{header: "gzip;q=0.001", want: true},
		{header: "gzip;q=0.999", want: true},
		{header: "gzip;q=1.000", want: true},
		{header: "gzip;q=1.001", want: false},
		{header: "gzip;q=0.", want: false},
		{header: "gzip;q=0.2a", want: false},
		{header: "gzip;q=0.0001", want: true},
		{header: "gzip;q=0.1e2", want: false},
		{header: "gzip;q=1;Q=0", want: false},
		{header: "gzip;q=0; Q = 0.01", want: true},
		{header: "br, *;q=0.2", want: true},
		{header: "gzip;q=0", want: false},
		{header: "gzip;q=0, *;q=1", want: false},
		{header: "gzip;q=invalid", want: false},
		{header: "gzip;q=0.3;Q=invalid, *", want: false},
		{header: "gzip;q=invalid; Q = 0.3", want: true},
		{header: "gzip;q=NaN", want: false},
		{header: "gzip;q=1.1", want: false},
		{header: "x-gzip", want: false},
		{header: "br", want: false},
		{header: "", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.header, func(t *testing.T) {
			t.Parallel()
			if got := acceptsGzip(tt.header); got != tt.want {
				t.Fatalf("acceptsGzip(%q) = %v, want %v", tt.header, got, tt.want)
			}
		})
	}
}

func TestGzipAcrossHeaderLines(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		lines []string
		want  bool
	}{
		{nil, false},
		{[]string{"gzip, br", "gzip;q=0", "*"}, false},
		{[]string{"gzip;q=0", "br, GZip; q=0.5", "*;q=0"}, true},
		{[]string{"gzip", "gzip;q=1, gzip;q=0", ""}, false},
		{[]string{"*;q=0", "br, *;q=0, *;q=0.5", "identity"}, true},
		{[]string{"*", "*;q=0", "br, deflate"}, false},
		{[]string{"gzip;q=0", "br, *;q=1"}, false},
	} {
		if got := requestAcceptsGzip(http.Header{"Accept-Encoding": tt.lines}); got != tt.want {
			t.Errorf("Accept-Encoding %q: got %v, want %v", tt.lines, got, tt.want)
		}
	}
}

func TestStaticAssetHandlerGzipSemantics(t *testing.T) {
	t.Parallel()
	payload := bytes.Repeat([]byte("openbyte-static-asset\n"), 128)
	modTime := time.Unix(1_700_000_000, 0)
	h := newStaticAllowlistHandler(http.FS(fstest.MapFS{
		"openbyte.js": &fstest.MapFile{Data: payload, ModTime: modTime},
	}))

	get := serveStaticRequest(h, http.MethodGet, "/openbyte.js", "br, gzip", "")
	if get.Code != http.StatusOK {
		t.Fatalf("gzip GET status = %d, want %d", get.Code, http.StatusOK)
	}
	if got := get.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("gzip GET Content-Encoding = %q, want gzip", got)
	}
	if got := get.Header().Get("Vary"); !strings.Contains(got, "Accept-Encoding") {
		t.Fatalf("gzip GET Vary = %q, want Accept-Encoding", got)
	}
	if got := get.Header().Get("Content-Length"); got != strconv.Itoa(get.Body.Len()) {
		t.Fatalf("gzip GET Content-Length = %q, body length %d", got, get.Body.Len())
	}
	if got := gunzipBody(t, get.Body.Bytes()); !bytes.Equal(got, payload) {
		t.Fatal("gzip GET body does not round-trip to the source asset")
	}

	head := serveStaticRequest(h, http.MethodHead, "/openbyte.js", "gzip", "")
	if head.Code != http.StatusOK {
		t.Fatalf("gzip HEAD status = %d, want %d", head.Code, http.StatusOK)
	}
	if head.Body.Len() != 0 {
		t.Fatalf("gzip HEAD body length = %d, want 0", head.Body.Len())
	}
	if got, want := head.Header().Get("Content-Length"), get.Header().Get("Content-Length"); got != want {
		t.Fatalf("gzip HEAD Content-Length = %q, want GET length %q", got, want)
	}

	ranged := serveStaticRequest(h, http.MethodGet, "/openbyte.js", "gzip", "bytes=0-9")
	if ranged.Code != http.StatusPartialContent {
		t.Fatalf("range status = %d, want %d", ranged.Code, http.StatusPartialContent)
	}
	if got := ranged.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("range Content-Encoding = %q, want identity", got)
	}
	if got := ranged.Body.Bytes(); !bytes.Equal(got, payload[:10]) {
		t.Fatalf("range body = %q, want %q", got, payload[:10])
	}
	if got, want := ranged.Header().Get("Content-Range"), "bytes 0-9/"+strconv.Itoa(len(payload)); got != want {
		t.Fatalf("Content-Range = %q, want %q", got, want)
	}

	identity := serveStaticRequest(h, http.MethodGet, "/openbyte.js", "gzip;q=0", "")
	if got := identity.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("q=0 Content-Encoding = %q, want identity", got)
	}
	if got := identity.Body.Bytes(); !bytes.Equal(got, payload) {
		t.Fatal("q=0 response body differs from the source asset")
	}
	multiValueReq := httptest.NewRequest(http.MethodGet, "/openbyte.js", nil)
	multiValueReq.Header.Add("Accept-Encoding", "br")
	multiValueReq.Header.Add("Accept-Encoding", "gzip")
	multiValue := httptest.NewRecorder()
	h.ServeHTTP(multiValue, multiValueReq)
	if got := multiValue.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("multi-value Content-Encoding = %q, want gzip", got)
	}

	conditionalReq := httptest.NewRequest(http.MethodGet, "/openbyte.js", nil)
	conditionalReq.Header.Set("Accept-Encoding", "gzip")
	conditionalReq.Header.Set("If-None-Match", `"asset-v1"`)
	conditional := httptest.NewRecorder()
	conditional.Header().Set("ETag", `"asset-v1"`)
	h.ServeHTTP(conditional, conditionalReq)
	if conditional.Code != http.StatusNotModified {
		t.Fatalf("conditional status = %d, want %d", conditional.Code, http.StatusNotModified)
	}
	if got := conditional.Header().Get("ETag"); got != `"asset-v1"` {
		t.Fatalf("conditional ETag = %q, want asset-v1", got)
	}
	if got := conditional.Header().Get("Content-Length"); got != "" {
		t.Fatalf("conditional Content-Length = %q, want empty", got)
	}

	failedPreconditionReq := httptest.NewRequest(http.MethodGet, "/openbyte.js", nil)
	failedPreconditionReq.Header.Set("Accept-Encoding", "gzip")
	failedPreconditionReq.Header.Set("If-Match", `"missing"`)
	failedPrecondition := httptest.NewRecorder()
	h.ServeHTTP(failedPrecondition, failedPreconditionReq)
	if failedPrecondition.Code != http.StatusPreconditionFailed {
		t.Fatalf("If-Match status = %d, want %d", failedPrecondition.Code, http.StatusPreconditionFailed)
	}
	if got := failedPrecondition.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("failed precondition Content-Encoding = %q, want empty", got)
	}
	if got := failedPrecondition.Header().Get("Content-Length"); got != "" {
		t.Fatalf("failed precondition Content-Length = %q, want empty", got)
	}

	modifiedReq := httptest.NewRequest(http.MethodGet, "/openbyte.js", nil)
	modifiedReq.Header.Set("Accept-Encoding", "gzip")
	modifiedReq.Header.Set("If-Modified-Since", get.Header().Get("Last-Modified"))
	modified := httptest.NewRecorder()
	h.ServeHTTP(modified, modifiedReq)
	if modified.Code != http.StatusNotModified {
		t.Fatalf("If-Modified-Since status = %d, want %d", modified.Code, http.StatusNotModified)
	}
}

func TestStaticAssetHandlerSkipsFontGzip(t *testing.T) {
	t.Parallel()
	payload := []byte("already-compressed-font")
	const fontName = "fonts/dm-sans-latin.woff2"
	h := newStaticAllowlistHandler(http.FS(fstest.MapFS{
		fontName: &fstest.MapFile{Data: payload},
	}))

	rec := serveStaticRequest(h, http.MethodGet, "/"+fontName, "gzip", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("font status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("font Content-Encoding = %q, want identity", got)
	}
	if got := rec.Header().Get("Vary"); strings.Contains(got, "Accept-Encoding") {
		t.Fatalf("font Vary = %q, should not vary by Accept-Encoding", got)
	}
	if got := rec.Body.Bytes(); !bytes.Equal(got, payload) {
		t.Fatal("font response body differs from source")
	}
}

func TestWebRootRangeWrites(t *testing.T) {
	const name = "fonts/dm-sans-latin.woff2"
	data := bytes.Repeat([]byte("font-data"), 8192)
	h := newStaticAllowlistHandler(http.FS(fstest.MapFS{name: {Data: data}}))
	for _, mode := range []string{"complete", "short", "error"} {
		req := httptest.NewRequest(http.MethodGet, "/"+name, nil)
		req.Header.Set("Range", "bytes=17-70000")
		rec := httptest.NewRecorder()
		want := data[17:70001]
		calls := 0
		w := assetWriter{rec, func(p []byte) (int, error) {
			calls++
			if len(p) > 32<<10 || len(p) == 0 || !bytes.HasPrefix(want, p) {
				t.Fatalf("%s: unexpected chunk of %d bytes", mode, len(p))
			}
			want = want[len(p):]
			switch mode {
			case "short":
				return len(p) - 1, nil
			case "error":
				return 0, io.ErrClosedPipe
			}
			return len(p), nil
		}}
		h.ServeHTTP(w, req)
		if rec.Code != http.StatusPartialContent || (mode == "complete" && len(want) != 0) || (mode != "complete" && calls != 1) {
			t.Errorf("%s: status=%d, writes=%d, remaining=%d", mode, rec.Code, calls, len(want))
		}
	}
}

func TestEmbeddedConditionalGzip(t *testing.T) {
	asset := newStaticAllowlistHandler(nil).embedded[homeHTML]
	load := asset.content.compressed
	calls := 0
	asset.content.compressed = func() (assetBody, error) {
		calls++
		return load()
	}
	request := func(method, encoding, header, value string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/", nil)
		req.Header.Set("Accept-Encoding", encoding)
		req.Header.Set(header, value)
		rec := httptest.NewRecorder()
		rec.Header().Set("ETag", `"live"`)
		asset.serve(rec, req, homeHTML, valueNoStore)
		if rec.Code != status || rec.Header().Get("Vary") != "Accept-Encoding" {
			t.Fatalf("%s %s: got %d %v", method, header, rec.Code, rec.Header())
		}
		return rec
	}
	request("GET", "gzip", "If-None-Match", `"old", W/"live"`, http.StatusNotModified)
	request("HEAD", "gzip", "If-Match", `"old"`, http.StatusPreconditionFailed)
	partial := request("GET", "gzip", "Range", "bytes=3-12", http.StatusPartialContent)
	if partial.Header().Get("Content-Encoding") != "" || !bytes.Equal(partial.Body.Bytes(), asset.content.identity.data[3:13]) {
		t.Fatal("byte range inherited a pending gzip load")
	}
	partial.Header().Add(headerCacheControl, "private")
	partial.Header().Add("Vary", "Origin")
	partial.Header().Add(headerContentType, "application/custom")
	partial.Header().Add("Accept-Ranges", "none")
	partial.Header().Add("Content-Range", "extra")
	if partial.Header().Get("Vary") != "Accept-Encoding" || partial.Header().Get(headerContentType) != asset.contentType ||
		partial.Header().Get("Accept-Ranges") != "bytes" || partial.Header().Get("Content-Length") != "10" ||
		partial.Header().Get("Content-Range") != "bytes 3-12/"+asset.content.identity.length {
		t.Fatalf("appending range headers corrupted another field: %v", partial.Header())
	}
	identity := request("GET", "identity", "If-Match", `"live"`, http.StatusOK)
	if identity.Header().Get("Content-Encoding") != "" || !bytes.Equal(identity.Body.Bytes(), asset.content.identity.data) {
		t.Fatal("identity request inherited a pending gzip load")
	}
	if calls != 0 {
		t.Fatalf("bodyless, range or identity responses requested gzip %d times", calls)
	}

	head := request("HEAD", "gzip", "If-Match", `"live"`, http.StatusOK)
	get := request("GET", "gzip", "If-None-Match", `"old"`, http.StatusOK)
	if calls != 2 || head.Body.Len() != 0 || !reflect.DeepEqual(head.Header(), get.Header()) ||
		get.Header().Get("Content-Encoding") != "gzip" || get.Header().Get("Content-Length") != strconv.Itoa(get.Body.Len()) ||
		!bytes.Equal(gunzipBody(t, get.Body.Bytes()), asset.content.identity.data) {
		t.Fatalf("gzip calls = %d, HEAD %v, GET %v", calls, head.Header(), get.Header())
	}

	asset.content.compressed = func() (assetBody, error) { return assetBody{}, io.ErrUnexpectedEOF }
	get.Header().Add(headerCacheControl, "private")
	if get.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatal("appending Cache-Control changed Vary")
	}
	fallback := request("GET", "gzip", "If-Match", `"live"`, http.StatusOK)
	if fallback.Header().Get("Content-Encoding") != "" || !bytes.Equal(fallback.Body.Bytes(), asset.content.identity.data) {
		t.Fatal("compression failure did not fall back to identity")
	}
}

type assetWriter struct {
	http.ResponseWriter
	write func([]byte) (int, error)
}

func (w assetWriter) Write(p []byte) (int, error) { return w.write(p) }

func TestEmbeddedConditionalWrites(t *testing.T) {
	const name = "openbyte.js"
	asset := newStaticAllowlistHandler(nil).embedded[name]
	compressed, err := asset.content.compressed()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"gzip", "identity", "fallback"} {
		t.Run(mode, func(t *testing.T) {
			a := asset
			req := httptest.NewRequest(http.MethodGet, "/"+name, nil)
			req.Header.Set("If-None-Match", `"old"`)
			want := a.content.identity.data
			if mode != "identity" {
				req.Header.Set("Accept-Encoding", "gzip")
			}
			if mode == "gzip" {
				want = compressed.data
			} else if mode == "fallback" {
				a.content.compressed = func() (assetBody, error) { return assetBody{}, io.ErrUnexpectedEOF }
			}
			rec := httptest.NewRecorder()
			rec.Header().Set("ETag", `"live"`)
			w := assetWriter{rec, func(p []byte) (int, error) {
				if len(p) == 0 || len(p) > 32<<10 || len(p) > len(want) || &p[0] != &want[0] {
					t.Fatal("expected a direct write from the selected representation")
				}
				want = want[len(p):]
				return len(p), nil
			}}
			a.serve(w, req, name, immutableCache)
			if rec.Code != http.StatusOK || len(want) != 0 || (rec.Header().Get("Content-Encoding") == "gzip") != (mode == "gzip") {
				t.Fatalf("status=%d, remaining=%d, headers=%v", rec.Code, len(want), rec.Header())
			}
		})
	}
}

func TestEmbeddedRangeWrites(t *testing.T) {
	h := newStaticAllowlistHandler(nil)
	const name = "themes/nebelwald.webp"
	data := h.embedded[name].content.identity.data
	req := httptest.NewRequest(http.MethodGet, embeddedRelease().url(name), nil)
	req.Header.Set("Range", "bytes=17-70000")
	req.Header.Set("Accept-Encoding", "gzip")
	for _, stop := range []bool{false, true} {
		rec := httptest.NewRecorder()
		pos := 17
		w := assetWriter{rec, func(p []byte) (int, error) {
			if len(p) == 0 || len(p) > 32<<10 || cap(p) != len(p) || pos+len(p) > 70001 || &p[0] != &data[pos] {
				t.Fatalf("expected direct range write at %d, length %d", pos, len(p))
			}
			if stop {
				if pos != 17 {
					t.Fatal("continued after write error")
				}
				pos++
				return 1, io.ErrClosedPipe
			}
			pos += len(p)
			return len(p), nil
		}}
		h.ServeHTTP(w, req)
		if rec.Code != http.StatusPartialContent || rec.Header().Get("Content-Encoding") != "" ||
			(stop && pos != 18) || (!stop && pos != 70001) {
			t.Fatalf("stop=%t, position=%d, status=%d, headers=%v", stop, pos, rec.Code, rec.Header())
		}
	}
}

func TestEmbeddedMultipartRange(t *testing.T) {
	h := newStaticAllowlistHandler(nil)
	data := h.embedded["openbyte.js"].content.identity.data
	rec := serveStaticRequest(h, http.MethodGet, "/openbyte.js", "gzip", "bytes=10-20,1-7")
	kind, params, err := mime.ParseMediaType(rec.Header().Get("Content-Type"))
	if err != nil || kind != "multipart/byteranges" || rec.Code != http.StatusPartialContent || rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("multipart status=%d headers=%v err=%v", rec.Code, rec.Header(), err)
	}
	parts := multipart.NewReader(rec.Body, params["boundary"])
	for _, want := range [][]byte{data[10:21], data[1:8]} {
		part, err := parts.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		if got := part.Header.Get(headerContentType); got != h.embedded["openbyte.js"].contentType {
			t.Fatalf("unexpected range part type %q", got)
		}
		if got, err := io.ReadAll(part); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("part = %q, want %q, err=%v", got, want, err)
		}
	}
	if _, err := parts.NextPart(); err != io.EOF {
		t.Fatalf("expected end of ranges, got %v", err)
	}
}

func TestEmbeddedResponsesMatchServeContent(t *testing.T) {
	// Compare files whose bytes are identical in both modes, including
	// byte ranges that the filesystem handler delegates to ServeContent.
	embedded := newStaticAllowlistHandler(nil)
	files := newStaticAllowlistHandler(http.FS(web.Assets))
	for _, path := range []string{"/openbyte.js", "/fonts/dm-sans-latin.woff2"} {
		const date = "Sun, 06 Nov 1994 08:49:37 GMT"
		for _, tc := range []struct {
			method, encoding, header, value string
			preset                          http.Header
		}{
			{"GET", "gzip, br", "", "", nil},
			{"HEAD", "gzip", "", "", nil},
			{"GET", "gzip;q=0, *;q=1", "", "", nil},
			{"GET", "gzip", "If-Modified-Since", date, nil},
			{"HEAD", "identity", "If-Unmodified-Since", date, nil},
			{"GET", "gzip", "If-Match", "*", nil},
			{"GET", "gzip", "If-Match", `"absent"`, nil},
			{"HEAD", "gzip", "If-Match", `"absent", *`, nil},
			{"GET", "gzip", "If-Match", `"absent"`, http.Header{"Content-Type": {"text/plain"}, "Content-Length": {"42"}}},
			{"GET", "gzip", "If-None-Match", `"old"`, nil},
			{"GET", "gzip", "If-None-Match", "*", nil},
			{"HEAD", "gzip", "If-None-Match", "*", http.Header{"Last-Modified": {date}, "Content-Length": {"42"}}},
			{"GET", "gzip", "If-None-Match", "*", http.Header{"Etag": {`"live"`}, "Last-Modified": {date}, "Content-Encoding": {"custom"}}},
			{"GET", "gzip", "If-None-Match", `"old", *`, nil},
			{"GET", "gzip", "If-None-Match", `W/"live"`, http.Header{"Etag": {`"live"`}}},
			{"GET", "gzip", "If-None-Match", `"old"`, http.Header{"Etag": {`"live"`}, "Vary": {"Origin"}}},
			{"GET", "gzip", "If-None-Match", `"old", W/"older"`, http.Header{"Etag": {`W/"live"`}}},
			{"HEAD", "gzip", "If-Match", `"old", "live"`, http.Header{"Etag": {`"live"`}}},
			{"GET", "gzip", "If-Modified-Since", date, http.Header{"Content-Type": nil}},
			{"HEAD", "identity", "If-Match", "*", http.Header{"Content-Encoding": {"custom"}}},
			{"GET", "gzip", "Range", "bytes=10-20", nil},
			{"HEAD", "gzip", "Range", "bytes=10-20", nil},
			{"GET", "gzip", "Range", "bytes=0000-0000", nil},
			{"GET", "gzip", "Range", "bytes=0-", http.Header{"Content-Length": {"42"}, "Content-Encoding": {"custom"}}},
			{"GET", "gzip", "Range", "bytes=-1", nil},
			{"GET", "gzip", "Range", "bytes=-0", nil},
			{"GET", "gzip", "Range", "bytes=17-65535", http.Header{"Content-Type": nil, "Vary": {"Origin"}}},
			{"HEAD", "gzip", "Range", "bytes=-65536", nil},
			{"GET", "identity", "Range", "bytes=-9223372036854775807", nil},
			{"GET", "gzip", "Range", "bytes=0-9223372036854775807", nil},
			{"GET", "gzip", "Range", "bytes=0-9223372036854775808", nil},
			{"GET", "gzip", "Range", "bytes=-9223372036854775808", nil},
			{"GET", "gzip", "Range", "bytes= 3 - 10 ", nil},
			{"GET", "gzip", "Range", "bytes=10-3", nil},
			{"GET", "gzip", "If-Range", `"absent"`, nil},
			{"GET", "gzip", "If-Range", `"live"`, http.Header{"Etag": {`"live"`}}},
			{"GET", "gzip", "Range", "bytes=10-20", http.Header{"Content-Type": nil}},
			{"GET", "gzip", "Range", "bytes=10-20", http.Header{"Content-Type": {"application/custom"}, "Vary": {"Origin"}}},
			{"GET", "gzip", "Range", "bytes=10-20,9999999-", nil},
			{"GET", "gzip", "Range", "bytes=123-", nil},
			{"GET", "gzip", "Range", "bytes=-5000", nil},
			{"GET", "gzip", "Range", "bytes=9999999-", nil},
		} {
			req := httptest.NewRequest(tc.method, path, nil)
			req.Header.Set("Accept-Encoding", tc.encoding)
			if tc.header != "" {
				req.Header.Set(tc.header, tc.value)
			}
			compare := func() {
				t.Helper()
				got, want := httptest.NewRecorder(), httptest.NewRecorder()
				for key, values := range tc.preset {
					got.Header()[key], want.Header()[key] = values, values
				}
				embedded.ServeHTTP(got, req)
				files.ServeHTTP(want, req)
				if got.Code != want.Code || !reflect.DeepEqual(got.Header(), want.Header()) || !bytes.Equal(got.Body.Bytes(), want.Body.Bytes()) {
					t.Errorf("%s %+v range %q got %d %v (%d bytes), want %d %v (%d bytes)", path, tc, req.Header.Get("Range"),
						got.Code, got.Header(), got.Body.Len(), want.Code, want.Header(), want.Body.Len())
				}
			}
			compare()
			if strings.HasPrefix(tc.header, "If-") {
				req.Header.Set("Range", "bytes=1-7")
				compare()
			}
		}
	}
}

// Classic has no branding overrides. Exercise gzip with a published stylesheet.
func routerWithScenicCSS(t testing.TB) *Router {
	t.Helper()
	r := NewRouter(nil, nil)
	theme, err := r.themes.render(r.themes.presets[nebelwaldPreset], r.themes.defaults.logos)
	if err != nil {
		t.Fatal(err)
	}
	r.themes.active.Store(theme)
	return r
}

func TestCachedAssetHeaders(t *testing.T) {
	h := routerWithScenicCSS(t).SetupRoutes()
	for _, path := range []string{"/", brandingCSSPath, embeddedRelease().url("site.css"), "/openbyte.js"} {
		t.Run(path, func(t *testing.T) {
			get := serveStaticRequest(h, "GET", path, "gzip, deflate, br, zstd", "")
			length := strconv.Itoa(get.Body.Len())
			fields := get.Header()
			if fields.Get("Content-Encoding") != "gzip" || fields.Get("Content-Length") != length {
				t.Fatalf("incorrect compressed response: %v", fields)
			}
			// Middleware can append to any field or change a value in place.
			// Neither operation should affect another field or another request.
			want := fields.Clone()
			keys := []string{headerContentType, "Content-Length", headerCacheControl, "Accept-Ranges", "Content-Encoding", "Vary"}
			for _, key := range keys {
				fields.Add(key, "extra")
			}
			for _, key := range keys {
				if got := fields.Values(key); !reflect.DeepEqual(got, append(want.Values(key), "extra")) {
					t.Fatalf("appending headers corrupted %s: %v", key, got)
				}
				fields.Values(key)[0] = "changed"
			}
			head := serveStaticRequest(h, "HEAD", path, "gzip", "")
			if head.Body.Len() != 0 {
				t.Fatal("HEAD returned a body")
			}
			for _, key := range keys {
				if got := head.Header().Values(key); !reflect.DeepEqual(got, want.Values(key)) {
					t.Fatalf("HEAD %s = %v, want %v", key, got, want.Values(key))
				}
			}

			req := httptest.NewRequest("GET", path, nil)
			req.Header.Add("Accept-Encoding", "gzip, deflate")
			req.Header.Add("Accept-Encoding", "gzip;q=0")
			rec := httptest.NewRecorder()
			rec.Header().Set("Vary", "Origin")
			h.ServeHTTP(rec, req)
			if got := rec.Header().Values("Vary"); !reflect.DeepEqual(got, []string{"Origin", "Accept-Encoding"}) {
				t.Fatalf("Vary = %v", got)
			}
			if rec.Header().Get("Content-Encoding") != "" || rec.Header().Get("Content-Length") != strconv.Itoa(rec.Body.Len()) ||
				!bytes.Equal(rec.Body.Bytes(), gunzipBody(t, get.Body.Bytes())) {
				t.Fatal("explicit gzip refusal did not select the identity representation")
			}
		})
	}
}

func TestWebRootConditionalGzip(t *testing.T) {
	const name = "openbyte.js"
	mod := time.Unix(1_700_000_000, 900_000_000)
	date := mod.UTC().Format(http.TimeFormat)
	older := mod.Add(-time.Second).UTC().Format(http.TimeFormat)
	data := []byte("const test = 1;")
	for _, tc := range []struct {
		name    string
		modTime time.Time
		headers http.Header
		status  int
	}{
		{"same second", mod, http.Header{"If-Modified-Since": {date}}, 304},
		{"older format", mod, http.Header{"If-Modified-Since": {mod.UTC().Format(time.ANSIC)}}, 304},
		{"changed", mod, http.Header{"If-Unmodified-Since": {older}}, 412},
		{"both dates fail", mod, http.Header{"If-Unmodified-Since": {older}, "If-Modified-Since": {date}}, 412},
		{"tag fails first", mod, http.Header{"If-Match": {`"old"`}, "If-Modified-Since": {date}}, 412},
		{"date fails first", mod, http.Header{"If-Unmodified-Since": {older}, "If-None-Match": {"*"}}, 412},
		{"exists", mod, http.Header{"If-None-Match": {"*"}}, 304},
		{"missing tag", mod, http.Header{"If-Match": {`"old"`}}, 412},
		{"stale", mod, http.Header{"If-Modified-Since": {older}}, 200},
		{"invalid", mod, http.Header{"If-Modified-Since": {"invalid"}}, 200},
		{"unknown", time.Time{}, http.Header{"If-Modified-Since": {time.Time{}.Format(http.TimeFormat)}}, 200},
		{"epoch", time.Unix(0, 0), http.Header{"If-Modified-Since": {time.Unix(0, 0).UTC().Format(http.TimeFormat)}}, 200},
		{"tag overrides date", mod, http.Header{"If-None-Match": {`"old"`}, "If-Modified-Since": {date}}, 200},
		{"match overrides date", mod, http.Header{"If-Match": {"*"}, "If-Unmodified-Since": {older}}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newStaticAllowlistHandler(http.FS(fstest.MapFS{
				name: &fstest.MapFile{Data: data, ModTime: tc.modTime},
			}))
			req := httptest.NewRequest(http.MethodGet, "/"+name, nil)
			req.Header = tc.headers
			req.Header.Set("Accept-Encoding", "gzip")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.status || rec.Header().Get("Vary") != "Accept-Encoding" {
				t.Fatalf("got %d %v", rec.Code, rec.Header())
			}
			if tc.status != http.StatusOK {
				if h.webFiles[name].gzip.Load() != nil || rec.Body.Len() != 0 || rec.Header().Get("Content-Encoding") != "" {
					t.Fatal("bodyless response prepared gzip data")
				}
			} else if rec.Header().Get("Content-Encoding") != "gzip" || !bytes.Equal(gunzipBody(t, rec.Body.Bytes()), data) {
				t.Fatal("expected the current gzip representation")
			}

			// A range selects identity, but the same preconditions still win.
			req.Header.Set("Range", "bytes=1-3")
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				req.Method = method
				want, got := httptest.NewRecorder(), httptest.NewRecorder()
				for _, w := range []*httptest.ResponseRecorder{want, got} {
					w.Header().Set("Content-Type", "text/javascript")
					w.Header().Set("Content-Length", "42")
					if method == http.MethodHead {
						w.Header().Set("ETag", `"live"`)
					}
				}
				want.Header().Add("Vary", "Accept-Encoding")
				http.ServeContent(want, req, name, tc.modTime, bytes.NewReader(data))
				h.ServeHTTP(got, req)
				if got.Code != want.Code || !bytes.Equal(got.Body.Bytes(), want.Body.Bytes()) || !reflect.DeepEqual(got.Header(), want.Header()) {
					t.Errorf("%s range got %d %v, want %d %v", method, got.Code, got.Header(), want.Code, want.Header())
				}
			}
		})
	}
}

func TestAssetTagPreconditions(t *testing.T) {
	const name = "openbyte.js"
	data := []byte("const test = 1;")
	embedded := newStaticAllowlistHandler(nil)
	for _, tc := range []struct {
		tag, match, none string
	}{
		{`"live"`, `"old"`, "*"},
		{`"live"`, `"live"`, `W/"live"`},
		{`W/"live"`, "", `"live"`},
		{`"a,b"`, "", `"a,b"`},
		{`""`, "", `W/""`},
		{`W/"live"`, `"live"`, ""},
		{`"live"`, `"old", "other"`, ""},
	} {
		h := newStaticAllowlistHandler(http.FS(fstest.MapFS{name: &fstest.MapFile{Data: data}}))
		req := httptest.NewRequest("GET", "/"+name, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		req.Header.Set("If-Match", tc.match)
		req.Header.Set("If-None-Match", tc.none)
		recorder := func() *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			rec.Header().Set("ETag", tc.tag)
			rec.Header().Set("Last-Modified", "previous")
			rec.Header().Set("Content-Length", "42")
			return rec
		}
		want := recorder()
		want.Header().Add("Vary", "Accept-Encoding")
		http.ServeContent(want, req, name, time.Time{}, bytes.NewReader(data))
		for _, handler := range []*staticAssetHandler{embedded, h} {
			got := recorder()
			handler.ServeHTTP(got, req)
			if got.Code != want.Code || got.Body.Len() != 0 || !reflect.DeepEqual(got.Header(), want.Header()) {
				t.Fatalf("%+v: got %d %v, want %d %v", tc, got.Code, got.Header(), want.Code, want.Header())
			}
		}
		if h.webFiles[name].gzip.Load() != nil {
			t.Fatalf("%+v: prepared gzip data for a bodyless request", tc)
		}
	}
}

func TestWebRootValidatorHeaders(t *testing.T) {
	const name = "openbyte.js"
	mod := time.Unix(1_700_000_000, 900_000_000)
	data := []byte("const test = 1;")
	h := newStaticAllowlistHandler(http.FS(fstest.MapFS{name: &fstest.MapFile{Data: data, ModTime: mod}}))
	gzipBody := serveStaticRequest(h, "GET", "/"+name, "gzip", "").Body.Bytes()
	for _, tc := range []struct {
		header, value, etag string
	}{
		{"If-Modified-Since", mod.UTC().Format(http.TimeFormat), ""},
		{"If-Modified-Since", mod.Add(time.Hour).UTC().Format(http.TimeFormat), `"current"`},
		{"If-Unmodified-Since", mod.Add(-time.Hour).UTC().Format(http.TimeFormat), `"current"`},
		{"If-None-Match", `"old", W/"current"`, `"current"`},
		{"If-None-Match", `"current"`, `W/"current"`},
		{"If-None-Match", `"old", *`, `"current"`},
		{"If-None-Match", `"old"`, `W/"current"`},
		{"If-None-Match", `"bad tag"`, `"bad tag"`},
		{"If-None-Match", `"one","two"`, `"one","two"`},
		{"If-Match", `W/"current"`, `W/"current"`},
		{"If-Match", `"current"`, `"current"`},
	} {
		req := httptest.NewRequest("GET", "/"+name, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		req.Header.Set(tc.header, tc.value)
		want, got := httptest.NewRecorder(), httptest.NewRecorder()
		for _, rec := range []*httptest.ResponseRecorder{want, got} {
			if tc.etag != "" {
				rec.Header().Set("ETag", tc.etag)
			}
			rec.Header().Set("Content-Length", "42")
			rec.Header().Set("Last-Modified", "previous")
		}
		want.Header().Add("Vary", "Accept-Encoding")
		http.ServeContent(&staticGzipResponseWriter{want}, req, name, mod, bytes.NewReader(gzipBody))
		h.ServeHTTP(got, req)
		if got.Code != want.Code || !bytes.Equal(got.Body.Bytes(), want.Body.Bytes()) || !reflect.DeepEqual(got.Header(), want.Header()) {
			t.Fatalf("%v returned %d %v, want %d %v", tc, got.Code, got.Header(), want.Code, want.Header())
		}
	}
}

func TestWebRootGzipHeaders(t *testing.T) {
	const name = "openbyte.js"
	file := &fstest.MapFile{Data: []byte("const test = 1;")}
	h := newStaticAllowlistHandler(http.FS(fstest.MapFS{name: file}))
	for _, mod := range []time.Time{time.Unix(1_700_000_000, 900_000_000), {}, time.Unix(0, 0)} {
		file.ModTime = mod
		get := serveStaticRequest(h, "GET", "/"+name, "gzip", "")
		if !bytes.Equal(gunzipBody(t, get.Body.Bytes()), file.Data) {
			t.Fatal("wrong gzip representation")
		}
		for _, prior := range []http.Header{
			{"Vary": {"Origin"}, "Content-Length": {"42"}},
			{"Content-Type": nil},
			{"Content-Type": {"text/plain"}, "Content-Encoding": {"custom"}},
		} {
			req := httptest.NewRequest("HEAD", "/"+name, nil)
			req.Header.Set("Accept-Encoding", "gzip")
			want, got := httptest.NewRecorder(), httptest.NewRecorder()
			maps.Copy(want.Header(), prior.Clone())
			maps.Copy(got.Header(), prior.Clone())
			want.Header().Add("Vary", "Accept-Encoding")
			http.ServeContent(&staticGzipResponseWriter{want}, req, name, mod, bytes.NewReader(get.Body.Bytes()))
			h.ServeHTTP(got, req)
			if got.Code != want.Code || got.Body.Len() != 0 || !reflect.DeepEqual(got.Header(), want.Header()) {
				t.Fatalf("HEAD at %v returned %d %v, want %d %v", mod, got.Code, got.Header(), want.Code, want.Header())
			}
		}
	}
}

func TestWebRootHeaderGrowth(t *testing.T) {
	const name = "openbyte.js"
	mod := time.Unix(1_700_000_000, 0).UTC()
	h := newStaticAllowlistHandler(http.FS(fstest.MapFS{
		name: &fstest.MapFile{Data: []byte("const test = 1;"), ModTime: mod},
	}))
	for _, status := range []int{http.StatusOK, http.StatusNotModified, http.StatusPreconditionFailed} {
		req := httptest.NewRequest("GET", "/"+name, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		switch status {
		case http.StatusNotModified:
			req.Header.Set("If-Modified-Since", mod.Format(http.TimeFormat))
		case http.StatusPreconditionFailed:
			req.Header.Set("If-Match", `"old"`)
		}
		spare := []string{"Origin", ""}[:1]
		for _, prior := range [][]string{nil, {"Origin"}, make([]string, 0, 1), {"Origin", "Accept-Language"}, spare} {
			rec := httptest.NewRecorder()
			wantVary := append(slices.Clone(prior), "Accept-Encoding")
			rec.Header()["Vary"] = prior
			h.ServeHTTP(rec, req)
			got := rec.Header()
			if rec.Code != status || !slices.Equal(got["Vary"], wantVary) || got.Get("Last-Modified") != mod.Format(http.TimeFormat) {
				t.Fatalf("expected %d with Vary %v, got %d %v", status, wantVary, rec.Code, got)
			}
			want := got.Clone()
			for key := range want {
				got.Add(key, "extra")
				want.Add(key, "extra")
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("growing headers on %d corrupted a neighboring field: got %v, want %v", status, got, want)
			}
		}
	}
}

func TestStaticGzipCopyLimits(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &staticGzipResponseWriter{rec}
	src := bytes.NewReader([]byte("abcdef"))
	for _, want := range []string{"ab", "cdef"} {
		rec.Body.Reset()
		limit := &io.LimitedReader{R: src, N: int64(len(want))}
		n, err := io.Copy(w, limit)
		if err != nil || n != int64(len(want)) || limit.N != 0 || rec.Body.String() != want {
			t.Fatalf("copy %q: wrote %q, n=%d remaining=%d err=%v", want, rec.Body.String(), n, limit.N, err)
		}
	}
}

func TestWebRootGzipRefreshDoesNotBlockHits(t *testing.T) {
	h := newStaticAllowlistHandler(http.FS(web.Assets))
	ready := make(map[string]*httptest.ResponseRecorder)
	for _, path := range []string{"/base.css", "/openbyte.js"} {
		ready[path] = serveStaticRequest(h, http.MethodGet, path, "gzip", "")
	}
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		_, err := h.webFiles["openbyte.js"].loadGzip(reader, 1, time.Time{})
		done <- err
	}()
	defer func() {
		writer.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	// The first byte is consumed, but compression still waits for EOF.
	if _, err := writer.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	// Requests that opened the previous version can still use its bytes.
	for path, want := range ready {
		hit := make(chan *httptest.ResponseRecorder, 1)
		go func() { hit <- serveStaticRequest(h, http.MethodGet, path, "gzip", "") }()
		select {
		case rec := <-hit:
			if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" || !bytes.Equal(rec.Body.Bytes(), want.Body.Bytes()) {
				t.Fatalf("cached %s changed during refresh", path)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("cache hit for %s waited for compression", path)
		}
	}
}

func TestConcurrentEmbeddedGzip(t *testing.T) {
	h := newStaticAllowlistHandler(nil)
	// Each file starts cold. Overlap first requests for different files
	// with duplicate requests waiting for the same representation.
	type response struct {
		name string
		rec  *httptest.ResponseRecorder
	}
	responses := make(chan response, 2*len(h.embedded))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for name, asset := range h.embedded {
		if asset.content.compressed == nil {
			continue
		}
		for range 2 {
			wg.Go(func() {
				<-start
				responses <- response{name, serveStaticRequest(h, http.MethodGet, "/"+name, "gzip", "")}
			})
		}
	}
	close(start)
	wg.Wait()
	close(responses)
	for res := range responses {
		if res.rec.Code != http.StatusOK || res.rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("missing gzip response for %s: %d", res.name, res.rec.Code)
		}
		if !bytes.Equal(gunzipBody(t, res.rec.Body.Bytes()), h.embedded[res.name].content.identity.data) {
			t.Fatalf("wrong compressed content for %s", res.name)
		}
	}
}

func TestGzipCacheOwnsCompressedBytes(t *testing.T) {
	// Keep older responses alive across cache replacements, including
	// a file whose compressed form is too large for the pooled buffer.
	large := make([]byte, 96<<10)
	_, _ = rand.NewChaCha8([32]byte{}).Read(large)
	inputs := [][]byte{[]byte("first"), large, []byte("last")}
	var asset webRootAsset
	var files, embedded [][]byte
	for i, data := range inputs {
		version := time.Unix(int64(i), 0)
		body, err := newCachedContent(data, true).compressed()
		if err != nil {
			t.Fatal(err)
		}
		embedded = append(embedded, body.data)

		broken := io.MultiReader(bytes.NewReader(data), iotest.ErrReader(io.ErrUnexpectedEOF))
		prior := asset.gzip.Load()
		if got, err := asset.loadGzip(broken, int64(len(data)), version); err != io.ErrUnexpectedEOF || got != nil || asset.gzip.Load() != prior {
			t.Fatalf("partial read must preserve the previous version, err = %v", err)
		}
		got, err := asset.loadGzip(bytes.NewReader(data), int64(len(data)), version)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, got.data)
	}
	for i, want := range inputs {
		if !bytes.Equal(gunzipBody(t, files[i]), want) || !bytes.Equal(gunzipBody(t, embedded[i]), want) {
			t.Fatalf("compressed response %d changed after reuse", i)
		}
	}
}

func TestStaticAssetHandlerRefreshesWebRootGzip(t *testing.T) {
	t.Parallel()
	webRoot := t.TempDir()
	assetPath := filepath.Join(webRoot, "openbyte.js")
	first := []byte("first static asset version")
	second := bytes.Repeat([]byte("x"), len(first))
	third := []byte("third static asset version with a different size")
	if err := os.WriteFile(assetPath, first, 0o644); err != nil {
		t.Fatalf("write first asset: %v", err)
	}

	h := newStaticAllowlistHandler(http.Dir(webRoot))
	firstRec := serveStaticRequest(h, http.MethodGet, "/openbyte.js", "gzip", "")
	if got := gunzipBody(t, firstRec.Body.Bytes()); !bytes.Equal(got, first) {
		t.Fatal("first WEB_ROOT response differs from source")
	}

	if err := os.WriteFile(assetPath, second, 0o644); err != nil {
		t.Fatalf("write second asset: %v", err)
	}
	newModTime := time.Now().Add(time.Second)
	if err := os.Chtimes(assetPath, newModTime, newModTime); err != nil {
		t.Fatalf("update asset modtime: %v", err)
	}
	secondRec := serveStaticRequest(h, http.MethodGet, "/openbyte.js", "gzip", "")
	if got := gunzipBody(t, secondRec.Body.Bytes()); !bytes.Equal(got, second) {
		t.Fatal("updated WEB_ROOT response was not recompressed")
	}
	if err := os.WriteFile(assetPath, third, 0o644); err != nil {
		t.Fatalf("write third asset: %v", err)
	}
	if err := os.Chtimes(assetPath, newModTime, newModTime); err != nil {
		t.Fatalf("preserve asset modtime: %v", err)
	}
	thirdRec := serveStaticRequest(h, http.MethodGet, "/openbyte.js", "gzip", "")
	if got := gunzipBody(t, thirdRec.Body.Bytes()); !bytes.Equal(got, third) {
		t.Fatal("resized WEB_ROOT response was not recompressed")
	}
	for _, rec := range []*httptest.ResponseRecorder{firstRec, secondRec, thirdRec} {
		if rec.Header().Get("Content-Length") != strconv.Itoa(rec.Body.Len()) {
			t.Fatalf("gzip length differs from body length %d", rec.Body.Len())
		}
	}
	if thirdRec.Header().Get("Last-Modified") != newModTime.UTC().Format(http.TimeFormat) {
		t.Fatal("stale modification time after WEB_ROOT update")
	}

	got := h.webFiles["openbyte.js"].gzip.Load()
	if got == nil || got.size != int64(len(third)) || !got.modTime.Equal(newModTime) || !bytes.Equal(got.data, thirdRec.Body.Bytes()) {
		t.Fatal("cache does not hold the current file version")
	}
	if err := os.Remove(assetPath); err != nil {
		t.Fatal(err)
	}
	if rec := serveStaticRequest(h, http.MethodGet, "/openbyte.js", "gzip", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("removed WEB_ROOT file returned %d, want 404", rec.Code)
	}
}

func serveStaticRequest(h http.Handler, method, target, acceptEncoding, byteRange string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if acceptEncoding != "" {
		req.Header.Set("Accept-Encoding", acceptEncoding)
	}
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func gunzipBody(t *testing.T, body []byte) []byte {
	t.Helper()
	reader, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("open gzip response: %v", err)
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read gzip response: %v", err)
	}
	return data
}
