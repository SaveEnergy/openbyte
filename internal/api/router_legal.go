package api

import (
	"net/http"
	"path"
	"strings"
)

// The Impressum (legal notice) is operator-specific content that openByte
// cannot author. When IMPRESSUM_URL is configured, /impressum redirects to the
// operator's document and /branding.css unhides the footer link that points
// here; unconfigured deployments keep the route as a 404 and the link hidden.
const impressumPath = "/impressum"
const privacyPath = "/privacy"

func (r *Router) serveImpressumRedirect(w http.ResponseWriter, req *http.Request) {
	w.Header().Set(headerCacheControl, valueNoStore)
	if r.impressumURL == "" {
		http.NotFound(w, req)
		return
	}
	http.Redirect(w, req, r.impressumURL, http.StatusFound)
}

// PRIVACY_URL lets each deployment provide the controller-specific Article 13
// notice that generic self-hosted software cannot author. Without it, /privacy
// serves openByte's bundled technical data-handling summary.
func (r *Router) privacyHandler(static *staticAssetHandler) http.HandlerFunc {
	const name = "privacy.html"
	page, embedded := static.embedded[name]
	return func(w http.ResponseWriter, req *http.Request) {
		p := req.URL.Path
		direct := p == privacyPath || p == privacyPath+"/" || p == "/"+name || p == "/"+name+"/"
		switch {
		case !direct && !isPrivacyPath(p):
			// The /privacy/ pattern also matches unrelated nested paths.
			w.Header().Set(headerCacheControl, valueNoStore)
			http.NotFound(w, req)
		case r.privacyURL != "":
			w.Header().Set(headerCacheControl, valueNoStore)
			http.Redirect(w, req, r.privacyURL, http.StatusFound)
		case !direct:
			// Aliases still need the static handler's asset-root checks.
			static.ServeHTTP(w, req)
		case embedded:
			page.serve(w, req, name, valueNoStore)
		default:
			static.serveAsset(w, req, name)
		}
	}
}

func isPrivacyPath(requestPath string) bool {
	// Cleaning can remove segments but cannot introduce a privacy segment.
	if !strings.Contains(requestPath, privacyPath) {
		return false
	}
	cleanPath := path.Clean(requestPath)
	return cleanPath == privacyPath || cleanPath == privacyPath+".html"
}
