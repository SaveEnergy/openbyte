package api

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/saveenergy/openbyte/internal/config"
	"github.com/saveenergy/openbyte/internal/results"
)

type Router struct {
	serverName       string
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
	var webFS http.FileSystem
	if cfg.WebRoot != "" {
		webFS = http.Dir(cfg.WebRoot)
	}
	return &Router{
		serverName:       serverName,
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
	staticHandler := staticCacheMiddleware(newStaticAllowlistHandler(r.webFS))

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
		respondJSON(w, map[string]string{"error": errNotFound}, http.StatusNotFound)
	})

	if r.resultsHandler != nil {
		resultsPageHandler := func(w http.ResponseWriter, req *http.Request) {
			id := req.PathValue("id")
			if !validResultID(id) {
				http.NotFound(w, req)
				return
			}
			// Start the existing same-origin fetch alongside the scripts. The
			// page stays identical for every ID and the API remains no-store.
			if r.webFS == nil && req.Method == http.MethodGet && req.Header.Get("Range") == "" {
				w.Header().Add("Link", "<"+apiV1Prefix+"/results/"+id+">; rel=preload; as=fetch; crossorigin")
			}
			staticReq := req.Clone(req.Context())
			staticReq.URL.Path = "/" + resultsHTML
			staticReq.URL.RawPath = ""
			staticHandler.ServeHTTP(w, staticReq)
		}
		mux.HandleFunc("GET /results/{id}", r.applyRateLimit(resultsPageHandler))
	}
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		// The static allowlist intentionally cleans paths before resolving assets.
		// Apply the privacy policy first so aliases cannot bypass an operator URL.
		if (req.Method == http.MethodGet || req.Method == http.MethodHead) && isPrivacyPath(req.URL.Path) {
			r.servePrivacy(w, req, staticHandler)
			return
		}
		// Start the active scene alongside the page modules, before the
		// browser discovers its background URL in the branding stylesheet.
		if r.webFS == nil && req.Method == http.MethodGet && (req.URL.Path == "/" || req.URL.Path == "/index.html") {
			switch r.themes.active.Load().theme.Name {
			case "nebelwald":
				w.Header().Add("Link", "</themes/nebelwald.webp?dusk>; rel=preload; as=image")
			case "feldberg":
				w.Header().Add("Link", "</themes/feldberg.webp>; rel=preload; as=image")
			}
		}
		staticHandler.ServeHTTP(w, req)
	}))

	handler := rejectBodylessRequestBodies(mux)
	handler = SecurityHeadersMiddleware(handler)
	return r.LoggingMiddleware(handler)
}

type pingResponse struct {
	ClientIP   string `json:"client_ip"`
	ServerName string `json:"server_name,omitempty"`
}

func (r *Router) ping(w http.ResponseWriter, req *http.Request) {
	serverName := ""
	if req.URL.RawQuery != "" && req.URL.Query().Get("meta") == "1" {
		serverName = r.serverName
	}
	w.Header().Set(headerCacheControl, valueNoStore)
	if req.Header.Get("Origin") != "" {
		w.Header().Set("Access-Control-Allow-Origin", "*")
	}
	respondJSON(w, pingResponse{
		ClientIP:   r.resolveClientIP(req),
		ServerName: serverName,
	}, http.StatusOK)
}

func (r *Router) HealthCheck(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte(`{"status":"ok"}`)); err != nil {
		slog.Warn("health: write response", "error", err)
	}
}

func (r *Router) resolveClientIP(req *http.Request) string {
	if r.clientIPResolver == nil {
		return ipString(parseRemoteIP(req.RemoteAddr))
	}
	return r.clientIPResolver.FromRequest(req)
}
