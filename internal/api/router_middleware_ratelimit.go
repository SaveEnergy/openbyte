package api

import "net/http"

// applyRateLimit wraps a handler with rate limit checking.
func (router *Router) applyRateLimit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !router.limiter.Allow(router.clientIPResolver.resolveForLimit(w, r)) {
			w.Header().Set(headerRetryAfter, retryAfterSec)
			respondJSON(w, map[string]string{"error": errRateLimitExceeded}, http.StatusTooManyRequests)
			return
		}
		next(w, r)
	}
}
