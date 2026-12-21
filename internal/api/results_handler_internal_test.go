package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/saveenergy/openbyte/internal/results"
)

func TestValidResultID(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		id   string
		want bool
	}{
		{id: "a1b2c3d4", want: true},
		{id: "ABCD1234", want: true},
		{id: "a1b2c3d", want: false},
		{id: "a1b2c3d!", want: false},
		{id: "a1b2c3ä4", want: false},
	} {
		if got := validResultID(test.id); got != test.want {
			t.Errorf("validResultID(%q) = %t, want %t", test.id, got, test.want)
		}
	}
}

func TestResultErrorResponseIsolation(t *testing.T) {
	h := &resultHandler{}
	reject := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/results", strings.NewReader(`{"upload_mbps":-1}`))
		req.Header.Set(headerContentType, contentTypeJSON)
		h.save(rec, req)
		if rec.Code != http.StatusBadRequest || rec.Body.String() != `{"error":"numeric fields must be \u003e= 0"}` {
			t.Fatalf("unexpected error response %d %q", rec.Code, rec.Body.String())
		}
		return rec
	}
	first := reject().Header()
	first.Add(headerCacheControl, "private")
	if first.Get(headerContentType) != contentTypeJSON {
		t.Fatal("appending Cache-Control changed Content-Type")
	}
	first[headerContentType][0] = "changed"
	second := reject().Header()
	if second.Get(headerContentType) != contentTypeJSON || second.Get(headerCacheControl) != valueNoStore || first.Get(headerContentType) != "changed" {
		t.Fatal("result responses shared header storage")
	}
}

func TestCreatedResultResponse(t *testing.T) {
	rec := httptest.NewRecorder()
	writeCreatedResult(rec, "0Az9Zab1")
	if rec.Code != http.StatusCreated || rec.Body.String() != `{"id":"0Az9Zab1","url":"/results/0Az9Zab1"}` {
		t.Fatalf("unexpected save response %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get(headerContentType) != contentTypeJSON || rec.Header().Get(headerCacheControl) != valueNoStore {
		t.Fatalf("unexpected save headers %v", rec.Header())
	}

	// A future change to the ID format must never produce unescaped JSON.
	rec = httptest.NewRecorder()
	writeCreatedResult(rec, `0123"567`)
	if rec.Code != http.StatusInternalServerError || rec.Body.String() != `{"error":"failed to save result"}` {
		t.Fatalf("unexpected invalid ID response %d %q", rec.Code, rec.Body.String())
	}
}

func TestRetryableStoreErrorsMapToServiceUnavailable(t *testing.T) {
	err := errors.Join(results.ErrStoreRetryable, errors.New("sqlite busy"))
	rec := httptest.NewRecorder()
	respondStoreError(rec, err, readResultFailed)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	var resp map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if got := resp["error"]; got != "store temporarily unavailable" {
		t.Fatalf("error = %q, want store temporarily unavailable", got)
	}
}
