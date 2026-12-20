package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

const uploadRequestLogMinDuration = time.Second

type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

type accessLogWriter struct {
	// Bring the wrapper to 64 bytes on 64-bit systems to reduce false
	// sharing when adjacent pooled writers serve concurrent requests.
	_ [16]byte
	responseWriter
	resolver *ClientIPResolver
	clientIP string
}

var accessLogWriters = sync.Pool{New: func() any { return new(accessLogWriter) }}

// Resolve independently for every limit check. Only the access log can reuse
// the result, and only if it uses the same proxy trust configuration.
func (r *ClientIPResolver) resolveForLimit(w http.ResponseWriter, req *http.Request) string {
	ip := r.FromRequest(req)
	if rw, ok := w.(*accessLogWriter); ok && rw.resolver == r {
		rw.clientIP = ip
	}
	return ip
}

func (rw *responseWriter) Unwrap() http.ResponseWriter {
	return rw.ResponseWriter
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

func (rw *responseWriter) Flush() {
	if flusher, ok := rw.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func shouldSkipRequestLog(path string) bool {
	return strings.HasSuffix(path, "/ping")
}

func (r *Router) LoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		path := req.URL.Path
		if !strings.HasPrefix(path, "/api/") || shouldSkipRequestLog(path) {
			next.ServeHTTP(w, req)
			return
		}

		start := time.Now()
		rw := accessLogWriters.Get().(*accessLogWriter)
		rw.ResponseWriter = w
		rw.statusCode = http.StatusOK
		upload := strings.HasSuffix(path, "/upload")
		if upload {
			// Short successful uploads need no address for the access log.
			next.ServeHTTP(&rw.responseWriter, req)
		} else {
			rw.resolver = r.clientIPResolver
			next.ServeHTTP(rw, req)
		}
		duration := time.Since(start)

		// Copy the log fields before releasing all request-specific references.
		status, ip := rw.statusCode, rw.clientIP
		*rw = accessLogWriter{}
		accessLogWriters.Put(rw)

		if upload && status < http.StatusBadRequest && duration < uploadRequestLogMinDuration {
			return
		}
		// Check the level at completion, before any fallback IP lookup.
		logger := slog.Default()
		ctx := context.Background()
		if !logger.Enabled(ctx, slog.LevelInfo) {
			return
		}
		if ip == "" {
			ip = r.clientIPResolver.FromRequest(req)
		}
		logger.LogAttrs(ctx, slog.LevelInfo, "HTTP request",
			slog.String("method", req.Method),
			slog.String("path", path),
			slog.Int("status", status),
			slog.Float64("duration_ms", float64(duration.Microseconds())/1000),
			slog.String("ip", ip),
		)
	})
}
