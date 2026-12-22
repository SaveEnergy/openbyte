package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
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

type settingsResponse struct {
	once sync.Once
	body []byte
	etag string
}

// Encode once per snapshot, only when an admin needs the response or revision.
// Hash the exact body including defaults so a pre-restart draft cannot pin old limits.
func (s *serverSnapshot) encodedSettings() *settingsResponse {
	res := &s.settingsJSON
	res.once.Do(func() {
		res.body, _ = json.Marshal(&s.settings)
		digest := sha256.Sum256(res.body)
		res.etag = `"` + hex.EncodeToString(digest[:]) + `"`
	})
	return res
}

func (res *settingsResponse) respond(w http.ResponseWriter) {
	w.Header().Set("ETag", res.etag)
	respondEncodedJSON(w, res.body, http.StatusOK)
}

func (r *Router) adminSettings(w http.ResponseWriter, req *http.Request) {
	var active config.ServerSettings
	switch req.Method {
	case http.MethodGet, http.MethodHead:
		r.live.Load().encodedSettings().respond(w)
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
	if tag := req.Header.Get("If-Match"); tag != "" && tag != "*" && tag != prev.encodedSettings().etag {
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
	if err := r.resultsHandler.store.SaveSettings(req.Context(), active, defaults); err != nil {
		r.settingsMu.Unlock()
		adminError(w, "could not save settings", http.StatusServiceUnavailable)
		return
	}
	next := newServerSnapshot(state, prev.speedtest.transferResources, prev)
	r.live.Store(next)
	r.settingsMu.Unlock()
	// A later edit may already be live. Reply with this write's revision.
	next.encodedSettings().respond(w)
}

// A missing field preserves the current retention. Explicit null and zero
// both decode to zero, but still invoke UnmarshalJSONFrom and must fail.
type retentionInput struct {
	seen bool
	days int
}

func (d *retentionInput) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	d.seen = true
	return jsonv2.UnmarshalDecode(dec, &d.days)
}

func readSettings(w http.ResponseWriter, req *http.Request) (config.ServerSettings, bool) {
	var settings config.ServerSettings
	if !isJSONContentType(req.Header.Get(headerContentType)) {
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
	// Shadow only fields that need presence checks. Empty strings can clear
	// legal links, while missing or null URLs must never disable them.
	var input struct {
		config.ServerSettings
		PrivacyURL          *string        `json:"privacyUrl"`
		ImpressumURL        *string        `json:"impressumUrl"`
		ResultRetentionDays retentionInput `json:"resultRetentionDays"`
	}
	if jsonv2.Unmarshal(body, &input, jsonv2.RejectUnknownMembers(true)) != nil ||
		input.PrivacyURL == nil || input.ImpressumURL == nil {
		adminError(w, "invalid request", http.StatusBadRequest)
		return settings, false
	}
	settings = input.ServerSettings
	settings.ServerName = strings.TrimSpace(settings.ServerName)
	settings.PrivacyURL = strings.TrimSpace(*input.PrivacyURL)
	settings.ImpressumURL = strings.TrimSpace(*input.ImpressumURL)
	settings.ResultRetentionDays = input.ResultRetentionDays.days
	if input.ResultRetentionDays.seen && settings.ResultRetentionDays == 0 {
		adminError(w, "invalid settings", http.StatusBadRequest)
		return settings, false
	}
	return settings, true
}
