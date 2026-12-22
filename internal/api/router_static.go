package api

import (
	"bytes"
	"compress/gzip"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"weak"
)

const immutableCache = "public, max-age=31536000, immutable"

// Only paths prepared from localized, allowlisted names reach the native open.
type webRootPath string

type webRootAsset struct {
	localPath webRootPath
	date      webRootDate
	gzipMu    sync.Mutex
	gzip      atomic.Pointer[gzipFileVersion]
}

// Publish immutable bytes and their metadata together after compression succeeds.
type gzipFileVersion struct {
	size                 int64
	modTime              time.Time
	data                 []byte
	length, lastModified string
}

// Cache the decimal length with the bytes of each representation. A request
// must use the length of the selected body, including on HEAD.
type assetBody struct {
	data         []byte
	length       string
	gzipped      bool
	varyEncoding bool
}

func newAssetBody(data []byte) assetBody {
	return assetBody{data: data, length: strconv.Itoa(len(data))}
}

// appendAssetHeader appends in place if the middleware field has room.
// Otherwise it returns the prior values and the total slots to reserve
// in the response's shared allocation. A count of zero means we're done.
func appendAssetHeader(h http.Header, name string, values ...string) ([]string, int) {
	prior := h[name]
	if len(prior) > 0 && cap(prior)-len(prior) >= len(values) {
		h[name] = append(prior, values...)
		return nil, 0
	}
	return prior, len(prior) + len(values)
}

// Group new values in one response-local array. Cap each slice so a later
// Header.Add cannot overwrite a neighboring field.
func (body assetBody) setHeaders(h http.Header, contentType, cacheControl string, ranges bool, links ...string) {
	n := 2 // Content-Type and Content-Length
	if cacheControl != "" {
		n++
	}
	if ranges {
		n++
	}
	if body.gzipped {
		n++
	}
	var priorVary, priorLinks []string
	var varyCount, linkCount int
	if body.varyEncoding {
		priorVary, varyCount = appendAssetHeader(h, "Vary", "Accept-Encoding")
	}
	if len(links) > 0 {
		priorLinks, linkCount = appendAssetHeader(h, "Link", links...)
	}
	fields := make([]string, n+linkCount+varyCount)
	if linkCount > 0 {
		i := copy(fields, priorLinks)
		copy(fields[i:], links)
		h["Link"] = fields[:linkCount:linkCount]
		fields = fields[linkCount:]
	}
	set := func(key, value string) {
		fields[0] = value
		h[key] = fields[:1:1]
		fields = fields[1:]
	}
	set(headerContentType, contentType)
	set("Content-Length", body.length)
	if cacheControl != "" {
		set(headerCacheControl, cacheControl)
	}
	if ranges {
		set("Accept-Ranges", "bytes")
	}
	if body.gzipped {
		set("Content-Encoding", "gzip")
	}
	if varyCount > 0 {
		copy(fields, priorVary)
		fields[len(priorVary)] = "Accept-Encoding"
		h["Vary"] = fields
	}
}

type cachedContent struct {
	identity   assetBody
	compressed func() (assetBody, error)
}

func newCachedContent(data []byte, compressible bool) cachedContent {
	c := cachedContent{identity: newAssetBody(data)}
	if compressible {
		c.compressed = sync.OnceValues(func() (assetBody, error) {
			z, err := gzipBytes(data)
			body := newAssetBody(z)
			body.gzipped = true
			body.varyEncoding = true
			return body, err
		})
	}
	return c
}

func (c cachedContent) selectBody(h http.Header, ranged bool) assetBody {
	if c.compressed != nil && !ranged && requestAcceptsGzip(h) {
		if body, err := c.compressed(); err == nil {
			return body
		}
	}
	// Even an identity response must vary when a compressed version exists.
	identity := c.identity
	identity.varyEncoding = c.compressed != nil
	return identity
}

type embeddedAsset struct {
	content     cachedContent
	revision    string
	contentType string
}

func newEmbeddedAsset(name string, data []byte, revision string) embeddedAsset {
	return embeddedAsset{
		content:     newCachedContent(data, compressibleAsset(name)),
		revision:    revision,
		contentType: mime.TypeByExtension(path.Ext(name)),
	}
}

// Cache one immutable date string per WEB_ROOT file at HTTP precision.
// Never hold the lock during file or response I/O.
type webRootDate struct {
	mu     sync.Mutex
	second int64
	text   string
}

type staticAssetHandler struct {
	embedded map[string]embeddedAsset

	// Only development files can change under a running server.
	webFS    http.FileSystem
	webFiles map[string]*webRootAsset
}

// A request owns the same open file from the metadata check through the
// last read. A cache hit or a validator may avoid reading it altogether.
type webRootFile struct {
	local   webRootFD
	file    http.File
	size    int64
	modTime time.Time
}

func (a *webRootAsset) open(root http.FileSystem, name string) (webRootFile, error) {
	if a.localPath != "" {
		return openLocalWebRoot(a.localPath)
	}
	return statWebRootFile(root.Open(name))
}

func statWebRootFile(file http.File, err error) (webRootFile, error) {
	if err != nil {
		return webRootFile{}, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return webRootFile{}, err
	}
	return webRootFile{file: file, size: info.Size(), modTime: info.ModTime()}, nil
}

func newStaticAllowlistHandler(webFS http.FileSystem) *staticAssetHandler {
	release := embeddedRelease()
	if webFS != nil {
		// Freeze the allowlist at setup. No request path can add an entry.
		files := make([]webRootAsset, len(release.files))
		allowed := make(map[string]*webRootAsset, len(files))
		var localPath func(string) webRootPath
		if dir, ok := webFS.(http.Dir); ok {
			localPath = webRootPaths(string(dir))
		}
		for name := range release.files {
			asset := &files[len(allowed)]
			if localPath != nil {
				// Only embedded names reach the filesystem. Cache the path
				// and keep opening and statting the file on each request.
				local, err := filepath.Localize(name)
				if err != nil {
					continue
				}
				asset.localPath = localPath(local)
				if asset.localPath == "" {
					continue
				}
			}
			allowed[name] = asset
		}
		return &staticAssetHandler{webFS: webFS, webFiles: allowed}
	}
	assets := make(map[string]embeddedAsset, len(release.files))
	for name, data := range release.files {
		assets[name] = newEmbeddedAsset(name, data, release.revisions[name])
	}
	return &staticAssetHandler{embedded: assets}
}

// Literal file routes avoid ServeMux's second lookup for a trailing slash.
// Only public assets with revisions get routes. HTML has separate page policies.
func (h *staticAssetHandler) registerAssetRoutes(mux *http.ServeMux) {
	for name := range embeddedRelease().revisions {
		file := (&url.URL{Path: name}).EscapedPath()
		mux.HandleFunc("GET /"+file, func(w http.ResponseWriter, r *http.Request) {
			h.serveAsset(w, r, name)
		})
		asset, ok := h.embedded[name]
		if !ok {
			// WEB_ROOT serves only unversioned paths.
			continue
		}
		mux.HandleFunc("GET /assets/"+asset.revision+"/"+file, func(w http.ResponseWriter, r *http.Request) {
			asset.serve(w, r, name, immutableCache)
		})
		// Keep older tabs working after a rollout without caching new bytes
		// under an old URL. Escaped path aliases still need normal cleaning.
		mux.HandleFunc("GET /assets/{revision}/"+file, func(w http.ResponseWriter, r *http.Request) {
			if !validRevision(r.PathValue("revision")) {
				h.ServeHTTP(w, r)
				return
			}
			asset.serve(w, r, name, valueNoStore)
		})
	}
}

func (h *staticAssetHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	name := staticPageName(path.Clean(strings.TrimPrefix(r.URL.Path, "/")))
	h.serveAsset(w, r, name)
}

// serveAsset accepts a resolved filename so routes can serve a fixed page
// without changing the request URL or copying the request and its headers.
func (h *staticAssetHandler) serveAsset(w http.ResponseWriter, r *http.Request, name string) {
	// Embedded assets already form the allowlist. Resolve the cache policy
	// before writing headers so the response can allocate their values together.
	if asset, ok := h.embedded[name]; ok && !strings.Contains(name, "..") {
		var cacheControl string
		switch {
		case strings.HasSuffix(name, ".html"):
			cacheControl = valueNoStore
		case strings.HasPrefix(name, "themes/"):
			cacheControl = "public, max-age=86400"
		}
		asset.serve(w, r, name, cacheControl)
		return
	}
	cacheName := name
	if strings.HasPrefix(name, "..") || strings.HasPrefix(name, "/") {
		// Rooted and relative cleaning differ for paths that escape the
		// asset root. Preserve the URL's cache policy even on a 404, but
		// never use the rooted path to grant access to a file.
		cacheName = staticPageName(strings.TrimPrefix(path.Clean(r.URL.Path), "/"))
	}
	if strings.HasSuffix(cacheName, ".html") {
		w.Header()[headerCacheControl] = []string{valueNoStore}
	}
	if rest, ok := strings.CutPrefix(name, "assets/"); ok {
		revision, file, found := strings.Cut(rest, "/")
		// Only public embedded files have a revision. WEB_ROOT has no entries.
		asset := h.embedded[file]
		if !found || asset.revision == "" {
			http.NotFound(w, r)
			return
		}
		if revision == asset.revision {
			asset.serve(w, r, file, immutableCache)
			return
		}
		if !validRevision(revision) {
			http.NotFound(w, r)
			return
		}
		// A tab opened before a rollout may still need a worker or a
		// dynamic import. Never cache new bytes under the old revision.
		asset.serve(w, r, file, valueNoStore)
		return
	}
	asset := h.webFiles[name]
	if asset == nil || strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	f, err := asset.open(h.webFS, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.close()
	modTime := f.modTime
	vary := compressibleAsset(name)
	if modified := firstHeader(r.Header, "If-Modified-Since"); modified != "" && asset.date.matches(r.Header, modTime, modified) {
		writeNotModified(w, modified, vary)
		return
	}
	useGzip := vary && !hasRange(r.Header) && requestAcceptsGzip(r.Header)
	match := firstHeader(r.Header, "If-Match")
	none := firstHeader(r.Header, "If-None-Match")
	checkTags := false
	if useGzip || match != "" || none != "" {
		// Check tags before wrapping the file, even for identity and range
		// requests. A failed precondition takes priority over a 304.
		tags := assetTagStatus(match, none, w.Header())
		checkTags = tags == 0
		dates := webRootDateStatus(r.Header, modTime, match, none)
		switch {
		case checkTags && (dates != http.StatusOK || none == "*"):
			// Even an unresolved tag list cannot result in a body here.
			// Let ServeContent decide between 304 and 412 before compression.
			if vary {
				w.Header().Add("Vary", "Accept-Encoding")
			}
			http.ServeContent(w, r, name, modTime, f.body())
			return
		case tags == http.StatusPreconditionFailed || dates == http.StatusPreconditionFailed:
			setWebRootCacheHeaders(w.Header(), vary, asset.date.format(modTime), 0)
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		case tags == http.StatusNotModified || dates == http.StatusNotModified:
			writeNotModified(w, asset.date.format(modTime), vary)
			return
		}
	}
	if useGzip {
		version := asset.gzip.Load()
		if !version.matches(f.size, modTime) {
			version, err = asset.loadGzip(f.body(), f.size, modTime)
		}
		if err == nil {
			version.serve(w, r, name, modTime, checkTags)
			return
		}
		// Compression failed. Rewind for the identity response.
		if _, err := f.body().Seek(0, io.SeekStart); err != nil {
			w.Header().Add("Vary", "Accept-Encoding")
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
	}
	if vary {
		w.Header().Add("Vary", "Accept-Encoding")
	}
	// Preserve native file copies (including HTTP/1.1 sendfile). Writers
	// without ReadFrom, such as HTTP/2, would allocate a buffer per body.
	if _, ok := w.(io.ReaderFrom); ok || r.Method == http.MethodHead {
		http.ServeContent(w, r, name, modTime, f.body())
		return
	}
	reply := webRootResponses.Get().(*webRootResponse)
	reply.ResponseWriter = w
	http.ServeContent(reply, r, name, modTime, f.body())
	reply.ResponseWriter = nil
	webRootResponses.Put(reply)
}

var webRootResponses = sync.Pool{New: func() any { return new(webRootResponse) }}

type webRootResponse struct {
	http.ResponseWriter
	scratch []byte
}

func (w *webRootResponse) ReadFrom(src io.Reader) (int64, error) {
	// Match io.Copy's buffer size, including small ranges. Pass the original
	// LimitedReader through so ServeContent still controls the byte limit.
	size := 32 << 10
	if limit, ok := src.(*io.LimitedReader); ok && limit.N < int64(size) {
		size = int(max(1, limit.N))
	}
	if len(w.scratch) < size {
		w.scratch = make([]byte, size)
	}
	buf := w.scratch[:size:size]
	n, err := io.CopyBuffer(w.ResponseWriter, src, buf)
	clear(buf)
	return n, err
}

// Set Vary and Last-Modified in one response-local array, returning extra
// slots for the gzip headers. Cap each field so Header.Add cannot overwrite
// a neighboring value, even if middleware retains the response.
func setWebRootCacheHeaders(h http.Header, vary bool, date string, extra int) []string {
	var prior []string
	var count int
	if vary {
		prior = h["Vary"]
		if len(prior) < cap(prior) {
			h["Vary"] = append(prior, "Accept-Encoding")
		} else {
			count = len(prior) + 1
		}
	}
	n := count + extra
	if date != "" {
		n++
	}
	values := make([]string, n)
	if count > 0 {
		copy(values, prior)
		values[len(prior)] = "Accept-Encoding"
		h["Vary"] = values[:count:count]
		values = values[count:]
	}
	if date != "" {
		values[0] = date
		h["Last-Modified"] = values[:1:1]
		values = values[1:]
	}
	return values
}

func (v *gzipFileVersion) serve(w http.ResponseWriter, r *http.Request, name string, modTime time.Time, checkTags bool) {
	// ServeContent handles unresolved tags, sniffing and middleware overrides,
	// including an explicitly suppressed Content-Type.
	h := w.Header()
	var contentType string
	if _, preset := h[headerContentType]; !checkTags && !preset && firstHeader(h, "Content-Encoding") == "" {
		contentType = mime.TypeByExtension(path.Ext(name))
	}
	if contentType == "" {
		h.Add("Vary", "Accept-Encoding")
		http.ServeContent(&staticGzipResponseWriter{w}, r, name, modTime, bytes.NewReader(v.data))
		return
	}

	fields := setWebRootCacheHeaders(h, true, v.lastModified, 4)
	set := func(key, value string) {
		fields[0] = value
		h[key] = fields[:1:1]
		fields = fields[1:]
	}
	set(headerContentType, contentType)
	set("Content-Length", v.length)
	set("Accept-Ranges", "bytes")
	set("Content-Encoding", "gzip")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(v.data)
	}
}

// isQuotedETag checks one opaque tag (RFC 9110, section 8.8.3).
// Equality alone could accept a list or a malformed middleware value.
func isQuotedETag(value string) bool {
	if len(value) < 2 || value[0] != '"' || value[len(value)-1] != '"' {
		return false
	}
	for i := 1; i < len(value)-1; i++ {
		if c := value[i]; c < 0x21 || c == '"' || c == 0x7f {
			return false
		}
	}
	return true
}

// assetTagStatus checks If-Match (strong) before If-None-Match (weak).
// A match requires either a wildcard or the tag itself somewhere in
// the field. Return zero for possible matches we cannot decide here,
// leaving list parsing and unusual syntax to ServeContent.
func assetTagStatus(match, none string, response http.Header) int {
	if match != "" && match != "*" {
		tag := firstHeader(response, "Etag")
		if !strings.Contains(match, "*") && (tag == "" || !strings.Contains(match, tag)) {
			return http.StatusPreconditionFailed
		}
		if match != tag || !isQuotedETag(match) {
			return 0
		}
	}
	if none == "*" {
		return http.StatusNotModified
	}
	if none != "" {
		tag := strings.TrimPrefix(firstHeader(response, "Etag"), "W/")
		if tag != "" && strings.TrimPrefix(none, "W/") == tag && isQuotedETag(tag) {
			return http.StatusNotModified
		}
		if strings.Contains(none, "*") || tag != "" && strings.Contains(none, tag) {
			return 0
		}
	}
	return http.StatusOK
}

// Match ServeContent's 304 header cleanup. Embedded files have no
// modification time, so preserve any existing date unless an ETag wins.
func writeNotModified(w http.ResponseWriter, lastModified string, vary bool) {
	h := w.Header()
	delete(h, headerContentType)
	delete(h, "Content-Length")
	delete(h, "Content-Encoding")
	if firstHeader(h, "Etag") != "" {
		delete(h, "Last-Modified")
		lastModified = ""
	}
	if vary || lastModified != "" {
		setWebRootCacheHeaders(h, vary, lastModified, 0)
	}
	w.WriteHeader(http.StatusNotModified)
}

// ServeContent treats both zero time and the Unix epoch as unknown.
func hasWebRootDate(modTime time.Time) bool {
	return !modTime.IsZero() && !modTime.Equal(time.Unix(0, 0))
}

// Browsers usually echo Last-Modified exactly. Compare every byte with the
// current file date before selecting an encoding or processing a range.
// Leave competing validators to the normal precondition checks.
func (d *webRootDate) matches(req http.Header, modTime time.Time, modified string) bool {
	if len(modified) != len(http.TimeFormat) ||
		firstHeader(req, "If-Match") != "" || firstHeader(req, "If-None-Match") != "" ||
		firstHeader(req, "If-Unmodified-Since") != "" {
		return false
	}
	return modified == d.format(modTime)
}

func (d *webRootDate) format(modTime time.Time) string {
	if !hasWebRootDate(modTime) {
		return ""
	}
	second := modTime.Unix()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.text == "" || d.second != second {
		d.second = second
		d.text = modTime.UTC().Format(http.TimeFormat)
	}
	return d.text
}

// Each entity tag takes precedence over its corresponding date. As in
// ServeContent, check If-Unmodified-Since first and compare whole seconds.
func webRootDateStatus(req http.Header, modTime time.Time, match, none string) int {
	var modified, unmodified string
	if match == "" {
		unmodified = firstHeader(req, "If-Unmodified-Since")
	}
	if none == "" {
		modified = firstHeader(req, "If-Modified-Since")
	}
	if (modified == "" && unmodified == "") || !hasWebRootDate(modTime) {
		return http.StatusOK
	}
	if unmodified != "" {
		if t, err := http.ParseTime(unmodified); err == nil && modTime.Unix() > t.Unix() {
			return http.StatusPreconditionFailed
		}
	}
	if modified != "" {
		if t, err := http.ParseTime(modified); err == nil && modTime.Unix() <= t.Unix() {
			return http.StatusNotModified
		}
	}
	return http.StatusOK
}

func compressibleAsset(name string) bool {
	return !strings.HasPrefix(name, "fonts/") && !strings.HasSuffix(name, ".webp")
}

func requestAcceptsGzip(h http.Header) bool {
	return acceptsGzip(h["Accept-Encoding"]...)
}

func hasRange(h http.Header) bool {
	return firstHeader(h, "Range") != ""
}

// Like Header.Get for names already in net/http's canonical form.
func firstHeader(h http.Header, name string) string {
	if values := h[name]; len(values) > 0 {
		return values[0]
	}
	return ""
}

func (asset *embeddedAsset) serve(w http.ResponseWriter, r *http.Request, name, cacheControl string, links ...string) {
	ranges := r.Header["Range"]
	ranged := len(ranges) > 0 && ranges[0] != ""
	if ranged {
		// Suppress page preloads even when a precondition wins over Range.
		links = nil
	}
	h := w.Header()
	var status int
	if asset.contentType != "" {
		status = embeddedStatus(r.Header, h, ranged)
	}
	// Full responses can skip ServeContent's temporary copy buffer.
	if status == http.StatusOK && !ranged {
		body := asset.content.selectBody(r.Header, false)
		body.setHeaders(h, asset.contentType, cacheControl, true, links...)
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			if len(body.data) > 32<<10 && firstHeader(h, "Etag") != "" &&
				(firstHeader(r.Header, "If-None-Match") != "" || firstHeader(r.Header, "If-Match") != "") {
				writeEmbeddedChunks(w, body.data)
			} else {
				_, _ = w.Write(body.data)
			}
		}
		return
	}

	// Only range requests can still have status OK here. Preserve any
	// explicit Content-Type, including a nil entry that suppresses it.
	var partial embeddedRange
	var contentType string
	if status == http.StatusOK {
		if _, set := h[headerContentType]; !set {
			contentType = asset.contentType
		}
		if len(ranges) == 1 && len(r.Header["If-Range"]) == 0 {
			partial = asset.content.identity.singleRange(ranges[0])
		}
	}
	compressible := asset.content.compressed != nil
	setEmbeddedCacheHeaders(h, contentType, cacheControl, compressible, links, partial)
	if partial.data != nil {
		w.WriteHeader(http.StatusPartialContent)
		if r.Method == http.MethodGet {
			writeEmbeddedChunks(w, partial.data)
		}
		return
	}
	if status == http.StatusNotModified {
		writeNotModified(w, "", false)
		return
	}
	if status == http.StatusPreconditionFailed {
		w.WriteHeader(status)
		return
	}

	// Multipart reads can outlive ServeContent. Keep a private reader for
	// range lists and repeated Range fields, even if only one range is valid.
	reusable := len(ranges) == 0 || len(ranges) == 1 && !strings.Contains(ranges[0], ",")
	var reply *conditionalResponse
	if reusable {
		reply = conditionalResponses.Get().(*conditionalResponse)
	} else {
		reply = new(conditionalResponse)
	}
	reply.ResponseWriter = w
	reply.data = asset.content.identity.data
	if !ranged && compressible && requestAcceptsGzip(r.Header) {
		reply.load = asset.content.compressed
	} else {
		reply.selected.Reset(reply.data)
	}
	http.ServeContent(reply, r, name, time.Time{}, reply)
	if reusable {
		*reply = conditionalResponse{}
		conditionalResponses.Put(reply)
	}
}

// Preserve ServeContent's maximum write size and stop on short writes.
func writeEmbeddedChunks(w http.ResponseWriter, data []byte) {
	for chunk := range slices.Chunk(data, 32<<10) {
		if _, err := bytes.NewReader(chunk).WriteTo(w); err != nil {
			return
		}
	}
}

// A zero embeddedRange leaves selection and error handling to ServeContent.
type embeddedRange struct {
	data                 []byte
	contentRange, length string
}

// Any nonnegative int64 fits in 19 digits, and any 19 digits fit in uint64.
const maxRangeDigits = 19

func (body assetBody) singleRange(value string) embeddedRange {
	start, end, ok := rangeBounds(value, len(body.data))
	if !ok {
		return embeddedRange{}
	}

	// Share a string allocation between Content-Range and Content-Length.
	var buf [len("bytes -/") + 4*maxRangeDigits]byte
	v := append(buf[:0], "bytes "...)
	v = strconv.AppendInt(v, int64(start), 10)
	v = append(v, '-')
	v = strconv.AppendInt(v, int64(end-1), 10)
	v = append(v, '/')
	v = append(v, body.length...)
	n := len(v)
	v = strconv.AppendInt(v, int64(end-start), 10)
	pair := string(v)
	return embeddedRange{data: body.data[start:end:end], contentRange: pair[:n], length: pair[n:]}
}

// rangeBounds returns a single nonempty span with an exclusive end.
// Clip valid ends and suffixes before converting to int. Leave lists,
// unusual syntax and unsatisfiable ranges to ServeContent.
func rangeBounds(value string, size int) (int, int, bool) {
	spec, ok := strings.CutPrefix(value, "bytes=")
	if !ok || size == 0 || len(spec) > 2*maxRangeDigits+1 {
		return 0, 0, false
	}
	first, last, ok := strings.Cut(spec, "-")
	if !ok {
		return 0, 0, false
	}
	if first == "" {
		suffix, ok := rangeNumber(last)
		if !ok || suffix == 0 {
			return 0, 0, false
		}
		return size - int(min(suffix, uint64(size))), size, true
	}
	start, ok := rangeNumber(first)
	if !ok || start >= uint64(size) {
		return 0, 0, false
	}
	if last == "" {
		return int(start), size, true
	}
	end, ok := rangeNumber(last)
	if !ok || end < start {
		return 0, 0, false
	}
	return int(start), int(min(end+1, uint64(size))), true
}

// Accumulate at most 19 digits, then enforce ServeContent's signed limit
// before clipping. An overflowing end must still produce a range error.
func rangeNumber(s string) (uint64, bool) {
	if len(s) == 0 || len(s) > maxRangeDigits {
		return 0, false
	}
	var n uint64
	for i := range len(s) {
		d := s[i] - '0'
		if d > 9 {
			return 0, false
		}
		n = n*10 + uint64(d)
	}
	return n, n <= math.MaxInt64
}

func setEmbeddedCacheHeaders(h http.Header, contentType, cacheControl string, vary bool, links []string, partial embeddedRange) {
	var priorLinks, priorVary []string
	var linkCount, varyCount int
	if len(links) > 0 {
		priorLinks, linkCount = appendAssetHeader(h, "Link", links...)
	}
	if vary {
		priorVary, varyCount = appendAssetHeader(h, "Vary", "Accept-Encoding")
	}
	n := linkCount + varyCount
	if partial.data != nil {
		n += 3
	}
	if cacheControl != "" {
		n++
	}
	if contentType != "" {
		n++
	}
	// Cap each slice so a later Header.Add cannot overwrite another field.
	fields := make([]string, n)
	set := func(key, value string) {
		fields[0] = value
		h[key] = fields[:1:1]
		fields = fields[1:]
	}
	if cacheControl != "" {
		set(headerCacheControl, cacheControl)
	}
	if contentType != "" {
		set(headerContentType, contentType)
	}
	if partial.data != nil {
		set("Accept-Ranges", "bytes")
		set("Content-Range", partial.contentRange)
		set("Content-Length", partial.length)
	}
	if varyCount > 0 {
		copy(fields, priorVary)
		fields[len(priorVary)] = "Accept-Encoding"
		h["Vary"] = fields[:varyCount:varyCount]
		fields = fields[varyCount:]
	}
	if linkCount > 0 {
		i := copy(fields, priorLinks)
		copy(fields[i:], links)
		h["Link"] = fields
	}
}

// embeddedStatus evaluates preconditions before range selection. Zero
// leaves the decision to ServeContent. A 200 still permits a byte range.
// Embedded files exist and have no modification date. Check If-Match first.
func embeddedStatus(req, response http.Header, ranged bool) int {
	match := firstHeader(req, "If-Match")
	none := firstHeader(req, "If-None-Match")
	if match != "" || none != "" {
		if status := assetTagStatus(match, none, response); status != http.StatusOK {
			return status
		}
	} else if ranged || firstHeader(req, "If-Modified-Since") == "" && firstHeader(req, "If-Unmodified-Since") == "" {
		// Embedded files have zero modtime. Ranges already preserve
		// a preset type and handle length separately.
		return http.StatusOK
	}
	// On conditional requests, preserve ServeContent's handling of type
	// and length when middleware has already set representation headers.
	_, hasType := response[headerContentType]
	if hasType || firstHeader(response, "Content-Encoding") != "" {
		return 0
	}
	return http.StatusOK
}

var conditionalResponses = sync.Pool{New: func() any { return new(conditionalResponse) }}

// ServeContent checks preconditions before its first Read or Seek. A 304 or
// 412 can therefore finish without starting or waiting for gzip compression.
type conditionalResponse struct {
	http.ResponseWriter
	load     func() (assetBody, error)
	data     []byte // Identity until a successful gzip load.
	selected bytes.Reader
	gzipped  bool
}

func (w *conditionalResponse) reader() *bytes.Reader {
	if w.load != nil {
		if body, err := w.load(); err == nil {
			w.data = body.data
			w.gzipped = true
		}
		w.load = nil
		w.selected.Reset(w.data)
	}
	return &w.selected
}

func (w *conditionalResponse) Read(p []byte) (int, error) {
	return w.reader().Read(p)
}

func (w *conditionalResponse) Seek(offset int64, whence int) (int64, error) {
	return w.reader().Seek(offset, whence)
}

// ServeContent wraps its source in a LimitedReader for CopyN. Only write
// from the cached bytes if the source is ours and the entire span is valid.
// Multipart responses arrive on a separate pipe with their own MIME framing.
func (w *conditionalResponse) ReadFrom(r io.Reader) (int64, error) {
	limit, ok := r.(*io.LimitedReader)
	if !ok || limit.R != w || limit.N <= 0 || limit.N > int64(w.selected.Len()) {
		return io.Copy(w.ResponseWriter, r)
	}
	start := len(w.data) - w.selected.Len()
	var written int64
	for limit.N > 0 {
		// Preserve CopyN's 32 KiB writes and stop on the first write error.
		size := min(limit.N, 32<<10)
		end := start + int(size)
		limit.N -= size
		_, _ = w.selected.Seek(size, io.SeekCurrent)
		n, err := bytes.NewReader(w.data[start:end:end]).WriteTo(w.ResponseWriter)
		written += n
		if err != nil {
			return written, err
		}
		start = end
	}
	return written, nil
}

func (w *conditionalResponse) WriteHeader(status int) {
	// Let ServeContent set Content-Length before publishing the encoding.
	if status == http.StatusOK && w.gzipped {
		w.Header()["Content-Encoding"] = []string{"gzip"}
	}
	w.ResponseWriter.WriteHeader(status)
}

type staticGzipResponseWriter struct {
	http.ResponseWriter
}

func (w *staticGzipResponseWriter) WriteHeader(status int) {
	if status == http.StatusOK {
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.ResponseWriter.WriteHeader(status)
}

// ServeContent's CopyN hides bytes.Reader.WriteTo behind a LimitedReader.
// Write the cached bytes directly only if the entire remainder fits exactly.
func (w *staticGzipResponseWriter) ReadFrom(r io.Reader) (int64, error) {
	if limited, ok := r.(*io.LimitedReader); ok {
		if src, ok := limited.R.(*bytes.Reader); ok && limited.N == int64(src.Len()) {
			n, err := src.WriteTo(w.ResponseWriter)
			limited.N -= n
			return n, err
		}
	}
	return io.Copy(w.ResponseWriter, r)
}

func (v *gzipFileVersion) matches(size int64, modTime time.Time) bool {
	return v != nil && v.size == size && v.modTime.Equal(modTime)
}

func (asset *webRootAsset) loadGzip(f io.Reader, size int64, modTime time.Time) (*gzipFileVersion, error) {
	// Only misses for the same file wait. A concurrent reader may have
	// already compressed this version while we waited for the lock.
	asset.gzipMu.Lock()
	defer asset.gzipMu.Unlock()
	if v := asset.gzip.Load(); v.matches(size, modTime) {
		return v, nil
	}

	compressed, err := gzipFile(f)
	if err != nil {
		return nil, err
	}
	version := &gzipFileVersion{
		size: size, modTime: modTime,
		data: compressed, length: strconv.Itoa(len(compressed)),
		lastModified: asset.date.format(modTime),
	}
	asset.gzip.Store(version)
	return version, nil
}

const gzipBufferSize = 32 * 1024

type gzipCompressor struct {
	writer  *gzip.Writer
	out     bytes.Buffer
	scratch []byte // Only WEB_ROOT needs an input buffer.
}

func newGzipCompressor() *gzipCompressor {
	return &gzipCompressor{writer: gzip.NewWriter(io.Discard)}
}

// A new compressor allocates roughly 1 MiB. Share two across the parallel
// cache misses of a first page load, even when requests run on different
// processors. Weak references let GC reclaim them once the burst is over.
var (
	embeddedGzipSlots = make(chan struct{}, 2)
	idleEmbeddedGzip  = make(chan weak.Pointer[gzipCompressor], cap(embeddedGzipSlots))
)

func gzipBytes(data []byte) ([]byte, error) {
	embeddedGzipSlots <- struct{}{}
	defer func() { <-embeddedGzipSlots }()

	var c *gzipCompressor
	select {
	case idle := <-idleEmbeddedGzip:
		c = idle.Value()
	default:
	}
	if c == nil {
		c = newGzipCompressor()
	}
	c.writer.Reset(&c.out)
	_, err := c.writer.Write(data)
	blob, err := c.finish(err)
	// Return the writer before releasing its slot so a waiter can reuse it.
	idleEmbeddedGzip <- weak.Make(c)
	return blob, err
}

// A slow WEB_ROOT read must never occupy an embedded compression slot.
var fileGzipWriters = sync.Pool{New: func() any { return newGzipCompressor() }}

func gzipFile(f io.Reader) ([]byte, error) {
	c := fileGzipWriters.Get().(*gzipCompressor)
	defer fileGzipWriters.Put(c)
	c.writer.Reset(&c.out)
	if c.scratch == nil {
		c.scratch = make([]byte, gzipBufferSize)
	}
	// Hide os.File.WriteTo so its fallback can't bypass the pooled buffer.
	_, err := io.CopyBuffer(c.writer, struct{ io.Reader }{f}, c.scratch)
	return c.finish(err)
}

func (c *gzipCompressor) finish(err error) ([]byte, error) {
	if closeErr := c.writer.Close(); err == nil {
		err = closeErr
	}

	// The cache owns the result. Hand off large buffers whole to keep
	// them out of the pool and avoid copying a large file a second time.
	var data []byte
	if c.out.Cap() > gzipBufferSize {
		data = c.out.Bytes()
		c.out = bytes.Buffer{}
	} else {
		if err == nil {
			data = bytes.Clone(c.out.Bytes())
		}
		c.out.Reset()
	}
	if err != nil {
		return nil, err
	}
	return data, nil
}

func acceptsGzip(headers ...string) bool {
	// Browsers typically list gzip first without weights. A later q=0
	// can override it, including on another line.
	if len(headers) == 1 {
		h := headers[0]
		if h == "gzip" || (strings.HasPrefix(h, "gzip,") && !strings.Contains(h, ";")) {
			return true
		}
	}

	// Last occurrence wins, but explicit gzip always outranks a wildcard.
	// Visit lines from the end so we can stop at the last one mentioning
	// gzip. Scan tokens within each line in wire order.
	var wildcard string
	var haveWildcard bool
	for _, line := range slices.Backward(headers) {
		var gzipParams string
		var explicit, lineWildcard bool
		for line != "" {
			var part string
			part, line, _ = strings.Cut(line, ",")
			token, params, _ := strings.Cut(part, ";")
			token = strings.TrimSpace(token)
			if strings.EqualFold(token, "gzip") {
				gzipParams, explicit = params, true
			} else if token == "*" && !haveWildcard {
				wildcard, lineWildcard = params, true
			}
		}
		if explicit {
			return acceptsQuality(gzipParams)
		}
		haveWildcard = haveWildcard || lineWildcard
	}
	return haveWildcard && acceptsQuality(wildcard)
}

func acceptsQuality(params string) bool {
	if params == "" {
		return true
	}
	value := qualityValue(params)
	switch value {
	case "0", "0.0", "0.00", "0.000":
		return false
	case "1", "1.0", "1.00", "1.000":
		return true
	}
	// With zero ruled out, a standard 0.xxx weight always permits gzip.
	// Keep ParseFloat's behavior for other forms, including exponents.
	if fraction, ok := strings.CutPrefix(value, "0."); ok && validQualityDigits(fraction) {
		return true
	}
	q, err := strconv.ParseFloat(value, 64)
	return err == nil && q > 0 && q <= 1
}

func validQualityDigits(s string) bool {
	if len(s) < 1 || len(s) > 3 {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// Only the final q parameter of the selected encoding affects the response.
func qualityValue(params string) string {
	if v, ok := strings.CutPrefix(params, "q="); ok && !strings.Contains(v, ";") {
		return strings.TrimSpace(v)
	}
	value := "1"
	for params != "" {
		var param string
		param, params, _ = strings.Cut(params, ";")
		key, v, ok := strings.Cut(param, "=")
		if ok && strings.EqualFold(strings.TrimSpace(key), "q") {
			value = strings.TrimSpace(v)
		}
	}
	return value
}

func staticPageName(name string) string {
	switch name {
	case "", ".", "/":
		return homeHTML
	case "privacy", "results":
		return name + ".html"
	default:
		return name
	}
}
