package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/saveenergy/openbyte/internal/config"
	"github.com/saveenergy/openbyte/internal/results"
)

type Router struct {
	pingMetadata     string
	pingBuffers      *sync.Pool
	themes           *siteThemes
	impressumURL     string
	privacyURL       string
	speedtest        *SpeedTestHandler
	resultsHandler   *resultHandler
	limiter          *RateLimiter
	clientIPResolver *ClientIPResolver
	webFS            http.FileSystem
}

func NewRouter(cfg *config.Config, resultsStore *results.Store) *Router {
	if cfg == nil {
		cfg = config.DefaultConfig()
	}
	return PrepareRouter(cfg)(PrepareStoreHandlers(cfg, resultsStore))
}

// StoreHandlers groups the two router dependencies that need an open store.
type StoreHandlers struct {
	themes  *siteThemes
	results *resultHandler
}

// PrepareStoreHandlers restores the saved theme before routes become visible.
func PrepareStoreHandlers(cfg *config.Config, store *results.Store) StoreHandlers {
	return StoreHandlers{themes: newSiteThemes(cfg, store), results: newResultHandler(store)}
}

// PrepareRouter builds the transfer handler while the server opens SQLite.
// Call the returned constructor once with the completed store handlers.
func PrepareRouter(cfg *config.Config) func(StoreHandlers) *Router {
	// Valid configuration is whole seconds. Invalid direct callers get the
	// safest usable limit instead of widening a truncated value to 300 seconds.
	maxDur := max(1, int(cfg.MaxTestDuration/time.Second))
	resolver := NewClientIPResolver(cfg)
	speedtest := NewSpeedTestHandler(cfg.MaxConcurrentTransfers, maxDur, cfg.MaxConcurrentPerIP, resolver)

	return func(handlers StoreHandlers) *Router {
		return newRouter(cfg, handlers, speedtest)
	}
}

func newRouter(cfg *config.Config, handlers StoreHandlers, speedtest *SpeedTestHandler) *Router {
	serverName := strings.TrimSpace(cfg.ServerName)
	if serverName == "" {
		serverName = config.DefaultServerName
	}
	// The name is constant for this router. Let encoding/json escape it once.
	nameJSON, _ := json.Marshal(serverName)
	metadata := `,"server_name":` + string(nameJSON)
	// Allow for a full IPv6 address, the closing quote and the closing brace.
	pingSize := len(pingPrefix) + 39 + len(metadata) + 2

	var webFS http.FileSystem
	if cfg.WebRoot != "" {
		webFS = http.Dir(cfg.WebRoot)
	}
	return &Router{
		pingMetadata: metadata,
		pingBuffers: &sync.Pool{New: func() any {
			buf := make([]byte, pingSize)
			return &buf
		}},
		themes:           handlers.themes,
		impressumURL:     cfg.ImpressumURL,
		privacyURL:       cfg.PrivacyURL,
		speedtest:        speedtest,
		resultsHandler:   handlers.results,
		limiter:          NewRateLimiter(cfg),
		clientIPResolver: speedtest.clientIPResolver,
		webFS:            webFS,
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
	mux.HandleFunc("GET "+apiV1Prefix+"/download", r.speedtest.Download)
	mux.HandleFunc("POST "+apiV1Prefix+"/upload", r.speedtest.Upload)
	mux.HandleFunc("GET "+apiV1Prefix+"/ping", r.ping)

	mux.HandleFunc("GET /health", r.HealthCheck)
	r.registerThemeAdmin(mux)
	mux.HandleFunc("GET "+brandingCSSPath, r.serveBrandingCSS)
	mux.HandleFunc("GET "+brandingLogoPath, r.serveBrandLogo)
	mux.HandleFunc("GET "+impressumPath, legalRedirect(r.impressumURL, legalNotFound))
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
	buf := r.pingBuffers.Get().(*[]byte)
	payload := r.appendPingJSON((*buf)[:0], req)
	writeJSONBody(w, payload, http.StatusOK)
	clear(*buf)
	r.pingBuffers.Put(buf)
}

const pingPrefix = `{"client_ip":"`

func (r *Router) appendPingJSON(buf []byte, req *http.Request) []byte {
	// The browser uses exactly meta=1. Preserve URL.Query's handling of
	// escaped parameters and repeated keys for other clients.
	var metadata string
	if q := req.URL.RawQuery; q == "meta=1" || (q != "" && req.URL.Query().Get("meta") == "1") {
		metadata = r.pingMetadata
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
