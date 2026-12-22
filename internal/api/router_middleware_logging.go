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
	clientIP   requestIP
	clientAddr netip.Addr
}

type accessLogWriter struct {
	responseWriter
}

var accessLogWriters = sync.Pool{New: func() any { return new(accessLogWriter) }}

// Preformat only fixed fields on the server's original logger. These maps
// are built once and never retain paths or other data from requests.
var (
	serverLogger    = slog.Default()
	getAccessLogger = serverLogger.With(slog.String("method", http.MethodGet))
	accessLogPC     atomic.Uintptr

	downloadLoggers = routeAccessLoggers(http.MethodGet, apiV1Prefix+"/download", http.StatusOK, http.StatusBadRequest, http.StatusServiceUnavailable)
	uploadLoggers   = routeAccessLoggers(http.MethodPost, apiV1Prefix+"/upload", http.StatusOK, http.StatusInternalServerError, http.StatusServiceUnavailable)
	saveLoggers     = routeAccessLoggers(http.MethodPost, apiV1Prefix+"/results", http.StatusCreated, http.StatusBadRequest, http.StatusTooManyRequests)
	themeLoggers    = routeAccessLoggers(http.MethodGet, themeAPI, http.StatusOK, http.StatusUnauthorized, http.StatusTooManyRequests)
	previewLoggers  = routeAccessLoggers(http.MethodPost, themeAPI+"/preview", http.StatusOK, http.StatusBadRequest, http.StatusTooManyRequests)
)

func routeAccessLoggers(method, path string, statuses ...int) map[int]*slog.Logger {
	base := serverLogger.With(slog.String("method", method), slog.String("path", path))
	loggers := make(map[int]*slog.Logger, len(statuses))
	for _, status := range statuses {
		loggers[status] = base.With(slog.Int("status", status))
	}
	return loggers
}

func fixedAccessLogger(method, path string, status int) *slog.Logger {
	switch {
	case method == http.MethodGet && path == apiV1Prefix+"/download":
		return downloadLoggers[status]
	case method == http.MethodPost && path == apiV1Prefix+"/upload":
		return uploadLoggers[status]
	case method == http.MethodPost && path == apiV1Prefix+"/results":
		return saveLoggers[status]
	case method == http.MethodGet && path == themeAPI:
		return themeLoggers[status]
	case method == http.MethodPost && path == themeAPI+"/preview":
		return previewLoggers[status]
	}
	return nil
}

// Resolve independently for every limit check. Only the access log can reuse
// the result, and only if it uses the same proxy trust configuration.
func (r *ClientIPResolver) resolveForLimit(w http.ResponseWriter, req *http.Request) requestIP {
	if rw, ok := w.(*accessLogWriter); ok && rw.resolver == r {
		rw.clientIP = r.requestIP(req)
		return rw.clientIP
	}
	return r.requestIP(req)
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
		rw.clientIP = requestIP{text: literal}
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
		// A handler may abort through http.ErrAbortHandler.
		defer func() {
			*rw = accessLogWriter{}
			accessLogWriters.Put(rw)
		}()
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

		status, key, addr := rw.statusCode, rw.clientIP, rw.clientAddr
		if upload && status < http.StatusBadRequest && duration < uploadRequestLogMinDuration {
			return
		}
		// Check the level at completion, before any fallback IP lookup.
		logger := slog.Default()
		ctx := context.Background()
		if !logger.Enabled(ctx, slog.LevelInfo) {
			return
		}
		ip := key.text
		if ip == "" {
			if addr.IsValid() {
				ip = addr.String()
			} else {
				ip = r.clientIPResolver.FromRequest(req)
			}
		} else if logger != serverLogger {
			// A replacement handler may keep the record after Handle returns.
			ip = key.owned()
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

	// The built-in handler delegates timestamping to log.Logger. Replacement
	// handlers need the record time and all five attributes on every call.
	var fixed *slog.Logger
	var timestamp time.Time
	if logger == serverLogger {
		fixed = fixedAccessLogger(method, path, status)
	} else {
		timestamp = time.Now()
	}
	record := slog.NewRecord(timestamp, slog.LevelInfo, "HTTP request", pc)
	if fixed != nil {
		logger = fixed
	} else if logger == serverLogger && method == http.MethodGet {
		logger = getAccessLogger
		record.AddAttrs(slog.String("path", path), slog.Int("status", status))
	} else {
		record.AddAttrs(slog.String("method", method), slog.String("path", path), slog.Int("status", status))
	}
	record.AddAttrs(
		slog.Float64("duration_ms", float64(duration.Microseconds())/1000),
		slog.String("ip", ip),
	)
	_ = logger.Handler().Handle(ctx, record)
}
