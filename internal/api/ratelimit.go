package api

import (
	"hash/maphash"
	"sync"
	"sync/atomic"
	"time"

	"github.com/saveenergy/openbyte/internal/config"
)

type RateLimiter struct {
	// Keep the lock and the counters written on each admission close
	// together when a small number of clients share the limiter.
	mu           sync.Mutex
	globalTokens int
	initial      [2]IPLimit

	rateLimitPerIP   int
	globalRateLimit  int
	ipLimits         map[string]*IPLimit
	globalLastRefill time.Time
	lastCleanup      time.Time
	cleanupInterval  time.Duration
	ipLimitTTL       time.Duration
	maxIPEntries     int
	blockedUntil     atomic.Pointer[time.Time]
	denials          atomic.Pointer[denialCache]
}

type IPLimit struct {
	tokens     int
	lastRefill time.Time
}

// The first two denials are stored directly. All deadlines use the same
// monotonic origin, including records carried over when the cache grows.
type denialCache struct {
	start  time.Time
	first  ipDenial
	second atomic.Pointer[ipDenial]
	slots  atomic.Pointer[ipDenials]
}

// Each primary slot can grow one fixed-size overflow group. A second
// collision only costs a cache miss.
type ipDenials [64]atomic.Pointer[ipDenial]

type denialGroup [16]atomic.Pointer[ipDenial]

type ipDenial struct {
	ip       string
	until    atomic.Int64 // nanoseconds since denialCache.start
	overflow atomic.Pointer[denialGroup]
}

// Only the locked writer renews a denial. The IP stays immutable so a
// reader can safely check it before loading the current deadline.
func (d *denialCache) setUntil(record *ipDenial, deadline time.Time) {
	record.until.Store(int64(deadline.Sub(d.start)))
}

func (d *denialCache) newRecord(ip string, until time.Time) *ipDenial {
	r := &ipDenial{ip: ip}
	d.setUntil(r, until)
	return r
}

var denialSeed = maphash.MakeSeed()

// A lookup returns only an exact match. Writers holding rl.mu also need
// the current occupant of a colliding slot to check its expiry.
func (d *ipDenials) probe(ip string, insert bool) (*atomic.Pointer[ipDenial], *ipDenial) {
	h := maphash.String(denialSeed, ip)
	slot := &d[h%uint64(len(d))]
	hit := slot.Load()
	if hit == nil || hit.ip == ip {
		return slot, hit
	}
	group := hit.overflow.Load()
	if group == nil {
		if !insert {
			return nil, nil
		}
		group = new(denialGroup)
		hit.overflow.Store(group)
	}
	slot = &group[(h/uint64(len(d)))%uint64(len(group))]
	hit = slot.Load()
	if !insert && hit != nil && hit.ip != ip {
		return nil, nil
	}
	return slot, hit
}

func (d *ipDenials) lookup(ip string) *ipDenial {
	_, hit := d.probe(ip, false)
	return hit
}

func (d *ipDenials) insertionSlot(ip string) (*atomic.Pointer[ipDenial], *ipDenial) {
	return d.probe(ip, true)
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
	return rl.allowIP(ip, false)
}

func (rl *RateLimiter) allowIP(ip string, partial bool) bool {
	if d := rl.denials.Load(); d != nil {
		var hit *ipDenial
		if slots := d.slots.Load(); slots != nil {
			hit = slots.lookup(ip)
		} else if d.first.ip == ip {
			hit = &d.first
		} else if second := d.second.Load(); second != nil && second.ip == ip {
			hit = second
		}
		if hit != nil && time.Duration(hit.until.Load()) > time.Since(d.start) {
			return false
		}
	}

	rl.mu.Lock()
	defer rl.mu.Unlock()

	limit := rl.ipLimits[ip]
	// Neither bucket can refill within a second of the older refill.
	// Read the monotonic clock once, even when a refresh is needed.
	oldest := rl.globalLastRefill
	if limit != nil && limit.lastRefill.Before(oldest) {
		oldest = limit.lastRefill
	}
	age := time.Since(oldest)
	cleanupDue := rl.cleanupInterval > 0 && rl.ipLimitTTL > 0 &&
		oldest.Sub(rl.lastCleanup)+age >= rl.cleanupInterval
	if limit == nil || limit.tokens <= 0 || rl.globalTokens <= 0 || age >= time.Second || cleanupDue {
		limit = rl.refresh(requestIP{text: ip, partial: partial}, limit, oldest.Add(age), cleanupDue)
		if limit == nil {
			return false
		}
	}
	rl.globalTokens--
	limit.tokens--
	if rl.globalTokens == 0 {
		until := earliestRefill(rl.globalLastRefill, rl.globalRateLimit)
		rl.blockedUntil.Store(&until)
	}
	return true
}

// refresh runs under rl.mu and returns a bucket with an available token,
// or nil if either limit or the address cap prevents admission.
func (rl *RateLimiter) refresh(key requestIP, limit *IPLimit, now time.Time, cleanupDue bool) *IPLimit {
	refillTokens(&rl.globalTokens, &rl.globalLastRefill, rl.globalRateLimit, now)
	if rl.globalTokens <= 0 {
		return nil
	}

	if cleanupDue {
		rl.cleanupExpiredIPLimits(now)
		rl.lastCleanup = now
		// Cleanup may have removed the bucket we looked up before refreshing.
		limit = rl.ipLimits[key.text]
	}

	if limit == nil {
		if rl.maxIPEntries > 0 && len(rl.ipLimits) >= rl.maxIPEntries {
			return nil
		}
		// All active buckets have a refill timestamp and a map entry,
		// whether stored here or allocated separately.
		for i := range rl.initial {
			if rl.initial[i].lastRefill.IsZero() {
				limit = &rl.initial[i]
				break
			}
		}
		if limit == nil {
			limit = new(IPLimit)
		}
		*limit = IPLimit{tokens: rl.rateLimitPerIP, lastRefill: now}
		rl.ipLimits[key.owned()] = limit
	}

	refillTokens(&limit.tokens, &limit.lastRefill, rl.rateLimitPerIP, now)
	if limit.tokens <= 0 {
		if rl.rateLimitPerIP > 0 {
			rl.rememberDenial(key, limit, now)
		}
		return nil
	}
	return limit
}

// Refill requires both a full second and at least one token. Round down
// so a cached rejection can never delay a possible refill.
func earliestRefill(last time.Time, rate int) time.Time {
	return last.Add(max(time.Second, time.Minute/time.Duration(rate)))
}

// Called with rl.mu held. Skip only requests that could change neither
// bucket nor run cleanup. A cleanup could remove the exhausted bucket.
func (rl *RateLimiter) rememberDenial(key requestIP, limit *IPLimit, now time.Time) {
	ip := key.text
	d := rl.denials.Load()
	var second *ipDenial
	var firstActive, secondActive bool
	if d != nil {
		elapsed := now.Sub(d.start)
		if slots := d.slots.Load(); slots != nil {
			slot, prior := slots.insertionSlot(ip)
			if prior != nil && elapsed < time.Duration(prior.until.Load()) {
				return
			}
			if until := rl.denialUntil(limit); now.Before(until) {
				if prior != nil && prior.ip == ip {
					d.setUntil(prior, until)
				} else {
					// A different IP can only replace an expired overflow entry.
					slot.Store(d.newRecord(key.owned(), until))
				}
			}
			return
		}
		second = d.second.Load()
		firstActive = elapsed < time.Duration(d.first.until.Load())
		secondActive = second != nil && elapsed < time.Duration(second.until.Load())
	}
	until := rl.denialUntil(limit)
	if !now.Before(until) {
		return
	}
	// A concurrent request may already have renewed this IP.
	if d != nil && d.first.ip == ip {
		if !firstActive {
			d.setUntil(&d.first, until)
		}
		return
	}
	if second != nil && second.ip == ip {
		if !secondActive {
			d.setUntil(second, until)
		}
		return
	}
	ip = key.owned()
	switch {
	case firstActive && secondActive:
		// Publish only after populating the table and any overflow group.
		slots := new(ipDenials)
		for _, record := range []*ipDenial{d.newRecord(ip, until), second, &d.first} {
			slot, _ := slots.insertionSlot(record.ip)
			slot.Store(record)
		}
		d.slots.Store(slots)
	case firstActive:
		d.second.Store(d.newRecord(ip, until))
	default:
		next := &denialCache{first: ipDenial{ip: ip}, start: now}
		if secondActive {
			// Existing readers may still use the second record with d.start.
			next.start = d.start
			next.second.Store(second)
		}
		next.setUntil(&next.first, until)
		rl.denials.Store(next)
	}
}

func (rl *RateLimiter) denialUntil(limit *IPLimit) time.Time {
	until := earliestRefill(limit.lastRefill, rl.rateLimitPerIP)
	if global := earliestRefill(rl.globalLastRefill, rl.globalRateLimit); global.Before(until) {
		until = global
	}
	if rl.cleanupInterval > 0 && rl.ipLimitTTL > 0 {
		if cleanup := rl.lastCleanup.Add(rl.cleanupInterval); cleanup.Before(until) {
			until = cleanup
		}
	}
	return until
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
			// Only the embedded buckets can be reused.
			if limit == &rl.initial[0] || limit == &rl.initial[1] {
				*limit = IPLimit{}
			}
		}
	}
}
