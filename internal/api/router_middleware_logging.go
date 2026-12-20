package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

const uploadRequestLogMinDuration = time.Second

type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

type accessLogWriter struct {
	responseWriter
	resolver *ClientIPResolver
	clientIP string
}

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

func shouldLogRequest(path string, status int, duration time.Duration) bool {
	if !strings.HasPrefix(path, "/api/") || shouldSkipRequestLog(path) {
		return false
	}
	if strings.HasSuffix(path, "/upload") {
		return status >= http.StatusBadRequest || duration >= uploadRequestLogMinDuration
	}
	return true
}

func (r *Router) serveForAccessLog(w http.ResponseWriter, req *http.Request, next http.Handler) (int, string) {
	// Successful short uploads are quiet. Keep their wrapper small and
	// resolve again only if the request actually needs a log entry.
	if strings.HasSuffix(req.URL.Path, "/upload") {
		rw := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}
		next.ServeHTTP(rw, req)
		return rw.statusCode, ""
	}
	rw := &accessLogWriter{
		responseWriter: responseWriter{ResponseWriter: w, statusCode: http.StatusOK},
		resolver:       r.clientIPResolver,
	}
	next.ServeHTTP(rw, req)
	return rw.statusCode, rw.clientIP
}

func (r *Router) LoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		path := req.URL.Path
		if !strings.HasPrefix(path, "/api/") || shouldSkipRequestLog(path) {
			next.ServeHTTP(w, req)
			return
		}

		start := time.Now()
		status, ip := r.serveForAccessLog(w, req, next)
		duration := time.Since(start)

		if !shouldLogRequest(path, status, duration) {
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
