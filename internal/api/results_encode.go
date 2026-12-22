package api

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"math"
	"net/http"
	"sync"

	"github.com/saveenergy/openbyte/internal/results"
)

type resultJSONBuffer struct{ data []byte }

var resultJSONBuffers = sync.Pool{New: func() any {
	// Leave room for full-length addresses and a 200-byte server name.
	return &resultJSONBuffer{data: make([]byte, 0, 640)}
}}

func writeResultJSON(w http.ResponseWriter, r *results.Result) {
	buf := resultJSONBuffers.Get().(*resultJSONBuffer)
	body := appendResultJSON(buf.data, r)
	switch {
	case body == nil:
		// Preserve encoding/json's invalid UTF-8 replacement and error response.
		marshalAndWriteJSON(w, r, http.StatusOK)
	case needsHTMLEscape(body):
		escaped := jsonResponseBuffers.Get().(*bytes.Buffer)
		json.HTMLEscape(escaped, body)
		writeJSONBody(w, escaped.Bytes(), http.StatusOK)
		releaseJSONBuffer(escaped)
	default:
		writeJSONBody(w, body, http.StatusOK)
	}
	// Keep growth from escaping long strings within the usual pool limit.
	// Clear the entire retained buffer, including partial encodings on errors.
	if body != nil && cap(body) <= maxPooledJSONBytes {
		buf.data = body[:0]
	}
	clear(buf.data[:cap(buf.data)])
	resultJSONBuffers.Put(buf)
}

// AppendQuote uses minimal escaping. Let encoding/json handle HTML and
// the two JavaScript line separators (both start with byte 0xe2).
func needsHTMLEscape(body []byte) bool {
	return bytes.IndexByte(body, '<') >= 0 || bytes.IndexByte(body, '>') >= 0 ||
		bytes.IndexByte(body, '&') >= 0 || bytes.IndexByte(body, 0xe2) >= 0
}

// Match json.Marshal on results.Result without reflection on each lookup.
func appendResultJSON(dst []byte, r *results.Result) []byte {
	dst = append(dst, `{"id":`...)
	dst, err := jsontext.AppendQuote(dst, r.ID)
	if err != nil {
		return nil
	}
	for _, field := range [...]struct {
		key   string
		value float64
	}{
		{`,"download_mbps":`, r.DownloadMbps},
		{`,"upload_mbps":`, r.UploadMbps},
		{`,"latency_ms":`, r.LatencyMs},
		{`,"jitter_ms":`, r.JitterMs},
		{`,"loaded_latency_ms":`, r.LoadedLatencyMs},
	} {
		// AppendFloat would turn non-finite measurements into strings.
		if math.IsNaN(field.value) || math.IsInf(field.value, 0) {
			return nil
		}
		dst = append(dst, field.key...)
		dst = jsontext.AppendFloat(dst, field.value, 64)
	}
	if r.JitterUnavailable {
		dst = append(dst, `,"jitter_unavailable":true`...)
	}
	for _, field := range [...]struct{ key, value string }{
		{`,"bufferbloat_grade":`, r.BufferbloatGrade},
		{`,"ipv4":`, r.IPv4},
		{`,"ipv6":`, r.IPv6},
		{`,"server_name":`, r.ServerName},
	} {
		dst = append(dst, field.key...)
		dst, err = jsontext.AppendQuote(dst, field.value)
		if err != nil {
			return nil
		}
	}
	dst = append(dst, `,"created_at":"`...)
	dst, err = r.CreatedAt.AppendText(dst)
	if err != nil {
		return nil
	}
	return append(dst, '"', '}')
}
