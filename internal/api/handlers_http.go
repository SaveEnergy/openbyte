package api

import (
	"encoding/json"
	"log/slog"
	"mime"
	"net/http"
)

type errorResponse struct {
	Error string `json:"error"`
}

// Shared payloads contain no request data. Treat them as read-only.
var (
	notFoundJSON  = []byte(`{"error":"not found"}`)
	rateLimitJSON = []byte(`{"error":"rate limit exceeded"}`)
)

func isJSONContentType(r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mediaType == contentTypeJSON
}

func respondJSON(w http.ResponseWriter, data any, statusCode int) {
	payload, err := json.Marshal(data)
	if err != nil {
		slog.Warn("JSON response marshal failed", "error", err)
		statusCode = http.StatusInternalServerError
		payload = []byte(`{"error":"internal error"}`)
	}
	respondEncodedJSON(w, payload, statusCode)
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
