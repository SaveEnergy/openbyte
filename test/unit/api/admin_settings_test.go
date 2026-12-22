package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/saveenergy/openbyte/internal/api"
	"github.com/saveenergy/openbyte/internal/config"
)

const settingsPath = "/api/v1/admin/settings"

func settingsJSON(t *testing.T, settings config.ServerSettings) string {
	t.Helper()
	data, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAdminSettingsGuardAndValidation(t *testing.T) {
	cfg := adminConfig()
	cfg.DataDir = "/private/test-data"
	h := api.NewRouter(cfg, newTestResultsStore(t)).SetupRoutes()
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		if rec := themeRequest(h, method, settingsPath, "bad", ""); rec.Code != 401 {
			t.Errorf("%s without token: %d", method, rec.Code)
		}
	}
	req := httptest.NewRequest("DELETE", adminOrigin+settingsPath, nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Origin", "https://other.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("cross-origin delete: %d", rec.Code)
	}
	get := func() string { return themeRequest(h, "GET", settingsPath, testToken, "").Body.String() }
	original := get()
	for _, secret := range []string{cfg.DataDir, hex.EncodeToString(cfg.ThemeAdminTokenSHA256), testToken, cfg.PprofAddress, cfg.BindAddress} {
		if strings.Contains(original, secret) {
			t.Fatal("deployment-only config in settings response")
		}
	}
	settings := cfg.ServerSettings()
	settings.ServerName = "change"
	valid := settingsJSON(t, settings)
	replace := func(from, to string) string { return strings.Replace(valid, from, to, 1) }
	for _, body := range []string{
		"null", "{}", valid + "{}", replace("{", `{"bindAddress":"0.0.0.0",`), replace("{", `{"serverName":"extra",`),
		replace("change", "   "), replace("change", strings.Repeat("ü", 101)), replace("change", `a\nb`),
		replace(`"privacyUrl":"",`, ""), replace(`"impressumUrl":""`, `"impressumUrl":null`),
		replace(`"privacyUrl":""`, `"privacyUrl":null`), replace(`"impressumUrl":"",`, ""),
		replace(`"privacyUrl":""`, `"privacyUrl":"","privacy\u0055rl":""`),
		replace(`"resultRetentionDays":90`, `"resultRetentionDays":30,"resultRetentionDays":90`),
		replace(`"privacyUrl":""`, `"privacyUrl":"javascript:alert(1)"`),
		replace(`"impressumUrl":""`, `"impressumUrl":"https://user:secret@example.com"`),
		replace(`"privacyUrl":""`, `"privacyUrl":"//example.com"`),
		replace(`"maxTestDurationSeconds":300`, `"maxTestDurationSeconds":9223372036854775807`),
		replace(`"maxConcurrentTransfers":200`, `"maxConcurrentTransfers":1.5`),
		replace(`"maxConcurrentPerIp":64`, `"maxConcurrentPerIp":0`),
		replace(`"globalRateLimit":1000`, `"globalRateLimit":99`),
		replace(`"maxStoredResults":10000`, `"maxStoredResults":-1`),
		replace(`"resultRetentionDays":90`, `"resultRetentionDays":null`),
		replace(`"resultRetentionDays":90`, `"resultRetentionDays":0`),
		replace(`"resultRetentionDays":90`, `"resultRetentionDays":-1`),
		replace(`"resultRetentionDays":90`, `"resultRetentionDays":1.5`),
		replace(`"resultRetentionDays":90`, `"resultRetentionDays":106752`),
	} {
		got := themeRequest(h, "PUT", settingsPath, testToken, body)
		if got.Code != 400 || strings.Contains(got.Body.String(), "secret") {
			t.Errorf("PUT %q: %d %q", body, got.Code, got.Body.String())
		}
	}
	if got := themeRequest(h, "PUT", settingsPath, testToken, valid+strings.Repeat(" ", 16<<10)); got.Code != 413 {
		t.Errorf("oversized settings: %d", got.Code)
	}
	req = httptest.NewRequest("PUT", adminOrigin+settingsPath, strings.NewReader(valid))
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 415 || get() != original {
		t.Fatal("invalid input changed settings or missing content type accepted")
	}
}

func TestAdminSettingsLivePersistenceAndReset(t *testing.T) {
	cfg, store := adminConfig(), newTestResultsStore(t)
	cfg.PrivacyURL = "https://example.org/default"
	h := api.NewRouter(cfg, store).SetupRoutes()
	get := func(path string) *httptest.ResponseRecorder { return themeRequest(h, "GET", path, "", "") }
	const theme = `{"name":"feldberg","primaryDark":"#ffcd7a","primaryLight":"#9c381e","secondaryDark":"#a4eadb","secondaryLight":"#165654"}`
	if rec := themeRequest(h, "PUT", adminPath, testToken, theme); rec.Code != 200 {
		t.Fatal(rec.Body)
	}
	original := get("/branding.css").Body.String()
	values := cfg.ServerSettings()
	values.ServerName = `Stadt "Köln"`
	values.PrivacyURL = ""
	values.ImpressumURL = "https://example.org/legal"
	values.MaxTestDurationSeconds = 2
	values.MaxConcurrentTransfers = 8
	values.RateLimitPerIP = 1
	values.GlobalRateLimit = 2
	values.MaxStoredResults = 200
	values.ResultRetentionDays = 180
	put := func() *httptest.ResponseRecorder {
		return themeRequest(h, "PUT", settingsPath, testToken, settingsJSON(t, values))
	}
	if rec := put(); rec.Code != 200 {
		t.Fatal(rec.Body)
	}
	check := func() {
		t.Helper()
		var meta struct {
			Name string `json:"server_name"`
		}
		if err := json.Unmarshal(get("/api/v1/ping?meta=1").Body.Bytes(), &meta); err != nil || meta.Name != values.ServerName || strings.Contains(get("/api/v1/ping").Body.String(), "server_name") {
			t.Fatalf("ping: %+v %v", meta, err)
		}
		if get("/privacy.html").Code != 200 || get("/impressum").Header().Get("Location") != values.ImpressumURL {
			t.Fatal("incorrect legal routes")
		}
		css := get("/branding.css").Body.String()
		if !strings.Contains(css, ".footer-impressum") || !strings.Contains(css, "feldberg.webp") {
			t.Fatal("missing legal link or theme")
		}
		// A regression should fail the assertion without streaming into memory.
		req := httptest.NewRequest("GET", "/api/v1/download?duration=3", nil)
		ctx, cancel := context.WithCancel(req.Context())
		cancel()
		got := httptest.NewRecorder()
		h.ServeHTTP(got, req.WithContext(ctx))
		if got.Code != 400 || !strings.Contains(got.Body.String(), "1-2") {
			t.Fatal("old test duration still in use")
		}
	}
	check()
	if preview := themeRequest(h, "POST", adminPath+"/preview", testToken, theme); preview.Body.String() != get("/branding.css").Body.String() {
		t.Fatal("theme preview lost legal link")
	}
	const result = "/api/v1/results/abcdefgh"
	if get(result).Code == 429 || get(result).Code != 429 {
		t.Fatal("new result quota is not active")
	}
	values.ServerName = "Brooklyn"
	// An older client can rename the server without overwriting the new setting.
	legacy := strings.Replace(settingsJSON(t, values), `,"resultRetentionDays":180`, "", 1)
	if themeRequest(h, "PUT", settingsPath, testToken, legacy).Code != 200 || get(result).Code != 429 {
		t.Fatal("editing the name must not replenish the results quota")
	}
	// Unchanged fields follow a new environment on restart. A deliberately
	// cleared URL stays blank, including when administration is disabled.
	cfg.PrivacyURL = "https://example.org/new"
	cfg.MaxConcurrentPerIP = 3
	cfg.ThemeAdminTokenSHA256 = nil
	h = api.NewRouter(cfg, store).SetupRoutes()
	check()
	cfg.ThemeAdminTokenSHA256 = adminConfig().ThemeAdminTokenSHA256
	h = api.NewRouter(cfg, store).SetupRoutes()
	var state struct {
		Active, Defaults config.ServerSettings
		Customized       bool
	}
	values.MaxConcurrentPerIP = 3
	if err := json.Unmarshal(themeRequest(h, "GET", settingsPath, testToken, "").Body.Bytes(), &state); err != nil || state.Active != values || state.Defaults != cfg.ServerSettings() || !state.Customized {
		t.Fatalf("restored state: %+v %v", state, err)
	}
	if got := themeRequest(h, "DELETE", settingsPath, testToken, ""); got.Code != 200 || get("/branding.css").Body.String() != original || get("/impressum").Code != 404 {
		t.Fatal("reset affected appearance or retained legal link")
	}
	if err := json.Unmarshal(themeRequest(h, "GET", settingsPath, testToken, "").Body.Bytes(), &state); err != nil || state.Active != cfg.ServerSettings() || state.Customized {
		t.Fatalf("reset state: %+v %v", state, err)
	}
	for _, path := range []string{"/privacy", "/privacy.html", "/privacy/"} {
		if get(path).Header().Get("Location") != cfg.PrivacyURL {
			t.Errorf("%s did not revert", path)
		}
	}
	store.Close()
	if put().Code != 503 || get("/impressum").Code != 404 {
		t.Fatal("failed write changed live settings")
	}
}

func TestSettingsConcurrentPublication(t *testing.T) {
	cfg, store := adminConfig(), newTestResultsStore(t)
	h := api.NewRouter(cfg, store).SetupRoutes()
	a, b := cfg.ServerSettings(), cfg.ServerSettings()
	a.ServerName, b.ServerName = "A", strings.Repeat("B", 200)
	var wg sync.WaitGroup
	for _, v := range []config.ServerSettings{a, b} {
		body := settingsJSON(t, v)
		wg.Go(func() {
			for range 8 {
				saved := themeRequest(h, "PUT", settingsPath, testToken, body)
				var reply struct{ Active config.ServerSettings }
				if saved.Code != 200 || json.Unmarshal(saved.Body.Bytes(), &reply) != nil || reply.Active != v {
					t.Errorf("wrong publication for %q: %d %q", v.ServerName, saved.Code, saved.Body)
				}
				digest := sha256.Sum256(saved.Body.Bytes())
				if saved.Header().Get("ETag") != `"`+hex.EncodeToString(digest[:])+`"` {
					t.Error("settings revision does not match the published body")
				}
				got := themeRequest(h, "GET", "/api/v1/ping?meta=1", "", "")
				var data map[string]string
				if json.Unmarshal(got.Body.Bytes(), &data) != nil || (data["server_name"] != a.ServerName && data["server_name"] != b.ServerName) {
					t.Errorf("torn metadata: %q", got.Body)
				}
			}
		})
	}
	wg.Wait()
	restarted := api.NewRouter(cfg, store).SetupRoutes()
	if themeRequest(h, "GET", settingsPath, testToken, "").Body.String() != themeRequest(restarted, "GET", settingsPath, testToken, "").Body.String() {
		t.Fatal("live publication diverged from storage")
	}
}

func TestSettingsStaleDraftCannotUndoAnotherSave(t *testing.T) {
	cfg := adminConfig()
	h := api.NewRouter(cfg, newTestResultsStore(t)).SetupRoutes()
	current := themeRequest(h, "GET", settingsPath, testToken, "")
	etag := current.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing revision")
	}
	values := cfg.ServerSettings()
	values.MaxStoredResults *= 2
	latest := themeRequest(h, "PUT", settingsPath, testToken, settingsJSON(t, values))
	if latest.Code != 200 || latest.Header().Get("ETag") == etag {
		t.Fatal("no new revision on save")
	}
	for _, method := range []string{"PUT", "DELETE"} {
		body := ""
		if method == "PUT" {
			body = settingsJSON(t, cfg.ServerSettings())
		}
		req := httptest.NewRequest(method, adminOrigin+settingsPath, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+testToken)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("If-Match", etag)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		got := themeRequest(h, "GET", settingsPath, testToken, "")
		if rec.Code != 412 || got.Body.String() != latest.Body.String() || got.Header().Get("ETag") != latest.Header().Get("ETag") {
			t.Errorf("stale %s: %d", method, rec.Code)
		}
	}
}
