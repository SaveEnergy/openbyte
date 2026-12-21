package api

import (
	"errors"
	"net/http"
	"time"
)

func streamDownload(w http.ResponseWriter, r *http.Request, randomSource []byte, chunkSize int, duration time.Duration) {
	flusher, canFlush := w.(http.Flusher)
	streamDeadline := time.Now().Add(duration)
	controller := http.NewResponseController(w)
	writeCount := 0
	flushInterval := 8
	offset := 0
	refreshAt := initialRefreshThreshold

	for {
		remaining := time.Until(streamDeadline)
		if remaining <= 0 {
			break
		}
		if r.Context().Err() != nil {
			return
		}
		if remaining <= refreshAt {
			_ = controller.SetWriteDeadline(speedtestIdleDeadline(streamDeadline, remaining, speedtestCloseGrace))
			refreshAt = remaining - speedtestDeadlineRefreshPeriod
		}
		if writeChunkFromSource(w, randomSource, chunkSize, &offset) != nil {
			return
		}
		writeCount++
		if canFlush && writeCount%flushInterval == 0 {
			flusher.Flush()
		}
	}
	if canFlush {
		// The stream has ended. The final flush gets only the original grace.
		_ = controller.SetWriteDeadline(streamDeadline.Add(speedtestCloseGrace))
		flusher.Flush()
	}
}

func writeChunkFromSource(w http.ResponseWriter, source []byte, chunkSize int, offset *int) error {
	if len(source) == 0 || chunkSize <= 0 || offset == nil {
		return errors.New("invalid chunk source")
	}

	remaining := chunkSize
	for remaining > 0 {
		start := *offset
		if start >= len(source) {
			start = 0
			*offset = 0
		}

		available := len(source) - start
		toWrite := min(remaining, available)
		if toWrite <= 0 {
			*offset = 0
			continue
		}

		if _, err := w.Write(source[start : start+toWrite]); err != nil {
			return err
		}

		remaining -= toWrite
		*offset = start + toWrite
		if *offset >= len(source) {
			*offset = 0
		}
	}
	return nil
}
