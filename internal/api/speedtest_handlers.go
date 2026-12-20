package api

import (
	"net/http"
	"time"

	"github.com/saveenergy/openbyte/internal/httpbody"
)

func respondSpeedtestError(w http.ResponseWriter, msg string, code int) {
	respondJSON(w, map[string]string{"error": msg}, code)
}

func (h *SpeedTestHandler) Download(w http.ResponseWriter, r *http.Request) {
	clientIP := h.clientIPResolver.resolveForLimit(w, r)
	if !h.tryAcquireSpeedtestSlot(clientIP, true) {
		respondSpeedtestError(w, "too many concurrent downloads", http.StatusServiceUnavailable)
		return
	}
	defer h.releaseSpeedtestSlot(clientIP, true)

	duration, chunkSize, parseErr := parseDownloadParams(r, h.maxDurationSec)
	if parseErr != nil {
		respondSpeedtestError(w, parseErr.Error(), http.StatusBadRequest)
		return
	}

	values := [...][1]string{{contentTypeOctetStream}, {valueNoStore}}
	headers := w.Header()
	headers[headerContentType] = values[0][:]
	headers[headerCacheControl] = values[1][:]

	streamDownload(w, r, h.randomData, chunkSize, duration)
}

func (h *SpeedTestHandler) Upload(w http.ResponseWriter, r *http.Request) {
	clientIP := h.clientIPResolver.FromRequest(r)
	if !h.tryAcquireSpeedtestSlot(clientIP, false) {
		httpbody.DrainAndClose(w, r)
		respondSpeedtestError(w, "too many concurrent uploads", http.StatusServiceUnavailable)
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
	closeTimer := h.uploadTimerPool.Get().(*uploadTimer)
	closeTimer.start(r.Body, deadline)
	defer func() {
		if closeTimer.stop() {
			h.uploadTimerPool.Put(closeTimer)
		}
	}()

	// Read and acknowledge with one buffer. Keep it until Write returns.
	buf := h.uploadBufPool.Get().(*uploadBuffer)
	defer h.uploadBufPool.Put(buf)
	totalBytes, readFailed := buf.readUploadBody(r, controller, deadline)
	if readFailed {
		httpbody.Abort(w, r)
		respondSpeedtestError(w, "upload failed", http.StatusInternalServerError)
		return
	}
	if readCtx.Err() != nil || !time.Now().Before(deadline) {
		httpbody.Abort(w, r)
	} else {
		_ = r.Body.Close()
	}

	buf.writeUploadResponse(w, controller, totalBytes, startTime)
}
