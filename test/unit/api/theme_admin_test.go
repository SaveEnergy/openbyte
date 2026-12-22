package api_test

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/saveenergy/openbyte/internal/api"
	"github.com/saveenergy/openbyte/internal/config"
	"github.com/saveenergy/openbyte/internal/results"
)

const (
	adminPath   = "/api/v1/admin/theme"
	testToken   = "temporary-test-token-only-for-httptest"
	adminOrigin = "https://speed.example"
)

func adminConfig() *config.Config {
	cfg := config.DefaultConfig()
	hash := sha256.Sum256([]byte(testToken))
	cfg.ThemeAdminTokenSHA256 = hash[:]
	return cfg
}

func themeRequest(h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, adminOrigin+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestThemeEditorOptIn(t *testing.T) {
	cfg := config.DefaultConfig()
	store := newTestResultsStore(t)
	h := api.NewRouter(cfg, store).SetupRoutes()
	for _, path := range []string{"/admin", "/admin/", "/admin/index.html", "/admin/editor.js", "/admin/logos.js", "/admin/settings.js", settingsPath, "/admin/editor.css", "/themes/design.css", adminPath, adminPath + "/preview"} {
		if got := themeRequest(h, "GET", path, testToken, "").Code; got != 404 {
			t.Errorf("disabled %s returned %d", path, got)
		}
	}
	t.Setenv("THEME_ADMIN_TOKEN_SHA256", "not-a-digest")
	if err := cfg.LoadFromEnv(); err == nil || strings.Contains(err.Error(), "not-a-digest") {
		t.Fatalf("malformed digest should fail without exposing input: %v", err)
	}
	t.Setenv("THEME_ADMIN_TOKEN_SHA256", hex.EncodeToString(adminConfig().ThemeAdminTokenSHA256))
	if err := cfg.LoadFromEnv(); err != nil {
		t.Fatal(err)
	}
	h = api.NewRouter(cfg, store).SetupRoutes()
	if rec := themeRequest(h, "GET", adminPath, testToken, ""); rec.Code != 200 || strings.Contains(rec.Body.String(), testToken) {
		t.Fatal("configured editor did not return safe settings")
	}
	if strings.Contains(themeRequest(h, "GET", "/", "", "").Body.String(), "/admin") {
		t.Fatal("public page links to editor")
	}
}

func TestThemeEditorRequiresSecureTransport(t *testing.T) {
	cfg := adminConfig()
	cfg.TrustProxyHeaders = true
	cfg.TrustedProxyCIDRs = []string{"192.0.2.0/24"}
	h := api.NewRouter(cfg, newTestResultsStore(t)).SetupRoutes()
	for _, tc := range []struct {
		origin, remote, proto string
		want                  int
	}{
		{adminOrigin, "198.51.100.1:42", "", 200},
		{"http://127.0.0.1:8081", "127.0.0.1:42", "", 200},
		{"http://localhost:8081", "[::1]:42", "", 200},
		{"http://speed.example", "127.0.0.1:42", "", 404},
		{"http://localhost", "198.51.100.1:42", "https", 404},
		{"http://speed.example", "192.0.2.1:42", "http", 404},
		{"http://speed.example", "192.0.2.1:42", "https", 200},
	} {
		for _, path := range []string{"/admin", "/admin/editor.js", "/admin/settings.js", adminPath, settingsPath} {
			r := httptest.NewRequest("GET", tc.origin+path, nil)
			r.RemoteAddr = tc.remote
			r.Header.Set("X-Forwarded-Proto", tc.proto)
			r.Header.Set("Authorization", "Bearer "+testToken)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != tc.want || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Errorf("%+v %s: got %d headers %v", tc, path, rec.Code, rec.Header())
			}
		}
	}
}

func TestThemeEditorStaticEncoding(t *testing.T) {
	h := api.NewRouter(adminConfig(), newTestResultsStore(t)).SetupRoutes()
	for _, path := range []string{"/admin", "/admin/editor.css", "/admin/editor.js"} {
		get := func(byteRange string) *httptest.ResponseRecorder {
			req := httptest.NewRequest("GET", adminOrigin+path, nil)
			req.Header.Set("Accept-Encoding", "gzip")
			if byteRange != "" {
				req.Header.Set("Range", byteRange)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Security-Policy") == "" {
				t.Fatalf("%s lost admin headers: %v", path, rec.Header())
			}
			return rec
		}
		compressed := get("")
		if compressed.Code != 200 || compressed.Header().Get("Content-Encoding") != "gzip" || compressed.Header().Get("Vary") != "Accept-Encoding" {
			t.Fatalf("%s gzip response: %d %v", path, compressed.Code, compressed.Header())
		}
		z, err := gzip.NewReader(compressed.Body)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := io.ReadAll(z)
		z.Close()
		plain := themeRequest(h, "GET", path, "", "").Body.String()
		if err != nil || len(plain) < 10 || string(decoded) != plain {
			t.Fatalf("%s gzip body mismatch: %v", path, err)
		}
		partial := get("bytes=0-9")
		if partial.Code != 206 || partial.Header().Get("Content-Encoding") != "" || partial.Body.String() != plain[:10] {
			t.Fatalf("%s range response: %d %v", path, partial.Code, partial.Header())
		}
	}
}

func TestThemeGuardHeadersAreIndependent(t *testing.T) {
	h := api.NewRouter(adminConfig(), newTestResultsStore(t)).SetupRoutes()
	first := themeRequest(h, "GET", adminPath, "", "").Header()
	second := themeRequest(h, "GET", adminPath, testToken, "").Header()
	for _, key := range []string{"Cache-Control", "X-Robots-Tag", "Content-Security-Policy"} {
		want := second.Get(key)
		if want == "" || first.Get(key) != want {
			t.Fatalf("missing or inconsistent %s", key)
		}
		second[key][0] = "changed"
		first.Add(key, "extra")
		if first.Get(key) != want {
			t.Fatalf("shared %s header", key)
		}
	}
}

func TestThemeEditorRejectsInvalidChanges(t *testing.T) {
	h := api.NewRouter(adminConfig(), newTestResultsStore(t)).SetupRoutes()
	original := themeRequest(h, "GET", "/branding.css", "", "").Body.String()
	for _, method := range []string{"GET", "PUT", "DELETE", "POST"} {
		path := adminPath
		if method == "POST" {
			path += "/preview"
		}
		for _, token := range []string{"", "wrong"} {
			rec := themeRequest(h, method, path, token, "")
			if rec.Code != 401 || rec.Header().Get("WWW-Authenticate") == "" || rec.Body.String() != `{"error":"unauthorized"}` {
				t.Errorf("%s without authorization: %d %q", method, rec.Code, rec.Body.String())
			}
		}
	}
	req := httptest.NewRequest("DELETE", adminOrigin+adminPath, nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Origin", "https://other.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("cross-origin delete returned %d", rec.Code)
	}
	const valid = `{"name":"current","primaryDark":"#ffcd7a","primaryLight":"#9c381e","secondaryDark":"#a4eadb","secondaryLight":"#165654"}`
	for _, body := range []string{
		"null", "{}", valid + "{}", strings.Replace(valid, "{", `{"extra":1,`, 1),
		strings.Replace(valid, "current", "../admin/editor", 1),
		strings.Replace(valid, "#ffcd7a", "#000000", 1),
		strings.Replace(valid, "#165654", "#ffffff", 1),
		strings.Replace(valid, "#9c381e", "green;display:none", 1),
	} {
		if got := themeRequest(h, "PUT", adminPath, testToken, body).Code; got != 400 {
			t.Errorf("invalid theme %q returned %d", body, got)
		}
	}
	if got := themeRequest(h, "PUT", adminPath, testToken, valid+strings.Repeat(" ", 1024)).Code; got != 413 {
		t.Errorf("oversized theme: %d", got)
	}
	for _, contentType := range []string{"", "application/json; charset", "multipart/form-data; boundary"} {
		req := httptest.NewRequest("PUT", adminOrigin+adminPath, strings.NewReader(valid))
		req.Header.Set("Authorization", "Bearer "+testToken)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 415 {
			t.Errorf("content type %q: %d", contentType, rec.Code)
		}
	}
	if css := themeRequest(h, "GET", "/branding.css", "", "").Body.String(); css != original {
		t.Fatal("unexpected publication")
	}
}

func scenePreload(t *testing.T, h http.Handler) string {
	t.Helper()
	var link string
	for _, hint := range themeRequest(h, "GET", "/", "", "").Header().Values("Link") {
		if strings.Contains(hint, "as=image") {
			if link != "" {
				t.Fatal("duplicate scene preload")
			}
			link = hint
		}
	}
	return link
}

func TestThemePreviewPublishRestartAndReset(t *testing.T) {
	cfg := adminConfig()
	cfg.ImpressumURL = "https://legal.example"
	cfg.BrandPrimaryColorDark, cfg.BrandPrimaryColorLight = "#ffcc00", "#805f00"
	store := newTestResultsStore(t)
	h := api.NewRouter(cfg, store).SetupRoutes()
	css := func() string { return themeRequest(h, "GET", "/branding.css", "", "").Body.String() }
	original := css()
	if strings.Contains(original, "/themes/") || !strings.Contains(original, "--brand-primary: #ffcc00") {
		t.Fatal("environment colors should retain the Classic presentation")
	}
	var data struct {
		Active     results.Theme   `json:"active"`
		Presets    []results.Theme `json:"presets"`
		Customized bool            `json:"customized"`
		Logo       string          `json:"logo"`
	}
	read := func() string { return themeRequest(h, "GET", adminPath, testToken, "").Body.String() }
	initial := read()
	if err := json.Unmarshal([]byte(initial), &data); err != nil || len(data.Presets) != 4 {
		t.Fatalf("get presets: %+v %v", data, err)
	}
	if data.Active != data.Presets[0] || data.Active.PrimaryDark != cfg.BrandPrimaryColorDark || data.Customized || data.Logo != "wordmark" {
		t.Fatalf("unexpected deployment theme: %+v", data)
	}
	for i, preset := range data.Presets {
		if preset.Name != []string{"classic", "orbit", "bloom", "current"}[i] {
			t.Fatalf("unexpected theme %d: %s", i, preset.Name)
		}
		body, _ := json.Marshal(preset)
		before := css()
		preview := themeRequest(h, "POST", adminPath+"/preview", testToken, string(body))
		if preview.Code != 200 || css() != before {
			t.Fatalf("preview %s changed live CSS or failed", preset.Name)
		}
		res := themeRequest(h, "PUT", adminPath, testToken, string(body))
		if res.Code != 200 || css() != preview.Body.String() || !strings.Contains(css(), ".footer-impressum") {
			t.Fatalf("publish %s failed", preset.Name)
		}
		data.Active, data.Customized = preset, preset.Name != "classic"
		want, err := json.Marshal(data)
		if err != nil || res.Body.String() != string(want) || read() != string(want) {
			t.Fatalf("publication or subsequent read differs from expected %s JSON", preset.Name)
		}
		link := scenePreload(t, h)
		if preset.Name == "classic" {
			if link != "" {
				t.Fatal("Classic must not preload scene artwork")
			}
		} else {
			image, _, ok := strings.Cut(strings.TrimPrefix(link, "<"), ">; rel=preload; as=image")
			if !ok || !strings.HasPrefix(image, "/assets/") || !strings.HasSuffix(image, "/themes/"+preset.Name+".webp") ||
				!strings.Contains(css(), `url("`+image+`")`) {
				t.Fatalf("preload %q does not match the published %s artwork", link, preset.Name)
			}
			art := themeRequest(h, "GET", image, "", "")
			if art.Code != 200 || !strings.Contains(art.Header().Get("Cache-Control"), "immutable") {
				t.Fatalf("published artwork %q should be immutable", image)
			}
		}
	}
	saved := css()
	h = api.NewRouter(config.DefaultConfig(), store).SetupRoutes()
	if !strings.Contains(css(), "current.webp") || strings.Contains(css(), ".footer-impressum") {
		t.Fatal("stored design or new environment was not applied")
	}
	h = api.NewRouter(cfg, store).SetupRoutes()
	if css() != saved {
		t.Fatal("restart lost published CSS")
	}
	reset := themeRequest(h, "DELETE", adminPath, testToken, "")
	if reset.Code != 200 || css() != original || reset.Body.String() != initial || read() != initial {
		t.Fatal("reset failed to restore deployment defaults")
	}
	if theme, err := store.LoadTheme(t.Context()); err != nil || theme != nil {
		t.Fatalf("reset persisted %v: %v", theme, err)
	}
	store.Close()
	if rec := themeRequest(h, "PUT", adminPath, testToken, `{"name":"classic","primaryDark":"#abcdef","primaryLight":"#006633","secondaryDark":"#a4eadb","secondaryLight":"#165654"}`); rec.Code != 503 || css() != original {
		t.Fatal("database failure must leave current theme unchanged")
	}
}

func publishOrbit(t *testing.T, h http.Handler) {
	t.Helper()
	const orbit = `{"name":"orbit","primaryDark":"#95eaff","primaryLight":"#115b9c","secondaryDark":"#c5b6ff","secondaryLight":"#6347bd"}`
	if saved := themeRequest(h, "PUT", adminPath, testToken, orbit); saved.Code != 200 {
		t.Fatalf("publishing Orbit: %d", saved.Code)
	}
}

func TestClassicDefaultAndExplicitSceneSurviveRestart(t *testing.T) {
	cfg, store := adminConfig(), newTestResultsStore(t)
	h := api.NewRouter(cfg, store).SetupRoutes()
	checkClassic := func() {
		t.Helper()
		if themeRequest(h, "GET", "/branding.css", "", "").Body.Len() != 0 ||
			scenePreload(t, h) != "" {
			t.Fatal("Classic should use the built-in palette without a scene preload")
		}
	}
	checkClassic()
	publishOrbit(t, h)
	h = api.NewRouter(config.DefaultConfig(), store).SetupRoutes()
	css := themeRequest(h, "GET", "/branding.css", "", "").Body.String()
	if !strings.Contains(css, "/themes/orbit.webp") || strings.Contains(css, "/themes/bloom.webp") ||
		!strings.Contains(css, "--brand-primary:") || strings.Contains(css, "current.webp") {
		t.Fatal("restart lost the explicitly published scene or its built-in brand palette")
	}
	h = api.NewRouter(cfg, store).SetupRoutes()
	if reset := themeRequest(h, "DELETE", adminPath, testToken, ""); reset.Code != 200 {
		t.Fatalf("reset: %d", reset.Code)
	}
	checkClassic()
	h = api.NewRouter(config.DefaultConfig(), store).SetupRoutes()
	checkClassic()
}

func TestConcurrentThemePreviews(t *testing.T) {
	h := api.NewRouter(adminConfig(), newTestResultsStore(t)).SetupRoutes()
	var drafts []string
	var styles []string
	for _, name := range []string{"orbit", "classic", "bloom", "current"} {
		body := `{"name":"` + name + `","primaryDark":"#abcdef","primaryLight":"#9c381e","secondaryDark":"#a4eadb","secondaryLight":"#165654"}`
		if got := themeRequest(h, "PUT", adminPath, testToken, body).Code; got != 200 {
			t.Fatalf("publish %s: %d", name, got)
		}
		drafts = append(drafts, body)
		styles = append(styles, themeRequest(h, "GET", "/branding.css", "", "").Body.String())
	}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			for j := range drafts {
				k := (i + j) % len(drafts)
				rec := themeRequest(h, "POST", adminPath+"/preview", testToken, drafts[k])
				if rec.Code != 200 || rec.Header().Get("Content-Length") != strconv.Itoa(len(styles[k])) || rec.Body.String() != styles[k] {
					t.Errorf("preview %d does not match the published stylesheet", k)
				}
			}
		})
	}
	wg.Wait()
	if themeRequest(h, "GET", "/branding.css", "", "").Body.String() != styles[len(styles)-1] {
		t.Fatal("preview changed the active stylesheet")
	}
}

func TestConcurrentThemePublication(t *testing.T) {
	store := newTestResultsStore(t)
	cfg := adminConfig()
	h := api.NewRouter(cfg, store).SetupRoutes()
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			name := []string{"current", "orbit"}[i%2]
			body := `{"name":"` + name + `","primaryDark":"#ffcd7a","primaryLight":"#9c381e","secondaryDark":"#a4eadb","secondaryLight":"#165654"}`
			saved := themeRequest(h, "PUT", adminPath, testToken, body)
			var reply struct{ Active results.Theme }
			if saved.Code != 200 || json.Unmarshal(saved.Body.Bytes(), &reply) != nil || reply.Active.Name != name {
				t.Errorf("wrong publication for %s: %d %q", name, saved.Code, saved.Body)
			}
			css := themeRequest(h, "GET", "/branding.css", "", "").Body.String()
			if strings.Contains(css, "current.webp") == strings.Contains(css, "orbit.webp") {
				t.Error("incomplete or mixed theme")
			}
		})
	}
	wg.Wait()
	fresh := api.NewRouter(cfg, store).SetupRoutes()
	if themeRequest(h, "GET", "/branding.css", "", "").Body.String() != themeRequest(fresh, "GET", "/branding.css", "", "").Body.String() {
		t.Fatal("database and live styles diverged")
	}
}

func TestWebRootKeepsThemeArtworkUnversioned(t *testing.T) {
	cfg := adminConfig()
	cfg.WebRoot = t.TempDir()
	h := api.NewRouter(cfg, newTestResultsStore(t)).SetupRoutes()
	publishOrbit(t, h)
	css := themeRequest(h, "GET", "/branding.css", "", "").Body.String()
	local := strings.Contains(css, `url("/themes/orbit.webp")`) || strings.Contains(css, "url(/themes/orbit.webp)")
	if !local || strings.Contains(css, "/assets/") {
		t.Fatal("WEB_ROOT must resolve local artwork without immutable URLs")
	}
	// The same server process may also render a versioned copy of this scene.
	cfg.WebRoot = ""
	embedded := api.NewRouter(cfg, newTestResultsStore(t)).SetupRoutes()
	publishOrbit(t, embedded)
	if !strings.Contains(themeRequest(embedded, "GET", "/branding.css", "", "").Body.String(), "/assets/") {
		t.Fatal("embedded router reused unversioned artwork")
	}
	publishOrbit(t, h)
	if themeRequest(h, "GET", "/branding.css", "", "").Body.String() != css {
		t.Fatal("embedded artwork leaked into WEB_ROOT")
	}
	if !strings.Contains(themeRequest(h, "GET", "/admin", "", "").Body.String(), `data-style="/site.css"`) {
		t.Fatal("WEB_ROOT admin page must keep unversioned site.css reference")
	}
	embeddedAdmin := themeRequest(embedded, "GET", "/admin", "", "").Body.String()
	home := themeRequest(embedded, "GET", "/", "", "").Body.String()
	_, after, ok := strings.Cut(embeddedAdmin, `data-style="`)
	styleURL, _, cut := strings.Cut(after, `"`)
	if !ok || !cut || !strings.HasPrefix(styleURL, "/assets/") || !strings.HasSuffix(styleURL, "/site.css") ||
		!strings.Contains(home, `href="`+styleURL+`"`) {
		t.Fatalf("embedded admin data-style %q does not match home stylesheet", styleURL)
	}
}

func TestThemeStatePreviewParameter(t *testing.T) {
	cfg := adminConfig()
	cfg.ImpressumURL = "https://legal.example"
	h := api.NewRouter(cfg, newTestResultsStore(t)).SetupRoutes()
	css := func() string { return themeRequest(h, "GET", "/branding.css", "", "").Body.String() }
	parse := func(rec *httptest.ResponseRecorder) (results.Theme, *string) {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("unexpected status %d: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Active results.Theme `json:"active"`
			CSS    *string       `json:"css"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode theme state: %v", err)
		}
		return body.Active, body.CSS
	}

	if _, got := parse(themeRequest(h, "GET", adminPath+"?preview=0", testToken, "")); got != nil {
		t.Fatal("preview=0 must omit css")
	}
	for _, query := range []string{"?preview=1", "?other=1&preview=1"} {
		_, got := parse(themeRequest(h, "GET", adminPath+query, testToken, ""))
		if got == nil || *got != css() || !strings.Contains(*got, ".footer-impressum") {
			t.Fatalf("GET %s css mismatch", query)
		}
	}

	const orbit = `{"name":"orbit","primaryDark":"#95eaff","primaryLight":"#115b9c","secondaryDark":"#c5b6ff","secondaryLight":"#6347bd"}`
	active, got := parse(themeRequest(h, "PUT", adminPath+"?preview=1", testToken, orbit))
	if active.Name != "orbit" || got == nil || *got != css() || !strings.Contains(*got, "orbit.webp") {
		t.Fatal("PUT ?preview=1 css did not match published branding.css")
	}

	// Clearing Impressum via live settings updates subsequent preview=1 reads.
	settings := themeRequest(h, "GET", settingsPath, testToken, "")
	var current struct {
		Active map[string]any `json:"active"`
	}
	if err := json.Unmarshal(settings.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	current.Active["impressumUrl"] = ""
	raw, _ := json.Marshal(current.Active)
	if rec := themeRequest(h, "PUT", settingsPath, testToken, string(raw)); rec.Code != http.StatusOK {
		t.Fatalf("clear impressum: %d %s", rec.Code, rec.Body.String())
	}
	_, got = parse(themeRequest(h, "GET", adminPath+"?preview=1", testToken, ""))
	if got == nil || *got != css() || strings.Contains(*got, ".footer-impressum") {
		t.Fatal("GET ?preview=1 kept stale impressum rule")
	}

	active, got = parse(themeRequest(h, "DELETE", adminPath+"?preview=1", testToken, ""))
	if active.Name != "classic" || got == nil || *got != "" {
		t.Fatalf("DELETE ?preview=1 returned %q for default Classic", func() string {
			if got == nil {
				return "<nil>"
			}
			return *got
		}())
	}

	// Concurrent PUT/GET with ?preview=1 must return CSS from the same snapshot as active.
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			name := []string{"current", "orbit"}[i%2]
			body := `{"name":"` + name + `","primaryDark":"#ffcd7a","primaryLight":"#9c381e","secondaryDark":"#a4eadb","secondaryLight":"#165654"}`
			putActive, putCSS := parse(themeRequest(h, "PUT", adminPath+"?preview=1", testToken, body))
			if putActive.Name != name || putCSS == nil || !strings.Contains(*putCSS, name+".webp") {
				t.Errorf("PUT ?preview=1 snapshot mismatch for %s", name)
			}
			getActive, getCSS := parse(themeRequest(h, "GET", adminPath+"?preview=1", testToken, ""))
			if getCSS == nil || (getActive.Name != "classic" && !strings.Contains(*getCSS, getActive.Name+".webp")) {
				t.Errorf("GET ?preview=1 snapshot mismatch for %s", getActive.Name)
			}
		})
	}
	wg.Wait()
}

func TestPublishedThemeGzipAndArtCache(t *testing.T) {
	h := api.NewRouter(adminConfig(), newTestResultsStore(t)).SetupRoutes()
	for _, name := range []string{"current", "bloom", "orbit"} {
		body := `{"name":"` + name + `","primaryDark":"#ffcd7a","primaryLight":"#9c381e","secondaryDark":"#a4eadb","secondaryLight":"#165654"}`
		if res := themeRequest(h, "PUT", adminPath, testToken, body); res.Code != http.StatusOK {
			t.Fatalf("publish %s: %d", name, res.Code)
		}
		get := func(path, byteRange string) *httptest.ResponseRecorder {
			req := httptest.NewRequest("GET", adminOrigin+path, nil)
			req.Header.Set("Accept-Encoding", "gzip")
			req.Header.Set("Range", byteRange)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			return rec
		}
		art := get("/themes/"+name+".webp", "")
		if art.Code != 200 || art.Header().Get("Content-Encoding") != "" || art.Header().Get("Content-Type") != "image/webp" || !strings.Contains(art.Header().Get("Cache-Control"), "max-age=") {
			t.Errorf("artwork headers: %v", art.Header())
		}
		css := get("/branding.css", "")
		if css.Header().Get("Content-Encoding") != "gzip" || css.Header().Get("Vary") != "Accept-Encoding" || css.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("branding headers: %v", css.Header())
		}
		z, err := gzip.NewReader(css.Body)
		if err != nil {
			t.Fatal(err)
		}
		plain, err := io.ReadAll(z)
		z.Close()
		if err != nil || !strings.Contains(string(plain), name+".webp") || string(plain) != themeRequest(h, "GET", "/branding.css", "", "").Body.String() {
			t.Fatalf("stale or invalid compressed %s CSS: %v", name, err)
		}
		if get("/branding.css", "bytes=0-9").Header().Get("Content-Encoding") != "" {
			t.Fatal("compressed range response")
		}
	}
}
