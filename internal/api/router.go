package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/saveenergy/openbyte/internal/config"
	"github.com/saveenergy/openbyte/internal/results"
)

type Router struct {
	pingMetadata     string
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
	// Valid configuration is whole seconds. Invalid direct callers get the
	// safest usable limit instead of widening a truncated value to 300 seconds.
	maxDur := max(1, int(cfg.MaxTestDuration/time.Second))
	resolver := NewClientIPResolver(cfg)
	speedtest := NewSpeedTestHandler(cfg.MaxConcurrentTransfers, maxDur, cfg.MaxConcurrentPerIP, resolver)

	serverName := strings.TrimSpace(cfg.ServerName)
	if serverName == "" {
		serverName = config.DefaultServerName
	}
	// The name is constant for this router. Let encoding/json escape it once.
	nameJSON, _ := json.Marshal(serverName)
	var webFS http.FileSystem
	if cfg.WebRoot != "" {
		webFS = http.Dir(cfg.WebRoot)
	}
	return &Router{
		pingMetadata:     `,"server_name":` + string(nameJSON),
		themes:           newSiteThemes(cfg, resultsStore),
		impressumURL:     cfg.ImpressumURL,
		privacyURL:       cfg.PrivacyURL,
		speedtest:        speedtest,
		resultsHandler:   newResultHandler(resultsStore),
		limiter:          NewRateLimiter(cfg),
		clientIPResolver: resolver,
		webFS:            webFS,
	}
}

func (r *Router) SetupRoutes() http.Handler {
	mux := http.NewServeMux()
	staticHandler := newStaticAllowlistHandler(r.webFS)
	staticHandler.registerVersionedAssets(mux)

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
	mux.HandleFunc("GET "+impressumPath, r.serveImpressumRedirect)
	privacyHandler := func(w http.ResponseWriter, req *http.Request) {
		r.servePrivacy(w, req, staticHandler)
	}
	mux.HandleFunc("GET "+privacyPath, privacyHandler)
	mux.HandleFunc("GET "+privacyPath+"/", privacyHandler)
	mux.HandleFunc("GET "+privacyPath+".html", privacyHandler)
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, req *http.Request) {
		respondEncodedJSON(w, notFoundJSON, http.StatusNotFound)
	})

	styleLink := "<" + embeddedRelease.url("site.css") + ">; rel=preload; as=style"
	const brandingLink = "<" + brandingCSSPath + ">; rel=preload; as=style"
	if r.resultsHandler != nil {
		// Every share uses the same HTML. Only the data URL depends on the ID.
		page, embedded := staticHandler.embedded[resultsHTML]
		moduleLink := "<" + embeddedRelease.url("results.js") + ">; rel=modulepreload"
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
			if req.Method == http.MethodGet && !hasRange(req.Header) {
				h := w.Header()
				// Start the render-blocking CSS and entry module alongside the
				// result fetch, before the HTML parser discovers the fonts.
				resultLink := "<" + apiV1Prefix + "/results/" + id + ">; rel=preload; as=fetch; crossorigin"
				h["Link"] = append(h["Link"], resultLink, styleLink, brandingLink, moduleLink)
			}
			page.serve(w, req, resultsHTML, valueNoStore)
		}
		mux.HandleFunc("GET /results/{id}", r.applyRateLimit(resultsPageHandler))
	}
	homeLink := strings.Join([]string{
		styleLink, brandingLink,
		"<" + embeddedRelease.url("openbyte.js") + ">; rel=modulepreload",
		"<" + embeddedRelease.url("state.js") + ">; rel=modulepreload",
		"<" + apiV1Prefix + "/ping?meta=1>; rel=preload; as=fetch; crossorigin",
	}, ", ")
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		// The static allowlist intentionally cleans paths before resolving assets.
		// Apply the privacy policy first so aliases cannot bypass an operator URL.
		if (req.Method == http.MethodGet || req.Method == http.MethodHead) && isPrivacyPath(req.URL.Path) {
			r.servePrivacy(w, req, staticHandler)
			return
		}
		// Advertise the resources needed to enable GO before the large scene
		// image can occupy the connection. WEB_ROOT may use different URLs.
		if req.Method == http.MethodGet && (req.URL.Path == "/" || req.URL.Path == "/index.html") &&
			r.webFS == nil && !hasRange(req.Header) {
			h := w.Header()
			if scene := r.themes.active.Load().preload; scene != "" {
				h["Link"] = append(h["Link"], homeLink, scene)
			} else {
				h.Add("Link", homeLink)
			}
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
	writeJSONBody(w, r.pingJSON(req), http.StatusOK)
}

func (r *Router) pingJSON(req *http.Request) []byte {
	// The browser uses exactly meta=1. Preserve URL.Query's handling of
	// escaped parameters and repeated keys for other clients.
	var metadata string
	if q := req.URL.RawQuery; q == "meta=1" || (q != "" && req.URL.Query().Get("meta") == "1") {
		metadata = r.pingMetadata
	}

	const prefix = `{"client_ip":"`
	// Reserve room for the longest address in this family, the closing
	// quote, optional pre-encoded metadata and the closing brace.
	ip, _ := r.clientIPResolver.addrFromRequest(req)
	maxAddrLen := 15
	if ip.Is6() {
		maxAddrLen = 39
	}
	buf := make([]byte, 0, len(prefix)+maxAddrLen+len(metadata)+2)
	buf = append(buf, prefix...)
	// Only zone-free numeric addresses can go directly inside JSON quotes.
	if ip.IsValid() && ip.Zone() == "" {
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
	if _, err := w.Write([]byte(`{"status":"ok"}`)); err != nil {
		slog.Warn("health: write response", "error", err)
	}
}
