package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/saveenergy/openbyte/internal/config"
	"github.com/saveenergy/openbyte/internal/results"
	"github.com/saveenergy/openbyte/web"
)

type themeSnapshot struct {
	theme         results.Theme
	logos         *themeLogos
	css           cachedContent
	withImpressum func() cachedContent
	preload       string
	themeOnce     sync.Once
	themeJSON     []byte
}

func newThemeSnapshot(theme results.Theme, logos *themeLogos, css []byte) *themeSnapshot {
	return &themeSnapshot{
		theme: theme, logos: logos, css: newCachedContent(css, len(css) > 1024),
		withImpressum: sync.OnceValue(func() cachedContent {
			data := append(css[:len(css):len(css)], impressumCSS...)
			return newCachedContent(data, len(data) > 1024)
		}),
	}
}

// The public path reads one immutable snapshot. Only publishers wait for
// SQLite, and the publication order must match the order of durable writes.
type siteThemes struct {
	active         atomic.Pointer[themeSnapshot]
	writeMu        sync.Mutex
	store          *results.Store
	defaults       *themeSnapshot
	presets        []results.Theme
	embedded       bool
	logoUploadMu   sync.Mutex
	defaultPalette config.BrandPalette
	presetsOnce    sync.Once
	presetsJSON    []byte
}

const (
	classicPreset = iota
	orbitPreset
	bloomPreset
	currentPreset
)

func newSiteThemes(cfg *config.Config, store *results.Store) *siteThemes {
	palette, _ := cfg.BrandPalette()
	classic := results.Theme{Name: "classic", PrimaryDark: "#00d4aa", PrimaryLight: "#00796b", SecondaryDark: "#667eea", SecondaryLight: "#667eea"}
	if palette.HasPrimary {
		classic.PrimaryDark, classic.PrimaryLight = palette.Dark.Primary, palette.Light.Primary
	}
	if palette.HasSecondary {
		classic.SecondaryDark, classic.SecondaryLight = palette.Dark.Secondary, palette.Light.Secondary
	}
	s := &siteThemes{
		embedded: cfg.WebRoot == "",
		store:    store,
		presets: []results.Theme{
			classicPreset: classic,
			orbitPreset:   {Name: "orbit", PrimaryDark: "#95eaff", PrimaryLight: "#115b9c", SecondaryDark: "#c5b6ff", SecondaryLight: "#6347bd"},
			bloomPreset:   {Name: "bloom", PrimaryDark: "#ffda55", PrimaryLight: "#501735", SecondaryDark: "#d1b5ff", SecondaryLight: "#782555"},
			currentPreset: {Name: "current", PrimaryDark: "#88bbff", PrimaryLight: "#075ed5", SecondaryDark: "#c7a6ff", SecondaryLight: "#7037c3"},
		},
	}
	logos := &themeLogos{light: deploymentLogo(cfg, "light")}
	if cfg.BrandLogoPathDark != "" {
		logos.dark = deploymentLogo(cfg, "dark")
	}
	s.defaultPalette = palette
	s.defaults = newThemeSnapshot(classic, logos, renderBrandingCSS(new(bytes.Buffer), palette, logos.visible(), false))
	s.active.Store(s.defaults)
	if store != nil {
		saved, err := store.LoadThemeWithDefaults(context.Background(),
			logos.light.deploymentMatcher(), logos.dark.deploymentMatcher())
		if err != nil {
			slog.Warn("theme: could not read saved theme, using deployment defaults", "error", err)
		} else if saved != nil {
			// The store already compared each image with its deployment default.
			logos, err := s.mergeLogos(s.defaults.logos, saved.LogoMode, saved.LogoLight, saved.LogoDark, false)
			if err != nil {
				slog.Warn("theme: invalid saved logo, using deployment logo")
				logos = s.defaults.logos
			}
			// Retired presets fall back to Classic with the user's logo. Leave the
			// stored selection intact until an explicit edit, so rollback is safe.
			theme := saved.Theme
			if theme.Name == "nebelwald" || theme.Name == "feldberg" {
				theme = classic
			}
			if snapshot, err := s.render(theme, logos); err == nil {
				s.active.Store(snapshot)
			} else {
				slog.Warn("theme: invalid saved theme, using deployment defaults")
			}
		}
	}
	return s
}

type themeStyle func(embedded bool) ([]byte, error)

// Share only the fixed source files. A process can host routers with
// different URL policies, so load each representation independently.
var (
	designCSS  = themeStylesheet("design")
	orbitCSS   = themeStylesheet("orbit")
	bloomCSS   = themeStylesheet("bloom")
	currentCSS = themeStylesheet("current")
)

func themeStylesheet(name string) themeStyle {
	read := func() ([]byte, error) { return web.ThemeFiles.ReadFile("themes/" + name + ".css") }
	local := sync.OnceValues(read)
	release := sync.OnceValues(func() ([]byte, error) {
		data, err := read()
		if err != nil {
			return nil, err
		}
		return embeddedRelease().rewriteCSS(data), nil
	})
	return func(embedded bool) ([]byte, error) {
		if embedded {
			return release()
		}
		return local()
	}
}

// Previews and publications share validation and layer selection. Only a
// published theme needs its own permanent CSS, gzip cache and preload link.
type preparedTheme struct {
	theme   results.Theme
	palette config.BrandPalette
	layers  [2][]byte
}

func (s *siteThemes) prepare(t results.Theme) (preparedTheme, error) {
	cfg := config.Config{
		BrandPrimaryColorDark: t.PrimaryDark, BrandPrimaryColorLight: t.PrimaryLight,
		BrandSecondaryColorDark: t.SecondaryDark, BrandSecondaryColorLight: t.SecondaryLight,
	}
	palette, _, err := cfg.ParseBrandPalette()
	if err != nil || !palette.HasPrimary || !palette.HasSecondary {
		return preparedTheme{}, errors.New("invalid colors")
	}
	t.PrimaryDark, t.PrimaryLight = palette.Dark.Primary, palette.Light.Primary
	t.SecondaryDark, t.SecondaryLight = palette.Dark.Secondary, palette.Light.Secondary
	if t == s.presets[classicPreset] {
		palette = s.defaultPalette
	}

	prepared := preparedTheme{theme: t, palette: palette}
	var style themeStyle
	switch t.Name {
	case "classic":
		return prepared, nil
	case "orbit":
		style = orbitCSS
	case "bloom":
		style = bloomCSS
	case "current":
		style = currentCSS
	default:
		return preparedTheme{}, errors.New("unknown theme")
	}
	for i, layer := range [...]themeStyle{designCSS, style} {
		data, err := layer(s.embedded)
		if err != nil {
			return preparedTheme{}, err
		}
		prepared.layers[i] = data
	}
	return prepared, nil
}

func (s *siteThemes) render(t results.Theme, logos *themeLogos) (*themeSnapshot, error) {
	prepared, err := s.prepare(t)
	if err != nil {
		return nil, err
	}
	t = prepared.theme
	if t == s.defaults.theme && logos == s.defaults.logos {
		return s.defaults, nil
	}
	css := renderBrandingCSS(new(bytes.Buffer), prepared.palette, logos.visible(), false, prepared.layers[:]...)
	snapshot := newThemeSnapshot(t, logos, css)
	if s.embedded && t.Name != "classic" {
		snapshot.preload = "<" + embeddedRelease().url("themes/"+t.Name+".webp") + ">; rel=preload; as=image"
		// A CSS mask uses anonymous CORS even when its URL is same-origin.
		if t.Name == "bloom" {
			snapshot.preload += "; crossorigin=anonymous"
		}
	}
	return snapshot, nil
}

func (s *siteThemes) publish(ctx context.Context, edit *themeEdit) (*themeSnapshot, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	snapshot := s.defaults
	if edit != nil {
		logos, err := s.resolveLogos(s.active.Load().logos, edit.Logo, edit.light, edit.dark)
		if err != nil {
			return nil, errInvalidLogo
		}
		snapshot, err = s.render(edit.Theme, logos)
		if err != nil {
			return nil, errInvalidTheme
		}
	}
	if err := s.save(ctx, snapshot, edit == nil || edit.Logo != ""); err != nil {
		return nil, err
	}
	s.active.Store(snapshot)
	return snapshot, nil
}

func (s *siteThemes) save(ctx context.Context, snapshot *themeSnapshot, replaceLogo bool) error {
	if snapshot == s.defaults {
		return s.store.SaveTheme(ctx, nil, replaceLogo)
	}
	logos := snapshot.logos
	if !replaceLogo || logos == s.defaults.logos {
		return s.store.SaveTheme(ctx, &results.SavedTheme{Theme: snapshot.theme}, replaceLogo)
	}

	// Persist the complete pair, including any deployment image that a
	// partial edit kept. SaveTheme reads both images synchronously.
	return logos.light.withBytes(func(light []byte) error {
		return logos.dark.withBytes(func(dark []byte) error {
			return s.store.SaveTheme(ctx, &results.SavedTheme{
				Theme: snapshot.theme, LogoMode: logos.mode(),
				LogoLight: light, LogoDark: dark,
			}, true)
		})
	})
}
