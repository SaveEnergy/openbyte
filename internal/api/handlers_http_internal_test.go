package api

import "testing"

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
