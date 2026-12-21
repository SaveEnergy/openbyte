package api

import (
	"hash/maphash"
	"sync"
	"sync/atomic"
	"time"

	"github.com/saveenergy/openbyte/internal/config"
)

type RateLimiter struct {
	rateLimitPerIP   int
	globalRateLimit  int
	ipLimits         map[string]*IPLimit
	mu               sync.Mutex
	globalTokens     int
	globalLastRefill time.Time
	blockedUntil     atomic.Pointer[time.Time]
	lastCleanup      time.Time
	cleanupInterval  time.Duration
	ipLimitTTL       time.Duration
	maxIPEntries     int
	denials          atomic.Pointer[ipDenials]
}

type IPLimit struct {
	tokens     int
	lastRefill time.Time
}

// A slot holds one immutable denial. Hash collisions only cost a cache miss.
type ipDenials [64]atomic.Pointer[ipDenial]

type ipDenial struct {
	ip    string
	until time.Time
}

var denialSeed = maphash.MakeSeed()

func (d *ipDenials) slot(ip string) *atomic.Pointer[ipDenial] {
	return &d[maphash.String(denialSeed, ip)%uint64(len(d))]
}

func NewRateLimiter(cfg *config.Config) *RateLimiter {
	maxIPEntries := max(cfg.GlobalRateLimit*20, 10000)
	now := time.Now()
	return &RateLimiter{
		rateLimitPerIP:   cfg.RateLimitPerIP,
		globalRateLimit:  cfg.GlobalRateLimit,
		ipLimits:         make(map[string]*IPLimit),
		globalTokens:     cfg.GlobalRateLimit,
		globalLastRefill: now,
		lastCleanup:      now,
		cleanupInterval:  5 * time.Minute,
		ipLimitTTL:       10 * time.Minute,
		maxIPEntries:     maxIPEntries,
	}
}

func (rl *RateLimiter) Allow(ip string) bool {
	if d := rl.denials.Load(); d != nil {
		if hit := d.slot(ip).Load(); hit != nil && hit.ip == ip && time.Until(hit.until) > 0 {
			return false
		}
	}

	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	refillTokens(&rl.globalTokens, &rl.globalLastRefill, rl.globalRateLimit, now)
	if rl.globalTokens <= 0 {
		return false
	}

	if rl.cleanupInterval > 0 && rl.ipLimitTTL > 0 && now.Sub(rl.lastCleanup) >= rl.cleanupInterval {
		rl.cleanupExpiredIPLimits(now)
		rl.lastCleanup = now
	}

	limit, exists := rl.ipLimits[ip]
	if !exists {
		if rl.maxIPEntries > 0 && len(rl.ipLimits) >= rl.maxIPEntries {
			return false
		}
		limit = &IPLimit{
			tokens:     rl.rateLimitPerIP,
			lastRefill: now,
		}
		rl.ipLimits[ip] = limit
	}

	refillTokens(&limit.tokens, &limit.lastRefill, rl.rateLimitPerIP, now)
	if limit.tokens <= 0 {
		if rl.rateLimitPerIP > 0 {
			rl.rememberDenial(ip, limit, now)
		}
		return false
	}

	rl.globalTokens--
	limit.tokens--
	if rl.globalTokens == 0 {
		until := earliestRefill(rl.globalLastRefill, rl.globalRateLimit)
		rl.blockedUntil.Store(&until)
	}
	return true
}

// Refill requires both a full second and at least one token. Round down
// so a cached rejection can never delay a possible refill.
func earliestRefill(last time.Time, rate int) time.Time {
	return last.Add(max(time.Second, time.Minute/time.Duration(rate)))
}

// Called with rl.mu held. Skip only requests that could change neither
// bucket nor run cleanup. A cleanup could remove the exhausted bucket.
func (rl *RateLimiter) rememberDenial(ip string, limit *IPLimit, now time.Time) {
	d := rl.denials.Load()
	if d == nil {
		d = new(ipDenials)
		rl.denials.Store(d)
	}
	slot := d.slot(ip)
	if prior := slot.Load(); prior != nil && now.Before(prior.until) {
		return // Don't churn allocations for colliding addresses.
	}
	until := earliestRefill(limit.lastRefill, rl.rateLimitPerIP)
	if global := earliestRefill(rl.globalLastRefill, rl.globalRateLimit); global.Before(until) {
		until = global
	}
	if rl.cleanupInterval > 0 && rl.ipLimitTTL > 0 {
		if cleanup := rl.lastCleanup.Add(rl.cleanupInterval); cleanup.Before(until) {
			until = cleanup
		}
	}
	if now.Before(until) {
		slot.Store(&ipDenial{ip: ip, until: until})
	}
}

func refillTokens(tokens *int, lastRefill *time.Time, rate int, now time.Time) {
	elapsed := now.Sub(*lastRefill)
	if elapsed < time.Second {
		return
	}
	tokensToAdd := int(elapsed.Seconds() * float64(rate) / 60.0)
	if tokensToAdd <= 0 {
		return
	}
	*tokens += tokensToAdd
	if *tokens > rate {
		*tokens = rate
	}
	consumed := time.Duration(float64(tokensToAdd) / float64(rate) * 60.0 * float64(time.Second))
	*lastRefill = (*lastRefill).Add(consumed)
}

// cleanupExpiredIPLimits removes stale buckets while Allow holds rl.mu.
func (rl *RateLimiter) cleanupExpiredIPLimits(now time.Time) {
	rl.denials.Store(nil)
	for key, limit := range rl.ipLimits {
		if now.Sub(limit.lastRefill) >= rl.ipLimitTTL {
			delete(rl.ipLimits, key)
		}
	}
}
