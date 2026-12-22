package api

import (
	"net/http"
	"time"
)

// Skip proxy resolution and lock contention while no request can pass.
// Only Allow can admit a request or change the token counts.
func (rl *RateLimiter) allowRequest(resolver *ClientIPResolver, w http.ResponseWriter, req *http.Request) bool {
	if until := rl.blockedUntil.Load(); until != nil {
		if time.Until(*until) > 0 {
			return false
		}
		// Another request may already have exhausted the next refill.
		rl.blockedUntil.CompareAndSwap(until, nil)
	}
	ip := resolver.resolveForLimit(w, req)
	return rl.allowIP(ip.text, ip.partial)
}

func respondRateLimited(w http.ResponseWriter) {
	h := w.Header()
	fields := [2]string{retryAfterSec, contentTypeJSON}
	h[headerRetryAfter] = fields[:1:1]
	h[headerContentType] = fields[1:]
	writeJSONBody(w, rateLimitJSON, http.StatusTooManyRequests)
}

func (router *Router) applyRateLimit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !router.live.Load().limiter.allowRequest(router.clientIPResolver, w, r) {
			respondRateLimited(w)
			return
		}
		next(w, r)
	}
}
