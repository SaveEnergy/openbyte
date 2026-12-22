package api

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/saveenergy/openbyte/internal/config"
	"github.com/saveenergy/openbyte/internal/httpbody"
	"github.com/saveenergy/openbyte/web"
)

const themeAPI = apiV1Prefix + "/admin/theme"

func (r *Router) registerAdmin(mux *http.ServeMux) {
	s := r.themes
	if len(r.adminDigest) != sha256.Size || s.store == nil {
		return
	}
	// Isolate editor traffic from the public results API's rate budget.
	limits := NewRateLimiter(&config.Config{RateLimitPerIP: 120, GlobalRateLimit: 600})
	origin := http.NewCrossOriginProtection()
	guard := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, req *http.Request) {
			// Use separate, capacity-limited slices in one response-local array.
			fields := [...][1]string{
				{valueNoStore},
				{"noindex, nofollow"},
				{"default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' blob:; " +
					"connect-src 'self'; frame-ancestors 'none'; form-action 'none'; base-uri 'none'"},
			}
			h := w.Header()
			h[headerCacheControl] = fields[0][:]
			h["X-Robots-Tag"] = fields[1][:]
			h["Content-Security-Policy"] = fields[2][:]
			if !r.secureAdminRequest(req) {
				httpbody.Abort(w, req)
				http.NotFound(w, req)
				return
			}
			next(w, req)
		}
	}
	for route, file := range map[string]string{
		"/admin":             "admin/index.html",
		"/admin/editor.js":   "admin/editor.js",
		"/admin/settings.js": "admin/settings.js",
		"/admin/logos.js":    "admin/logos.js",
		"/admin/editor.css":  "admin/editor.css",
	} {
		mux.HandleFunc("GET "+route, guard(adminFile(file, s.embedded)))
	}
	protect := func(next http.HandlerFunc) http.HandlerFunc {
		return guard(func(w http.ResponseWriter, req *http.Request) {
			if !limits.allowRequest(r.clientIPResolver, w, req) {
				httpbody.Abort(w, req)
				respondRateLimited(w)
				return
			}
			if origin.Check(req) != nil {
				httpbody.Abort(w, req)
				adminError(w, "cross-origin request", http.StatusForbidden)
				return
			}
			token, ok := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
			digest := sha256.Sum256([]byte(token))
			if !ok || token == "" || subtle.ConstantTimeCompare(digest[:], r.adminDigest) != 1 {
				httpbody.Abort(w, req)
				w.Header().Set("WWW-Authenticate", `Bearer realm="openByte"`)
				adminError(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			next(w, req)
		})
	}
	mux.HandleFunc("GET "+settingsAPI, protect(r.adminSettings))
	mux.HandleFunc("PUT "+settingsAPI, protect(r.adminSettings))
	mux.HandleFunc("DELETE "+settingsAPI, protect(r.adminSettings))
	mux.HandleFunc("GET "+themeAPI, protect(r.readTheme))
	mux.HandleFunc("PUT "+themeAPI, protect(r.updateTheme))
	mux.HandleFunc("DELETE "+themeAPI, protect(r.updateTheme))
	mux.HandleFunc("POST "+themeAPI+"/preview", protect(r.updateTheme))
}

// Share the static gzip and range handling without registering public paths.
// The admin guard supplies Cache-Control and checks transport before loading.
func adminFile(file string, embedded bool) http.HandlerFunc {
	load := sync.OnceValue(func() *embeddedAsset {
		data, err := web.ThemeFiles.ReadFile(file)
		if err != nil {
			return nil
		}
		if embedded && file == "admin/index.html" {
			data = bytes.Replace(data, []byte(`data-style="/site.css"`),
				[]byte(`data-style="`+embeddedRelease().url("site.css")+`"`), 1)
		}
		asset := newEmbeddedAsset(file, data, "")
		return &asset
	})
	return func(w http.ResponseWriter, req *http.Request) {
		asset := load()
		if asset == nil {
			http.NotFound(w, req)
			return
		}
		asset.serve(w, req, file, "")
	}
}

func (r *Router) secureAdminRequest(req *http.Request) bool {
	if req.TLS != nil {
		return true
	}
	remote := parseClientIP(req.RemoteAddr)
	if r.clientIPResolver.trustProxyHeaders && r.clientIPResolver.isTrustedProxy(remote) {
		proto := req.Header.Values("X-Forwarded-Proto")
		return len(proto) == 1 && proto[0] == "https"
	}
	host, _, err := net.SplitHostPort(req.Host)
	if err != nil {
		host = req.Host
	}
	return remote.IsLoopback() && (host == "localhost" || parseClientIP(host).IsLoopback())
}

func adminError(w http.ResponseWriter, message string, status int) {
	respondJSON(w, errorResponse{Error: message}, status)
}

func (r *Router) readTheme(w http.ResponseWriter, req *http.Request) {
	r.respondTheme(w, req, r.themes.active.Load())
}

func (r *Router) respondTheme(w http.ResponseWriter, req *http.Request, active *themeSnapshot) {
	if wantsThemePreview(req) {
		r.themes.writeState(w, active, true, r.activeThemeCSS(active))
		return
	}
	r.themes.writeState(w, active, false, nil)
}

func (r *Router) activeThemeCSS(active *themeSnapshot) []byte {
	css := active.css
	if r.live.Load().settings.Active.ImpressumURL != "" {
		css = active.withImpressum()
	}
	return css.identity.data
}

func wantsThemePreview(req *http.Request) bool {
	switch req.URL.RawQuery {
	case "":
		return false
	case "preview=1":
		return true
	default:
		return req.URL.Query().Get("preview") == "1"
	}
}

func (s *siteThemes) writeState(w http.ResponseWriter, active *themeSnapshot, includeCSS bool, css []byte) {
	// Classic depends on deployment colors. Share the presets only within
	// this site, and keep each published palette with its own snapshot.
	s.presetsOnce.Do(func() { s.presetsJSON, _ = json.Marshal(&s.presets) })
	active.themeOnce.Do(func() { active.themeJSON, _ = json.Marshal(&active.theme) })
	if s.presetsJSON == nil || active.themeJSON == nil {
		adminError(w, "internal error", http.StatusInternalServerError)
		return
	}

	pool := &jsonResponseBuffers
	maxCap := maxPooledJSONBytes
	extra := 64
	if includeCSS {
		pool = &previewBuffers
		maxCap = 32 << 10
		extra += len(css) + len(css)/8 + 32
	}
	buf := pool.Get().(*bytes.Buffer)
	// Reserve space for the field names, boolean, quoted logo mode and optional CSS.
	buf.Grow(len(active.themeJSON) + len(s.presetsJSON) + extra)
	data := append(buf.AvailableBuffer(), `{"active":`...)
	data = append(data, active.themeJSON...)
	data = append(data, `,"presets":`...)
	data = append(data, s.presetsJSON...)
	data = append(data, `,"customized":`...)
	data = strconv.AppendBool(data, active != s.defaults)
	data = append(data, `,"logo":`...)
	data, _ = jsontext.AppendQuote(data, active.logos.mode())
	if includeCSS {
		var err error
		data = append(data, `,"css":`...)
		data, err = jsontext.AppendQuote(data, css)
		if err != nil {
			clear(data)
			buf.Reset()
			if buf.Cap() <= maxCap {
				pool.Put(buf)
			}
			adminError(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	buf.Write(append(data, '}'))
	respondEncodedJSON(w, buf.Bytes(), http.StatusOK)
	clear(buf.Bytes())
	buf.Reset()
	if buf.Cap() <= maxCap {
		pool.Put(buf)
	}
}

func (r *Router) updateTheme(w http.ResponseWriter, req *http.Request) {
	s := r.themes
	var edit *themeEdit
	if req.Method == http.MethodDelete {
		httpbody.Abort(w, req)
	} else {
		edit = &themeEdit{}
		controller := http.NewResponseController(w)
		var err error
		contentType := requestMediaType(req.Header.Get(headerContentType))
		switch {
		case contentType == contentTypeJSON:
			_ = controller.SetReadDeadline(time.Now().Add(5 * time.Second))
			err = decodeSingleObject(w, req, edit, maxThemeBytes)
		case req.Method == http.MethodPut && contentType == "multipart/form-data":
			// Limit image buffering and decoding independently of public tests.
			if !s.logoUploadMu.TryLock() {
				httpbody.Abort(w, req)
				adminError(w, "logo upload in progress", http.StatusServiceUnavailable)
				return
			}
			defer s.logoUploadMu.Unlock()
			_ = controller.SetReadDeadline(time.Now().Add(30 * time.Second))
			err = readLogoForm(w, req, edit)
			if err != nil {
				httpbody.Abort(w, req)
			}
		default:
			httpbody.Abort(w, req)
			adminError(w, "unsupported content type", http.StatusUnsupportedMediaType)
			return
		}
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				adminError(w, "request too large", http.StatusRequestEntityTooLarge)
			} else {
				adminError(w, "invalid request", http.StatusBadRequest)
			}
			return
		}
		_ = controller.SetReadDeadline(time.Time{})
		if req.Method == http.MethodPost {
			logos, err := s.resolveLogos(s.active.Load().logos, edit.Logo, nil, nil)
			if err != nil {
				adminError(w, errInvalidLogo.Error(), http.StatusBadRequest)
				return
			}
			prepared, err := s.prepare(edit.Theme)
			if err != nil {
				adminError(w, errInvalidTheme.Error(), http.StatusBadRequest)
				return
			}
			prepared.preview(w, req, logos.visible(), r.live.Load().settings.Active.ImpressumURL != "")
			return
		}
	}
	snapshot, err := s.publish(req.Context(), edit)
	switch err {
	case nil:
		r.respondTheme(w, req, snapshot)
	case errInvalidTheme, errInvalidLogo:
		adminError(w, err.Error(), http.StatusBadRequest)
	default:
		adminError(w, "could not save theme", http.StatusServiceUnavailable)
	}
}

var previewBuffers = sync.Pool{New: func() any { return new(bytes.Buffer) }}

func (p *preparedTheme) preview(w http.ResponseWriter, req *http.Request, logo, impressum bool) {
	buf := previewBuffers.Get().(*bytes.Buffer)
	data := renderBrandingCSS(buf, p.palette, logo, impressum, p.layers[:]...)
	writeBrandingAsset(w, req, newAssetBody(data), brandingCSSContentType)
	// Write has returned. Clear the draft before reusing its storage and
	// discard oversized buffers if future stylesheets grow.
	clear(data)
	buf.Reset()
	if buf.Cap() <= 32<<10 {
		previewBuffers.Put(buf)
	}
}
