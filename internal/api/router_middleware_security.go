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
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Allocate the values together for this response. Each inner array
		// limits its slice to one value so Header.Add cannot affect a neighbor.
		values := [...][1]string{
			{"nosniff"},
			{"DENY"},
			{"strict-origin-when-cross-origin"},
			{"max-age=31536000; includeSubDomains"},
			{contentSecurityPolicy},
		}
		h := w.Header()
		h["X-Content-Type-Options"] = values[0][:]
		h["X-Frame-Options"] = values[1][:]
		h["Referrer-Policy"] = values[2][:]
		h["Strict-Transport-Security"] = values[3][:]
		h["Content-Security-Policy"] = values[4][:]
		next.ServeHTTP(w, r)
	})
}
