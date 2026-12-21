package api

import (
	"net/http"
	"time"

	"github.com/saveenergy/openbyte/internal/httpbody"
)

// Transfer errors shared across requests. Keep these bodies read-only.
var (
	chunkErrorJSON    = []byte(`{"error":"chunk must be 65536-4194304"}`)
	uploadFailedJSON  = []byte(`{"error":"upload failed"}`)
	uploadLimitJSON   = []byte(`{"error":"too many concurrent uploads"}`)
	downloadLimitJSON = []byte(`{"error":"too many concurrent downloads"}`)
)

func (h *SpeedTestHandler) Download(w http.ResponseWriter, r *http.Request) {
	clientIP := h.clientIPResolver.resolveForTransfer(w, r, true)
	if !h.tryAcquireSpeedtestSlot(clientIP, true) {
		respondEncodedJSON(w, downloadLimitJSON, http.StatusServiceUnavailable)
		return
	}
	defer h.releaseSpeedtestSlot(clientIP, true)

	duration, chunkSize, errJSON := h.parseDownloadParams(r)
	if errJSON != nil {
		respondEncodedJSON(w, errJSON, http.StatusBadRequest)
		return
	}

	values := [...][1]string{{contentTypeOctetStream}, {valueNoStore}}
	headers := w.Header()
	headers[headerContentType] = values[0][:]
	headers[headerCacheControl] = values[1][:]

	streamDownload(w, r, h.randomData, chunkSize, duration)
}

func (h *SpeedTestHandler) Upload(w http.ResponseWriter, r *http.Request) {
	clientIP := h.clientIPResolver.resolveForTransfer(w, r, false)
	if !h.tryAcquireSpeedtestSlot(clientIP, false) {
		httpbody.DrainAndClose(w, r)
		respondEncodedJSON(w, uploadLimitJSON, http.StatusServiceUnavailable)
		return
	}
	defer h.releaseSpeedtestSlot(clientIP, false)

	startTime := time.Now()
	deadline := uploadReadDeadline(startTime, h.maxDurationSec)
	readCtx := r.Context()
	if requestDeadline, ok := readCtx.Deadline(); ok && requestDeadline.Before(deadline) {
		deadline = requestDeadline
	}
	controller := http.NewResponseController(w)

	// net/http enforces a successful read deadline on the request body.
	// Standalone bodies may be unrelated to the writer. Guard those from
	// the start, and fall back to the same absolute cutoff on any failed
	// deadline refresh, even if an earlier refresh succeeded.
	var closeTimer *uploadTimer
	startCloseTimer := func() {
		if closeTimer == nil {
			closeTimer = h.uploadTimerPool.Get().(*uploadTimer)
			closeTimer.start(r.Body, deadline)
		}
	}
	if readCtx.Value(http.ServerContextKey) == nil {
		startCloseTimer()
	}
	defer func() {
		if closeTimer != nil && closeTimer.stop() {
			h.uploadTimerPool.Put(closeTimer)
		}
	}()

	// Read and acknowledge with one buffer. Keep it until Write returns.
	buf := h.uploadBufPool.Get().(*uploadBuffer)
	defer h.uploadBufPool.Put(buf)
	totalBytes, readFailed := buf.readUploadBody(r, controller, deadline, startCloseTimer)
	if readFailed {
		httpbody.Abort(w, r)
		respondEncodedJSON(w, uploadFailedJSON, http.StatusInternalServerError)
		return
	}
	if readCtx.Err() != nil || time.Until(deadline) <= 0 {
		httpbody.Abort(w, r)
	} else {
		_ = r.Body.Close()
	}

	buf.writeUploadResponse(w, controller, totalBytes, startTime)
}
