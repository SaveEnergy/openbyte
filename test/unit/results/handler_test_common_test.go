package results_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/saveenergy/openbyte/internal/api"
	"github.com/saveenergy/openbyte/internal/config"
	"github.com/saveenergy/openbyte/internal/results"
)

const (
	resultsPath         = "/api/v1/results"
	sampleResultPayload = `{
		"download_mbps": 500.5,
		"upload_mbps": 100.2,
		"latency_ms": 8.1,
		"jitter_ms": 0.5,
		"loaded_latency_ms": 15.3,
		"bufferbloat_grade": "B",
		"ipv4": "203.0.113.1",
		"ipv6": "2001:db8::1",
		"server_name": "Test"
	}`
)

func checkResponse(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, status, rec.Body)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("cache-control = %q, want no-store", got)
	}
}

func checkError(t *testing.T, rec *httptest.ResponseRecorder, status int, message string) {
	t.Helper()
	checkResponse(t, rec, status)
	var resp map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if got := resp["error"]; got != message {
		t.Fatalf("error = %q, want %q", got, message)
	}
}

type failingResponseWriter struct {
	*httptest.ResponseRecorder
	writes int
}

func (fw *failingResponseWriter) Write(_ []byte) (int, error) {
	fw.writes++
	return 0, errors.New("write failed")
}

type trackingBody struct {
	*strings.Reader
	closed bool
}

func (tb *trackingBody) Close() error {
	tb.closed = true
	return nil
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	readDeadlines []time.Time
}

func (w *deadlineRecorder) SetReadDeadline(deadline time.Time) error {
	w.readDeadlines = append(w.readDeadlines, deadline)
	return nil
}

func newResultsAPI(store *results.Store) http.Handler {
	return api.NewRouter(config.DefaultConfig(), store).SetupRoutes()
}
