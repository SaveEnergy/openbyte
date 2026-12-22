package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"mime"
	"net/http"
	"sync"
)

type errorResponse struct {
	Error string `json:"error"`
}

// Shared payloads contain no request data. Treat them as read-only.
var (
	healthJSON    = []byte(`{"status":"ok"}`)
	notFoundJSON  = []byte(`{"error":"not found"}`)
	rateLimitJSON = []byte(`{"error":"rate limit exceeded"}`)
)

func isJSONContentType(contentType string) bool {
	return requestMediaType(contentType) == contentTypeJSON
}

func requestMediaType(contentType string) string {
	// The browser uses the bare type. Leave parameters and case folding
	// to the MIME parser.
	if contentType == contentTypeJSON {
		return contentTypeJSON
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return ""
	}
	return mediaType
}

func respondJSON(w http.ResponseWriter, data any, statusCode int) {
	setJSONContentType(w.Header())
	marshalAndWriteJSON(w, data, statusCode)
}

const maxPooledJSONBytes = 4 << 10

var jsonResponseBuffers = sync.Pool{New: func() any { return new(bytes.Buffer) }}

func marshalAndWriteJSON(w http.ResponseWriter, data any, statusCode int) {
	// Finish encoding before committing the status or exposing any partial JSON.
	buf := jsonResponseBuffers.Get().(*bytes.Buffer)
	if err := json.NewEncoder(buf).Encode(data); err != nil {
		slog.Warn("JSON response marshal failed", "error", err)
		writeJSONBody(w, []byte(`{"error":"internal error"}`), http.StatusInternalServerError)
		return
	}

	// Encode appends a newline. Keep the exact json.Marshal wire format.
	payload := buf.Bytes()
	writeJSONBody(w, payload[:len(payload)-1], statusCode)
	releaseJSONBuffer(buf)
}

func releaseJSONBuffer(buf *bytes.Buffer) {
	// Erase result addresses after Write returns. Drop oversized buffers.
	if buf.Cap() <= maxPooledJSONBytes {
		clear(buf.Bytes())
		buf.Reset()
		jsonResponseBuffers.Put(buf)
	}
}

func respondEncodedJSON(w http.ResponseWriter, payload []byte, statusCode int) {
	setJSONContentType(w.Header())
	writeJSONBody(w, payload, statusCode)
}

func setJSONContentType(h http.Header) {
	h[headerContentType] = []string{contentTypeJSON}
}

func writeJSONBody(w http.ResponseWriter, payload []byte, statusCode int) {
	w.WriteHeader(statusCode)
	if _, err := w.Write(payload); err != nil {
		slog.Warn("JSON response write failed", "error", err)
	}
}
