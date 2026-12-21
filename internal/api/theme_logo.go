package api

import (
	"bytes"
	"errors"
	"io"
	"net/http"

	"github.com/saveenergy/openbyte/internal/config"
	"github.com/saveenergy/openbyte/internal/results"
)

var (
	errInvalidLogo  = errors.New("invalid logo")
	errInvalidTheme = errors.New("invalid theme or color contrast")
)

const (
	maxThemeBytes    = 1024
	maxLogoFormBytes = 2*config.MaxBrandLogoBytes + 4096
)

type themeEdit struct {
	results.Theme
	Logo        string `json:"logo,omitempty"`
	light, dark []byte
}

// Keep the decimal content length with the validated image bytes.
type themeLogo struct {
	assetBody
	contentType string
}

func newThemeLogo(logo config.BrandLogo) themeLogo {
	return themeLogo{assetBody: newAssetBody(logo.Data), contentType: logo.ContentType}
}

// A missing dark variant uses the same logo for both modes.
type themeLogos struct {
	light, dark themeLogo
}

func (l *themeLogos) visible() bool { return len(l.light.data) != 0 }

func (l *themeLogos) mode() string {
	if !l.visible() {
		return "wordmark"
	}
	if len(l.dark.data) == 0 {
		return "single"
	}
	return "pair"
}

// Omitted parts keep the corresponding validated image. No submitted path,
// filename, MIME type or URL is used to locate or serve a logo.
func (s *siteThemes) resolveLogos(current *themeLogos, mode string, light, dark []byte) (*themeLogos, error) {
	switch mode {
	case "", "wordmark":
		if light != nil || dark != nil {
			return nil, errInvalidLogo
		}
		if mode == "" {
			return current, nil
		}
		if !s.defaults.logos.visible() {
			return s.defaults.logos, nil
		}
		return &themeLogos{}, nil
	case "single":
		if dark != nil {
			return nil, errInvalidLogo
		}
	case "pair":
		if light != nil && dark != nil {
			l, d, err := config.ParseBrandLogoPair(light, dark)
			if err != nil {
				return nil, err
			}
			return &themeLogos{light: newThemeLogo(l), dark: newThemeLogo(d)}, nil
		}
	default:
		return nil, errInvalidLogo
	}
	next := *current
	if light != nil {
		logo, err := config.ParseBrandLogo(light)
		if err != nil {
			return nil, err
		}
		next.light = newThemeLogo(logo)
	}
	if dark != nil {
		logo, err := config.ParseBrandLogo(dark)
		if err != nil {
			return nil, err
		}
		next.dark = newThemeLogo(logo)
	}
	if mode == "single" {
		next.dark = themeLogo{}
	}
	if next.mode() != mode {
		return nil, errInvalidLogo
	}
	return &next, nil
}

// Stream only the three known fields into memory. The total request cap also
// bounds headers, boundaries and trailing data. Never spool uploads to disk.
func readLogoForm(w http.ResponseWriter, r *http.Request, edit *themeEdit) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxLogoFormBytes)
	reader, err := r.MultipartReader()
	if err != nil {
		return err
	}
	var theme []byte
	for {
		part, err := reader.NextRawPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		var dest *[]byte
		limit := int64(config.MaxBrandLogoBytes)
		switch part.FormName() {
		case "theme":
			dest, limit = &theme, maxThemeBytes
		case "light":
			dest = &edit.light
		case "dark":
			dest = &edit.dark
		default:
			return errInvalidLogo
		}
		if *dest != nil {
			return errInvalidLogo
		}
		*dest, err = io.ReadAll(io.LimitReader(part, limit+1))
		if err != nil {
			return err
		}
		if int64(len(*dest)) > limit {
			return &http.MaxBytesError{Limit: limit}
		}
		if len(*dest) == 0 {
			return errInvalidLogo
		}
	}
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		return err
	}
	if theme == nil || (edit.light == nil && edit.dark == nil) {
		return errInvalidLogo
	}
	return decodeObject(bytes.NewReader(theme), edit)
}
