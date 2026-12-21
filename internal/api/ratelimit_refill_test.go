package api

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/saveenergy/openbyte/internal/config"
)

func TestRefillTokensLowRates(t *testing.T) {
	tests := []struct {
		name    string
		rate    int
		elapsed time.Duration
	}{
		{name: "thirty per minute", rate: 30, elapsed: 2 * time.Second},
		{name: "ten per minute", rate: 10, elapsed: 6 * time.Second},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			start := time.Unix(1, 0)
			tokens := 0
			lastRefill := start

			refillTokens(&tokens, &lastRefill, test.rate, start.Add(test.elapsed))

			if tokens != 1 {
				t.Fatalf("tokens = %d, want 1", tokens)
			}
		})
	}
}

func TestRefillTokensPreservesFractionalRemainder(t *testing.T) {
	start := time.Unix(1, 0)
	tokens := 0
	lastRefill := start

	refillTokens(&tokens, &lastRefill, 10, start.Add(7*time.Second))
	if tokens != 1 {
		t.Fatalf("first refill tokens = %d, want 1", tokens)
	}
	if want := start.Add(6 * time.Second); !lastRefill.Equal(want) {
		t.Fatalf("first refill timestamp = %v, want %v", lastRefill, want)
	}

	refillTokens(&tokens, &lastRefill, 10, start.Add(12*time.Second))
	if tokens != 2 {
		t.Fatalf("second refill tokens = %d, want 2", tokens)
	}
	if want := start.Add(12 * time.Second); !lastRefill.Equal(want) {
		t.Fatalf("second refill timestamp = %v, want %v", lastRefill, want)
	}
}

func TestCleanupExpiredIPLimits(t *testing.T) {
	cfg := config.DefaultConfig()
	rl := NewRateLimiter(cfg)
	now := time.Unix(100, 0)
	rl.ipLimitTTL = time.Minute
	rl.ipLimits["expired"] = &IPLimit{tokens: 1, lastRefill: now.Add(-2 * time.Minute)}
	rl.ipLimits["current"] = &IPLimit{tokens: 1, lastRefill: now}

	rl.mu.Lock()
	rl.cleanupExpiredIPLimits(now)
	rl.mu.Unlock()

	if _, ok := rl.ipLimits["expired"]; ok {
		t.Fatal("expired IP limit was not removed")
	}
	if _, ok := rl.ipLimits["current"]; !ok {
		t.Fatal("current IP limit was removed")
	}
}

func TestRateLimiterCleanupConcurrentAllowStress(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.GlobalRateLimit = 5000
	cfg.RateLimitPerIP = 5000
	limiter := NewRateLimiter(cfg)
	limiter.cleanupInterval = 2 * time.Millisecond
	limiter.ipLimitTTL = 4 * time.Millisecond
	limiter.lastCleanup = time.Now().Add(-limiter.cleanupInterval)

	var wg sync.WaitGroup
	for worker := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range 2_000 {
				limiter.Allow(fmt.Sprintf("10.0.%d.%d", worker, n%64))
			}
		}()
	}
	wg.Wait()
}

func TestRateLimiterBoundedIPCardinality(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.GlobalRateLimit = 1000
	cfg.RateLimitPerIP = 1000
	limiter := NewRateLimiter(cfg)
	limiter.maxIPEntries = 2

	if !limiter.Allow("10.0.0.1") {
		t.Fatal("first IP should be allowed")
	}
	if !limiter.Allow("10.0.0.2") {
		t.Fatal("second IP should be allowed")
	}
	globalTokens := limiter.globalTokens
	if limiter.Allow("10.0.0.3") {
		t.Fatal("third unique IP should be rejected once map is full")
	}
	if limiter.globalTokens != globalTokens {
		t.Fatalf("capacity rejection consumed a global token: got %d, want %d", limiter.globalTokens, globalTokens)
	}
	if got := len(limiter.ipLimits); got != limiter.maxIPEntries {
		t.Fatalf("IP bucket count = %d, want %d", got, limiter.maxIPEntries)
	}
}

func TestRateLimiterCleanupReclaimsCapacityBeforeInsert(t *testing.T) {
	cfg := config.DefaultConfig()
	limiter := NewRateLimiter(cfg)
	now := time.Now()
	limiter.maxIPEntries = 1
	limiter.cleanupInterval = time.Minute
	limiter.ipLimitTTL = time.Minute
	limiter.lastCleanup = now.Add(-2 * time.Minute)
	limiter.ipLimits["expired"] = &IPLimit{
		tokens:     1,
		lastRefill: now.Add(-2 * time.Minute),
	}

	if !limiter.Allow("current") {
		t.Fatal("new IP should be admitted after due cleanup reclaims capacity")
	}
	if _, exists := limiter.ipLimits["expired"]; exists {
		t.Fatal("expired IP bucket was not removed")
	}
	if _, exists := limiter.ipLimits["current"]; !exists {
		t.Fatal("current IP bucket was not created")
	}
	if got := len(limiter.ipLimits); got != 1 {
		t.Fatalf("IP bucket count = %d, want 1", got)
	}
}

func TestRateLimiterGlobalExhaustionDoesNotTrackIP(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.GlobalRateLimit = 1
	cfg.RateLimitPerIP = 1
	limiter := NewRateLimiter(cfg)

	if !limiter.Allow("10.0.0.1") {
		t.Fatal("first IP should be allowed")
	}
	if limiter.Allow("10.0.0.2") {
		t.Fatal("second IP should be rejected by the global limit")
	}
	if _, exists := limiter.ipLimits["10.0.0.2"]; exists {
		t.Fatal("global rejection should not create an IP bucket")
	}
}

func TestRateLimiterRepeatedIPDenial(t *testing.T) {
	for _, rate := range []int{7, 120} {
		synctest.Test(t, func(t *testing.T) {
			rl := NewRateLimiter(&config.Config{RateLimitPerIP: rate, GlobalRateLimit: 600})
			const ip = "192.0.2.1"
			// Start the client's refill clock half a second after the global one.
			time.Sleep(500 * time.Millisecond)
			for range rate {
				if !rl.Allow(ip) {
					t.Fatalf("rate %d: rejected before quota exhausted", rate)
				}
			}
			if rl.Allow(ip) || rl.Allow(ip) || !rl.Allow("192.0.2.2") {
				t.Fatal("denial must apply only to the exhausted client")
			}
			time.Sleep(500 * time.Millisecond)
			if rl.Allow(ip) || !rl.globalLastRefill.Equal(time.Now()) {
				t.Fatal("repeated denial skipped the global refill")
			}
			wait := max(time.Second, (time.Minute+time.Duration(rate)-1)/time.Duration(rate))
			time.Sleep(wait - 500*time.Millisecond - time.Nanosecond)
			if rl.Allow(ip) {
				t.Fatalf("rate %d: admitted before refill", rate)
			}
			time.Sleep(time.Nanosecond)
			if !rl.Allow(ip) {
				t.Fatalf("rate %d: rejected at refill", rate)
			}
		})
	}
}

func TestRateLimiterIPDenialExpiresAtCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rl := NewRateLimiter(&config.Config{RateLimitPerIP: 1, GlobalRateLimit: 10})
		rl.cleanupInterval = 500 * time.Millisecond
		rl.ipLimitTTL = rl.cleanupInterval
		const ip = "192.0.2.1"
		if !rl.Allow(ip) || rl.Allow(ip) {
			t.Fatal("expected to exhaust the client quota")
		}
		time.Sleep(rl.cleanupInterval)
		if !rl.Allow(ip) || rl.globalTokens != 8 {
			t.Fatal("due cleanup must replace the expired bucket before checking quota")
		}
	})
}

func TestRateLimiterOverlappingDenials(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rl := NewRateLimiter(&config.Config{RateLimitPerIP: 60, GlobalRateLimit: 600})
		ips := []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"}
		const offset = 250 * time.Millisecond
		for i, ip := range ips {
			// Offset the client clocks from each other and the global clock.
			time.Sleep(offset)
			for range 60 {
				if !rl.Allow(ip) {
					t.Fatalf("early rejection for %s", ip)
				}
			}
			for _, exhausted := range ips[:i+1] {
				if rl.Allow(exhausted) {
					t.Fatalf("exhausted client %s admitted", exhausted)
				}
			}
		}
		time.Sleep(offset) // The global bucket refills before any client does.
		for _, due := range ips {
			time.Sleep(offset - time.Nanosecond)
			if rl.Allow(due) {
				t.Fatalf("admitted %s before refill", due)
			}
			time.Sleep(time.Nanosecond)
			for _, ip := range ips {
				if rl.Allow(ip) != (ip == due) {
					t.Fatalf("checking %s when only %s is due", ip, due)
				}
			}
		}
	})
}

func TestRateLimiterCarriesSecondDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rl := NewRateLimiter(&config.Config{RateLimitPerIP: 60, GlobalRateLimit: 600})
		const step = 100 * time.Millisecond
		for _, ip := range []string{"a", "b", "c"} {
			time.Sleep(step)
			for range 60 {
				if !rl.Allow(ip) {
					t.Fatalf("early rejection for %s", ip)
				}
			}
		}
		time.Sleep(time.Second - 3*step)
		if rl.Allow("a") || rl.Allow("b") {
			t.Fatal("only the global bucket should have refilled")
		}
		time.Sleep(step)
		// Replace the expired first denial while the second is still active.
		if rl.Allow("c") {
			t.Fatal("early admission for c")
		}
		for _, ip := range []string{"b", "c"} {
			time.Sleep(step - time.Nanosecond)
			if rl.Allow(ip) {
				t.Fatalf("admitted %s before refill", ip)
			}
			time.Sleep(time.Nanosecond)
			if !rl.Allow(ip) || rl.Allow(ip) {
				t.Fatalf("expected one token at refill for %s", ip)
			}
		}
	})
}

func TestRateLimiterDenialCollisions(t *testing.T) {
	// Occupy the primary slots to find clients that also share an overflow
	// slot, independent of the process hash seed.
	var table ipDenials
	for i := range table {
		table[i].Store(&ipDenial{ip: "occupied"})
	}
	groups := make(map[*atomic.Pointer[ipDenial]][]string)
	var ips []string
	for i := 0; len(ips) < 4; i++ {
		ip := fmt.Sprintf("2001:db8::%x", i+1)
		slot, _ := table.insertionSlot(ip)
		ips = append(groups[slot], ip)
		groups[slot] = ips
	}
	synctest.Test(t, func(t *testing.T) {
		rl := NewRateLimiter(&config.Config{RateLimitPerIP: 1, GlobalRateLimit: 1000})
		for _, ip := range ips {
			if !rl.Allow(ip) || rl.Allow(ip) || rl.Allow(ip) {
				t.Fatalf("expected one admission for %s", ip)
			}
		}
		slots := rl.denials.Load().slots.Load()
		cached := 0
		for _, ip := range ips {
			if hit := slots.lookup(strings.Clone(ip)); hit != nil {
				if hit.ip != ip {
					t.Fatalf("lookup for %s matched %s", ip, hit.ip)
				}
				cached++
			}
		}
		if cached != 2 {
			t.Fatalf("cached %d clients, want one primary and one overflow", cached)
		}
		time.Sleep(time.Second) // The global bucket can refill before any client.
		for _, ip := range ips {
			if rl.Allow(ip) {
				t.Fatalf("early admission for %s", ip)
			}
		}
		time.Sleep(59 * time.Second)
		for _, ip := range ips {
			if !rl.Allow(ip) || rl.Allow(ip) {
				t.Fatalf("incorrect refill for %s", ip)
			}
		}
	})
}

func TestRateLimiterWarmBucketsRefreshIndependently(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rl := NewRateLimiter(&config.Config{RateLimitPerIP: 60, GlobalRateLimit: 120})
		const ip = "192.0.2.1"
		check := func(global, client int) {
			t.Helper()
			if !rl.Allow(ip) {
				t.Fatal("expected admission")
			}
			if rl.globalTokens != global || rl.ipLimits[ip].tokens != client {
				t.Fatalf("global/client tokens = %d/%d, want %d/%d",
					rl.globalTokens, rl.ipLimits[ip].tokens, global, client)
			}
		}
		time.Sleep(500 * time.Millisecond)
		check(119, 59)
		time.Sleep(500*time.Millisecond - time.Nanosecond)
		check(118, 58)
		time.Sleep(time.Nanosecond)
		check(119, 57) // Only the global bucket has reached one second.
		time.Sleep(500 * time.Millisecond)
		check(118, 57) // Only the client bucket refills.
	})
}

func TestRateLimiterCleanupWithTokensRemaining(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rl := NewRateLimiter(&config.Config{RateLimitPerIP: 3, GlobalRateLimit: 10})
		rl.cleanupInterval = 500 * time.Millisecond
		rl.ipLimitTTL = rl.cleanupInterval
		const ip = "192.0.2.1"
		if !rl.Allow(ip) {
			t.Fatal("first admission failed")
		}
		time.Sleep(rl.cleanupInterval - time.Nanosecond)
		if !rl.Allow(ip) || rl.ipLimits[ip].tokens != 1 {
			t.Fatal("client bucket replaced too soon")
		}
		time.Sleep(time.Nanosecond)
		if !rl.Allow(ip) || rl.ipLimits[ip].tokens != 2 || rl.globalTokens != 7 {
			t.Fatal("must spend from the new bucket after cleanup")
		}
	})
}

func TestRateLimiterReusesExpiredBucketsIndependently(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rl := NewRateLimiter(&config.Config{RateLimitPerIP: 2, GlobalRateLimit: 20})
		rl.maxIPEntries = 3
		rl.cleanupInterval = 500 * time.Millisecond
		rl.ipLimitTTL = rl.cleanupInterval
		if !rl.Allow("a") || !rl.Allow("a") || rl.Allow("a") {
			t.Fatal("expected first client to exhaust its quota")
		}
		time.Sleep(250 * time.Millisecond)
		if !rl.Allow("b") || !rl.Allow("c") || rl.Allow("d") {
			t.Fatal("expected three distinct buckets at capacity")
		}
		time.Sleep(250 * time.Millisecond) // Only a has expired.
		if !rl.Allow("d") || rl.Allow("a") || rl.ipLimits["a"] != nil {
			t.Fatal("expected a fresh bucket for d at capacity")
		}
		for _, ip := range []string{"b", "c", "d"} {
			if !rl.Allow(ip) || rl.Allow(ip) {
				t.Fatalf("expected one remaining token for %s", ip)
			}
		}
		time.Sleep(rl.ipLimitTTL)
		if !rl.Allow("a") || !rl.Allow("b") || !rl.Allow("c") || len(rl.ipLimits) != 3 {
			t.Fatal("expected fresh balances after all buckets expired")
		}
	})
}

func BenchmarkRateLimiterDenialBurst(b *testing.B) {
	cfg := &config.Config{RateLimitPerIP: 1, GlobalRateLimit: 1000}
	for _, n := range []int{1, 2, 3, 8} {
		b.Run(fmt.Sprintf("Clients%d", n), func(b *testing.B) {
			ips := make([]string, n)
			for i := range ips {
				ips[i] = fmt.Sprintf("192.0.2.%d", i+1)
			}
			b.ReportAllocs()
			for b.Loop() {
				rl := NewRateLimiter(cfg)
				for _, ip := range ips {
					if !rl.Allow(ip) || rl.Allow(ip) {
						b.Fatal("expected one admission per client")
					}
				}
			}
		})
	}
}

func BenchmarkRateLimiterDenialRenewal(b *testing.B) {
	for _, n := range []int{1, 2, 8, 128, 256} {
		b.Run(fmt.Sprintf("Clients%d", n), func(b *testing.B) {
			rl := NewRateLimiter(&config.Config{RateLimitPerIP: 60, GlobalRateLimit: 1000})
			rl.cleanupInterval = 0
			keys := make([]requestIP, n)
			for i := range keys {
				keys[i].text = fmt.Sprintf("2001:db8::%x", i+1)
			}
			// Model the same clients exhausting their tokens each second.
			// Only the work of recording their denials is timed.
			rl.mu.Lock()
			defer rl.mu.Unlock()
			now := rl.globalLastRefill
			b.ReportAllocs()
			for b.Loop() {
				now = now.Add(time.Second)
				rl.globalLastRefill = now
				limit := IPLimit{lastRefill: now}
				for _, key := range keys {
					rl.rememberDenial(key, &limit, now)
				}
			}
		})
	}
}

func BenchmarkRateLimiterDeniedClients(b *testing.B) {
	for _, n := range []int{8, 32, 64, 128, 256} {
		b.Run(fmt.Sprintf("Clients%d", n), func(b *testing.B) {
			rl := NewRateLimiter(&config.Config{RateLimitPerIP: 1, GlobalRateLimit: 1000})
			// Keep the same exhausted clients for the entire timed interval.
			future := time.Now().Add(time.Hour)
			rl.globalLastRefill = future
			ips := make([]string, n)
			for i := range ips {
				ips[i] = fmt.Sprintf("2001:db8::%x", i+1)
				rl.ipLimits[ips[i]] = &IPLimit{lastRefill: future}
				if rl.Allow(ips[i]) {
					b.Fatal("expected initial denial")
				}
				// A later request supplies the same address in a different buffer.
				ips[i] = strings.Clone(ips[i])
			}
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				i := 0
				for pb.Next() {
					if rl.Allow(ips[i]) {
						b.Error("admitted an exhausted client")
						return
					}
					i++
					if i == n {
						i = 0
					}
				}
			})
		})
	}
}

func BenchmarkRateLimiterPerIP(b *testing.B) {
	for _, tc := range []struct {
		name        string
		rate        int
		want        bool
		afterDenial bool
	}{
		{"Allowed", 1_000_000_000, true, false},
		{"AllowedAfterDenial", 1_000_000_000, true, true},
		{"Denied", 1, false, false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			rl := NewRateLimiter(&config.Config{RateLimitPerIP: tc.rate, GlobalRateLimit: 1_000_000_000})
			const ip = "192.0.2.1"
			rl.Allow(ip)
			rl.ipLimits[ip].lastRefill = time.Now().Add(time.Hour)
			if tc.afterDenial {
				const other = "192.0.2.2"
				rl.ipLimits[other] = &IPLimit{lastRefill: time.Now().Add(time.Hour)}
				if rl.Allow(other) {
					b.Fatal("expected exhausted client to be denied")
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					if rl.Allow(ip) != tc.want {
						b.Error("unexpected rate limit decision")
						return
					}
				}
			})
		})
	}
}

func TestRateLimiterConcurrentExactLimits(t *testing.T) {
	const (
		ipCount       = 8
		perIPLimit    = 7
		attemptsPerIP = 50
	)

	cfg := config.DefaultConfig()
	cfg.GlobalRateLimit = ipCount * perIPLimit
	cfg.RateLimitPerIP = perIPLimit
	limiter := NewRateLimiter(cfg)
	future := time.Now().Add(time.Hour)
	limiter.globalLastRefill = future
	limiter.cleanupInterval = 0

	addresses := make([]string, ipCount)
	for i := range ipCount {
		addresses[i] = fmt.Sprintf("10.0.1.%d", i)
		limiter.ipLimits[addresses[i]] = &IPLimit{
			tokens:     perIPLimit,
			lastRefill: future,
		}
	}

	var total atomic.Int64
	perIP := make([]atomic.Int64, ipCount)
	var wg sync.WaitGroup
	for i := range ipCount {
		for range attemptsPerIP {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if limiter.Allow(addresses[i]) {
					perIP[i].Add(1)
					total.Add(1)
				}
			}()
		}
	}
	wg.Wait()

	if got, want := total.Load(), int64(ipCount*perIPLimit); got != want {
		t.Fatalf("allowed requests = %d, want %d", got, want)
	}
	for i := range ipCount {
		if got := perIP[i].Load(); got != perIPLimit {
			t.Fatalf("IP %s allowed requests = %d, want %d", addresses[i], got, perIPLimit)
		}
	}
}
