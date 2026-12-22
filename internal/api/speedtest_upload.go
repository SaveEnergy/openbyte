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

// uploadTimer closes a stalled body even when the response writer
// cannot set a read deadline.
type uploadTimer struct {
	timer *time.Timer
	body  io.Closer
}

func (t *uploadTimer) start(body io.Closer, deadline time.Time) {
	t.body = body
	if t.timer == nil {
		t.timer = time.AfterFunc(time.Until(deadline), func() { _ = t.body.Close() })
	} else {
		t.timer.Reset(time.Until(deadline))
	}
}

// stop reports whether the timer can be reused. After expiry the callback
// may still be reading t.body, so leave both fields alone and discard it.
func (t *uploadTimer) stop() bool {
	if !t.timer.Stop() {
		return false
	}
	t.body = nil
	return true
}

func uploadReadDeadline(start time.Time, maxDurationSec int) time.Time {
	if maxDurationSec <= 0 {
		maxDurationSec = 300
	}
	return start.Add(time.Duration(maxDurationSec) * time.Second)
}

func refreshReadDeadline(controller *http.ResponseController, deadline time.Time, remaining time.Duration, fallback func()) {
	if err := controller.SetReadDeadline(speedtestIdleDeadline(deadline, remaining, 0)); err != nil && fallback != nil {
		fallback()
	}
}

func (buf *uploadBuffer) readUploadBody(
	r *http.Request,
	controller *http.ResponseController,
	deadline time.Time,
	fallback func(),
) (totalBytes int64, readFailed bool) {
	// Poll before every read without creating a Done channel for each upload.
	ctx := r.Context()
	refreshAt := initialRefreshThreshold
	for {
		if ctx.Err() != nil {
			return totalBytes, false
		}
		remaining := time.Until(deadline)
		if remaining < 0 {
			return totalBytes, false
		}
		if controller != nil && remaining <= refreshAt {
			refreshReadDeadline(controller, deadline, remaining, fallback)
			refreshAt = remaining - speedtestDeadlineRefreshPeriod
		}
		n, err := r.Body.Read(buf[:])
		totalBytes += int64(n)
		if err != nil {
			return totalBytes, !errors.Is(err, io.EOF)
		}
	}
}

func (buf *uploadBuffer) writeUploadResponse(w http.ResponseWriter, controller *http.ResponseController, totalBytes int64, startTime time.Time) {
	now := time.Now()
	elapsed := now.Sub(startTime)
	if elapsed <= 0 {
		elapsed = time.Millisecond
	}
	durationMS := elapsed.Milliseconds()
	throughputMbps := float64(totalBytes*8) / elapsed.Seconds() / 1_000_000

	if controller != nil {
		_ = controller.SetWriteDeadline(now.Add(2 * time.Second))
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
	setJSONContentType(w.Header())
	writeJSONBody(w, payload[:len(payload):len(payload)], http.StatusOK)
}
