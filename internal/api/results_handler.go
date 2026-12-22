package api

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"

	"github.com/saveenergy/openbyte/internal/httpbody"
	"github.com/saveenergy/openbyte/internal/results"
)

const maxResultBodyBytes = 4096

var errExpectedSingleObject = errors.New("request body must contain a single JSON object")

// Fixed errors contain no request data. Encode each once and keep its
// body read-only so concurrent responses can share the bytes.
type resultErrorResponse struct {
	status int
	body   []byte
}

func newResultError(status int, message string) resultErrorResponse {
	// Marshal the string just as for a dynamic error, including HTML escaping.
	body, _ := json.Marshal(errorResponse{Error: message})
	return resultErrorResponse{status: status, body: body}
}

func (e resultErrorResponse) write(w http.ResponseWriter) {
	new(resultHeaders).set(w.Header())
	writeJSONBody(w, e.body, e.status)
}

var (
	unsupportedResultType = newResultError(http.StatusUnsupportedMediaType, "Content-Type must be application/json")
	resultTooLarge        = newResultError(http.StatusRequestEntityTooLarge, "request body too large")
	singleObjectRequired  = newResultError(http.StatusBadRequest, errExpectedSingleObject.Error())
	invalidResultBody     = newResultError(http.StatusBadRequest, "invalid request body")
	negativeResultField   = newResultError(http.StatusBadRequest, "numeric fields must be >= 0")
	resultOutOfRange      = newResultError(http.StatusBadRequest, "values out of reasonable range")
	resultFieldTooLong    = newResultError(http.StatusBadRequest, "field too long")
	invalidResultID       = newResultError(http.StatusBadRequest, "invalid result ID")
	resultNotFound        = newResultError(http.StatusNotFound, "result not found")
	storeUnavailable      = newResultError(http.StatusServiceUnavailable, "store temporarily unavailable")
	saveResultFailed      = newResultError(http.StatusInternalServerError, "failed to save result")
	readResultFailed      = newResultError(http.StatusInternalServerError, "internal error")
)

type resultHandler struct {
	store *results.Store
}

func newResultHandler(store *results.Store) *resultHandler {
	if store == nil {
		return nil
	}
	return &resultHandler{store: store}
}

type saveResultRequest struct {
	DownloadMbps     float64  `json:"download_mbps"`
	UploadMbps       float64  `json:"upload_mbps"`
	LatencyMs        float64  `json:"latency_ms"`
	JitterMs         *float64 `json:"jitter_ms"`
	LoadedLatencyMs  float64  `json:"loaded_latency_ms"`
	BufferbloatGrade string   `json:"bufferbloat_grade"`
	IPv4             string   `json:"ipv4"`
	IPv6             string   `json:"ipv6"`
	ServerName       string   `json:"server_name"`
}

// Decode through a pointer so JSON null clears dst while {} leaves a
// valid zero result. Reuse the pointer and its target together.
type resultInput struct {
	value saveResultRequest
	dst   *saveResultRequest
}

var resultInputs = sync.Pool{New: func() any { return new(resultInput) }}

func decodeResult(w http.ResponseWriter, r *http.Request) (saveResultRequest, error) {
	input := resultInputs.Get().(*resultInput)
	defer func() {
		// Drop addresses and measurements even after a partial decode.
		*input = resultInput{}
		resultInputs.Put(input)
	}()

	input.dst = &input.value
	if err := decodeSingleObject(w, r, &input.dst, maxResultBodyBytes); err != nil {
		return saveResultRequest{}, err
	}
	if input.dst == nil {
		return saveResultRequest{}, errExpectedSingleObject
	}
	return *input.dst, nil
}

func (h *resultHandler) save(w http.ResponseWriter, r *http.Request) {
	if r.Context().Err() == context.Canceled {
		httpbody.Abort(w, r)
		panic(http.ErrAbortHandler)
	}

	if contentType := r.Header.Get(headerContentType); contentType != "" && !isJSONContentType(contentType) {
		httpbody.DrainAndClose(w, r)
		unsupportedResultType.write(w)
		return
	}

	req, err := decodeResult(w, r)
	if err != nil {
		_, tooLarge := errors.AsType[*http.MaxBytesError](err)
		switch {
		case tooLarge:
			resultTooLarge.write(w)
		case errors.Is(err, errExpectedSingleObject):
			singleObjectRequired.write(w)
		default:
			invalidResultBody.write(w)
		}
		return
	}

	var jitter float64
	if req.JitterMs != nil {
		jitter = *req.JitterMs
	}
	if req.DownloadMbps < 0 || req.UploadMbps < 0 || req.LatencyMs < 0 ||
		jitter < 0 || req.LoadedLatencyMs < 0 {
		negativeResultField.write(w)
		return
	}
	if req.DownloadMbps > 100000 || req.UploadMbps > 100000 ||
		req.LatencyMs > 60000 || jitter > 60000 || req.LoadedLatencyMs > 60000 {
		resultOutOfRange.write(w)
		return
	}
	if len(req.ServerName) > 200 || len(req.IPv4) > 45 || len(req.IPv6) > 45 ||
		len(req.BufferbloatGrade) > 5 {
		resultFieldTooLong.write(w)
		return
	}

	// net/http starts a goroutine per HTTP/2 stream. Reuse the store
	// worker's stack for SQLite even when only one stream is saving.
	save := h.store.Save
	if r.ProtoMajor == 2 {
		save = h.store.SaveQueued
	}
	id, err := save(r.Context(), results.Result{
		DownloadMbps:      req.DownloadMbps,
		UploadMbps:        req.UploadMbps,
		LatencyMs:         req.LatencyMs,
		JitterMs:          jitter,
		JitterUnavailable: req.JitterMs == nil,
		LoadedLatencyMs:   req.LoadedLatencyMs,
		BufferbloatGrade:  req.BufferbloatGrade,
		IPv4:              req.IPv4,
		IPv6:              req.IPv6,
		ServerName:        req.ServerName,
	})
	if err != nil {
		abortCanceledResult(r, err)
		slog.Warn("results: save failed", "error", err)
		respondStoreError(w, err, saveResultFailed)
		return
	}

	writeCreatedResult(w, id)
}

func writeCreatedResult(w http.ResponseWriter, id string) {
	// Only the generated base62 ID can be inserted without JSON escaping.
	if !validResultID(id) {
		saveResultFailed.write(w)
		return
	}

	// Keep the headers and the 43-byte response in one allocation per save.
	var response struct {
		headers resultHeaders
		body    [48]byte
	}
	response.headers.set(w.Header())
	body := append(response.body[:0], `{"id":"`...)
	body = append(body, id...)
	body = append(body, `","url":"/results/`...)
	body = append(body, id...)
	body = append(body, `"}`...)
	writeJSONBody(w, body, http.StatusCreated)
}

func (h *resultHandler) get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validResultID(id) {
		invalidResultID.write(w)
		return
	}

	// A canceled lookup need not join the HTTP/2 reader queue.
	if r.Context().Err() == context.Canceled {
		panic(http.ErrAbortHandler)
	}

	// Only HTTP/2 starts a fresh goroutine for each request.
	get := h.store.Get
	if r.ProtoMajor == 2 {
		get = h.store.GetQueued
	}
	result, err := get(r.Context(), id)
	if err != nil {
		abortCanceledResult(r, err)
		respondStoreError(w, err, readResultFailed)
		return
	}
	if result == nil {
		resultNotFound.write(w)
		return
	}

	new(resultHeaders).set(w.Header())
	writeResultJSON(w, result)
}

// Separate single-element arrays keep Header.Add from overwriting the next field.
type resultHeaders struct {
	cacheControl [1]string
	contentType  [1]string
}

func (values *resultHeaders) set(h http.Header) {
	values.cacheControl[0] = valueNoStore
	values.contentType[0] = contentTypeJSON
	h[headerCacheControl] = values.cacheControl[:]
	h[headerContentType] = values.contentType[:]
}

func decodeSingleObject(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	// Use the body limit as the read hint for streams without a length.
	// A single Read can return a fragment. Never wait to fill the buffer.
	size := r.ContentLength
	if size < 0 {
		size = limit
	}
	// The buffer must fit the entire limit, including any drained bytes.
	// Copying small, known-size HTTP/2 results costs more than it saves.
	const smallHTTP2Body = 256
	if size > 0 && size <= limit && limit <= maxResultBodyBytes &&
		(r.ProtoMajor == 1 || (r.ProtoMajor == 2 && size > smallHTTP2Body)) {
		return decodeBufferedObject(w, r, dst, int(size))
	}
	err := decodeObject(r.Body, dst)
	if err != nil {
		httpbody.DrainAndClose(w, r)
	}
	return err
}

// Keep encoding/json's field matching and merge rules, but decode fields
// directly from the bounded stream without a preliminary syntax pass.
var objectOptions = jsonv2.JoinOptions(
	json.DefaultOptionsV1(),
	jsonv2.RejectUnknownMembers(true),
	json.ReportErrorsWithLegacySemantics(false),
)

type objectBlock struct {
	data [maxResultBodyBytes]byte
	buf  bytes.Buffer
	rest io.Reader
	tail objectTail
	// Switching a decoder from bytes.Buffer to a stream discards its
	// scratch space. Keep the two input modes separate across requests.
	decoder jsontext.Decoder
	stream  jsontext.Decoder
}

func (b *objectBlock) Read(p []byte) (int, error) {
	if b.buf.Len() > 0 {
		return b.buf.Read(p)
	}
	if b.tail.err != nil {
		return 0, b.tail.err
	}
	return b.rest.Read(p)
}

var objectBlocks = sync.Pool{New: func() any { return new(objectBlock) }}

// Try one read without waiting for more fragments. HTTP/1 can report
// EOF with the last bytes. HTTP/2 typically reports it on the next read.
func decodeBufferedObject(w http.ResponseWriter, r *http.Request, dst any, size int) error {
	block := objectBlocks.Get().(*objectBlock)
	n, readErr := r.Body.Read(block.data[:size])
	block.buf = *bytes.NewBuffer(block.data[:n])
	defer func() {
		block.rest = nil
		clear(block.data[:n+block.tail.extra])
		block.tail = objectTail{}
		objectBlocks.Put(block)
	}()

	decoder := &block.decoder
	if readErr == io.EOF {
		decoder.Reset(&block.buf, objectOptions)
	} else {
		block.rest = r.Body
		decoder = &block.stream
		decoder.Reset(block, objectOptions)
	}
	defer decoder.Reset(http.NoBody)
	err := decodeJSON(decoder, dst)
	if err == nil {
		return nil
	}
	if readErr != io.EOF && unfinishedField(decoder, err) {
		return block.rejectField(w, r, err)
	}
	httpbody.DrainAndClose(w, r)
	return err
}

// Once a field is invalid, a successful bounded drain proves the entire
// body fits. Only a failed drain can still change the error to 413.
func (b *objectBlock) rejectField(w http.ResponseWriter, r *http.Request, err error) error {
	b.tail = objectTail{ReadCloser: r.Body, buf: &b.buf}
	r.Body = &b.tail
	defer func() { r.Body = b.tail.ReadCloser }()
	if httpbody.DrainAndClose(w, r) {
		return err
	}
	return finishValue(&b.stream, err)
}

// Save bytes drained after the first read so the decoder can finish
// the first value if the drain hits the limit. MaxBytesReader bounds
// the prefix and tail together, even when the length is unknown.
type objectTail struct {
	io.ReadCloser
	buf   *bytes.Buffer
	extra int
	err   error
}

func (t *objectTail) Read(p []byte) (int, error) {
	n, err := t.ReadCloser.Read(p)
	if n > 0 {
		t.buf.Write(p[:n])
		t.extra += n
	}
	t.err = err
	return n, err
}

var objectDecoders = sync.Pool{New: func() any { return new(jsontext.Decoder) }}

func decodeObject(reader io.Reader, dst any) error {
	// All callers bound the input. Reset detaches the reader and response
	// writer while keeping the decoder's scratch space for the next call.
	decoder := objectDecoders.Get().(*jsontext.Decoder)
	decoder.Reset(reader, objectOptions)
	defer func() {
		decoder.Reset(http.NoBody)
		objectDecoders.Put(decoder)
	}()

	err := decodeJSON(decoder, dst)
	if unfinishedField(decoder, err) {
		return finishValue(decoder, err)
	}
	return err
}

func unfinishedField(decoder *jsontext.Decoder, err error) bool {
	_, ok := err.(*jsonv2.SemanticError)
	return ok && decoder.StackDepth() > 0
}

// Finish only the first value so an oversized second value cannot
// override an earlier field error.
func finishValue(decoder *jsontext.Decoder, err error) error {
	for decoder.StackDepth() > 0 {
		if _, readErr := decoder.ReadToken(); readErr != nil {
			return readErr
		}
	}
	return err
}

func decodeJSON(decoder *jsontext.Decoder, dst any) error {
	if err := decodeFirstValue(decoder, dst); err != nil {
		return err
	}
	if _, err := decoder.ReadValue(); !errors.Is(err, io.EOF) {
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			return err
		}
		return errExpectedSingleObject
	}
	return nil
}

// validResultID reports whether id is exactly eight ASCII letters or digits.
func validResultID(id string) bool {
	if len(id) != 8 {
		return false
	}
	for i := range len(id) {
		if !isAlnumByte(id[i]) {
			return false
		}
	}
	return true
}

func isAlnumByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func respondStoreError(w http.ResponseWriter, err error, fallback resultErrorResponse) {
	if errors.Is(err, results.ErrStoreRetryable) {
		storeUnavailable.write(w)
		return
	}
	fallback.write(w)
}

// Only abort when both the request and its store operation were canceled.
// Returning without a response would let net/http send an implicit 200.
func abortCanceledResult(r *http.Request, err error) {
	if r.Context().Err() == context.Canceled && errors.Is(err, context.Canceled) {
		panic(http.ErrAbortHandler)
	}
}
