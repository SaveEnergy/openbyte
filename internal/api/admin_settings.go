package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/saveenergy/openbyte/internal/config"
	"github.com/saveenergy/openbyte/internal/httpbody"
)

const settingsAPI = apiV1Prefix + "/admin/settings"

type settingsState struct {
	Active     config.ServerSettings `json:"active"`
	Defaults   config.ServerSettings `json:"defaults"`
	Customized bool                  `json:"customized"`
}

// Include deployment defaults so a form opened before a restart cannot
// silently pin old defaults or reset to an unexpected retention limit.
func (s settingsState) etag() string {
	data, _ := json.Marshal(s)
	digest := sha256.Sum256(data)
	return `"` + hex.EncodeToString(digest[:]) + `"`
}

func (s settingsState) respond(w http.ResponseWriter) {
	w.Header().Set("ETag", s.etag())
	respondJSON(w, s, http.StatusOK)
}

func (r *Router) adminSettings(w http.ResponseWriter, req *http.Request) {
	var active config.ServerSettings
	switch req.Method {
	case http.MethodGet, http.MethodHead:
		r.live.Load().settings.respond(w)
		return
	case http.MethodDelete:
		httpbody.Abort(w, req)
		active = r.live.Load().settings.Defaults
	case http.MethodPut:
		var ok bool
		active, ok = readSettings(w, req)
		if !ok {
			return
		}
	}
	// Preserve the order of durable writes and publications. A failed write
	// must leave the entire live configuration unchanged.
	r.settingsMu.Lock()
	prev := r.live.Load()
	if tag := req.Header.Get("If-Match"); tag != "" && tag != "*" && tag != prev.settings.etag() {
		r.settingsMu.Unlock()
		adminError(w, "settings have changed", http.StatusPreconditionFailed)
		return
	}
	if req.Method == http.MethodPut {
		// Clients predating this field must never shorten retention as a side
		// effect of an unrelated edit. Resolve omission under the write lock.
		if active.ResultRetentionDays == 0 {
			active.ResultRetentionDays = prev.settings.Active.ResultRetentionDays
		}
		if active.Validate() != nil {
			r.settingsMu.Unlock()
			adminError(w, "invalid settings", http.StatusBadRequest)
			return
		}
	}
	defaults := prev.settings.Defaults
	state := settingsState{Active: active, Defaults: defaults, Customized: active != defaults}
	err := r.resultsHandler.store.SaveSettings(req.Context(), active, defaults)
	if err == nil {
		r.live.Store(newServerSnapshot(state, prev.speedtest.transferResources, prev))
	}
	r.settingsMu.Unlock()
	if err != nil {
		adminError(w, "could not save settings", http.StatusServiceUnavailable)
		return
	}
	state.respond(w)
}

func readSettings(w http.ResponseWriter, req *http.Request) (config.ServerSettings, bool) {
	var settings config.ServerSettings
	media, _, err := mime.ParseMediaType(req.Header.Get(headerContentType))
	if err != nil || media != contentTypeJSON {
		httpbody.Abort(w, req)
		adminError(w, "unsupported content type", http.StatusUnsupportedMediaType)
		return settings, false
	}
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(5 * time.Second))
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, 16<<10))
	if err != nil {
		httpbody.Abort(w, req)
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			adminError(w, "request too large", http.StatusRequestEntityTooLarge)
		} else {
			adminError(w, "invalid request", http.StatusBadRequest)
		}
		return settings, false
	}
	_ = controller.SetReadDeadline(time.Time{})
	// Missing or null URLs must not silently disable legal notices. Reserve
	// zero for omitted retention in older requests. Explicit null and zero fail.
	var fields map[string]jsontext.Value
	if jsonv2.Unmarshal(body, &fields) != nil || fields["privacyUrl"].Kind() != '"' || fields["impressumUrl"].Kind() != '"' ||
		jsonv2.Unmarshal(body, &settings, jsonv2.RejectUnknownMembers(true)) != nil {
		adminError(w, "invalid request", http.StatusBadRequest)
		return settings, false
	}
	settings.ServerName = strings.TrimSpace(settings.ServerName)
	settings.PrivacyURL = strings.TrimSpace(settings.PrivacyURL)
	settings.ImpressumURL = strings.TrimSpace(settings.ImpressumURL)
	if _, sent := fields["resultRetentionDays"]; sent && settings.ResultRetentionDays == 0 {
		adminError(w, "invalid settings", http.StatusBadRequest)
		return settings, false
	}
	return settings, true
}
