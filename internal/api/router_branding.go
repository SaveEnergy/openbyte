package api

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/saveenergy/openbyte/internal/config"
)

const (
	brandingCSSContentType = "text/css; charset=utf-8"
	brandingCSSPath        = "/branding.css"
	brandingLogoPath       = "/branding/logo"
)

// renderBrandingCSS produces the deployment-configured presentation overrides
// served at /branding.css: brand colors, the header logo swap, and the footer
// legal-notice link that only configured deployments show.
func renderBrandingCSS(palette config.BrandPalette, colorsConfigured, logoConfigured, impressumConfigured bool) []byte {
	if !colorsConfigured && !logoConfigured && !impressumConfigured {
		return nil
	}

	var css strings.Builder
	if logoConfigured {
		css.WriteString(".brand-wordmark { display: none; }\n")
		css.WriteString(".brand-logo { display: block; }\n")
	}
	if impressumConfigured {
		css.WriteString(".footer-impressum { display: contents; }\n")
	}
	if colorsConfigured {
		css.WriteString(":root {\n")
		writeBrandTheme(&css, palette.Dark, palette.HasPrimary, palette.HasSecondary, "  ")
		css.WriteString("}\n")
		css.WriteString("@media (prefers-color-scheme: light) {\n")
		css.WriteString("  :root:not([data-theme=\"dark\"]) {\n")
		writeBrandTheme(&css, palette.Light, palette.HasPrimary, palette.HasSecondary, "    ")
		css.WriteString("  }\n}\n")
		css.WriteString(":root[data-theme=\"light\"] {\n")
		writeBrandTheme(&css, palette.Light, palette.HasPrimary, palette.HasSecondary, "  ")
		css.WriteString("}\n")
	}
	return []byte(css.String())
}

func writeBrandTheme(
	css *strings.Builder,
	theme config.BrandTheme,
	hasPrimary bool,
	hasSecondary bool,
	indent string,
) {
	if hasPrimary {
		writeCSSVariable(css, indent, "brand-primary", theme.Primary)
		writeCSSVariable(css, indent, "brand-secondary", theme.AccentSecondary)
		writeCSSVariable(css, indent, "on-brand", theme.OnBrand)
		writeCSSVariable(css, indent, "accent-primary", theme.Primary)
		writeCSSVariable(css, indent, "accent-secondary", theme.AccentSecondary)
		writeCSSVariable(css, indent, "accent-glow", theme.AccentGlow)
		writeCSSVariable(css, indent, "ambient-primary", theme.AmbientPrimary)
		writeCSSVariable(css, indent, "download-color", theme.Primary)
	}
	if hasSecondary {
		writeCSSVariable(css, indent, "ambient-secondary", theme.AmbientSecondary)
		writeCSSVariable(css, indent, "upload-color", theme.Secondary)
	}
}

func writeCSSVariable(css *strings.Builder, indent, name, value string) {
	fmt.Fprintf(css, "%s--%s: %s;\n", indent, name, value)
}

func (r *Router) serveBrandingCSS(w http.ResponseWriter, req *http.Request) {
	css := r.themes.active.Load().css.selectBody(req.Header, hasRange(req.Header))
	writeBrandingAsset(w, req, css, brandingCSSContentType)
}

func (r *Router) serveBrandLogo(w http.ResponseWriter, req *http.Request) {
	logos := r.themes.active.Load().logos
	logo := logos.light
	if req.URL.Query().Get("theme") == "dark" && len(logos.dark.Data) > 0 {
		logo = logos.dark
	}
	if len(logo.Data) == 0 || logo.ContentType == "" {
		w.Header().Set(headerCacheControl, valueNoStore)
		http.NotFound(w, req)
		return
	}
	writeBrandingAsset(w, req, newAssetBody(logo.Data), logo.ContentType)
}

func writeBrandingAsset(
	w http.ResponseWriter,
	req *http.Request,
	body assetBody,
	contentType string,
) {
	body.setHeaders(w.Header(), contentType, valueNoStore, false)
	w.WriteHeader(http.StatusOK)
	if req.Method == http.MethodHead || len(body.data) == 0 {
		return
	}
	if _, err := w.Write(body.data); err != nil {
		slog.Warn("branding: write asset", "path", req.URL.Path, "error", err)
	}
}
