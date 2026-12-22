package config

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"runtime"
	"strconv"
	"sync"
)

const (
	MaxBrandLogoBytes  = 1 << 20
	maxBrandLogoWidth  = 4096
	maxBrandLogoHeight = 4096
	maxBrandLogoPixels = 16_000_000

	darkThemeSurface  = "#1a1a24"
	lightThemeSurface = "#f6f8fb"
)

type BrandTheme struct {
	Primary          string
	AccentSecondary  string
	AccentGlow       string
	OnBrand          string
	Secondary        string
	AmbientPrimary   string
	AmbientSecondary string
}

type BrandPalette struct {
	Dark         BrandTheme
	Light        BrandTheme
	HasPrimary   bool
	HasSecondary bool
}

type BrandLogo struct {
	Data        []byte
	ContentType string
}

// LogoSnapshot shares validated image data across server components.
type LogoSnapshot struct {
	data        []byte
	ContentType string
}

func (s LogoSnapshot) Len() int { return len(s.data) }

// Equal compares the complete image without exposing the snapshot's bytes.
func (s LogoSnapshot) Equal(data []byte) bool { return bytes.Equal(s.data, data) }

// WithBytes lends the validated image to a synchronous consumer. As with
// io.Writer.Write, consume must neither modify the bytes nor retain them.
func (s LogoSnapshot) WithBytes(consume func([]byte) error) error {
	return consume(s.data[:len(s.data):len(s.data)])
}

// Clone returns an independently writable copy of the validated logo.
func (s LogoSnapshot) Clone() BrandLogo {
	return BrandLogo{Data: bytes.Clone(s.data), ContentType: s.ContentType}
}

func (s LogoSnapshot) WriteTo(w io.Writer) (int64, error) {
	return bytes.NewReader(s.data).WriteTo(w)
}

type rgbColor struct {
	r uint8
	g uint8
	b uint8
}

func (c *Config) BrandPalette() (BrandPalette, bool) {
	palette, configured, err := c.ParseBrandPalette()
	if err != nil {
		return BrandPalette{}, false
	}
	return palette, configured
}

func (c *Config) BrandLogo() BrandLogo {
	return c.BrandLogoForTheme("light")
}

func (c *Config) BrandLogoForTheme(theme string) BrandLogo {
	return c.BrandLogoSnapshot(theme).Clone()
}

// BrandLogoSnapshot remains valid after the configuration is revalidated.
func (c *Config) BrandLogoSnapshot(theme string) LogoSnapshot {
	logo := c.brandLogo
	if theme == "dark" {
		logo = c.brandLogoDark
	}
	return LogoSnapshot{data: logo.Data, ContentType: logo.ContentType}
}

func (c *Config) validateBranding() error {
	if err := c.normalizeBrandColors(); err != nil {
		return err
	}
	return c.loadBrandLogo()
}

func (c *Config) normalizeBrandColors() error {
	palette, _, err := c.ParseBrandPalette()
	if err != nil {
		return err
	}
	if palette.HasPrimary {
		c.BrandPrimaryColorDark = palette.Dark.Primary
		c.BrandPrimaryColorLight = palette.Light.Primary
	}
	if palette.HasSecondary {
		c.BrandSecondaryColorDark = palette.Dark.Secondary
		c.BrandSecondaryColorLight = palette.Light.Secondary
	}
	return nil
}

// ParseBrandPalette applies the same format and contrast checks to deployment
// colors and to colors submitted through the theme editor.
func (c *Config) ParseBrandPalette() (BrandPalette, bool, error) {
	primarySet, err := validateBrandPair(
		"BRAND_PRIMARY_COLOR", c.BrandPrimaryColorDark, c.BrandPrimaryColorLight,
	)
	if err != nil {
		return BrandPalette{}, false, err
	}
	secondarySet, err := validateBrandPair(
		"BRAND_SECONDARY_COLOR", c.BrandSecondaryColorDark, c.BrandSecondaryColorLight,
	)
	if err != nil {
		return BrandPalette{}, false, err
	}

	palette := BrandPalette{HasPrimary: primarySet, HasSecondary: secondarySet}
	if primarySet {
		dark, err := parseAndCheckBrandColor(
			"BRAND_PRIMARY_COLOR_DARK", c.BrandPrimaryColorDark, darkThemeSurface, 4.5,
		)
		if err != nil {
			return BrandPalette{}, false, err
		}
		light, err := parseAndCheckBrandColor(
			"BRAND_PRIMARY_COLOR_LIGHT", c.BrandPrimaryColorLight, lightThemeSurface, 4.5,
		)
		if err != nil {
			return BrandPalette{}, false, err
		}
		palette.Dark = brandThemeFromPrimary(dark, rgbColor{255, 255, 255}, 0.30)
		palette.Light = brandThemeFromPrimary(light, rgbColor{}, 0.22)
	}
	if secondarySet {
		dark, err := parseAndCheckBrandColor(
			"BRAND_SECONDARY_COLOR_DARK", c.BrandSecondaryColorDark, darkThemeSurface, 3.0,
		)
		if err != nil {
			return BrandPalette{}, false, err
		}
		light, err := parseAndCheckBrandColor(
			"BRAND_SECONDARY_COLOR_LIGHT", c.BrandSecondaryColorLight, lightThemeSurface, 3.0,
		)
		if err != nil {
			return BrandPalette{}, false, err
		}
		palette.Dark.Secondary = dark.hex()
		palette.Dark.AmbientSecondary = dark.rgba(0.05)
		palette.Light.Secondary = light.hex()
		palette.Light.AmbientSecondary = light.rgba(0.05)
	}
	return palette, primarySet || secondarySet, nil
}

func validateBrandPair(name, dark, light string) (bool, error) {
	if (dark == "") != (light == "") {
		return false, fmt.Errorf("%s_DARK and %s_LIGHT must both be set or both be empty", name, name)
	}
	return dark != "", nil
}

func parseAndCheckBrandColor(name, value, surface string, minimum float64) (rgbColor, error) {
	color, err := parseHexColor(value)
	if err != nil {
		return rgbColor{}, fmt.Errorf("invalid %s %q: must be #RRGGBB", name, value)
	}
	background, _ := parseHexColor(surface)
	ratio := contrastRatio(color, background)
	if ratio < minimum {
		return rgbColor{}, fmt.Errorf(
			"invalid %s %q: contrast against %s is %.2f:1, must be >= %.1f:1",
			name, value, surface, ratio, minimum,
		)
	}
	return color, nil
}

func parseHexColor(value string) (rgbColor, error) {
	if len(value) != 7 || value[0] != '#' {
		return rgbColor{}, fmt.Errorf("invalid hex color")
	}
	parsed, err := strconv.ParseUint(value[1:], 16, 24)
	if err != nil {
		return rgbColor{}, err
	}
	return rgbColor{
		r: uint8(parsed >> 16),
		g: uint8(parsed >> 8),
		b: uint8(parsed),
	}, nil
}

func brandThemeFromPrimary(primary, hoverTarget rgbColor, glowAlpha float64) BrandTheme {
	return BrandTheme{
		Primary:         primary.hex(),
		AccentSecondary: mixColor(primary, hoverTarget, 0.12).hex(),
		AccentGlow:      primary.rgba(glowAlpha),
		OnBrand:         highestContrastForeground(primary),
		AmbientPrimary:  primary.rgba(0.08),
	}
}

func mixColor(base, target rgbColor, targetWeight float64) rgbColor {
	baseWeight := 1 - targetWeight
	return rgbColor{
		r: uint8(math.Round(float64(base.r)*baseWeight + float64(target.r)*targetWeight)),
		g: uint8(math.Round(float64(base.g)*baseWeight + float64(target.g)*targetWeight)),
		b: uint8(math.Round(float64(base.b)*baseWeight + float64(target.b)*targetWeight)),
	}
}

func highestContrastForeground(background rgbColor) string {
	black := rgbColor{}
	white := rgbColor{255, 255, 255}
	if contrastRatio(background, black) >= contrastRatio(background, white) {
		return black.hex()
	}
	return white.hex()
}

func contrastRatio(a, b rgbColor) float64 {
	lighter := max(relativeLuminance(a), relativeLuminance(b))
	darker := min(relativeLuminance(a), relativeLuminance(b))
	return (lighter + 0.05) / (darker + 0.05)
}

// sRGB channels are eight bits. Evaluate the same transfer function once
// for each possible input, keeping the full float64 values for contrast.
var linearRGB = func() [256]float64 {
	var linear [256]float64
	for i := range linear {
		normalized := float64(i) / 255
		if normalized <= 0.04045 {
			linear[i] = normalized / 12.92
		} else {
			linear[i] = math.Pow((normalized+0.055)/1.055, 2.4)
		}
	}
	return linear
}()

func relativeLuminance(color rgbColor) float64 {
	return 0.2126*linearRGB[color.r] + 0.7152*linearRGB[color.g] + 0.0722*linearRGB[color.b]
}

func (color rgbColor) hex() string {
	var text [7]byte
	text[0] = '#'
	hex.Encode(text[1:], []byte{color.r, color.g, color.b})
	return string(text[:])
}

func (color rgbColor) rgba(alpha float64) string {
	var buf [32]byte
	text := append(buf[:0], "rgba("...)
	for _, c := range [...]uint8{color.r, color.g, color.b} {
		text = strconv.AppendUint(text, uint64(c), 10)
		text = append(text, ',', ' ')
	}
	text = strconv.AppendFloat(text, alpha, 'f', 2, 64)
	return string(append(text, ')'))
}

func (c *Config) loadBrandLogo() error {
	c.brandLogo, c.brandLogoDark = BrandLogo{}, BrandLogo{}
	paired, err := validateBrandPair("BRAND_LOGO_PATH", c.BrandLogoPathDark, c.BrandLogoPathLight)
	if err != nil {
		return err
	}
	if paired && c.BrandLogoPath != "" {
		return fmt.Errorf("BRAND_LOGO_PATH cannot be combined with BRAND_LOGO_PATH_LIGHT and BRAND_LOGO_PATH_DARK")
	}
	name, path := "BRAND_LOGO_PATH", c.BrandLogoPath
	if paired {
		name, path = "BRAND_LOGO_PATH_LIGHT", c.BrandLogoPathLight
	}
	if path == "" {
		return nil
	}

	light, err := inspectLogoFile(path)
	if err != nil {
		return fmt.Errorf("invalid %s %q: %w", name, path, err)
	}
	var dark logoDecoder
	var darkErr error
	if paired {
		dark, darkErr = inspectLogoFile(c.BrandLogoPathDark)
	}
	if paired && darkErr == nil {
		err, darkErr = decodeLogoPair(light, dark)
	} else {
		// A malformed light image still takes precedence over a dark file error.
		err = light.decode()
	}
	if err != nil {
		return fmt.Errorf("invalid %s %q: %w", name, path, err)
	}
	c.brandLogo = light.logo()
	if darkErr != nil {
		return fmt.Errorf("invalid BRAND_LOGO_PATH_DARK %q: %w", c.BrandLogoPathDark, darkErr)
	}
	if paired {
		c.brandLogoDark = dark.logo()
	} else {
		c.brandLogoDark = c.brandLogo
	}
	return nil
}

func inspectLogoFile(path string) (logoDecoder, error) {
	pathInfo, err := os.Stat(path)
	if err != nil {
		return logoDecoder{}, err
	}
	if err := validateBrandLogoFileInfo(pathInfo); err != nil {
		return logoDecoder{}, err
	}
	file, err := os.Open(path)
	if err != nil {
		return logoDecoder{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return logoDecoder{}, fmt.Errorf("stat: %w", err)
	}
	if err := validateBrandLogoFileInfo(info); err != nil {
		return logoDecoder{}, err
	}
	// ReadFrom needs MinRead spare bytes for the final EOF check. The file
	// can grow after Stat, so keep the independent limit and overflow byte.
	var data bytes.Buffer
	data.Grow(int(info.Size()) + bytes.MinRead)
	if _, err := data.ReadFrom(io.LimitReader(file, MaxBrandLogoBytes+1)); err != nil {
		return logoDecoder{}, fmt.Errorf("read: %w", err)
	}
	return inspectLogo(data.Bytes())
}

// ParseBrandLogo validates both the header and the full raster before serving
// any bytes. Callers must leave the accepted data immutable.
func ParseBrandLogo(data []byte) (BrandLogo, error) {
	d, err := inspectLogo(data)
	if err != nil {
		return BrandLogo{}, err
	}
	if err := d.decode(); err != nil {
		return BrandLogo{}, err
	}
	return d.logo(), nil
}

// ParseBrandLogoPair validates both immutable images before either is published.
// Check both headers first so a pair of large rasters never decodes in parallel.
func ParseBrandLogoPair(light, dark []byte) (BrandLogo, BrandLogo, error) {
	l, err := inspectLogo(light)
	if err != nil {
		return BrandLogo{}, BrandLogo{}, err
	}
	d, err := inspectLogo(dark)
	if err != nil {
		return BrandLogo{}, BrandLogo{}, err
	}
	lightErr, darkErr := decodeLogoPair(l, d)
	if lightErr != nil {
		return BrandLogo{}, BrandLogo{}, lightErr
	}
	if darkErr != nil {
		return BrandLogo{}, BrandLogo{}, darkErr
	}
	return l.logo(), d.logo(), nil
}

// Keep errors separate so deployment validation can identify the failing path.
func decodeLogoPair(light, dark logoDecoder) (lightErr, darkErr error) {
	// Small images finish too quickly to justify a worker. Cap concurrent
	// decoding by pixel count because compressed size can hide a large raster.
	const minWorkerPixels, maxParallelPixels = 20_000, 1_000_000
	if min(light.pixels, dark.pixels) >= minWorkerPixels &&
		light.pixels+dark.pixels <= maxParallelPixels && runtime.GOMAXPROCS(0) > 1 {
		var wg sync.WaitGroup
		var workerErr error
		wg.Go(func() { workerErr = dark.decode() })
		lightErr = light.decode()
		wg.Wait()
		return lightErr, workerErr
	}
	if err := light.decode(); err != nil {
		return err, nil
	}
	return nil, dark.decode()
}

type logoDecoder struct {
	data   []byte
	src    *bytes.Reader
	reader *bufio.Reader
	format string
	pixels int
}

func inspectLogo(data []byte) (logoDecoder, error) {
	if len(data) == 0 || len(data) > MaxBrandLogoBytes {
		return logoDecoder{}, fmt.Errorf("size must be 1-%d bytes", MaxBrandLogoBytes)
	}

	// Both image decoders peek at the format. Reuse one small buffer for
	// the header and full decode, rewinding the source between passes.
	src := bytes.NewReader(data)
	reader := bufio.NewReaderSize(src, 512)
	decoded, format, err := image.DecodeConfig(reader)
	if err != nil || (format != "png" && format != "jpeg") {
		return logoDecoder{}, fmt.Errorf("must be a PNG or JPEG image")
	}
	if decoded.Width <= 0 || decoded.Height <= 0 ||
		decoded.Width > maxBrandLogoWidth || decoded.Height > maxBrandLogoHeight ||
		int64(decoded.Width)*int64(decoded.Height) > maxBrandLogoPixels {
		return logoDecoder{}, fmt.Errorf(
			"dimensions must be <= %dx%d and <= %d pixels",
			maxBrandLogoWidth, maxBrandLogoHeight, maxBrandLogoPixels,
		)
	}
	return logoDecoder{data: data, src: src, reader: reader, format: format, pixels: decoded.Width * decoded.Height}, nil
}

func (d logoDecoder) decode() error {
	d.src.Reset(d.data)
	d.reader.Reset(d.src)
	if _, decodedFormat, decodeErr := image.Decode(d.reader); decodeErr != nil || decodedFormat != d.format {
		return fmt.Errorf("image data is malformed")
	}
	return nil
}

func (d logoDecoder) logo() BrandLogo {
	return BrandLogo{Data: d.data, ContentType: "image/" + d.format}
}

func validateBrandLogoFileInfo(info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return fmt.Errorf("must be a regular file")
	}
	if info.Size() <= 0 || info.Size() > MaxBrandLogoBytes {
		return fmt.Errorf("size must be 1-%d bytes", MaxBrandLogoBytes)
	}
	return nil
}
