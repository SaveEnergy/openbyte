package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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

func TestRetryableStoreErrorsMapToServiceUnavailable(t *testing.T) {
	err := errors.Join(results.ErrStoreRetryable, errors.New("sqlite busy"))
	rec := httptest.NewRecorder()
	respondStoreError(rec, err, "internal error")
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
