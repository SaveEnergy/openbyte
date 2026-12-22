package api

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strconv"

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

// Each image is either a read-only deployment snapshot or owned bytes
// from an upload or SQLite. Both cache the decimal length for GET and HEAD.
type themeLogo struct {
	data                []byte
	deployment          *config.LogoSnapshot
	contentType, length string
}

func newThemeLogo(logo config.BrandLogo) themeLogo {
	return themeLogo{data: logo.Data, contentType: logo.ContentType, length: strconv.Itoa(len(logo.Data))}
}

func deploymentLogo(cfg *config.Config, theme string) themeLogo {
	logo := cfg.BrandLogoSnapshot(theme)
	if logo.Len() == 0 {
		return themeLogo{}
	}
	return themeLogo{
		length:      strconv.Itoa(logo.Len()),
		contentType: logo.ContentType,
		deployment:  new(logo),
	}
}

func (l *themeLogo) deploymentMatcher() func([]byte) bool {
	if l.deployment == nil {
		return nil
	}
	return l.deployment.Equal
}

// A partial edit must persist the retained file too. Copy it once into the
// new override so later edits can use the same bytes as other saved images.
func (l *themeLogo) retainForStorage() {
	if l.deployment != nil {
		*l = newThemeLogo(l.deployment.Clone())
	}
}

// Reuse a full decode only for an exact match. For a deployment image,
// keep the override's own bytes so the next edit needn't clone the file.
func (l *themeLogo) reuseValidation(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	if l.deployment == nil {
		return bytes.Equal(l.data, data)
	}
	if !l.deployment.Equal(data) {
		return false
	}
	l.data, l.deployment = data, nil
	return true
}

// A missing dark variant uses the same logo for both modes.
type themeLogos struct {
	light, dark themeLogo
}

func (l *themeLogos) visible() bool { return l.light.contentType != "" }

func (l *themeLogos) mode() string {
	if !l.visible() {
		return "wordmark"
	}
	if l.dark.contentType == "" {
		return "single"
	}
	return "pair"
}

// Omitted parts keep the corresponding validated image. No submitted path,
// filename, MIME type or URL is used to locate or serve a logo.
func (s *siteThemes) resolveLogos(current *themeLogos, mode string, light, dark []byte) (*themeLogos, error) {
	return s.mergeLogos(current, mode, light, dark, true)
}

func (s *siteThemes) mergeLogos(current *themeLogos, mode string, light, dark []byte, compare bool) (*themeLogos, error) {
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
	case "single", "pair":
		if mode == "single" && dark != nil {
			return nil, errInvalidLogo
		}
	default:
		return nil, errInvalidLogo
	}
	next := *current
	checkLight := light != nil && (!compare || !next.light.reuseValidation(light))
	checkDark := dark != nil && (!compare || !next.dark.reuseValidation(dark))
	switch {
	case checkLight && checkDark:
		l, d, err := config.ParseBrandLogoPair(light, dark)
		if err != nil {
			return nil, err
		}
		next.light, next.dark = newThemeLogo(l), newThemeLogo(d)
	case checkLight:
		logo, err := config.ParseBrandLogo(light)
		if err != nil {
			return nil, err
		}
		next.light = newThemeLogo(logo)
	case checkDark:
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
	var scratch bytes.Buffer
	remaining := max(r.ContentLength, 0)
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
		*dest, err = readLogoPart(&scratch, io.LimitReader(part, limit+1), min(remaining, limit))
		if err != nil {
			return err
		}
		if int64(len(*dest)) > limit {
			return &http.MaxBytesError{Limit: limit}
		}
		if len(*dest) == 0 {
			return errInvalidLogo
		}
		remaining -= int64(len(*dest))
	}
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		return err
	}
	if theme == nil || (edit.light == nil && edit.dark == nil) {
		return errInvalidLogo
	}
	return decodeObject(bytes.NewReader(theme), edit)
}

// Content-Length includes the boundaries, headers and possibly another
// image. Use it only to size the buffer. The caller limits the actual read.
func readLogoPart(buf *bytes.Buffer, part io.Reader, hint int64) ([]byte, error) {
	if hint <= maxThemeBytes {
		return io.ReadAll(part)
	}
	// ReadFrom needs MinRead spare bytes for the final EOF check.
	buf.Grow(int(hint) + bytes.MinRead)
	if _, err := buf.ReadFrom(part); err != nil {
		return nil, err
	}
	// Copy out a small image so it doesn't retain space for its sibling.
	// Reuse the oversized buffer only within this request.
	if buf.Available() > min(8<<10, buf.Len()) {
		data := bytes.Clone(buf.Bytes())
		buf.Reset()
		return data, nil
	}
	data := buf.Bytes()
	*buf = bytes.Buffer{}
	return data, nil
}
