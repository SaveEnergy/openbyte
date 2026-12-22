package results_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func saveRequest(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, resultsPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestHandlerSaveValidation(t *testing.T) {
	h := newResultsAPI(tempStore(t, 100))
	for _, tt := range []struct {
		name   string
		body   string
		status int
	}{
		{"empty object", `{}`, http.StatusCreated},
		{"case-insensitive field", `{"DOWNLOAD_MBPS":1.5}`, http.StatusCreated},
		{"missing underscore", `{"downloadMbps":1.5}`, http.StatusBadRequest},
		{"object at body limit", `{}` + strings.Repeat(" ", 4094), http.StatusCreated},
		{"null", `null`, http.StatusBadRequest},
		{"null with whitespace", " \nnull\t ", http.StatusBadRequest},
		{"negative download", `{"download_mbps":-1}`, http.StatusBadRequest},
		{"out of range", `{"download_mbps":200000}`, http.StatusBadRequest},
		{"multiple json objects", `{"download_mbps":100}{"upload_mbps":50}`, http.StatusBadRequest},
		{"trailing null", `{"download_mbps":100}null`, http.StatusBadRequest},
		{"invalid json", `{bad}`, http.StatusBadRequest},
		{"empty body", ``, http.StatusBadRequest},
		{"removed diagnostics", `{"diagnostics":{"download":{"peakMbps":105}}}`, http.StatusBadRequest},
		{"unknown field", `{"unknown":1}`, http.StatusBadRequest},
		{"long server name", `{"server_name":"` + strings.Repeat("x", 201) + `"}`, http.StatusBadRequest},
		{"oversized object", `{"server_name":"` + strings.Repeat("x", 5000) + `"}`, http.StatusRequestEntityTooLarge},
		{"unknown field before limit", `{"extra":0,"server_name":"` + strings.Repeat("x", 4096) + `"}`, http.StatusRequestEntityTooLarge},
		{"wrong type with oversized nested value", `{"jitter_ms":[{"x":"` + strings.Repeat("x", 4096) + `"}]}`, http.StatusRequestEntityTooLarge},
		{"unknown field before oversized second value", `{"extra":0}{"x":"` + strings.Repeat("x", 4096) + `"}`, http.StatusBadRequest},
		{"oversized second object", `{}{"server_name":"` + strings.Repeat("x", 4096) + `"}`, http.StatusRequestEntityTooLarge},
		{"oversized trailing whitespace", `{}` + strings.Repeat(" ", 4095), http.StatusRequestEntityTooLarge},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, saveRequest(tt.body))
			if tt.status == http.StatusRequestEntityTooLarge {
				checkError(t, rec, tt.status, "request body too large")
			} else {
				checkResponse(t, rec, tt.status)
			}
		})
	}
}

func TestSaveReturnsInternalErrorWhenStoreFails(t *testing.T) {
	store := tempStore(t, 100)
	store.Close()
	rec := httptest.NewRecorder()
	newResultsAPI(store).ServeHTTP(rec, saveRequest(sampleResultPayload))
	checkError(t, rec, http.StatusInternalServerError, "failed to save result")
}

func TestHandlerSaveRejectsWrongContentTypeDrainsBody(t *testing.T) {
	h := newResultsAPI(tempStore(t, 100))
	for _, contentType := range []string{"text/plain", "application/jsonp"} {
		t.Run(contentType, func(t *testing.T) {
			tb := &trackingBody{Reader: strings.NewReader(`{"download_mbps":1}`)}
			req := httptest.NewRequest(http.MethodPost, resultsPath, nil)
			req.Body = tb
			req.ContentLength = int64(tb.Len())
			req.Header.Set("Content-Type", contentType)
			rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}

			h.ServeHTTP(rec, req)

			checkError(t, rec.ResponseRecorder, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
			if tb.Len() != 0 {
				t.Fatal("expected body to be drained")
			}
			if !tb.closed {
				t.Fatal("expected body to be closed")
			}
			if len(rec.readDeadlines) != 2 || !rec.readDeadlines[1].IsZero() {
				t.Fatalf("read deadlines = %v, want bounded drain then reset", rec.readDeadlines)
			}
		})
	}
}

func TestSaveWithWriteFailureStillSetsCreatedStatus(t *testing.T) {
	fw := &failingResponseWriter{ResponseRecorder: httptest.NewRecorder()}
	newResultsAPI(tempStore(t, 100)).ServeHTTP(fw, saveRequest(sampleResultPayload))
	if fw.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", fw.Code, http.StatusCreated)
	}
	if fw.writes == 0 {
		t.Fatal("expected write to be attempted")
	}
}
