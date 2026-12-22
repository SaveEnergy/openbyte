package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/saveenergy/openbyte/internal/config"
	"github.com/saveenergy/openbyte/internal/results"
)

type Router struct {
	live             atomic.Pointer[serverSnapshot]
	adminDigest      []byte
	settingsMu       sync.Mutex
	themes           *siteThemes
	resultsHandler   *resultHandler
	clientIPResolver *ClientIPResolver
	webFS            http.FileSystem
}

func NewRouter(cfg *config.Config, resultsStore *results.Store) *Router {
	if cfg == nil {
		cfg = config.DefaultConfig()
	}
	return PrepareRouter(cfg)(PrepareStoreHandlers(cfg, resultsStore))
}

// StoreHandlers groups router dependencies that need an open store.
type StoreHandlers struct {
	themes   *siteThemes
	results  *resultHandler
	settings *config.ServerSettings
}

// PrepareStoreHandlers restores persisted overrides before routes become visible.
func PrepareStoreHandlers(cfg *config.Config, store *results.Store) StoreHandlers {
	handlers := StoreHandlers{themes: newSiteThemes(cfg, store), results: newResultHandler(store)}
	if store != nil {
		var err error
		handlers.settings, err = store.LoadSettings(context.Background(), cfg.ServerSettings())
		if err != nil {
			slog.Warn("settings: could not restore overrides, using deployment defaults")
		}
	}
	return handlers
}

// PrepareRouter builds the transfer handler while the server opens SQLite.
// Call the returned constructor once with the completed store handlers.
func PrepareRouter(cfg *config.Config) func(StoreHandlers) *Router {
	resources := newTransferResources(NewClientIPResolver(cfg))
	return func(handlers StoreHandlers) *Router {
		r := &Router{
			adminDigest:      cfg.ThemeAdminTokenSHA256,
			themes:           handlers.themes,
			resultsHandler:   handlers.results,
			clientIPResolver: resources.clientIPResolver,
		}
		if cfg.WebRoot != "" {
			r.webFS = http.Dir(cfg.WebRoot)
		}
		defaults := cfg.ServerSettings()
		state := settingsState{Defaults: defaults, Active: defaults}
		if handlers.settings != nil {
			state.Active = *handlers.settings
			state.Customized = true
		}
		r.live.Store(newServerSnapshot(state, resources, nil))
		return r
	}
}

// All values derived from a publication become visible together. Public
// requests only load a pointer and do not wait for admin writes or SQLite.
type serverSnapshot struct {
	settings           settingsState
	pingMetadata       string
	pingBuffers        sync.Pool
	privacy, impressum http.HandlerFunc
	speedtest          *SpeedTestHandler
	limiter            *RateLimiter
	settingsJSON       settingsResponse
}

func newServerSnapshot(state settingsState, resources *transferResources, previous *serverSnapshot) *serverSnapshot {
	v := state.Active
	nameJSON, _ := json.Marshal(v.ServerName)
	metadata := `,"server_name":` + string(nameJSON)
	pingSize := len(pingPrefix) + 39 + len(metadata) + 2
	var limiter *RateLimiter
	if previous != nil && previous.settings.Active.GlobalRateLimit == v.GlobalRateLimit && previous.settings.Active.RateLimitPerIP == v.RateLimitPerIP {
		limiter = previous.limiter
	} else {
		limiter = NewRateLimiter(&config.Config{RateLimitPerIP: v.RateLimitPerIP, GlobalRateLimit: v.GlobalRateLimit})
	}
	return &serverSnapshot{
		settings:     state,
		pingMetadata: metadata,
		pingBuffers:  sync.Pool{New: func() any { buf := make([]byte, pingSize); return &buf }},
		privacy:      legalRedirect(v.PrivacyURL, nil),
		impressum:    legalRedirect(v.ImpressumURL, legalNotFound),
		speedtest:    resources.withLimits(v.MaxConcurrentTransfers, v.MaxTestDurationSeconds, v.MaxConcurrentPerIP),
		limiter:      limiter,
	}
}

func (r *Router) SetupRoutes() http.Handler {
	release := embeddedRelease()
	mux := http.NewServeMux()
	staticHandler := newStaticAllowlistHandler(r.webFS)
	staticHandler.registerAssetRoutes(mux)

	if r.resultsHandler != nil {
		mux.HandleFunc("POST "+apiV1Prefix+"/results", r.applyRateLimit(r.resultsHandler.save))
		mux.HandleFunc("GET "+apiV1Prefix+"/results/{id}", r.applyRateLimit(r.resultsHandler.get))
	}
	mux.HandleFunc("GET "+apiV1Prefix+"/download", func(w http.ResponseWriter, req *http.Request) { r.live.Load().speedtest.Download(w, req) })
	mux.HandleFunc("POST "+apiV1Prefix+"/upload", func(w http.ResponseWriter, req *http.Request) { r.live.Load().speedtest.Upload(w, req) })
	mux.HandleFunc("GET "+apiV1Prefix+"/ping", r.ping)

	mux.HandleFunc("GET /health", r.HealthCheck)
	r.registerAdmin(mux)
	mux.HandleFunc("GET "+brandingCSSPath, r.serveBrandingCSS)
	mux.HandleFunc("GET "+brandingLogoPath, r.serveBrandLogo)
	mux.HandleFunc("GET "+impressumPath, func(w http.ResponseWriter, req *http.Request) { r.live.Load().impressum(w, req) })
	privacyHandler := r.privacyHandler(staticHandler)
	mux.HandleFunc("GET "+privacyPath, privacyHandler)
	mux.HandleFunc("GET "+privacyPath+"/", privacyHandler)
	mux.HandleFunc("GET "+privacyPath+".html", privacyHandler)
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, req *http.Request) {
		respondEncodedJSON(w, notFoundJSON, http.StatusNotFound)
	})

	styleLink := "<" + release.url("site.css") + ">; rel=preload; as=style"
	const brandingLink = "<" + brandingCSSPath + ">; rel=preload; as=style"
	if r.resultsHandler != nil {
		// Every share uses the same HTML. Only the data URL depends on the ID.
		page, embedded := staticHandler.embedded[resultsHTML]
		moduleLink := "<" + release.url("results.js") + ">; rel=modulepreload"
		staticLinks := strings.Join([]string{styleLink, brandingLink, moduleLink}, ", ")
		resultsPageHandler := func(w http.ResponseWriter, req *http.Request) {
			id := req.PathValue("id")
			if !validResultID(id) {
				http.NotFound(w, req)
				return
			}
			if !embedded {
				// WEB_ROOT can change while the server is running.
				staticHandler.serveAsset(w, req, resultsHTML)
				return
			}
			var links []string
			if req.Method == http.MethodGet && !hasRange(req.Header) {
				// Start the render-blocking CSS and entry module alongside the
				// result fetch, before the HTML parser discovers the fonts.
				resultLink := "<" + apiV1Prefix + "/results/" + id + ">; rel=preload; as=fetch; crossorigin"
				links = []string{resultLink, staticLinks}
			}
			page.serve(w, req, resultsHTML, valueNoStore, links...)
		}
		mux.HandleFunc("GET /results/{id}", r.applyRateLimit(resultsPageHandler))
	}
	if home, ok := staticHandler.embedded[homeHTML]; ok {
		// Start styles, modules and the readiness ping before the scene image.
		// WEB_ROOT may use different URLs and stays on the static handler.
		homeLink := strings.Join([]string{
			styleLink, brandingLink,
			"<" + release.url("openbyte.js") + ">; rel=modulepreload",
			"<" + release.url("state.js") + ">; rel=modulepreload",
			"<" + apiV1Prefix + "/ping?meta=1>; rel=preload; as=fetch; crossorigin",
		}, ", ")
		serveHome := func(w http.ResponseWriter, req *http.Request) {
			var links []string
			// ServeMux can also match an escaped slash on the root route.
			if req.Method == http.MethodGet && (req.URL.Path == "/" || req.URL.Path == "/"+homeHTML) {
				links = []string{homeLink, r.themes.active.Load().preload}
				if links[1] == "" {
					links = links[:1]
				}
			}
			home.serve(w, req, homeHTML, valueNoStore, links...)
		}
		mux.HandleFunc("GET /{$}", serveHome)
		mux.HandleFunc("GET /"+homeHTML, serveHome)
	}
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		// The static allowlist intentionally cleans paths before resolving assets.
		// Apply the privacy policy first so aliases cannot bypass an operator URL.
		if (req.Method == http.MethodGet || req.Method == http.MethodHead) && isPrivacyPath(req.URL.Path) {
			privacyHandler(w, req)
			return
		}
		staticHandler.ServeHTTP(w, req)
	}))

	handler := rejectBodylessRequestBodies(mux)
	handler = SecurityHeadersMiddleware(handler)
	return r.LoggingMiddleware(handler)
}

func (r *Router) ping(w http.ResponseWriter, req *http.Request) {
	// Keep each field independently appendable and local to this response.
	h := w.Header()
	var fields []string
	if origins := req.Header["Origin"]; len(origins) > 0 && origins[0] != "" {
		fields = []string{valueNoStore, contentTypeJSON, "*"}
		h["Access-Control-Allow-Origin"] = fields[2:3:3]
	} else {
		fields = []string{valueNoStore, contentTypeJSON}
	}
	h[headerCacheControl] = fields[:1:1]
	h[headerContentType] = fields[1:2:2]

	// Keep the bytes private until Write returns and erase the client IP
	// before allowing another request to reuse the buffer.
	live := r.live.Load()
	buf := live.pingBuffers.Get().(*[]byte)
	payload := r.appendPingJSON((*buf)[:0], req, live.pingMetadata)
	writeJSONBody(w, payload, http.StatusOK)
	clear(*buf)
	live.pingBuffers.Put(buf)
}

const pingPrefix = `{"client_ip":"`

func (r *Router) appendPingJSON(buf []byte, req *http.Request, serverMetadata string) []byte {
	// The browser uses exactly meta=1. Preserve URL.Query's handling of
	// escaped parameters and repeated keys for other clients.
	var metadata string
	if q := req.URL.RawQuery; q == "meta=1" || (q != "" && req.URL.Query().Get("meta") == "1") {
		metadata = serverMetadata
	}

	ip, literal, _ := r.clientIPResolver.resolve(req)
	buf = append(buf, pingPrefix...)
	// Appending copies canonical text, even when it came from a proxy chain.
	if literal != "" {
		buf = append(buf, literal...)
	} else if ip.IsValid() && ip.Zone() == "" {
		buf = ip.AppendTo(buf)
	} else {
		buf = append(buf, unknownClientIP...)
	}
	buf = append(buf, '"')
	buf = append(buf, metadata...)
	return append(buf, '}')
}

func (r *Router) HealthCheck(w http.ResponseWriter, req *http.Request) {
	setJSONContentType(w.Header())
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(healthJSON); err != nil {
		slog.Warn("health: write response", "error", err)
	}
}
