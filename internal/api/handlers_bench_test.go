package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/saveenergy/openbyte/internal/config"
	"github.com/saveenergy/openbyte/internal/results"
)

// benchJSONWriter is a minimal [http.ResponseWriter] for BenchmarkRespondJSON
// (avoids per-iteration [httptest.NewRecorder] allocations).
type benchJSONWriter struct {
	hdr http.Header
	buf bytes.Buffer
}

func (w *benchJSONWriter) Header() http.Header {
	if w.hdr == nil {
		w.hdr = make(http.Header)
	}
	return w.hdr
}

func (w *benchJSONWriter) WriteHeader(int) {}

func (w *benchJSONWriter) Write(b []byte) (int, error) {
	return w.buf.Write(b)
}

func BenchmarkRespondJSON(b *testing.B) {
	data := map[string]any{
		"version": "0.0.0+bench",
		"commit":  "deadbeef",
	}
	var w benchJSONWriter
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		w.buf.Reset()
		for k := range w.hdr {
			delete(w.hdr, k)
		}
		respondJSON(&w, data, 200)
	}
}

// Measure the bounded request decoder separately from validation and SQLite.
func BenchmarkDecodeResult(b *testing.B) {
	const payload = `{"download_mbps":555.123,"upload_mbps":123.899,"latency_ms":3.55,"jitter_ms":0.86,"loaded_latency_ms":32,"bufferbloat_grade":"A","ipv4":"192.0.2.1","ipv6":"2001:db8::1","server_name":"openByte"}`
	for _, name := range []string{"browser", "atLimit"} {
		b.Run(name, func(b *testing.B) {
			data := payload
			if name == "atLimit" {
				data += strings.Repeat(" ", maxResultBodyBytes-len(data))
			}
			var reader strings.Reader
			body := io.NopCloser(&reader)
			var r http.Request
			var w benchJSONWriter
			b.ReportAllocs()
			for b.Loop() {
				reader.Reset(data)
				r.Body = body
				req, err := decodeResult(&w, &r)
				if err != nil {
					b.Fatal(err)
				}
				if req.DownloadMbps != 555.123 || req.ServerName != "openByte" {
					b.Fatal("incorrect decoded result")
				}
			}
		})
	}
}

// Measure a shared result after lookup, including the write and buffer cleanup.
func BenchmarkResultJSON(b *testing.B) {
	for _, name := range []string{"browser", "escaped"} {
		b.Run(name, func(b *testing.B) {
			r := results.Result{
				ID: "B7I3q5Z1", DownloadMbps: 555.123, UploadMbps: 123.899, LatencyMs: 3.55, JitterMs: 0.86,
				LoadedLatencyMs: 32, BufferbloatGrade: "A", IPv4: "192.0.2.1", IPv6: "2001:db8::1",
				ServerName: "openByte", CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC),
			}
			if name == "escaped" {
				r.ServerName = "München <B> & C"
			}
			var w benchJSONWriter
			b.ReportAllocs()
			for b.Loop() {
				w.buf.Reset()
				writeResultJSON(&w, &r)
			}
			want, err := json.Marshal(&r)
			if err != nil || !bytes.Equal(w.buf.Bytes(), want) {
				b.Fatal("incorrect result response")
			}
		})
	}
}

// Isolate the response after SQLite has assigned a share ID.
func BenchmarkCreatedResult(b *testing.B) {
	var w benchJSONWriter
	b.ReportAllocs()
	for b.Loop() {
		clear(w.hdr)
		w.buf.Reset()
		writeCreatedResult(&w, "0Az9Zab1")
	}
	if w.buf.String() != `{"id":"0Az9Zab1","url":"/results/0Az9Zab1"}` {
		b.Fatal("unexpected save response")
	}
}

// Invalid IDs are rejected before the SQLite lookup.
// Include SQLite on hits and misses with a cancellable request, without
// timing the router or writing an access log for every iteration.
func BenchmarkGetResult(b *testing.B) {
	for _, name := range []string{"hit", "miss", "invalid"} {
		b.Run(name, func(b *testing.B) {
			store, err := results.New(filepath.Join(b.TempDir(), "results.db"), 10)
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(store.Close)
			id, status := "notFound", http.StatusNotFound
			switch name {
			case "invalid":
				id, status = "short", http.StatusBadRequest
			case "hit":
				status = http.StatusOK
				id, err = store.Save(b.Context(), results.Result{
					DownloadMbps: 500.5, UploadMbps: 100.2, LatencyMs: 8.1, JitterMs: 0.5,
					LoadedLatencyMs: 15.3, BufferbloatGrade: "B", IPv4: "192.0.2.1",
					IPv6: "2001:db8::1", ServerName: "bench",
				})
				if err != nil {
					b.Fatal(err)
				}
			}
			h := newResultHandler(store)
			req := httptest.NewRequestWithContext(b.Context(), http.MethodGet, "/api/v1/results/"+id, nil)
			req.SetPathValue("id", id)
			rec := httptest.NewRecorder()
			h.get(rec, req)
			if rec.Code != status {
				b.Fatalf("status %d, want %d", rec.Code, status)
			}
			var w benchJSONWriter
			b.ReportAllocs()
			for b.Loop() {
				clear(w.hdr)
				w.buf.Reset()
				h.get(&w, req)
			}
			if !bytes.Equal(w.buf.Bytes(), rec.Body.Bytes()) {
				b.Fatal("result response changed during benchmark")
			}
		})
	}
}

// Exercise the two URLs used by branding.js with a published logo pair.
func BenchmarkBrandLogo(b *testing.B) {
	var light, dark bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 256, 64))
	if err := png.Encode(&light, img); err != nil {
		b.Fatal(err)
	}
	if err := jpeg.Encode(&dark, img, nil); err != nil {
		b.Fatal(err)
	}
	r := NewRouter(nil, nil)
	s := r.themes
	logos, err := s.resolveLogos(s.defaults.logos, "pair", light.Bytes(), dark.Bytes())
	if err != nil {
		b.Fatal(err)
	}
	snapshot, err := s.render(s.defaults.theme, logos)
	if err != nil {
		b.Fatal(err)
	}
	s.active.Store(snapshot)
	h := r.SetupRoutes()
	for _, tc := range []struct {
		name, query string
		want        []byte
	}{
		{"light", "", light.Bytes()},
		{"dark", "?theme=dark", dark.Bytes()},
	} {
		b.Run(tc.name, func(b *testing.B) {
			req := httptest.NewRequest(http.MethodGet, brandingLogoPath+tc.query, nil)
			var w benchJSONWriter
			h.ServeHTTP(&w, req)
			b.ReportAllocs()
			for b.Loop() {
				clear(w.hdr)
				w.buf.Reset()
				h.ServeHTTP(&w, req)
			}
			if !bytes.Equal(w.buf.Bytes(), tc.want) {
				b.Fatal("incorrect logo")
			}
		})
	}
}

// Measure publication before compression or storage. Alternate validated
// colors so the output must change even when the artwork stays the same.
func BenchmarkThemeRender(b *testing.B) {
	s := newSiteThemes(config.DefaultConfig(), nil)
	for _, preset := range s.presets {
		b.Run(preset.Name, func(b *testing.B) {
			colors := [2]string{"#abcdef", "#ffcc00"}
			i := 0
			b.ReportAllocs()
			for b.Loop() {
				preset.PrimaryDark = colors[i]
				snap, err := s.render(preset, s.defaults.logos)
				if err != nil || snap.theme.PrimaryDark != colors[i] || len(snap.css.identity.data) == 0 {
					b.Fatalf("invalid theme render: %v", err)
				}
				i ^= 1
			}
		})
	}
}

type adminBenchWriter struct{ benchJSONWriter }

// Accept read deadlines so the benchmark doesn't measure ErrNotSupported formatting.
func (*adminBenchWriter) SetReadDeadline(time.Time) error { return nil }

// Measure the settings handler after authentication. Alternate real SQLite
// writes using the revision from the previous response, as the editor does.
func BenchmarkAdminSettings(b *testing.B) {
	store, err := results.New(filepath.Join(b.TempDir(), "results.db"), 10)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(store.Close)
	cfg := config.DefaultConfig()
	r := NewRouter(cfg, store)
	var w adminBenchWriter
	get := httptest.NewRequestWithContext(b.Context(), http.MethodGet, settingsAPI, nil)
	r.adminSettings(&w, get)
	initialTag := w.hdr.Get("ETag")
	if initialTag == "" {
		b.Fatal("missing initial settings revision")
	}
	b.Run("get", func(b *testing.B) {
		want := bytes.Clone(w.buf.Bytes())
		b.ReportAllocs()
		for b.Loop() {
			clear(w.hdr)
			w.buf.Reset()
			r.adminSettings(&w, get)
		}
		if !bytes.Equal(w.buf.Bytes(), want) || w.hdr.Get("ETag") != initialTag {
			b.Fatal("settings changed during reads")
		}
	})
	b.Run("put", func(b *testing.B) {
		var bodies [2][]byte
		for i, name := range []string{"London", "Berlin"} {
			settings := cfg.ServerSettings()
			settings.ServerName = name
			body, err := json.Marshal(settings)
			if err != nil {
				b.Fatal(err)
			}
			bodies[i] = body
		}
		reader := bytes.NewReader(bodies[0])
		req := httptest.NewRequestWithContext(b.Context(), http.MethodPut, settingsAPI, reader)
		req.Header.Set("Content-Type", contentTypeJSON)
		match := []string{initialTag}
		req.Header["If-Match"] = match
		i := 0
		b.ReportAllocs()
		for b.Loop() {
			clear(w.hdr)
			w.buf.Reset()
			reader.Reset(bodies[i])
			r.adminSettings(&w, req)
			tag := w.hdr.Get("ETag")
			if tag == "" || tag == match[0] {
				b.Fatal("missing or stale settings revision")
			}
			match[0] = tag
			i ^= 1
		}
	})
}

// Measure reads and palette edits after authentication. Edits include SQLite.
func BenchmarkAdminTheme(b *testing.B) {
	store, err := results.New(filepath.Join(b.TempDir(), "theme.db"), 10)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(store.Close)
	r := NewRouter(nil, store)
	s := r.themes
	b.Run("get", func(b *testing.B) {
		req := httptest.NewRequest(http.MethodGet, themeAPI, nil)
		var w adminBenchWriter
		r.readTheme(&w, req)
		want := bytes.Clone(w.buf.Bytes())
		b.ReportAllocs()
		for b.Loop() {
			clear(w.hdr)
			w.buf.Reset()
			r.readTheme(&w, req)
		}
		if !bytes.Equal(w.buf.Bytes(), want) || !bytes.Contains(want, []byte(`"presets"`)) {
			b.Fatal("incorrect theme response")
		}
	})
	b.Run("getPreview", func(b *testing.B) {
		for _, preset := range s.presets[:2] {
			b.Run(preset.Name, func(b *testing.B) {
				snap, err := s.render(preset, s.defaults.logos)
				if err != nil {
					b.Fatal(err)
				}
				s.active.Store(snap)
				b.Cleanup(func() { s.active.Store(s.defaults) })
				req := httptest.NewRequest(http.MethodGet, themeAPI+"?preview=1", nil)
				var w adminBenchWriter
				r.readTheme(&w, req)
				want := bytes.Clone(w.buf.Bytes())
				b.ReportAllocs()
				for b.Loop() {
					clear(w.hdr)
					w.buf.Reset()
					r.readTheme(&w, req)
				}
				if !bytes.Equal(w.buf.Bytes(), want) || !bytes.Contains(want, []byte(`"css":`)) {
					b.Fatal("incorrect preview theme response")
				}
			})
		}
	})
	b.Run("put", func(b *testing.B) {
		var bodies [2][]byte
		for i, color := range []string{"#abcdef", "#ffcc00"} {
			theme := s.defaults.theme
			theme.PrimaryDark = color
			data, err := json.Marshal(theme)
			if err != nil {
				b.Fatal(err)
			}
			bodies[i] = data
		}
		reader := bytes.NewReader(bodies[0])
		req := httptest.NewRequestWithContext(b.Context(), http.MethodPut, themeAPI, reader)
		req.Header.Set("Content-Type", contentTypeJSON)
		body := req.Body
		var w adminBenchWriter
		i := 0
		b.ReportAllocs()
		for b.Loop() {
			clear(w.hdr)
			w.buf.Reset()
			reader.Reset(bodies[i])
			req.Body = body
			r.updateTheme(&w, req)
			if !bytes.Contains(w.buf.Bytes(), bodies[i]) {
				b.Fatal("incorrect published theme")
			}
			i ^= 1
		}
	})
}

// Include request decoding and the CSS response, after authentication.
func BenchmarkThemePreview(b *testing.B) {
	r := NewRouter(nil, nil)
	s := r.themes
	for _, preset := range s.presets {
		b.Run(preset.Name, func(b *testing.B) {
			var bodies, want [2][]byte
			for i, color := range []string{"#abcdef", "#ffcc00"} {
				preset.PrimaryDark = color
				body, err := json.Marshal(preset)
				if err != nil {
					b.Fatal(err)
				}
				snap, err := s.render(preset, s.defaults.logos)
				if err != nil {
					b.Fatal(err)
				}
				bodies[i], want[i] = body, snap.css.identity.data
			}
			reader := bytes.NewReader(bodies[0])
			req := httptest.NewRequest(http.MethodPost, themeAPI+"/preview", reader)
			req.Header.Set("Content-Type", contentTypeJSON)
			body := req.Body
			var w adminBenchWriter
			i := 0
			b.ReportAllocs()
			for b.Loop() {
				clear(w.hdr)
				w.buf.Reset()
				reader.Reset(bodies[i])
				req.Body = body
				r.updateTheme(&w, req)
				i ^= 1
			}
			if !bytes.Equal(w.buf.Bytes(), want[i^1]) {
				b.Fatal("preview differs from published CSS")
			}
		})
	}
}
