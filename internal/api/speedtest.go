package api

import (
	"crypto/rand"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type SpeedTestHandler struct {
	// Keep the two hot locks apart so uploads and downloads can progress independently.
	downloads          transferSlots
	maxConcurrent      int
	maxConcurrentPerIP int
	maxDurationSec     int
	clientIPResolver   *ClientIPResolver
	randomData         []byte
	uploadBufPool      sync.Pool
	uploadTimerPool    sync.Pool
	uploads            transferSlots
	durationErrorJSON  []byte
}

// Each direction admits a transfer against both limits under the same lock.
type transferSlots struct {
	mu     sync.Mutex
	active int
	full   atomic.Bool

	// Keep the first client's count here until its last transfer ends.
	// Only reuse the slot once the direction is idle. The zero Addr
	// represents all unknown clients, so firstCount marks occupancy.
	firstIP    netip.Addr
	firstCount int
	others     map[netip.Addr]int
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
	if resolver == nil {
		resolver = NewClientIPResolver(nil)
	}
	handler := &SpeedTestHandler{
		durationErrorJSON:  []byte(`{"error":"duration must be 1-` + strconv.Itoa(maxDurationSec) + `"}`),
		maxConcurrent:      maxConcurrent,
		maxConcurrentPerIP: maxConcurrentPerIP,
		maxDurationSec:     maxDurationSec,
		clientIPResolver:   resolver,
		randomData:         make([]byte, speedtestRandomSize),
		uploads:            transferSlots{others: make(map[netip.Addr]int)},
		downloads:          transferSlots{others: make(map[netip.Addr]int)},
		uploadBufPool:      sync.Pool{New: func() any { return new(uploadBuffer) }},
		uploadTimerPool:    sync.Pool{New: func() any { return new(uploadTimer) }},
	}
	rand.Read(handler.randomData)
	return handler
}

func (h *SpeedTestHandler) slots(isDownload bool) *transferSlots {
	if isDownload {
		return &h.downloads
	}
	return &h.uploads
}

func (h *SpeedTestHandler) tryAcquireSpeedtestSlot(clientIP netip.Addr, isDownload bool) bool {
	s := h.slots(isDownload)
	// Reject a saturated direction without contending for its lock.
	// A free slot still has to be confirmed under the lock.
	if s.full.Load() {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active >= h.maxConcurrent {
		return false
	}
	if h.maxConcurrentPerIP > 0 && !s.tryAcquireIP(clientIP, h.maxConcurrentPerIP) {
		return false
	}
	s.active++
	if s.active == h.maxConcurrent {
		s.full.Store(true)
	}
	return true
}

// Called with s.mu held.
func (s *transferSlots) tryAcquireIP(clientIP netip.Addr, limit int) bool {
	if s.active == 0 || (s.firstCount > 0 && s.firstIP == clientIP) {
		if s.firstCount >= limit {
			return false
		}
		s.firstIP = clientIP
		s.firstCount++
		return true
	}
	current := s.others[clientIP]
	if current >= limit {
		return false
	}
	s.others[clientIP] = current + 1
	return true
}

func (h *SpeedTestHandler) releaseSpeedtestSlot(clientIP netip.Addr, isDownload bool) {
	s := h.slots(isDownload)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == h.maxConcurrent {
		s.full.Store(false)
	}
	s.active--
	if h.maxConcurrentPerIP == 0 {
		return
	}
	if s.firstCount > 0 && s.firstIP == clientIP {
		s.firstCount--
		if s.firstCount == 0 {
			s.firstIP = netip.Addr{}
		}
	} else if current := s.others[clientIP]; current > 1 {
		s.others[clientIP] = current - 1
	} else {
		delete(s.others, clientIP)
	}
}
