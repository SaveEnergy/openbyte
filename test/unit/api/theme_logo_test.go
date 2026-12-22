package api_test

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/saveenergy/openbyte/internal/api"
	"github.com/saveenergy/openbyte/internal/config"
	"github.com/saveenergy/openbyte/internal/results"
)

const logoTheme = `{"name":"orbit","primaryDark":"#ffda95","primaryLight":"#805310","secondaryDark":"#a4f1d8","secondaryLight":"#146454"`

type logoPart struct {
	name string
	data []byte
}

func logoRequest(t *testing.T, token, theme string, parts ...logoPart) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("theme", theme); err != nil {
		t.Fatal(err)
	}
	for _, part := range parts {
		file, err := writer.CreateFormFile(part.name, "ignored.png")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(part.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("PUT", adminOrigin+adminPath, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

func submitLogo(t *testing.T, h http.Handler, token, theme string, parts ...logoPart) int {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, logoRequest(t, token, theme, parts...))
	return rec.Code
}

func TestLogoUploadLengthHints(t *testing.T) {
	h := api.NewRouter(adminConfig(), newTestResultsStore(t)).SetupRoutes()
	var small, large bytes.Buffer
	if err := png.Encode(&small, image.NewNRGBA(image.Rect(0, 0, 4, 2))); err != nil {
		t.Fatal(err)
	}
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&large, image.NewNRGBA(image.Rect(0, 0, 256, 128))); err != nil {
		t.Fatal(err)
	}
	// Send the smaller image first so the parser can reuse its oversized buffer.
	pair := logoTheme + `,"logo":"pair"}`
	for _, length := range []int64{-1, 2048, 1 << 40} {
		req := logoRequest(t, testToken, pair, logoPart{"dark", small.Bytes()}, logoPart{"light", large.Bytes()})
		req.ContentLength = length
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("length %d: status %d", length, rec.Code)
		}
		for mode, want := range map[string][]byte{"dark": small.Bytes(), "light": large.Bytes()} {
			got := themeRequest(h, "GET", "/branding/logo?theme="+mode, "", "")
			if !bytes.Equal(got.Body.Bytes(), want) {
				t.Fatalf("length %d: %s image changed", length, mode)
			}
		}
	}
}

func TestThemeLogoPublication(t *testing.T) {
	cfg, store := adminConfig(), newTestResultsStore(t)
	var original, light, dark bytes.Buffer
	if err := png.Encode(&original, image.NewNRGBA(image.Rect(0, 0, 4, 2))); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&light, image.NewNRGBA(image.Rect(0, 0, 256, 128))); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&dark, image.NewNRGBA(image.Rect(0, 0, 320, 96)), nil); err != nil {
		t.Fatal(err)
	}
	cfg.BrandLogoPath = filepath.Join(t.TempDir(), "logo.png")
	if err := os.WriteFile(cfg.BrandLogoPath, original.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	h := api.NewRouter(cfg, store).SetupRoutes()
	if css := themeRequest(h, "GET", "/branding.css", "", "").Body.String(); strings.Contains(css, "/themes/") {
		t.Fatal("deployment logos should retain the Classic presentation")
	}
	check := func(theme, contentType string, data []byte) {
		t.Helper()
		rec := themeRequest(h, "GET", "/branding/logo?theme="+theme, "", "")
		if rec.Code != 200 || rec.Header().Get("Content-Type") != contentType || !bytes.Equal(rec.Body.Bytes(), data) {
			t.Fatalf("%s logo mismatch, status %d, type %s", theme, rec.Code, rec.Header().Get("Content-Type"))
		}
		if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(data)) {
			t.Fatalf("%s logo Content-Length = %q, want %d", theme, got, len(data))
		}
	}
	check("light", "image/png", original.Bytes())
	pair := logoTheme + `,"logo":"pair"}`
	// A matching header and length must never hide a damaged final checksum.
	corrupt := bytes.Clone(original.Bytes())
	corrupt[len(corrupt)-1] ^= 1
	rejectCorrupt := func() {
		t.Helper()
		if status := submitLogo(t, h, testToken, pair, logoPart{"light", corrupt}, logoPart{"dark", dark.Bytes()}); status != 400 {
			t.Fatalf("corrupt replacement: %d", status)
		}
		check("light", "image/png", original.Bytes())
	}
	rejectCorrupt()
	// The retained deployment logo must survive restart without the file.
	if status := submitLogo(t, h, testToken, pair, logoPart{"dark", dark.Bytes()}); status != 200 {
		t.Fatalf("add dark logo: %d", status)
	}
	check("light", "image/png", original.Bytes())
	check("dark", "image/jpeg", dark.Bytes())
	h = api.NewRouter(config.DefaultConfig(), store).SetupRoutes()
	check("light", "image/png", original.Bytes())
	check("dark", "image/jpeg", dark.Bytes())
	h = api.NewRouter(cfg, store).SetupRoutes()
	// The restored light image matches the deployment. The unchanged dark
	// image on a later upload must not exempt the light image from validation.
	rejectCorrupt()
	check("dark", "image/jpeg", dark.Bytes())
	if status := submitLogo(t, h, testToken, pair, logoPart{"light", light.Bytes()}, logoPart{"dark", dark.Bytes()}); status != 200 {
		t.Fatalf("publish pair: %d", status)
	}
	check("light", "image/png", light.Bytes())
	check("dark", "image/jpeg", dark.Bytes())
	// A theme-only change must retain both logos, including on restart
	// with admin routes disabled.
	next := strings.Replace(logoTheme, "orbit", "current", 1)
	if rec := themeRequest(h, "PUT", adminPath, testToken, next+"}"); rec.Code != 200 {
		t.Fatalf("theme-only publication: %d", rec.Code)
	}
	h = api.NewRouter(config.DefaultConfig(), store).SetupRoutes()
	check("light", "image/png", light.Bytes())
	check("dark", "image/jpeg", dark.Bytes())
	h = api.NewRouter(cfg, store).SetupRoutes()
	// Replacing only the dark image must also replace its type and length.
	if status := submitLogo(t, h, testToken, next+`,"logo":"pair"}`, logoPart{"dark", original.Bytes()}); status != 200 {
		t.Fatalf("replace dark logo: %d", status)
	}
	check("light", "image/png", light.Bytes())
	check("dark", "image/png", original.Bytes())
	if rec := themeRequest(h, "PUT", adminPath, testToken, next+`,"logo":"wordmark"}`); rec.Code != 200 {
		t.Fatalf("remove: %d", rec.Code)
	}
	h = api.NewRouter(cfg, store).SetupRoutes()
	if rec := themeRequest(h, "GET", "/branding/logo", "", ""); rec.Code != 404 {
		t.Fatal("wordmark retained a public logo")
	}
	css := themeRequest(h, "GET", "/branding.css", "", "").Body.String()
	if strings.Contains(css, ".brand-logo") || !strings.Contains(css, "current.webp") {
		t.Fatal("removing logo should preserve the design")
	}
	if rec := themeRequest(h, "DELETE", adminPath, testToken, ""); rec.Code != 200 {
		t.Fatalf("reset: %d", rec.Code)
	}
	h = api.NewRouter(cfg, store).SetupRoutes()
	check("dark", "image/png", original.Bytes())
}

func TestRetainedDeploymentPair(t *testing.T) {
	cfg, store := adminConfig(), newTestResultsStore(t)
	makeLogo := func(path string, width int) []byte {
		t.Helper()
		var data bytes.Buffer
		if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, width, 2))); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		return data.Bytes()
	}
	cfg.BrandLogoPathLight = filepath.Join(t.TempDir(), "light.png")
	cfg.BrandLogoPathDark = filepath.Join(t.TempDir(), "dark.png")
	light := makeLogo(cfg.BrandLogoPathLight, 4)
	dark := makeLogo(cfg.BrandLogoPathDark, 8)
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	pair := logoTheme + `,"logo":"pair"}`
	h := api.NewRouter(cfg, store).SetupRoutes()
	if rec := themeRequest(h, "PUT", adminPath, testToken, pair); rec.Code != 200 {
		t.Fatalf("retain pair: %d", rec.Code)
	}
	check := func(wantLight []byte) {
		t.Helper()
		saved, err := store.LoadTheme(t.Context())
		if err != nil || saved == nil || saved.LogoMode != "pair" ||
			!bytes.Equal(saved.LogoLight, wantLight) || !bytes.Equal(saved.LogoDark, dark) {
			t.Fatalf("wrong persisted pair, error %v", err)
		}
	}
	check(light)
	h = api.NewRouter(cfg, store).SetupRoutes()
	// A partial save uses the active snapshot even if a different writer
	// removed the stored pair and the deployment file has since changed.
	if err := store.SaveTheme(t.Context(), nil, true); err != nil {
		t.Fatal(err)
	}
	replacement := makeLogo(cfg.BrandLogoPathDark, 16)
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if status := submitLogo(t, h, testToken, pair, logoPart{"light", replacement}); status != 200 {
		t.Fatalf("replace light logo: %d", status)
	}
	check(replacement)
}

func TestInvalidLogoNeverPublishesPartialChanges(t *testing.T) {
	store := newTestResultsStore(t)
	h := api.NewRouter(adminConfig(), store).SetupRoutes()
	original := themeRequest(h, "GET", "/branding.css", "", "").Body.String()
	encode := func(width int) []byte {
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, width, 96))); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	good := logoPart{"light", encode(320)}
	truncated := good.data[:len(good.data)-15]
	single := logoTheme + `,"logo":"single"}`
	pair := logoTheme + `,"logo":"pair"}`
	if got := submitLogo(t, h, "invalid", single, good); got != 401 {
		t.Fatalf("unauthorized upload: %d", got)
	}
	for _, tc := range []struct {
		name, edit string
		parts      []logoPart
		status     int
	}{
		{"missing image", single, nil, 400},
		{"missing mode", logoTheme + "}", []logoPart{good}, 400},
		{"malformed JSON", single + "{}", []logoPart{good}, 400},
		{"oversized JSON", single + strings.Repeat(" ", 1024), []logoPart{good}, 413},
		{"unknown field", single, []logoPart{good, {"other", good.data}}, 400},
		{"duplicate field", single, []logoPart{good, good}, 400},
		{"truncated PNG", single, []logoPart{{"light", truncated}}, 400},
		{"truncated light", pair, []logoPart{{"light", truncated}, {"dark", good.data}}, 400},
		{"truncated dark", pair, []logoPart{good, {"dark", truncated}}, 400},
		{"too wide", single, []logoPart{{"light", encode(4097)}}, 400},
		{"oversized image", single, []logoPart{{"light", make([]byte, (1<<20)+1)}}, 413},
		{"missing dark", pair, []logoPart{good}, 400},
		{"invalid dark", pair, []logoPart{good, {"dark", []byte("<svg/>")}}, 400},
		{"unknown mode", logoTheme + `,"logo":"/tmp/path"}`, []logoPart{good}, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := submitLogo(t, h, testToken, tc.edit, tc.parts...); got != tc.status {
				t.Fatalf("got %d want %d", got, tc.status)
			}
			if css := themeRequest(h, "GET", "/branding.css", "", "").Body.String(); css != original {
				t.Fatal("theme changed on rejected logo")
			}
			if saved, err := store.LoadTheme(t.Context()); saved != nil || err != nil {
				t.Fatal("rejected theme persisted")
			}
		})
	}
}

func TestRetiredThemesUseClassicWithoutDroppingPublishedLogos(t *testing.T) {
	var logo bytes.Buffer
	if err := png.Encode(&logo, image.NewNRGBA(image.Rect(0, 0, 14, 8))); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"nebelwald", "feldberg"} {
		t.Run(name, func(t *testing.T) {
			store := newTestResultsStore(t)
			legacy := &results.SavedTheme{
				Theme:    results.Theme{Name: name, PrimaryDark: "#ffda95", PrimaryLight: "#805310", SecondaryDark: "#a4f1d8", SecondaryLight: "#146454"},
				LogoMode: "single", LogoLight: logo.Bytes(),
			}
			if err := store.SaveTheme(t.Context(), legacy, true); err != nil {
				t.Fatal(err)
			}
			cfg := adminConfig()
			cfg.BrandPrimaryColorLight, cfg.BrandPrimaryColorDark = "#12556a", "#81dcfe"
			h := api.NewRouter(cfg, store).SetupRoutes()
			css := themeRequest(h, "GET", "/branding.css", "", "").Body.String()
			if strings.Contains(css, "/themes/") || !strings.Contains(css, "#12556a") || scenePreload(t, h) != "" {
				t.Fatal("expected Classic with deployment colors and no theme assets")
			}
			if got := themeRequest(h, "GET", "/branding/logo", "", ""); got.Code != 200 || !bytes.Equal(got.Body.Bytes(), logo.Bytes()) {
				t.Fatal("published logo was lost")
			}
			if saved, err := store.LoadTheme(t.Context()); err != nil || saved == nil || saved.Theme != legacy.Theme {
				t.Fatalf("startup should preserve the record for rollback: %v", err)
			}
			payload := strings.Replace(logoTheme, "orbit", name, 1) + "}"
			if res := themeRequest(h, "PUT", adminPath, testToken, payload); res.Code != 400 {
				t.Fatalf("retired theme accepted: %s", name)
			}
			if got := themeRequest(h, "GET", "/themes/"+name+".webp", "", ""); got.Code != 404 {
				t.Fatalf("retired theme asset is still public: %s", name)
			}
		})
	}
}
