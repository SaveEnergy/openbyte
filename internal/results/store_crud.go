package results

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	insertResultColumns = `INSERT INTO results (id, download_mbps, upload_mbps, latency_ms, jitter_ms,
	loaded_latency_ms, jitter_unavailable, bufferbloat_grade, ipv4, ipv6, server_name, created_at)`
	insertResultSQL  = insertResultColumns + ` VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	insertMetricsSQL = insertResultColumns + ` VALUES (?, ?, ?, ?, ?, ?, ?, '', '', '', '', ?)`
)

// modernc builds metadata and copies text per column on every lookup.
// Legacy clients saved zero for both unavailable and measured zero jitter.
// Treat ambiguous zeros as unavailable until the flag is present.
// Keep measurements numeric. Select +created_at without the declared
// TIMESTAMP type so the driver leaves parsing to lookupTimestamp. Return
// a lone server name directly unless it starts with NUL. Packed text has
// a leading NUL and three byte lengths (grade, IPv4, IPv6), then the text.
// The API limits (5, 45, 45) fit in single-byte UTF-8 characters.
const (
	lookupMetrics = `SELECT +download_mbps AS d, +upload_mbps AS u, +latency_ms AS l,
		+jitter_ms AS j, +loaded_latency_ms AS b, COALESCE(jitter_unavailable, jitter_ms = 0) AS missing, `
	lookupByID      = ` FROM results WHERE id = ?`
	lookupResultSQL = lookupMetrics + `
		CASE WHEN bufferbloat_grade = '' AND ipv4 = '' AND ipv6 = ''
			AND (server_name = '' OR unicode(server_name) > 0)
			THEN server_name ELSE concat(
				char(0, octet_length(bufferbloat_grade), octet_length(ipv4), octet_length(ipv6)),
				bufferbloat_grade, ipv4, ipv6, server_name)
		END AS s, +created_at AS t` + lookupByID
	lookupSeparateSQL = lookupMetrics + `bufferbloat_grade AS g, ipv4 AS "4", ipv6 AS "6", server_name AS s, created_at AS t` + lookupByID
)

// A burst of canceled requests can leave many workers returning the
// same error. Keep its operation and cause without formatting it per call.
var (
	errInsertCanceled = fmt.Errorf("insert result: %w", context.Canceled)
	errQueryCanceled  = fmt.Errorf("query result: %w", context.Canceled)
)

func (s *Store) Save(ctx context.Context, r Result) (string, error) {
	return s.save(ctx, r, false)
}

// SaveQueued runs every insert on the store worker so short-lived callers
// can avoid growing their stack for SQLite. Like Save, it waits for the result.
func (s *Store) SaveQueued(ctx context.Context, r Result) (string, error) {
	return s.save(ctx, r, true)
}

func (s *Store) save(ctx context.Context, r Result, queued bool) (string, error) {
	now := time.Now().UTC()
	busyDeadline := time.Now().Add(busyRetryBudget)
	for range maxIDRetries {
		if err := ctx.Err(); err != nil {
			return "", err
		}

		id, err := generateID()
		if err != nil {
			return "", fmt.Errorf("generate id: %w", err)
		}

		insertErr := s.insertResultWithRetry(ctx, id, r, now, busyDeadline, queued)
		if insertErr == nil {
			return id, nil
		}
		if insertErr != errInsertCanceled && isUniqueViolation(insertErr) {
			continue
		}
		return "", insertErr
	}
	return "", fmt.Errorf("failed to generate unique ID after %d attempts", maxIDRetries)
}

func (s *Store) insertResultWithRetry(
	ctx context.Context,
	id string,
	r Result,
	now time.Time,
	busyDeadline time.Time,
	queued bool,
) error {
	var backoff busyBackoff
	err := backoff.retry(ctx, busyDeadline, func() error {
		observed := s.insertBusy.Load()
		// A timer can fire well before this goroutine runs. If another
		// insert already found the lock during that interval, skip the
		// queue and stagger the next retry with the other waiters.
		backoff.shared = observed.covers(backoff.retryAt)
		if backoff.shared {
			return observed
		}
		req := resultInsert{ctx: ctx, id: id, result: r, now: now, observed: observed}
		// Count both paths so new arrivals join queued inserts
		// instead of racing them for the write slot.
		active := s.activeInserts.Add(1)
		defer s.activeInserts.Add(-1)
		if active == 1 && !queued {
			return s.insertWithSlot(req)
		}

		done := insertReplies.Get().(chan error)
		defer insertReplies.Put(done)
		req.done = done
		select {
		case s.inserts <- req:
			// Once accepted, the worker observes ctx. Wait for the actual
			// outcome before returning the reply channel to the pool.
			return <-done
		case <-ctx.Done():
			return ctx.Err()
		case <-s.stopCh:
			return sql.ErrConnDone
		}
	})
	if err != nil {
		if err == context.Canceled {
			return errInsertCanceled
		}
		return fmt.Errorf("insert result: %w", err)
	}
	return nil
}

// A buffered reply lets the worker accept the next insert immediately.
var insertReplies = sync.Pool{New: func() any { return make(chan error, 1) }}

type resultInsert struct {
	observed *insertConflict
	done     chan error
	ctx      context.Context
	id       string
	result   Result
	now      time.Time
}

// Reuse one goroutine's stack for SQLite's deep call chain during bursts.
func (s *Store) insertLoop() {
	for {
		select {
		case req := <-s.inserts:
			// Return busy errors to the caller so backoff never stalls the queue.
			req.done <- s.insertWithSlot(req)
		case <-s.stopCh:
			return
		}
	}
}

// Each real SQLITE_BUSY gets a new pointer. All conflicts since the last
// successful insert share a wakeup so sleepers can retry as soon as one
// writer makes progress. Only the write slot publishes or clears a conflict.
type insertConflict struct {
	error
	ready      chan struct{}
	concurrent bool
	at         time.Time
}

func (busy *insertConflict) covers(retryAt time.Time) bool {
	// First attempts and wakeups after a successful insert have no timer.
	return busy != nil && !retryAt.IsZero() && busy.at.After(retryAt)
}

func (s *Store) insertWithSlot(req resultInsert) error {
	return s.withWriteSlot(req.ctx, func() error {
		busy := s.insertBusy.Load()
		if busy != nil && busy != req.observed {
			// A writer already hit the lock while we queued. A fresh
			// attempt observes the new pointer and tries SQLite again.
			return busy
		}
		err := s.insertResult(req.ctx, req.id, req.result, req.now)
		if e, ok := err.(*sqlite.Error); ok && e.Code() == sqlite3.SQLITE_BUSY {
			next := &insertConflict{error: e, concurrent: s.activeInserts.Load() > 1, at: time.Now()}
			if busy == nil {
				next.ready = make(chan struct{})
			} else {
				next.ready = busy.ready
			}
			s.insertBusy.Store(next)
			return next
		}
		if err == nil && busy != nil {
			s.insertBusy.Store(nil)
			close(busy.ready)
		}
		return err
	})
}

func (s *Store) insertResult(ctx context.Context, id string, r Result, now time.Time) error {
	if r.BufferbloatGrade == "" && r.IPv4 == "" && r.IPv6 == "" && r.ServerName == "" {
		// The write slot serializes first use. As with theme writes,
		// DB.Close releases the statement with its connections.
		if s.insertMetrics == nil {
			stmt, err := s.db.PrepareContext(ctx, insertMetricsSQL)
			if err != nil {
				return err
			}
			s.insertMetrics = stmt
		}
		_, err := s.insertMetrics.ExecContext(ctx, id, r.DownloadMbps, r.UploadMbps,
			r.LatencyMs, r.JitterMs, r.LoadedLatencyMs, r.JitterUnavailable, now)
		return err
	}
	_, err := s.insert.ExecContext(ctx, id, r.DownloadMbps, r.UploadMbps,
		r.LatencyMs, r.JitterMs, r.LoadedLatencyMs, r.JitterUnavailable, r.BufferbloatGrade,
		r.IPv4, r.IPv6, r.ServerName, now)
	return err
}

func isUniqueViolation(err error) bool {
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		code := sqliteErr.Code()
		return code == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY || code == sqlite3.SQLITE_CONSTRAINT_UNIQUE
	}
	return strings.Contains(err.Error(), "UNIQUE constraint")
}

func isBusyError(err error) bool {
	// Neither a miss nor a cancellation needs a driver lookup or message scan.
	if err == sql.ErrNoRows || err == context.Canceled {
		return false
	}
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		code := sqliteErr.Code()
		return code == sqlite3.SQLITE_BUSY || code == sqlite3.SQLITE_LOCKED
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "database is locked") || strings.Contains(msg, "sqlite_busy")
}

func (s *Store) Get(ctx context.Context, id string) (*Result, error) {
	return s.get(ctx, id, nil)
}

type resultLookup struct {
	ctx  context.Context
	id   string
	done chan lookupReply
}

type lookupReply struct {
	result *Result
	err    error
}

var lookupReplies = sync.Pool{New: func() any { return make(chan lookupReply, 1) }}

// GetQueued reuses a reader's stack for SQLite on short-lived goroutines.
// Each request still queries the database with its own cancellation context.
func (s *Store) GetQueued(ctx context.Context, id string) (*Result, error) {
	done := lookupReplies.Get().(chan lookupReply)
	defer lookupReplies.Put(done)
	return s.get(ctx, id, done)
}

func (s *Store) lookupLoop() {
	for {
		select {
		case req := <-s.lookups:
			// Return busy errors immediately. The caller waits between retries.
			result, err := s.lookupResult(req.ctx, req.id)
			req.done <- lookupReply{result, err}
		case <-s.stopCh:
			return
		}
	}
}

func (s *Store) get(ctx context.Context, id string, done chan lookupReply) (*Result, error) {
	var result *Result
	err := retryBusy(ctx, time.Now().Add(busyRetryBudget), func() error {
		if done == nil {
			var err error
			result, err = s.lookupResult(ctx, id)
			return err
		}
		select {
		case s.lookups <- resultLookup{ctx, id, done}:
			// Always consume the accepted query's reply before reusing done.
			reply := <-done
			result = reply.result
			return reply.err
		case <-ctx.Done():
			return ctx.Err()
		case <-s.stopCh:
			return sql.ErrConnDone
		}
	})
	if err != nil {
		if err == context.Canceled {
			return nil, errQueryCanceled
		}
		return nil, fmt.Errorf("query result: %w", err)
	}
	return result, nil
}

func (s *Store) lookupResult(ctx context.Context, id string) (*Result, error) {
	rows, err := s.lookup.QueryContext(ctx, id)
	if err != nil {
		return nil, err
	}
	r, err := scanResult(rows, id, s.separateText)
	if err == nil {
		if r == nil || s.separateText || unpackResultText(r) {
			return r, nil
		}
	} else if !errors.Is(err, errTypedTimestamp) {
		return nil, err
	}

	// Let the driver handle other timestamp formats and oversized fields.
	// Read a fresh complete row so a concurrent prune cannot mix snapshots.
	rows, err = s.db.QueryContext(ctx, lookupSeparateSQL, id)
	if err != nil {
		return nil, err
	}
	return scanResult(rows, id, true)
}

func scanResult(rows *sql.Rows, id string, separateText bool) (*Result, error) {
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}

	// Allocate only for a hit and publish it only after a successful
	// close. A busy retry may see a different row or a miss.
	r := &Result{ID: id}
	var err error
	if separateText {
		err = rows.Scan(&r.DownloadMbps, &r.UploadMbps, &r.LatencyMs, &r.JitterMs,
			&r.LoadedLatencyMs, &r.JitterUnavailable, &r.BufferbloatGrade, &r.IPv4, &r.IPv6, &r.ServerName, &r.CreatedAt)
	} else {
		err = rows.Scan(&r.DownloadMbps, &r.UploadMbps, &r.LatencyMs, &r.JitterMs,
			&r.LoadedLatencyMs, &r.JitterUnavailable, &r.ServerName, (*lookupTimestamp)(&r.CreatedAt))
	}
	if err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return r, nil
}

func unpackResultText(r *Result) bool {
	text := r.ServerName
	if text == "" || text[0] != 0 {
		return true
	}
	if len(text) >= 4 && text[1] < 128 && text[2] < 128 && text[3] < 128 {
		endGrade := 4 + int(text[1])
		endIPv4 := endGrade + int(text[2])
		endIPv6 := endIPv4 + int(text[3])
		if endIPv6 <= len(text) {
			r.BufferbloatGrade = text[4:endGrade]
			r.IPv4 = text[endGrade:endIPv4]
			r.IPv6 = text[endIPv4:endIPv6]
			r.ServerName = text[endIPv6:]
			return true
		}
	}

	return false
}

var errTypedTimestamp = errors.New("timestamp needs typed lookup")

type lookupTimestamp time.Time

func (t *lookupTimestamp) Scan(src any) error {
	stamp, ok := src.(string)
	if !ok {
		return errTypedTimestamp
	}
	// Normalize the driver's UTC time.String output and SQLite's
	// CURRENT_TIMESTAMP without rounding fractional seconds. An existing
	// RFC3339 timestamp goes straight to the parser with its offset intact.
	date, utc := strings.CutSuffix(stamp, " +0000 UTC")
	if len(date) >= len(time.DateTime) && date[10] == ' ' {
		zone := "Z"
		if !utc && strings.ContainsAny(date[len(time.DateTime):], "+-Z") {
			zone = ""
		}
		stamp = date[:10] + "T" + date[11:] + zone
	}
	created, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return errTypedTimestamp
	}
	*t = lookupTimestamp(created)
	return nil
}
