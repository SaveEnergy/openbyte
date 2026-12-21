package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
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
	resolver   *ClientIPResolver
	clientIP   string
	clientAddr netip.Addr
}

type accessLogWriter struct {
	responseWriter
}

var accessLogWriters = sync.Pool{New: func() any { return new(accessLogWriter) }}

// Only preformat constant fields for the server's original logger. A replacement
// handler must still receive every attribute on each record.
var (
	serverLogger       = slog.Default()
	downloadOKLogger   = newTransferLogger(http.MethodGet, "/download", http.StatusOK)
	downloadBadLogger  = newTransferLogger(http.MethodGet, "/download", http.StatusBadRequest)
	downloadFullLogger = newTransferLogger(http.MethodGet, "/download", http.StatusServiceUnavailable)
	uploadOKLogger     = newTransferLogger(http.MethodPost, "/upload", http.StatusOK)
	uploadErrorLogger  = newTransferLogger(http.MethodPost, "/upload", http.StatusInternalServerError)
	uploadFullLogger   = newTransferLogger(http.MethodPost, "/upload", http.StatusServiceUnavailable)
	accessLogPC        atomic.Uintptr
)

func newTransferLogger(method, path string, status int) *slog.Logger {
	return serverLogger.With(
		slog.String("method", method),
		slog.String("path", apiV1Prefix+path),
		slog.Int("status", status),
	)
}

func transferAccessLogger(method, path string, status int) *slog.Logger {
	switch {
	case method == http.MethodGet && path == apiV1Prefix+"/download":
		switch status {
		case http.StatusOK:
			return downloadOKLogger
		case http.StatusBadRequest:
			return downloadBadLogger
		case http.StatusServiceUnavailable:
			return downloadFullLogger
		}
	case method == http.MethodPost && path == apiV1Prefix+"/upload":
		switch status {
		case http.StatusOK:
			return uploadOKLogger
		case http.StatusInternalServerError:
			return uploadErrorLogger
		case http.StatusServiceUnavailable:
			return uploadFullLogger
		}
	}
	return nil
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

// Transfer limits use the parsed address. Defer formatting until a request
// is logged, retaining any canonical IPv4 text the resolver already has.
// Uploads expose only the inner writer so an earlier rate limit check
// cannot supply the upload's address.
func (r *ClientIPResolver) resolveForTransfer(w http.ResponseWriter, req *http.Request, download bool) netip.Addr {
	ip, literal := r.addrFromRequest(req)
	var rw *responseWriter
	if download {
		if outer, ok := w.(*accessLogWriter); ok {
			rw = &outer.responseWriter
		}
	} else {
		rw, _ = w.(*responseWriter)
	}
	if rw != nil && rw.resolver == r {
		if !ip.IsValid() {
			literal = unknownClientIP
		}
		rw.clientIP = literal
		rw.clientAddr = ip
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
		rw.resolver = r.clientIPResolver
		if upload {
			next.ServeHTTP(&rw.responseWriter, req)
		} else {
			next.ServeHTTP(rw, req)
		}
		duration := time.Since(start)

		// Copy the log fields before releasing all request-specific references.
		status, ip, addr := rw.statusCode, rw.clientIP, rw.clientAddr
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
			if addr.IsValid() {
				ip = addr.String()
			} else {
				ip = r.clientIPResolver.FromRequest(req)
			}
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
	var fixed *slog.Logger
	if logger == serverLogger {
		fixed = transferAccessLogger(method, path, status)
	}
	if fixed != nil {
		logger = fixed
	} else {
		record.AddAttrs(slog.String("method", method), slog.String("path", path), slog.Int("status", status))
	}
	record.AddAttrs(
		slog.Float64("duration_ms", float64(duration.Microseconds())/1000),
		slog.String("ip", ip),
	)
	_ = logger.Handler().Handle(ctx, record)
}
