package api

import (
	"context"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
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

// Only preformat constant fields for the server's original logger. A replacement
// handler must still receive every attribute on each record.
var (
	serverLogger     = slog.Default()
	downloadOKLogger = serverLogger.With(
		slog.String("method", http.MethodGet),
		slog.String("path", apiV1Prefix+"/download"),
		slog.Int("status", http.StatusOK),
	)
	accessLogPC atomic.Uintptr
)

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
		writeAccessLog(logger, req.Method, path, status, duration, ip)
	})
}

func writeAccessLog(logger *slog.Logger, method, path string, status int, duration time.Duration, ip string) {
	ctx := context.Background()
	// Match LogAttrs' level check after the address lookup.
	if !logger.Enabled(ctx, slog.LevelInfo) {
		return
	}

	// This call site is fixed. Keep source reporting without walking the
	// stack for each request. Concurrent first calls capture the same PC.
	pc := accessLogPC.Load()
	if pc == 0 {
		var pcs [1]uintptr
		runtime.Callers(2, pcs[:]) // skip Callers and writeAccessLog
		pc = pcs[0]
		accessLogPC.Store(pc)
	}
	record := slog.NewRecord(time.Now(), slog.LevelInfo, "HTTP request", pc)
	if logger == serverLogger && status == http.StatusOK && path == apiV1Prefix+"/download" && method == http.MethodGet {
		logger = downloadOKLogger
	} else {
		record.AddAttrs(slog.String("method", method), slog.String("path", path), slog.Int("status", status))
	}
	record.AddAttrs(
		slog.Float64("duration_ms", float64(duration.Microseconds())/1000),
		slog.String("ip", ip),
	)
	_ = logger.Handler().Handle(ctx, record)
}
