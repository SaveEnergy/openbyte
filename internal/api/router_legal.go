package api

import (
	"bytes"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// The Impressum (legal notice) is operator-specific content that openByte
// cannot author. When IMPRESSUM_URL is configured, /impressum redirects to the
// operator's document and /branding.css unhides the footer link that points
// here; unconfigured deployments keep the route as a 404 and the link hidden.
const impressumPath = "/impressum"
const privacyPath = "/privacy"

func legalNotFound(w http.ResponseWriter, req *http.Request) {
	w.Header().Set(headerCacheControl, valueNoStore)
	http.NotFound(w, req)
}

// Let net/http escape the Location header and the HTML link separately.
type redirectPage struct {
	bytes.Buffer
	header http.Header
}

func (p *redirectPage) Header() http.Header { return p.header }
func (*redirectPage) WriteHeader(int)       {}

func legalRedirect(target string, unset http.HandlerFunc) http.HandlerFunc {
	if target == "" {
		return unset
	}
	// Validated URLs are absolute. Keep request-relative resolution for
	// callers that construct a router without validating the configuration.
	u, err := url.Parse(target)
	if err != nil || !u.IsAbs() {
		return func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set(headerCacheControl, valueNoStore)
			http.Redirect(w, req, target, http.StatusFound)
		}
	}

	page := &redirectPage{header: make(http.Header)}
	http.Redirect(page, &http.Request{Method: http.MethodGet, URL: u}, target, http.StatusFound)
	location, contentType := page.header.Get("Location"), page.header.Get(headerContentType)
	body := page.Bytes()
	return func(w http.ResponseWriter, req *http.Request) {
		h := w.Header()
		// Like http.Redirect, suppress the HTML if middleware set Content-Type.
		_, hadType := h[headerContentType]
		values := [...][1]string{{valueNoStore}, {location}, {contentType}}
		h[headerCacheControl] = values[0][:]
		h["Location"] = values[1][:]
		if !hadType {
			h[headerContentType] = values[2][:]
		}
		w.WriteHeader(http.StatusFound)
		if !hadType && req.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
	}
}

// PRIVACY_URL lets each deployment provide the controller-specific Article 13
// notice that generic self-hosted software cannot author. Without it, /privacy
// serves openByte's bundled technical data-handling summary.
func (r *Router) privacyHandler(static *staticAssetHandler) http.HandlerFunc {
	const name = "privacy.html"
	page, embedded := static.embedded[name]
	redirect := legalRedirect(r.privacyURL, nil)
	return func(w http.ResponseWriter, req *http.Request) {
		p := req.URL.Path
		direct := p == privacyPath || p == privacyPath+"/" || p == "/"+name || p == "/"+name+"/"
		switch {
		case !direct && !isPrivacyPath(p):
			// The /privacy/ pattern also matches unrelated nested paths.
			legalNotFound(w, req)
		case redirect != nil:
			redirect(w, req)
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
