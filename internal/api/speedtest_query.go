package api

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func parseDownloadParams(r *http.Request, maxDurationSec int) (time.Duration, int, error) {
	durationRaw, chunkRaw := downloadQuery(r.URL)
	duration := min(10, maxDurationSec)
	if durationRaw != "" {
		d, err := strconv.Atoi(durationRaw)
		if err != nil || d < 1 || d > maxDurationSec {
			return 0, 0, errors.New("duration must be 1-" + strconv.Itoa(maxDurationSec))
		}
		duration = d
	}

	chunkSize := 1048576
	if chunkRaw != "" {
		c, err := strconv.Atoi(chunkRaw)
		if err != nil || c < 65536 || c > 4194304 {
			return 0, 0, errors.New("chunk must be 65536-4194304")
		}
		chunkSize = c
	}
	return time.Duration(duration) * time.Second, chunkSize, nil
}

// The browser sends plain decimal values. Leave escapes, duplicates and
// extra fields to URL.Query so its decoding and first-value rules still apply.
func downloadQuery(u *url.URL) (string, string) {
	raw := u.RawQuery
	if raw == "" {
		return "", ""
	}

	first, second, hasSecond := strings.Cut(raw, "&")
	if strings.HasPrefix(first, "chunk=") {
		first, second = second, first
	}
	duration, okDuration := plainDownloadParam(first, "duration=")
	chunk, okChunk := plainDownloadParam(second, "chunk=")
	if !okDuration || !okChunk {
		q := u.Query()
		return q.Get("duration"), q.Get("chunk")
	}

	// net/url counts separators before skipping empty fields. Check the same
	// parameter count against urlmaxqueryparams without building value slices.
	separators := ""
	if hasSecond {
		separators = "&"
	}
	if _, err := url.ParseQuery(separators); err != nil {
		return "", ""
	}
	return duration, chunk
}

func plainDownloadParam(field, prefix string) (string, bool) {
	value, ok := strings.CutPrefix(field, prefix)
	if !ok {
		return "", field == ""
	}
	for i := range len(value) {
		if value[i] < '0' || value[i] > '9' {
			return "", false
		}
	}
	return value, true
}
