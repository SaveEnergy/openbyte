package api

import (
	"encoding/json/jsontext"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"
)

type uploadBuffer [uploadReadBufferSize]byte

func uploadReadDeadline(start time.Time, maxDurationSec int) time.Time {
	if maxDurationSec <= 0 {
		maxDurationSec = 300
	}
	return start.Add(time.Duration(maxDurationSec) * time.Second)
}

func (buf *uploadBuffer) readUploadBody(
	r *http.Request,
	controller *http.ResponseController,
	deadline time.Time,
) (totalBytes int64, readFailed bool) {
	done := r.Context().Done()
	var nextDeadlineRefresh time.Time
	for {
		select {
		case <-done:
			return totalBytes, false
		default:
		}
		now := time.Now()
		if now.After(deadline) {
			return totalBytes, false
		}
		if controller != nil && !now.Before(nextDeadlineRefresh) {
			_ = refreshReadDeadline(controller, deadline)
			nextDeadlineRefresh = now.Add(speedtestDeadlineRefreshPeriod)
		}
		n, err := r.Body.Read(buf[:])
		totalBytes += int64(n)
		if err != nil {
			return totalBytes, !errors.Is(err, io.EOF)
		}
	}
}

func (buf *uploadBuffer) writeUploadResponse(w http.ResponseWriter, controller *http.ResponseController, totalBytes int64, startTime time.Time) {
	elapsed := time.Since(startTime)
	if elapsed <= 0 {
		elapsed = time.Millisecond
	}
	durationMS := elapsed.Milliseconds()
	throughputMbps := float64(totalBytes*8) / elapsed.Seconds() / 1_000_000

	if controller != nil {
		_ = controller.SetWriteDeadline(time.Now().Add(2 * time.Second))
	}
	// Start at length zero and expose only the JSON bytes to the writer.
	// AppendFloat preserves encoding/json's full float64 precision.
	payload := append(buf[:0], `{"bytes":`...)
	payload = strconv.AppendInt(payload, totalBytes, 10)
	payload = append(payload, `,"duration_ms":`...)
	payload = strconv.AppendInt(payload, durationMS, 10)
	payload = append(payload, `,"throughput_mbps":`...)
	payload = jsontext.AppendFloat(payload, throughputMbps, 64)
	payload = append(payload, '}')
	w.Header().Set(headerContentType, contentTypeJSON)
	writeJSONBody(w, payload[:len(payload):len(payload)], http.StatusOK)
}
