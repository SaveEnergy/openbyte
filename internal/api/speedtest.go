package api

import (
	"crypto/rand"
	"hash/maphash"
	"net/netip"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type SpeedTestHandler struct {
	*transferResources
	durationErrorJSON  []byte
	maxConcurrent      int
	maxConcurrentPerIP int
	maxDurationSec     int
}

// Keep active counters, per-client slots and buffers across settings changes.
// Each request retains the limits it was admitted under.
type transferResources struct {
	downloads        transferSlots
	clientIPResolver *ClientIPResolver
	randomData       []byte
	uploadBufPool    sync.Pool
	uploadTimerPool  sync.Pool
	uploads          transferSlots
}

// Each direction has one hard cap. Only clients in the same shard need
// the same lock to update their per-IP counts.
type transferSlots struct {
	active atomic.Int64
	seed   maphash.Seed
	_      [48]byte // Separate the shared counter from the first shard.
	shards [32]clientShard
}

type clientShard struct {
	mu         sync.Mutex
	firstIP    netip.Addr
	firstCount int
	others     map[netip.Addr]int
	_          [16]byte // Space adjacent locks 64 bytes apart on 64-bit hosts.
}

const (
	speedtestRandomSize    = 4 * 1024 * 1024
	uploadReadBufferSize   = 64 * 1024
	headerContentType      = "Content-Type"
	contentTypeJSON        = "application/json"
	contentTypeOctetStream = "application/octet-stream"
)

const (
	speedtestIOIdleTimeout         = 5 * time.Second
	speedtestDeadlineRefreshPeriod = time.Second
	speedtestCloseGrace            = 1 * time.Second
)

func NewSpeedTestHandler(maxConcurrent, maxDurationSec, maxConcurrentPerIP int, resolver *ClientIPResolver) *SpeedTestHandler {
	if maxDurationSec <= 0 {
		maxDurationSec = 300
	}
	if maxConcurrentPerIP < 0 {
		maxConcurrentPerIP = 0
	}
	return newTransferResources(resolver).withLimits(maxConcurrent, maxDurationSec, maxConcurrentPerIP)
}

func newTransferResources(resolver *ClientIPResolver) *transferResources {
	if resolver == nil {
		resolver = NewClientIPResolver(nil)
	}
	resources := &transferResources{
		clientIPResolver: resolver,
		randomData:       make([]byte, speedtestRandomSize),
		uploads:          transferSlots{seed: maphash.MakeSeed()},
		downloads:        transferSlots{seed: maphash.MakeSeed()},
		uploadBufPool:    sync.Pool{New: func() any { return new(uploadBuffer) }},
		uploadTimerPool:  sync.Pool{New: func() any { return new(uploadTimer) }},
	}
	fillDownloadData(resources.randomData)
	return resources
}

func (resources *transferResources) withLimits(maxConcurrent, maxDurationSec, maxConcurrentPerIP int) *SpeedTestHandler {
	return &SpeedTestHandler{
		transferResources:  resources,
		durationErrorJSON:  []byte(`{"error":"duration must be 1-` + strconv.Itoa(maxDurationSec) + `"}`),
		maxConcurrent:      maxConcurrent,
		maxConcurrentPerIP: maxConcurrentPerIP,
		maxDurationSec:     maxDurationSec,
	}
}

// Keep the 4 MiB fill bounded to 16 workers. Short reads let the scheduler
// run the other startup work between calls to the random source.
func fillDownloadData(data []byte) {
	if runtime.GOMAXPROCS(0) == 1 {
		rand.Read(data)
		return
	}

	var wg sync.WaitGroup
	for part := range slices.Chunk(data, 256<<10) {
		wg.Go(func() {
			for chunk := range slices.Chunk(part, 32<<10) {
				rand.Read(chunk)
			}
		})
	}
	wg.Wait()
}

func (h *SpeedTestHandler) slots(isDownload bool) *transferSlots {
	if isDownload {
		return &h.downloads
	}
	return &h.uploads
}

func (s *transferSlots) shard(ip netip.Addr) *clientShard {
	return &s.shards[maphash.Comparable(s.seed, ip)%uint64(len(s.shards))]
}

// Reserve only after checking the per-IP limit under the shard lock.
// Rejected requests never consume capacity, even temporarily.
func (s *transferSlots) reserve(limit int64) bool {
	for n := s.active.Load(); n < limit; n = s.active.Load() {
		if s.active.CompareAndSwap(n, n+1) {
			return true
		}
	}
	return false
}

func (h *SpeedTestHandler) tryAcquireSpeedtestSlot(clientIP netip.Addr, isDownload bool) bool {
	s := h.slots(isDownload)
	limit := int64(h.maxConcurrent)
	if h.maxConcurrentPerIP == 0 {
		return s.reserve(limit)
	}
	if s.active.Load() >= limit {
		return false
	}
	c := s.shard(clientIP)
	c.mu.Lock()
	defer c.mu.Unlock()

	// Reuse the inline count only once the shard empties. An address
	// still in the map must never acquire a second count. The zero Addr
	// represents unknown clients, so firstCount marks occupancy.
	if (c.firstCount == 0 && len(c.others) == 0) || (c.firstCount > 0 && c.firstIP == clientIP) {
		if c.firstCount >= h.maxConcurrentPerIP || !s.reserve(limit) {
			return false
		}
		c.firstIP = clientIP
		c.firstCount++
		return true
	}
	current := c.others[clientIP]
	if current >= h.maxConcurrentPerIP || !s.reserve(limit) {
		return false
	}
	if c.others == nil {
		c.others = make(map[netip.Addr]int)
	}
	c.others[clientIP] = current + 1
	return true
}

func (h *SpeedTestHandler) releaseSpeedtestSlot(clientIP netip.Addr, isDownload bool) {
	s := h.slots(isDownload)
	if h.maxConcurrentPerIP == 0 {
		s.active.Add(-1)
		return
	}
	c := s.shard(clientIP)
	c.mu.Lock()
	if c.firstCount > 0 && c.firstIP == clientIP {
		c.firstCount--
		if c.firstCount == 0 {
			c.firstIP = netip.Addr{}
		}
	} else if current := c.others[clientIP]; current > 1 {
		c.others[clientIP] = current - 1
	} else {
		delete(c.others, clientIP)
	}
	s.active.Add(-1)
	c.mu.Unlock()
}
