package results_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/saveenergy/openbyte/internal/results"
)

func TestHandlerRoundTrip(t *testing.T) {
	h := newResultsAPI(tempStore(t, 100))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, saveRequest(sampleResultPayload))
	checkResponse(t, rec, http.StatusCreated)

	var saved struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&saved); err != nil {
		t.Fatalf("decode save response: %v", err)
	}
	if len(saved.ID) != 8 || saved.URL != "/results/"+saved.ID {
		t.Fatalf("expected an 8-character ID and matching share URL, got %+v", saved)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, resultsPath+"/"+saved.ID, nil))
	checkResponse(t, rec, http.StatusOK)
	req := httptest.NewRequest(http.MethodGet, resultsPath+"/"+saved.ID, nil)
	req.Proto, req.ProtoMajor, req.ProtoMinor = "HTTP/2.0", 2, 0
	stream := httptest.NewRecorder()
	h.ServeHTTP(stream, req)
	checkResponse(t, stream, http.StatusOK)
	if !bytes.Equal(rec.Body.Bytes(), stream.Body.Bytes()) {
		t.Fatal("HTTP/2 returned different result bytes")
	}
	var result results.Result
	if err := json.NewDecoder(rec.Body).Decode(&result); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if result.ID != saved.ID || result.DownloadMbps != 500.5 || result.ServerName != "Test" {
		t.Errorf("unexpected saved result: %+v", result)
	}
}

func TestHandlerGetInvalidID(t *testing.T) {
	h := newResultsAPI(tempStore(t, 100))
	for _, tt := range []struct {
		name    string
		id      string
		status  int
		message string
	}{
		{"too short", "abc", http.StatusBadRequest, "invalid result ID"},
		{"too long", "abcdefgh1234", http.StatusBadRequest, "invalid result ID"},
		{"special chars", "abc-_...", http.StatusBadRequest, "invalid result ID"},
		{"valid but missing", "abcd1234", http.StatusNotFound, "result not found"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, resultsPath+"/"+tt.id, nil))
			checkError(t, rec, tt.status, tt.message)
		})
	}
}

func TestGetReturnsInternalErrorWhenStoreFails(t *testing.T) {
	store := tempStore(t, 100)
	store.Close()
	rec := httptest.NewRecorder()
	newResultsAPI(store).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, resultsPath+"/abc12345", nil))
	checkError(t, rec, http.StatusInternalServerError, "internal error")
}

func TestJitterAvailabilityRoundTrip(t *testing.T) {
	h := newResultsAPI(tempStore(t, 100))
	for _, tc := range []struct {
		body    string
		missing bool
		want    float64
	}{
		{`{}`, true, 0},
		{`{"jitter_ms":null,"server_name":"Frankfurt"}`, true, 0},
		{`{"jitter_ms":0,"server_name":"Frankfurt"}`, false, 0},
		{`{"jitter_ms":0.4}`, false, .4},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, saveRequest(tc.body))
		checkResponse(t, rec, http.StatusCreated)
		var saved struct{ ID string }
		if err := json.NewDecoder(rec.Body).Decode(&saved); err != nil {
			t.Fatal(err)
		}
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, resultsPath+"/"+saved.ID, nil))
		checkResponse(t, rec, http.StatusOK)
		var result results.Result
		if err := json.NewDecoder(rec.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		if result.JitterUnavailable != tc.missing || result.JitterMs != tc.want {
			t.Errorf("save %s returned %+v", tc.body, result)
		}
	}
}
