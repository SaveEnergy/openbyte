package results

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/saveenergy/openbyte/internal/config"
)

func TestNewConfiguresSQLitePragmasAcrossPool(t *testing.T) {
	store, err := New(filepath.Join(t.TempDir(), "pragma.db"), 10)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	conns := make([]*sql.Conn, 0, sqliteMaxOpenConns)
	for i := 0; i < sqliteMaxOpenConns; i++ {
		conn, err := store.db.Conn(ctx)
		if err != nil {
			t.Fatalf("db.Conn(%d): %v", i, err)
		}
		conns = append(conns, conn)
	}
	defer func() {
		for _, conn := range conns {
			_ = conn.Close()
		}
	}()

	for i, conn := range conns {
		var pageSize int
		if err := conn.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize); err != nil {
			t.Fatalf("conn %d page size: %v", i, err)
		}
		if pageSize != 2048 {
			t.Fatalf("conn %d page size = %d, want 2048", i, pageSize)
		}

		var synchronous int
		if err := conn.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&synchronous); err != nil {
			t.Fatalf("conn %d synchronous: %v", i, err)
		}
		if synchronous != 1 {
			t.Fatalf("conn %d PRAGMA synchronous = %d, want 1 (NORMAL)", i, synchronous)
		}

		var busyTimeout int
		if err := conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
			t.Fatalf("conn %d busy_timeout: %v", i, err)
		}
		if busyTimeout != sqliteBusyTimeout {
			t.Fatalf("conn %d PRAGMA busy_timeout = %d, want %d", i, busyTimeout, sqliteBusyTimeout)
		}
	}
}

func TestNewPreservesConfiguredAndExistingPageSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom.db")
	open := func(dsn string) *Store {
		t.Helper()
		store, err := New(dsn, 10)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(store.Close)
		var size int
		if err := store.db.QueryRow("PRAGMA page_size").Scan(&size); err != nil || size != 8192 {
			t.Fatalf("%s: page size = %d, want 8192, err = %v", dsn, size, err)
		}
		return store
	}

	store := open(path + "?_pragma=page_size(8192)")
	id, err := store.Save(t.Context(), Result{DownloadMbps: 500.125})
	if err != nil {
		t.Fatal(err)
	}
	store.Close()

	got, err := open(path).Get(t.Context(), id)
	if err != nil || got == nil || got.DownloadMbps != 500.125 {
		t.Fatalf("reopened result = %+v, err = %v", got, err)
	}
}

func TestCleanupKeepsResultsBelowAndAtCapacity(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "cleanup.db"), 3)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	for count := 1; count <= s.maxResults; count++ {
		if _, err := s.Save(t.Context(), Result{}); err != nil {
			t.Fatal(err)
		}
		s.cleanup()
		var got int
		if err := s.db.QueryRow("SELECT count(*) FROM results").Scan(&got); err != nil || got != count {
			t.Fatalf("retained %d of %d results: %v", got, count, err)
		}
	}

	// A full, current store needs no deletion. A simultaneous save can hold
	// the local write slot for the entire pass.
	s.writeSlot <- struct{}{}
	defer func() { <-s.writeSlot }()
	done := make(chan struct{})
	go func() {
		s.cleanup()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("up-to-date cleanup queued behind a local writer")
	}
}

func TestCleanupNeeded(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "span.db"), 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	check := func(want bool) {
		t.Helper()
		if expired, trim := s.cleanupNeeded(t.Context(), time.Now().UTC().Add(-time.Hour)); expired || trim != want {
			t.Fatalf("cleanupNeeded = (%v, %v), want (false, %v)", expired, trim, want)
		}
	}
	exec := func(query string) {
		t.Helper()
		if _, err := s.db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	check(false)
	exec(`INSERT INTO results (rowid, id, download_mbps, upload_mbps, latency_ms, jitter_ms)
		VALUES (51, 'AAA00001', 1, 1, 1, 1), (52, 'AAA00002', 1, 1, 1, 1)`)
	check(false)
	if expired, trim := s.cleanupNeeded(t.Context(), time.Now().UTC().Add(time.Hour)); !expired || trim {
		t.Fatal("expired rows require cleanup even when the count fits")
	}
	exec(`INSERT INTO results (rowid, id, download_mbps, upload_mbps, latency_ms, jitter_ms)
		VALUES (53, 'AAA00003', 1, 1, 1, 1)`)
	check(true)
	exec("DELETE FROM results WHERE rowid = 52")
	check(true) // The two remaining rows fit, but the span cannot prove it.
	exec("UPDATE results SET rowid = -9223372036854775808 WHERE rowid = 51")
	check(true) // The difference exceeds the signed integer range.
}

func TestStoreOperationsHonorContextWhileWaitingForConnection(t *testing.T) {
	store, err := New(filepath.Join(t.TempDir(), "context.db"), 10)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer store.Close()

	heldConns := make([]*sql.Conn, 0, sqliteMaxOpenConns)
	for i := 0; i < sqliteMaxOpenConns; i++ {
		conn, connErr := store.db.Conn(context.Background())
		if connErr != nil {
			t.Fatalf("db.Conn(%d): %v", i, connErr)
		}
		heldConns = append(heldConns, conn)
	}
	defer func() {
		for _, conn := range heldConns {
			_ = conn.Close()
		}
	}()

	tests := []struct {
		name string
		run  func(context.Context) error
	}{
		{
			name: "save",
			run: func(ctx context.Context) error {
				_, saveErr := store.Save(ctx, Result{DownloadMbps: 1})
				return saveErr
			},
		},
		{
			name: "queued save",
			run: func(ctx context.Context) error {
				_, saveErr := store.SaveQueued(ctx, Result{DownloadMbps: 1})
				return saveErr
			},
		},
		{
			name: "save theme",
			run: func(ctx context.Context) error {
				return store.SaveTheme(ctx, &SavedTheme{Theme: Theme{Name: "classic"}}, false)
			},
		},
		{
			name: "get",
			run: func(ctx context.Context) error {
				_, getErr := store.Get(ctx, "abcd1234")
				return getErr
			},
		},
		{
			name: "queued get",
			run: func(ctx context.Context) error {
				_, getErr := store.GetQueued(ctx, "abcd1234")
				return getErr
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()

			errCh := make(chan error, 1)
			go func() {
				errCh <- tt.run(ctx)
			}()

			select {
			case err := <-errCh:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("error = %v, want context deadline exceeded", err)
				}
			case <-time.After(time.Second):
				t.Fatal("operation did not stop after context deadline")
			}
		})
	}

	t.Run("close with accepted reads and writes", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		reply := make(chan error, 1)
		before := store.db.Stats().WaitCount
		select {
		case store.inserts <- resultInsert{ctx: ctx, id: "abcd1234", now: time.Now(), done: reply}:
		case <-ctx.Done():
			t.Fatal("worker did not accept the insert")
		}
		reads := make(chan lookupReply, 2)
		for range cap(reads) {
			select {
			case store.lookups <- resultLookup{ctx, "abcd1234", reads}:
			case <-ctx.Done():
				t.Fatal("worker did not accept the lookup")
			}
		}
		// Keep every connection checked out until Close has joined the workers.
		for store.db.Stats().WaitCount < before+3 {
			if ctx.Err() != nil {
				t.Fatal("workers did not reach the connection pool")
			}
			time.Sleep(time.Millisecond)
		}
		// A third lookup must be cancellable before a reader accepts it.
		wait, stop := context.WithTimeout(ctx, 50*time.Millisecond)
		defer stop()
		if got, err := store.GetQueued(wait, "abcd1234"); got != nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("waiting lookup: got %v, error %v", got, err)
		}
		store.Close()
		for range cap(reads) {
			select {
			case got := <-reads:
				if got.result != nil || got.err == nil || ctx.Err() != nil {
					t.Fatalf("close did not interrupt lookup: %+v, context %v", got, ctx.Err())
				}
			default:
				t.Fatal("close returned without a reply to an accepted lookup")
			}
		}
		select {
		case err := <-reply:
			if err == nil || ctx.Err() != nil {
				t.Fatalf("close did not interrupt the insert: error %v, context %v", err, ctx.Err())
			}
		default:
			t.Fatal("close returned without a reply to the accepted insert")
		}
	})
}

func TestThemeLogoUpdateRollsBackAndCanRetry(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "theme.db"), 10)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// A save must work with just one available connection, even on first use.
	s.db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	before := SavedTheme{
		Theme: Theme{Name: "classic"}, LogoMode: "pair",
		LogoLight: []byte("light"), LogoDark: []byte("dark"),
	}
	if err := s.SaveTheme(ctx, &before, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER reject_update BEFORE UPDATE ON site_logo
		BEGIN SELECT RAISE(ABORT, 'logo rejected'); END`); err != nil {
		t.Fatal(err)
	}
	after := before
	after.Name, after.LogoDark = "current", []byte("dusk")
	if err := s.SaveTheme(ctx, &after, true); err == nil || !strings.Contains(err.Error(), "logo rejected") {
		t.Fatalf("expected rejected logo update, got %v", err)
	}
	if got, err := s.LoadTheme(ctx); err != nil || !reflect.DeepEqual(got, &before) {
		t.Fatalf("theme after rollback = %+v, error %v", got, err)
	}
	if _, err := s.db.ExecContext(ctx, "DROP TRIGGER reject_update"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveTheme(ctx, &after, true); err != nil {
		t.Fatal(err)
	}
	if got, err := s.LoadTheme(ctx); err != nil || !reflect.DeepEqual(got, &after) {
		t.Fatalf("theme after retry = %+v, error %v", got, err)
	}
}

func TestPairedLogoPadding(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "theme.db"), 10)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	save := func(light, dark int) [2]int {
		t.Helper()
		theme := SavedTheme{Theme: Theme{Name: "classic"}, LogoMode: "pair",
			LogoLight: bytes.Repeat([]byte{1}, light), LogoDark: bytes.Repeat([]byte{2}, dark)}
		if err := s.SaveTheme(ctx, &theme, true); err != nil {
			t.Fatal(err)
		}
		if got, err := s.LoadTheme(ctx); err != nil || !reflect.DeepEqual(got, &theme) {
			t.Fatalf("logo pair (%d, %d) did not round-trip: %v", light, dark, err)
		}
		var sizes [2]int
		err := s.db.QueryRowContext(ctx, `SELECT length(light) + coalesce(length(light_pad), 0),
			length(dark) + coalesce(length(dark_pad), 0) FROM site_logo`).Scan(&sizes[0], &sizes[1])
		if err != nil {
			t.Fatal(err)
		}
		return sizes
	}
	if got := save(1024, 2048); got != [2]int{1024, 2048} {
		t.Fatalf("small images padded to %v", got)
	}
	if save(1024, 32000) != save(2048, 32000) || save(32000, 1024) != save(32000, 2048) {
		t.Fatal("resizing a small image shifted a large sibling")
	}
	if save(32000, 24000) != save(39999, 31999) {
		t.Fatal("image slots changed size within a band")
	}
}

func TestLoadThemeWithDefaults(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "theme.db"), 10)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	saved := SavedTheme{Theme: Theme{Name: "classic"}, LogoLight: []byte("light"), LogoDark: []byte("dark")}
	light := func(b []byte) bool { return string(b) == "light" }
	dark := func(b []byte) bool { return string(b) == "dark" }
	ctx := t.Context()
	// Unexpected columns must remain visible to logo validation.
	for _, tc := range []struct {
		mode        string
		light, dark []byte
	}{
		{"pair", nil, nil},
		{"single", nil, saved.LogoDark},
		{"wordmark", saved.LogoLight, saved.LogoDark},
	} {
		saved.LogoMode = tc.mode
		if err := s.SaveTheme(ctx, &saved, true); err != nil {
			t.Fatal(err)
		}
		want := saved
		want.LogoLight, want.LogoDark = tc.light, tc.dark
		if got, err := s.LoadThemeWithDefaults(ctx, light, dark); err != nil || !reflect.DeepEqual(got, &want) {
			t.Fatalf("%s with defaults = %+v, error %v", tc.mode, got, err)
		}
		if got, err := s.LoadTheme(ctx); err != nil || !reflect.DeepEqual(got, &saved) {
			t.Fatalf("%s stored theme = %+v, error %v", tc.mode, got, err)
		}
	}
}

func TestBusyRetryWaitHonorsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := new(busyBackoff).wait(ctx, time.Now().Add(time.Hour), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("busy wait error = %v, want context canceled", err)
	}
}

func TestBusyRetryWaitReportsExpiredBudget(t *testing.T) {
	err := new(busyBackoff).wait(context.Background(), time.Now().Add(-time.Nanosecond), nil)
	if !errors.Is(err, errBusyRetryBudget) {
		t.Fatalf("busy wait error = %v, want busy retry budget exhausted", err)
	}
}

func TestBusyRetryRecoversBeforeShortDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
		defer cancel()
		err := retryBusy(ctx, start.Add(busyRetryBudget), func() error {
			if time.Since(start) < 4*time.Millisecond {
				return errors.New("database is locked")
			}
			return ctx.Err()
		})
		if err != nil {
			t.Fatalf("short lock outlasted request: %v", err)
		}
	})
}

func TestBusyRetryClampsReusedTimerToBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := errors.New("database is locked")
		start := time.Now()
		const budget = 10 * time.Millisecond
		err := retryBusy(t.Context(), start.Add(budget), func() error {
			if time.Since(start) >= budget {
				t.Fatal("retried after budget expired")
			}
			return busy
		})
		if !errors.Is(err, ErrStoreRetryable) || !errors.Is(err, busy) || time.Since(start) != budget {
			t.Fatalf("retry ended after %v with %v", time.Since(start), err)
		}
	})
}

func TestBusyRetryWakesOnInsertAndKeepsBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		const budget = 750 * time.Microsecond
		busy := errors.New("database is locked")
		ready := make(chan struct{})
		time.AfterFunc(budget/3, func() { close(ready) })
		attempts := 0
		err := retryBusy(t.Context(), start.Add(budget), func() error {
			attempts++
			if attempts == 1 {
				return &insertConflict{error: busy, ready: ready, concurrent: true}
			}
			if attempts != 2 || time.Since(start) != budget/3 {
				t.Fatalf("unexpected retry %d at %v", attempts, time.Since(start))
			}
			return busy
		})
		if attempts != 2 || !errors.Is(err, ErrStoreRetryable) || !errors.Is(err, busy) || time.Since(start) != budget {
			t.Fatalf("%d attempts in %v, error %v", attempts, time.Since(start), err)
		}
	})
}

func TestBusyRetrySharesOnlyConflictsAfterTimerFires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var b busyBackoff
		busy := &insertConflict{ready: make(chan struct{}), at: time.Now()}
		deadline := time.Now().Add(busyRetryBudget)
		if busy.covers(b.retryAt) {
			t.Fatal("first attempt reused a conflict")
		}
		if err := b.wait(t.Context(), deadline, busy); err != nil {
			t.Fatal(err)
		}
		if !b.retryAt.Equal(time.Now()) || busy.covers(b.retryAt) {
			t.Fatal("a conflict during backoff suppressed the next attempt")
		}
		// Another writer runs after the tick but before we join the queue.
		time.Sleep(time.Microsecond)
		next := &insertConflict{ready: busy.ready, at: time.Now()}
		if !next.covers(b.retryAt) {
			t.Fatal("missed a conflict while the retry was runnable")
		}
		close(next.ready)
		if err := b.wait(t.Context(), deadline, next); err != nil {
			t.Fatal(err)
		}
		if !b.retryAt.IsZero() {
			t.Fatal("successful write left a stale retry timestamp")
		}
	})
}

func TestBusyRetrySpreadsOnlyEarlyConcurrentInserts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, concurrent := range []bool{false, true} {
			busy := &insertConflict{ready: make(chan struct{}), concurrent: concurrent}
			var b busyBackoff
			for i := 0; ; i++ {
				start := time.Now()
				if err := b.wait(t.Context(), start.Add(busyRetryBudget), busy); err != nil {
					t.Fatal(err)
				}
				maxWait := busyRetryDelay(i)
				minWait := maxWait
				if concurrent && maxWait < busyRetryMaxBackoff {
					minWait /= 2
				}
				if got := time.Since(start); got < minWait || got > maxWait {
					t.Fatalf("concurrent=%v attempt %d waited %v, want %v to %v", concurrent, i, got, minWait, maxWait)
				}
				if maxWait == busyRetryMaxBackoff {
					break
				}
			}
		}
	})
}

func TestInsertResultReportsRetryableWhenBusyBudgetExpires(t *testing.T) {
	store, err := New(filepath.Join(t.TempDir(), "budget.db"), 10)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM results"); err != nil {
		t.Fatal(err)
	}

	// A real SQLite write lock must retain its cause and retryable classification
	// when the save's existing budget is exhausted, rather than starting a new one.
	now := time.Now()
	for _, queued := range []bool{false, true} {
		previous := store.insertBusy.Load()
		err = store.insertResultWithRetry(ctx, "abcd1234", Result{}, now, now.Add(-time.Second), queued)
		if !errors.Is(err, ErrStoreRetryable) || !isBusyError(err) {
			t.Fatalf("queued=%v: insert error = %v, want retryable SQLite busy error", queued, err)
		}
		busy := store.insertBusy.Load()
		if busy == nil || busy == previous || !errors.Is(err, busy.error) {
			t.Fatal("fresh attempt did not report its own SQLite conflict")
		}
		if previous != nil && previous.ready != busy.ready {
			t.Fatal("retry lost the first writer's wakeup")
		}
		// Model an insert that joined the queue before this conflict.
		req := resultInsert{ctx: ctx, id: "abcd5678", now: now, observed: previous}
		if got := store.insertWithSlot(req); got != busy {
			t.Fatalf("overlapping insert did not reuse the conflict: %v", got)
		}
	}
	busy := store.insertBusy.Load()
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveQueued(ctx, Result{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-busy.ready:
	default:
		t.Fatal("successful insert did not wake waiting callers")
	}
	if store.insertBusy.Load() != nil {
		t.Fatal("successful insert retained a stale conflict")
	}
}

func TestBusyRetryDelayIsCapped(t *testing.T) {
	if delay := busyRetryDelay(100); delay != busyRetryMaxBackoff {
		t.Fatalf("busyRetryDelay(100) = %v, want %v", delay, busyRetryMaxBackoff)
	}
}

func TestMigrateRetriesBusyError(t *testing.T) {
	execer := &busyOnceExecer{busyQuery: "CREATE TABLE"}

	if err := createTables(execer); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	want := []string{"CREATE TABLE", "CREATE TABLE", "CREATE INDEX", "DROP INDEX", "site_theme", "site_logo", "site_settings"}
	if len(execer.queries) != len(want) {
		t.Fatalf("unexpected migrations: %v", execer.queries)
	}
	for i, fragment := range want {
		if !strings.Contains(execer.queries[i], fragment) {
			t.Fatalf("migration %d = %q, want %q", i, execer.queries[i], fragment)
		}
	}
	if execer.queries[0] != execer.queries[1] {
		t.Fatal("migration did not retry the busy statement")
	}
}

func TestConfigureSQLitePragmasRetriesBusyAfterDisablingDriverWait(t *testing.T) {
	execer := &busyOnceExecer{busyQuery: "PRAGMA journal_mode=WAL"}

	if err := configureSQLitePragmas(context.Background(), execer); err != nil {
		t.Fatalf("configureSQLitePragmas: %v", err)
	}
	wantQueries := []string{
		"PRAGMA busy_timeout=0",
		"PRAGMA journal_mode=WAL",
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=NORMAL",
	}
	if len(execer.queries) != len(wantQueries) {
		t.Fatalf("ExecContext calls = %d, want %d", len(execer.queries), len(wantQueries))
	}
	for i, want := range wantQueries {
		if got := execer.queries[i]; got != want {
			t.Fatalf("query %d = %q, want %q", i, got, want)
		}
	}
}

type busyOnceExecer struct {
	busyQuery    string
	busyReturned bool
	queries      []string
}

func (e *busyOnceExecer) ExecContext(_ context.Context, query string, _ ...any) (sql.Result, error) {
	e.queries = append(e.queries, query)
	if !e.busyReturned && strings.Contains(query, e.busyQuery) {
		e.busyReturned = true
		return nil, errors.New("database is locked")
	}
	return nil, nil
}

func TestQueuedWritesRespectCancellationAndAllowReads(t *testing.T) {
	store, err := New(filepath.Join(t.TempDir(), "writer.db"), 10)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id, err := store.Save(t.Context(), Result{DownloadMbps: 100})
	if err != nil {
		t.Fatal(err)
	}

	// Hold the slot with a direct save, a worker save and another queued
	// save waiting. A theme update must still cancel independently.
	store.writeSlot <- struct{}{}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	done := make(chan error, 4)
	for range 3 {
		go func() {
			_, err := store.Save(ctx, Result{DownloadMbps: 200})
			done <- err
		}()
	}
	go func() {
		done <- store.SaveTheme(ctx, &SavedTheme{Theme: Theme{Name: "classic"}}, false)
	}()
	readCtx, cancelRead := context.WithTimeout(t.Context(), time.Second)
	defer cancelRead()
	got, err := store.Get(readCtx, id)
	if err != nil || got == nil || got.DownloadMbps != 100 {
		t.Fatalf("read during queued writes: %v, %v", got, err)
	}
	for range 4 {
		select {
		case err := <-done:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("queued write error = %v", err)
			}
		case <-readCtx.Done():
			t.Fatal("write ignored cancellation")
		}
	}
	<-store.writeSlot
	if _, err := store.Save(readCtx, Result{DownloadMbps: 300}); err != nil {
		t.Fatalf("slot did not become available: %v", err)
	}
	var count int
	if err := store.db.QueryRowContext(readCtx, "SELECT count(*) FROM results").Scan(&count); err != nil || count != 2 {
		t.Fatalf("expected only the two successful saves, got %d rows: %v", count, err)
	}
}

func TestCleanupUsesSavedLimitOnRestartAndReset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "retention.db")
	defaults := config.DefaultConfig().ServerSettings()
	defaults.MaxStoredResults = 2
	open := func() *Store {
		t.Helper()
		s, err := New(path, defaults.MaxStoredResults)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	ctx := t.Context()
	check := func(want int) {
		t.Helper()
		var count int
		if err := s.db.QueryRow("SELECT count(*) FROM results").Scan(&count); err != nil || count != want {
			t.Fatalf("count=%d, want %d: %v", count, want, err)
		}
	}
	for range 4 {
		if _, err := s.Save(ctx, Result{}); err != nil {
			t.Fatal(err)
		}
	}
	saved := defaults
	saved.MaxStoredResults = 4
	if err := s.SaveSettings(ctx, saved, defaults); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = open()
	check(4)
	if err := s.SaveSettings(ctx, defaults, defaults); err != nil {
		t.Fatal(err)
	}
	check(4)
	s.cleanup()
	check(2)
	// A high deployment default must not skip the administrator's lower cap.
	defaults.MaxStoredResults = 100_000
	saved.MaxStoredResults = 1
	if err := s.SaveSettings(ctx, saved, defaults); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = open()
	check(1)
}

func TestCleanupUsesSavedAgeOnRestartAndReset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "expiry.db")
	defaults := config.DefaultConfig().ServerSettings()
	defaults.ResultRetentionDays = 7
	open := func() *Store {
		t.Helper()
		s, err := NewWithRetention(path, defaults.MaxStoredResults, defaults.ResultRetentionDays)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	ctx := t.Context()
	for _, age := range []int{1, 10, 60, 120, 200} {
		id, err := s.Save(ctx, Result{})
		if err != nil {
			t.Fatal(err)
		}
		created := time.Now().UTC().Add(-time.Duration(age) * 24 * time.Hour)
		if _, err := s.db.Exec("UPDATE results SET created_at=? WHERE id=?", created, id); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want int) {
		t.Helper()
		var got int
		if err := s.db.QueryRow("SELECT count(*) FROM results").Scan(&got); err != nil || got != want {
			t.Fatalf("got %d results, want %d: %v", got, want, err)
		}
	}
	saved := defaults
	saved.ResultRetentionDays = 180
	if err := s.SaveSettings(ctx, saved, defaults); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = open()
	check(4)
	saved.ResultRetentionDays = 30
	if err := s.SaveSettings(ctx, saved, defaults); err != nil {
		t.Fatal(err)
	}
	check(4)
	s.cleanup()
	check(2)
	if err := s.SaveSettings(ctx, defaults, defaults); err != nil {
		t.Fatal(err)
	}
	check(2)
	s.cleanup()
	check(1)
}

func TestSettingsInheritChangedDefaultsAcrossRestarts(t *testing.T) {
	store, err := New(filepath.Join(t.TempDir(), "settings.db"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	ctx := t.Context()
	defaults := config.DefaultConfig().ServerSettings()
	saved := defaults
	saved.ServerName = "West"
	saved.RateLimitPerIP = 500
	if err := store.SaveSettings(ctx, saved, defaults); err != nil {
		t.Fatal(err)
	}

	// Simulate an existing database from before age was configurable.
	if _, err := store.db.Exec("ALTER TABLE site_settings DROP COLUMN retention_days"); err != nil {
		t.Fatal(err)
	}
	if err := migrate(store.db); err != nil {
		t.Fatal(err)
	}
	defaults.ResultRetentionDays = 365
	// The new deployment has a lower global rate than the saved per-IP
	// override. Only that pair falls back. The server name stays customized.
	defaults.GlobalRateLimit = 200
	defaults.MaxConcurrentTransfers = 50
	want := defaults
	want.ServerName = "West"
	got, err := store.LoadSettings(ctx, defaults)
	if err != nil || got == nil || *got != want {
		t.Fatalf("restored settings = %+v, want %+v: %v", got, want, err)
	}
	if err := store.SaveSettings(ctx, defaults, defaults); err != nil {
		t.Fatal(err)
	}
	if got, err := store.LoadSettings(ctx, defaults); err != nil || got != nil {
		t.Fatalf("reset kept overrides: %+v %v", got, err)
	}
}

func TestMigrateJitterAvailability(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	s, err := New(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	// Model the schema and data written before missing readings were tracked.
	_, err = s.db.Exec(`ALTER TABLE results DROP COLUMN jitter_unavailable;
	INSERT INTO results (id, download_mbps, upload_mbps, latency_ms, jitter_ms)
	VALUES ('legacy01', 42, 4, 12, 0), ('legacy02', 42, 4, 12, 1.5)`)
	s.Close()
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s, err = New(path, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			id      string
			jitter  float64
			missing bool
		}{
			{"legacy01", 0, true}, {"legacy02", 1.5, false},
		} {
			r, err := s.Get(t.Context(), tc.id)
			if err != nil || r == nil || r.JitterMs != tc.jitter || r.JitterUnavailable != tc.missing {
				t.Errorf("reopened %s: %+v, %v", tc.id, r, err)
			}
		}
		s.Close()
	}
}
