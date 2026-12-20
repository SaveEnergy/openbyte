package api

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/saveenergy/openbyte/web"
)

type staticGzipAsset struct {
	size    int64
	modTime time.Time
	data    []byte
}

type staticAssetHandler struct {
	webFS     http.FileSystem
	release   *assetRelease
	gzipMu    sync.Mutex
	gzipCache map[string]staticGzipAsset
}

func newStaticAllowlistHandler(webFS http.FileSystem) http.Handler {
	h := &staticAssetHandler{webFS: webFS, gzipCache: make(map[string]staticGzipAsset)}
	if webFS == nil {
		h.webFS = http.FS(web.Assets)
		h.release = &embeddedRelease
	}
	return h
}

var embeddedStaticAssets = loadEmbeddedStaticAssets()

func loadEmbeddedStaticAssets() map[string]bool {
	assets := make(map[string]bool)
	err := fs.WalkDir(web.Assets, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			assets[name] = true
		}
		return nil
	})
	if err != nil {
		panic("read embedded web assets: " + err.Error())
	}
	return assets
}

func (h *staticAssetHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	name := path.Clean(strings.TrimPrefix(r.URL.Path, "/"))
	if rest, ok := strings.CutPrefix(name, "assets/"); ok {
		revision, file, found := strings.Cut(rest, "/")
		if h.release == nil || !found || !versionedAsset(file) || !isAllowedStaticAsset(file) {
			http.NotFound(w, r)
			return
		}
		if revision == h.release.revision {
			w.Header().Set(headerCacheControl, "public, max-age=31536000, immutable")
		} else if h.release.validRevision(revision) {
			// A tab opened before a rollout may still need a worker or a
			// dynamic import. Never cache new bytes under the old revision.
			w.Header().Set(headerCacheControl, valueNoStore)
		} else {
			http.NotFound(w, r)
			return
		}
		name = file
	}
	if name == "." || name == "/" {
		name = "index.html"
	}
	if staticCleanHTMLPaths[name] {
		name += ".html"
	}
	if strings.Contains(name, "..") || !isAllowedStaticAsset(name) {
		http.NotFound(w, r)
		return
	}
	if h.release != nil {
		if page, ok := h.release.pages[name]; ok {
			h.serveFile(w, r, name, bytes.NewReader(page), int64(len(page)), time.Time{})
			return
		}
	}
	f, err := h.webFS.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}

	// Theme artwork is bundled with the binary. Let repeat visits reuse it,
	// while WEB_ROOT edits remain visible on refresh.
	if strings.HasPrefix(name, "themes/") && stat.ModTime().IsZero() {
		w.Header().Set(headerCacheControl, "public, max-age=86400")
	}
	h.serveFile(w, r, name, f, stat.Size(), stat.ModTime())
}

func (h *staticAssetHandler) serveFile(w http.ResponseWriter, r *http.Request, name string, f io.ReadSeeker, size int64, modTime time.Time) {
	gzipCandidate := !strings.HasPrefix(name, "fonts/") && !strings.HasSuffix(name, ".webp")
	if gzipCandidate {
		w.Header().Add("Vary", "Accept-Encoding")
	}
	acceptEncoding := strings.Join(r.Header.Values("Accept-Encoding"), ",")
	if gzipCandidate && r.Header.Get("Range") == "" && acceptsGzip(acceptEncoding) {
		compressed, compressErr := h.gzipAsset(f, name, size, modTime)
		if compressErr == nil {
			http.ServeContent(
				&staticGzipResponseWriter{ResponseWriter: w},
				r,
				name,
				modTime,
				bytes.NewReader(compressed),
			)
			return
		}
		if _, seekErr := f.Seek(0, io.SeekStart); seekErr != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
	}

	http.ServeContent(w, r, name, modTime, f)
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

func (h *staticAssetHandler) gzipAsset(f io.Reader, name string, size int64, modTime time.Time) ([]byte, error) {
	h.gzipMu.Lock()
	defer h.gzipMu.Unlock()
	if cached, ok := h.gzipCache[name]; ok && cached.size == size && cached.modTime.Equal(modTime) {
		return cached.data, nil
	}

	compressed, err := gzipContent(f)
	if err != nil {
		return nil, err
	}
	h.gzipCache[name] = staticGzipAsset{size: size, modTime: modTime, data: compressed}
	return compressed, nil
}

// Keep the compressor scratch space for the next cache miss. Output buffers
// belong to the immutable asset snapshots and are never pooled.
var gzipWriters = sync.Pool{New: func() any { return gzip.NewWriter(io.Discard) }}

func gzipContent(f io.Reader) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzipWriters.Get().(*gzip.Writer)
	gz.Reset(&buf)
	_, copyErr := io.Copy(gz, f)
	closeErr := gz.Close()
	if copyErr != nil {
		return nil, copyErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	gz.Reset(io.Discard)
	gzipWriters.Put(gz)
	return buf.Bytes(), nil
}

func acceptsGzip(header string) bool {
	gzipQuality, gzipFound := encodingQuality(header, "gzip")
	if gzipFound {
		return gzipQuality > 0
	}
	wildcardQuality, wildcardFound := encodingQuality(header, "*")
	return wildcardFound && wildcardQuality > 0
}

func encodingQuality(header, wanted string) (float64, bool) {
	var quality float64
	found := false
	for part := range strings.SplitSeq(header, ",") {
		fields := strings.Split(part, ";")
		if !strings.EqualFold(strings.TrimSpace(fields[0]), wanted) {
			continue
		}
		quality = 1
		found = true
		for _, param := range fields[1:] {
			key, value, ok := strings.Cut(param, "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(key), "q") {
				continue
			}
			parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if err != nil || parsed < 0 || parsed > 1 {
				quality = 0
			} else {
				quality = parsed
			}
		}
	}
	return quality, found
}

func isAllowedStaticAsset(name string) bool {
	return embeddedStaticAssets[name]
}

// Extension-less aliases for embedded HTML pages ("/privacy" -> privacy.html).
var staticCleanHTMLPaths = map[string]bool{
	"results": true,
	"privacy": true,
}

func staticPathIsRootOrHTML(requestPath string) bool {
	cleanPath := path.Clean(requestPath)
	if cleanPath == "/" {
		return true
	}
	if staticCleanHTMLPaths[strings.TrimPrefix(cleanPath, "/")] {
		return true
	}
	return strings.HasSuffix(cleanPath, ".html")
}

func staticCacheMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			if staticPathIsRootOrHTML(r.URL.Path) {
				w.Header().Set(headerCacheControl, valueNoStore)
			}
		}
		next.ServeHTTP(w, r)
	})
}
