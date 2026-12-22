// Package httpbody provides bounded server request-body cleanup.
package httpbody

import (
	"errors"
	"io"
	"net/http"
	"sync"
	"time"
)

const (
	maxDrainBytes = 64 << 10
	drainTimeout  = 100 * time.Millisecond
)

// Abort stops an unexpected or incomplete request body without waiting for
// the client to finish sending it. HTTP/1.x connections are closed; HTTP/2
// applies the deadline to only the current stream.
func Abort(w http.ResponseWriter, r *http.Request) {
	if !hasBody(r) {
		return
	}
	if r.ProtoMajor == 1 {
		w.Header().Set("Connection", "close")
	}
	controller := http.NewResponseController(w)
	if err := controller.SetReadDeadline(time.Now()); err == nil {
		_ = r.Body.Close()
	}
}

// DrainAndClose consumes a small, promptly available body so its connection
// can be reused. Bodies that exceed either bound are aborted instead.
func DrainAndClose(w http.ResponseWriter, r *http.Request) bool {
	if !hasBody(r) {
		return true
	}

	controller := http.NewResponseController(w)
	if err := controller.SetReadDeadline(time.Now().Add(drainTimeout)); err != nil {
		Abort(w, r)
		return false
	}

	if drain(r.Body) && r.Body.Close() == nil {
		if err := controller.SetReadDeadline(time.Time{}); err == nil {
			return true
		}
	}

	Abort(w, r)
	return false
}

type drainReader struct {
	io.LimitedReader
	_ [64]byte // Keep concurrent drains from updating counters on the same cache line.
}

var drainReaders = sync.Pool{New: func() any { return new(drainReader) }}

func drain(body io.Reader) bool {
	reader := drainReaders.Get().(*drainReader)
	reader.R, reader.N = body, maxDrainBytes+1
	n, err := io.Copy(io.Discard, &reader.LimitedReader)
	reader.R = nil
	drainReaders.Put(reader)

	// Copy reports nil on EOF, including when the extra byte and EOF
	// arrive together. Only a shorter read permits connection reuse.
	return n <= maxDrainBytes && (err == nil || errors.Is(err, io.EOF))
}

func hasBody(r *http.Request) bool {
	return r != nil && r.Body != nil && r.Body != http.NoBody
}
