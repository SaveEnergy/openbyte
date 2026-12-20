package api

import "net/http"

const contentSecurityPolicy = "default-src 'self'; " +
	"font-src 'self'; " +
	"style-src 'self'; " +
	"script-src 'self'; " +
	"worker-src 'self'; " +
	"img-src 'self' data:; " +
	"connect-src 'self' https: http:"

func SecurityHeadersMiddleware(next http.Handler) http.Handler {
	// Use canonical header names so each request can assign them directly.
	headers := [...]struct{ name, value string }{
		{"X-Content-Type-Options", "nosniff"},
		{"X-Frame-Options", "DENY"},
		{"Referrer-Policy", "strict-origin-when-cross-origin"},
		{"Strict-Transport-Security", "max-age=31536000; includeSubDomains"},
		{"Content-Security-Policy", contentSecurityPolicy},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// One array per response. Cap each slice at one element so Header.Add
		// cannot overwrite a neighboring header.
		h := w.Header()
		var values [len(headers)]string
		for i, header := range headers {
			values[i] = header.value
			h[header.name] = values[i : i+1 : i+1]
		}
		next.ServeHTTP(w, r)
	})
}
