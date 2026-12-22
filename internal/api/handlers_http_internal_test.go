package api

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRespondJSONCompleteBody(t *testing.T) {
	t.Parallel()
	for _, data := range []any{
		[]any{strings.Repeat("<&>", 100), 0.0000000123456789, "東京\n\xff"},
		[]any{strings.Repeat("x", 8192), math.NaN()},
		errorResponse{Error: "short"},
	} {
		wantStatus := http.StatusCreated
		want, err := json.Marshal(data)
		if err != nil {
			// A late encoding error must discard the entire response.
			wantStatus = http.StatusInternalServerError
			want = []byte(`{"error":"internal error"}`)
		}
		rec := httptest.NewRecorder()
		respondJSON(rec, data, http.StatusCreated)
		if rec.Code != wantStatus || rec.Body.String() != string(want) {
			t.Fatalf("got %d %q, want %d %q", rec.Code, rec.Body.String(), wantStatus, want)
		}
	}
}

func TestIsJSONContentType(t *testing.T) {
	t.Parallel()
	cases := []struct {
		ct   string
		want bool
	}{
		{"application/json", true},
		{"application/json; charset=utf-8", true},
		{"application/json;charset=utf-8", true},
		{"application/JSON", true},
		{"APPLICATION/JSON", true},
		{"application/jsonp", false},
		{"application/problem+json", false},
		{"application/json; charset", false},
		{"application/json; charset=utf-8; charset=ascii", false},
		{"text/plain", false},
		{"", false},
	}
	for _, tt := range cases {
		if got := isJSONContentType(tt.ct); got != tt.want {
			t.Errorf("Content-Type %q: got %v, want %v", tt.ct, got, tt.want)
		}
	}
}
