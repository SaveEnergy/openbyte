package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/saveenergy/openbyte/internal/results"
)

func TestResultDecoderCoversJSONFields(t *testing.T) {
	var req saveResultRequest
	fields := reflect.ValueOf(&req).Elem()
	for i := range fields.NumField() {
		name := fields.Type().Field(i).Tag.Get("json")
		if req.field([]byte(name)) != fields.Field(i).Addr().Interface() {
			t.Errorf("result decoder has no matching destination for %q", name)
		}
	}
}

func TestDecodeResultFieldCompatibility(t *testing.T) {
	for _, body := range []string{
		`{"download_mbps":1.2345678901234567,"upload_mbps":2.5e2,"latency_ms":3,
		  "jitter_ms":-0,"loaded_latency_ms":5e-324,"bufferbloat_grade":"A",
		  "ipv4":"192.0.2.1","ipv6":"2001:db8::1","server_name":"München"}`,
		`{"DOWNLOAD_MBPS":1,"download_mbps":2,"download_mbps":null,
		  "\u0069Pv4":"first","IPV4":null,"\u017ferver_name":"a\u0020b"}`,
		`{"jitter_ms":1e400}`,
		`{"latency_ms":"5"}`,
		`{"server_name":false}`,
		`{"download-mbps":1}`,
		`{"\u0065xtra":true}`,
	} {
		var want saveResultRequest
		ref := json.NewDecoder(strings.NewReader(body))
		ref.DisallowUnknownFields()
		wantErr := ref.Decode(&want)
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		got, err := decodeResult(httptest.NewRecorder(), req)
		if wantErr != nil {
			if err == nil || got != (saveResultRequest{}) {
				t.Errorf("%s decoded as %+v, %v, want rejection with no partial result", body, got, err)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, want) ||
			(want.JitterMs != nil && math.Signbit(*got.JitterMs) != math.Signbit(*want.JitterMs)) {
			t.Errorf("%s decoded as %+v, %v, want %+v", body, got, err, want)
		}
	}
}

func TestDecodeResultFixedLengthBody(t *testing.T) {
	decode := func(body io.Reader, length int64) (saveResultRequest, error) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/results", body)
		req.ContentLength = length
		return decodeResult(httptest.NewRecorder(), req)
	}
	const payload = `{"server_name":"private","download_mbps":1.25}`
	full := iotest.DataErrReader(strings.NewReader(payload))
	got, err := decode(full, int64(len(payload)))
	if err != nil || got.ServerName != "private" || got.DownloadMbps != 1.25 {
		t.Fatalf("final bytes with EOF: %+v, %v", got, err)
	}
	const unknown = `{"server_name":"private","extra":[1,2,3]}`
	bad, err := decode(iotest.DataErrReader(strings.NewReader(unknown)), int64(len(unknown)))
	if err == nil || bad != (saveResultRequest{}) {
		t.Fatalf("unknown field with EOF: %+v, %v", bad, err)
	}
	trailing := payload + "{}"
	if _, err := decode(iotest.DataErrReader(strings.NewReader(trailing)), int64(len(trailing))); !errors.Is(err, errExpectedSingleObject) {
		t.Fatalf("trailing object with EOF: %v", err)
	}
	split := io.MultiReader(strings.NewReader(payload[:7]), strings.NewReader(payload[7:]))
	if again, err := decode(split, int64(len(payload))); err != nil || again != got {
		t.Fatalf("split request: %+v, %v", again, err)
	}
	stopped := io.MultiReader(strings.NewReader(payload[:7]), iotest.ErrReader(context.Canceled))
	if _, err := decode(stopped, int64(len(payload))); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request: %v", err)
	}

	// A short length hint must not hide an overflow after a field error.
	const prefix = `{"extra":true,"server_name":"`
	oversized := prefix + strings.Repeat("x", maxResultBodyBytes) + `"}`
	_, err = decode(strings.NewReader(oversized), int64(len(prefix)))
	if _, ok := errors.AsType[*http.MaxBytesError](err); !ok {
		t.Fatalf("expected size error, got %v", err)
	}

	// A larger route limit must bypass the fixed buffer even when the
	// length hint is small. Draining the rest would exceed its capacity.
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(oversized))
	req.ContentLength = int64(len(prefix))
	w := &deadlineResponseWriter{header: make(http.Header)}
	err = decodeSingleObject(w, req, &saveResultRequest{}, int64(len(oversized)))
	if err == nil || !w.readDeadline.IsZero() {
		t.Fatalf("expected a drained invalid field, got %v, deadline %v", err, w.readDeadline)
	}
}

func TestValidResultID(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		id   string
		want bool
	}{
		{id: "a1b2c3d4", want: true},
		{id: "ABCD1234", want: true},
		{id: "a1b2c3d", want: false},
		{id: "a1b2c3d!", want: false},
		{id: "a1b2c3ä4", want: false},
	} {
		if got := validResultID(test.id); got != test.want {
			t.Errorf("validResultID(%q) = %t, want %t", test.id, got, test.want)
		}
	}
}

func TestResultErrorResponseIsolation(t *testing.T) {
	h := &resultHandler{}
	reject := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/results", strings.NewReader(`{"upload_mbps":-1}`))
		req.Header.Set(headerContentType, contentTypeJSON)
		h.save(rec, req)
		if rec.Code != http.StatusBadRequest || rec.Body.String() != `{"error":"numeric fields must be \u003e= 0"}` {
			t.Fatalf("unexpected error response %d %q", rec.Code, rec.Body.String())
		}
		return rec
	}
	first := reject().Header()
	first.Add(headerCacheControl, "private")
	if first.Get(headerContentType) != contentTypeJSON {
		t.Fatal("appending Cache-Control changed Content-Type")
	}
	first[headerContentType][0] = "changed"
	second := reject().Header()
	if second.Get(headerContentType) != contentTypeJSON || second.Get(headerCacheControl) != valueNoStore || first.Get(headerContentType) != "changed" {
		t.Fatal("result responses shared header storage")
	}
}

func TestCreatedResultResponse(t *testing.T) {
	rec := httptest.NewRecorder()
	writeCreatedResult(rec, "0Az9Zab1")
	if rec.Code != http.StatusCreated || rec.Body.String() != `{"id":"0Az9Zab1","url":"/results/0Az9Zab1"}` {
		t.Fatalf("unexpected save response %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get(headerContentType) != contentTypeJSON || rec.Header().Get(headerCacheControl) != valueNoStore {
		t.Fatalf("unexpected save headers %v", rec.Header())
	}

	// A future change to the ID format must never produce unescaped JSON.
	rec = httptest.NewRecorder()
	writeCreatedResult(rec, `0123"567`)
	if rec.Code != http.StatusInternalServerError || rec.Body.String() != `{"error":"failed to save result"}` {
		t.Fatalf("unexpected invalid ID response %d %q", rec.Code, rec.Body.String())
	}
}

type cancelOnResultRead struct {
	io.Reader
	cancel context.CancelFunc
}

func (r cancelOnResultRead) Read(p []byte) (int, error) {
	r.cancel()
	return r.Reader.Read(p)
}

func TestCanceledResultRequestsAbortWithoutLoggingFailure(t *testing.T) {
	store, err := results.New(filepath.Join(t.TempDir(), "results.db"), 10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	h := NewRouter(nil, store).SetupRoutes()
	var logs bytes.Buffer
	useAccessLogger(t, slog.NewTextHandler(&logs, nil))
	for _, name := range []string{"get", "save", "cancel during decode"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/results", strings.NewReader("{}"))
			if name == "get" {
				req = httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/results/AbCd2345", nil)
			}
			if name == "cancel during decode" {
				req.Body = io.NopCloser(cancelOnResultRead{req.Body, cancel})
			} else {
				cancel()
			}
			rec := httptest.NewRecorder()
			rec.Code = 0
			logs.Reset()
			defer func() {
				if got := recover(); got != http.ErrAbortHandler {
					t.Errorf("panic = %v, want http.ErrAbortHandler", got)
				}
				if rec.Code != 0 || rec.Body.Len() != 0 || logs.Len() != 0 {
					t.Errorf("unexpected response %d %q or logs %q", rec.Code, rec.Body, &logs)
				}
			}()
			h.ServeHTTP(rec, req)
		})
	}
}

func TestAbortCanceledResultRequiresBothCancellations(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/results/AbCd2345", nil)
	abortCanceledResult(req, context.Canceled)
	ctx, cancel := context.WithCancel(req.Context())
	cancel()
	req = req.WithContext(ctx)
	abortCanceledResult(req, results.ErrStoreRetryable)
	abortCanceledResult(req, context.DeadlineExceeded)
	defer func() {
		if got := recover(); got != http.ErrAbortHandler {
			t.Errorf("panic = %v, want http.ErrAbortHandler", got)
		}
	}()
	abortCanceledResult(req, errors.Join(errors.New("query result"), context.Canceled))
}

func TestRetryableStoreErrorsMapToServiceUnavailable(t *testing.T) {
	err := errors.Join(results.ErrStoreRetryable, errors.New("sqlite busy"))
	rec := httptest.NewRecorder()
	respondStoreError(rec, err, readResultFailed)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	var resp map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if got := resp["error"]; got != "store temporarily unavailable" {
		t.Fatalf("error = %q, want store temporarily unavailable", got)
	}
}

func TestResultJSONCompatibility(t *testing.T) {
	for _, r := range []results.Result{
		{},
		{
			ID: "B7I3q5Z1", DownloadMbps: 555.1234567890123, UploadMbps: 123.89,
			LatencyMs: 3.55, JitterMs: 0.86, LoadedLatencyMs: 32,
			BufferbloatGrade: "A", IPv4: "192.0.2.1", IPv6: "2001:db8::1", ServerName: "München",
			CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.FixedZone("local", 5400)),
		},
		{
			DownloadMbps: math.SmallestNonzeroFloat64, UploadMbps: math.MaxFloat64,
			LatencyMs: math.Copysign(0, -1), JitterMs: 1e-6, LoadedLatencyMs: 1e21,
			ID: "A\"\\", BufferbloatGrade: "A\n", IPv4: "\x00", IPv6: "\t", ServerName: "<a>&\u2028\u2029",
		},
		{ServerName: "\u2028\u2029"},
		{IPv4: "&"},
		{IPv6: ">"},
		{BufferbloatGrade: "<"},
		{ServerName: strings.Repeat("\x01", 200)},
		{IPv4: "\xff", ServerName: "\xfe"},
		{JitterUnavailable: true},
		{JitterMs: math.NaN()},
		{LoadedLatencyMs: math.Inf(1)},
		{CreatedAt: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)},
	} {
		want, err := json.Marshal(&r)
		status := http.StatusOK
		if err != nil {
			status = http.StatusInternalServerError
			want = []byte(`{"error":"internal error"}`)
		}
		rec := httptest.NewRecorder()
		writeResultJSON(rec, &r)
		if rec.Code != status || rec.Body.String() != string(want) {
			t.Errorf("got %d %q, want %d %q", rec.Code, rec.Body.String(), status, want)
		}
	}
}
