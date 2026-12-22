package api

import (
	"bytes"
	"log/slog"
	"net/http"

	"github.com/saveenergy/openbyte/internal/config"
)

const (
	impressumCSS           = ".footer-impressum { display: contents; }\n"
	brandingCSSContentType = "text/css; charset=utf-8"
	brandingCSSPath        = "/branding.css"
	brandingLogoPath       = "/branding/logo"
)

// The returned bytes belong to css. Append the scene layers in cascade order.
func renderBrandingCSS(css *bytes.Buffer, palette config.BrandPalette, logoConfigured, impressumConfigured bool, styles ...[]byte) []byte {
	colorsConfigured := palette.HasPrimary || palette.HasSecondary
	size := 0
	if colorsConfigured {
		size = 1280 // Approximate space for the dark and two light rule sets.
	} else if logoConfigured || impressumConfigured {
		size = 128
	}
	for _, data := range styles {
		size += len(data)
	}
	css.Grow(size)
	if logoConfigured {
		css.WriteString(".brand-wordmark { display: none; }\n")
		css.WriteString(".brand-logo { display: block; }\n")
	}
	if colorsConfigured {
		css.WriteString(":root {\n")
		writeBrandTheme(css, palette.Dark, palette.HasPrimary, palette.HasSecondary, "  ")
		css.WriteString("}\n")
		css.WriteString("@media (prefers-color-scheme: light) {\n")
		css.WriteString("  :root:not([data-theme=\"dark\"]) {\n")
		writeBrandTheme(css, palette.Light, palette.HasPrimary, palette.HasSecondary, "    ")
		css.WriteString("  }\n}\n")
		css.WriteString(":root[data-theme=\"light\"] {\n")
		writeBrandTheme(css, palette.Light, palette.HasPrimary, palette.HasSecondary, "  ")
		css.WriteString("}\n")
	}
	for _, data := range styles {
		css.Write(data)
	}
	if impressumConfigured {
		css.WriteString(impressumCSS)
	}
	return css.Bytes()
}

func writeBrandTheme(
	css *bytes.Buffer,
	theme config.BrandTheme,
	hasPrimary bool,
	hasSecondary bool,
	indent string,
) {
	data := css.AvailableBuffer()
	if hasPrimary {
		data = appendCSSVariable(data, indent, "--brand-primary: ", theme.Primary)
		data = appendCSSVariable(data, indent, "--brand-secondary: ", theme.AccentSecondary)
		data = appendCSSVariable(data, indent, "--on-brand: ", theme.OnBrand)
		data = appendCSSVariable(data, indent, "--accent-primary: ", theme.Primary)
		data = appendCSSVariable(data, indent, "--accent-secondary: ", theme.AccentSecondary)
		data = appendCSSVariable(data, indent, "--accent-glow: ", theme.AccentGlow)
		data = appendCSSVariable(data, indent, "--ambient-primary: ", theme.AmbientPrimary)
		data = appendCSSVariable(data, indent, "--download-color: ", theme.Primary)
	}
	if hasSecondary {
		data = appendCSSVariable(data, indent, "--ambient-secondary: ", theme.AmbientSecondary)
		data = appendCSSVariable(data, indent, "--upload-color: ", theme.Secondary)
	}
	css.Write(data)
}

func appendCSSVariable(data []byte, indent, property, value string) []byte {
	data = append(data, indent...)
	data = append(data, property...)
	data = append(data, value...)
	return append(data, ";\n"...)
}

func (r *Router) serveBrandingCSS(w http.ResponseWriter, req *http.Request) {
	theme := r.themes.active.Load()
	css := theme.css
	if r.live.Load().settings.Active.ImpressumURL != "" {
		css = theme.withImpressum()
	}
	writeBrandingAsset(w, req, css.selectBody(req.Header, hasRange(req.Header)), brandingCSSContentType)
}

func (r *Router) serveBrandLogo(w http.ResponseWriter, req *http.Request) {
	logos := r.themes.active.Load().logos
	logo := &logos.light
	if logos.dark.contentType != "" && wantsDarkLogo(req) {
		logo = &logos.dark
	}
	if logo.contentType == "" {
		w.Header().Set(headerCacheControl, valueNoStore)
		http.NotFound(w, req)
		return
	}
	if !writeBrandingHeaders(w, req, assetBody{length: logo.length}, logo.contentType) {
		return
	}
	var err error
	if logo.deployment != nil {
		_, err = logo.deployment.WriteTo(w)
	} else {
		_, err = w.Write(logo.data)
	}
	if err != nil {
		slog.Warn("branding: write asset", "path", req.URL.Path, "error", err)
	}
}

func wantsDarkLogo(req *http.Request) bool {
	// The page requests the plain URL or ?theme=dark. Preserve Query's
	// decoding and first-value semantics for other clients.
	switch req.URL.RawQuery {
	case "", "theme=light":
		return false
	case "theme=dark":
		return true
	default:
		return req.URL.Query().Get("theme") == "dark"
	}
}

func writeBrandingHeaders(w http.ResponseWriter, req *http.Request, body assetBody, contentType string) bool {
	body.setHeaders(w.Header(), contentType, valueNoStore, false)
	w.WriteHeader(http.StatusOK)
	return req.Method != http.MethodHead
}

func writeBrandingAsset(
	w http.ResponseWriter,
	req *http.Request,
	body assetBody,
	contentType string,
) {
	if !writeBrandingHeaders(w, req, body, contentType) || len(body.data) == 0 {
		return
	}
	if _, err := w.Write(body.data); err != nil {
		slog.Warn("branding: write asset", "path", req.URL.Path, "error", err)
	}
}
