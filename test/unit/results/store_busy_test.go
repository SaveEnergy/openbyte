package results_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/saveenergy/openbyte/internal/results"
	_ "modernc.org/sqlite" // Registers sqlite driver for direct sql.Open assertions.
)

func TestStoreSaveStopsWhenContextExpiresDuringBusyWait(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "busy-context.db")

	store, err := results.New(dbPath, 10)
	if err != nil {
		t.Fatalf(storeNewFmt, err)
	}
	defer store.Close()

	beginExclusiveLock(t, dbPath)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err = store.Save(ctx, results.Result{DownloadMbps: 1})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Save error = %v, want context deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Save ignored context deadline for %v", elapsed)
	}
}

func TestStoreSaveRetriesOnBusyError(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "busy-retry.db")

	store, err := results.New(dbPath, 10)
	if err != nil {
		t.Fatalf(storeNewFmt, err)
	}
	defer store.Close()

	lockDB := beginExclusiveLock(t, dbPath)

	released := make(chan struct{})
	go func() {
		time.Sleep(storeLockReleaseDelay)
		_, _ = lockDB.Exec(storeCommitSQL)
		close(released)
	}()

	start := time.Now()
	id, saveErr := store.Save(context.Background(), results.Result{
		DownloadMbps: 10,
		UploadMbps:   5,
		LatencyMs:    12,
		JitterMs:     1,
	})
	elapsed := time.Since(start)
	if saveErr != nil {
		t.Fatalf("Save after busy lock: %v", saveErr)
	}
	if id == "" {
		t.Fatal(storeExpectedNonEmptyID)
	}
	<-released
	if elapsed < storeMinLockWait {
		t.Fatalf("expected busy lock to delay save, elapsed=%v", elapsed)
	}
}

func TestStoreGetRetriesOnBusyError(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "busy-read-retry.db")

	store, err := results.New(dbPath, 10)
	if err != nil {
		t.Fatalf(storeNewFmt, err)
	}
	defer store.Close()

	id, err := store.Save(context.Background(), results.Result{DownloadMbps: 10, UploadMbps: 5, LatencyMs: 12, JitterMs: 1})
	if err != nil {
		t.Fatalf(storeSaveSeedFmt, err)
	}

	lockDB := beginExclusiveLock(t, dbPath)

	released := make(chan struct{})
	go func() {
		time.Sleep(storeLockReleaseDelay)
		_, _ = lockDB.Exec(storeCommitSQL)
		close(released)
	}()

	start := time.Now()
	got, getErr := store.Get(context.Background(), id)
	_ = time.Since(start)
	if getErr != nil {
		t.Fatalf("Get after busy lock: %v", getErr)
	}
	if got == nil {
		t.Fatal(storeExpectedResultAfterLock)
	}
	<-released
}

func TestStoreReopensAtCapacityWhileWriterActive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "at-capacity.db")
	s, err := results.New(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Save(t.Context(), results.Result{DownloadMbps: 123.456})
	s.Close()
	if err != nil {
		t.Fatal(err)
	}

	lock := beginExclusiveLock(t, path)
	// Keep the lock until after the read. Release it on timeout too, so a
	// regression doesn't have to exhaust the store's busy retry budget.
	timeout := time.AfterFunc(2*time.Second, func() { _, _ = lock.Exec(storeRollbackSQL) })
	reopened, err := results.New(path, 1)
	held := timeout.Stop()
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if !held {
		t.Fatal("opening an up-to-date store waited for the writer")
	}
	got, err := reopened.Get(t.Context(), id)
	if err != nil || got == nil || got.DownloadMbps != 123.456 {
		t.Fatalf("retained result = %+v, error %v", got, err)
	}
}

func TestStoreCleanupRetriesOnBusyError(t *testing.T) {
	t.Run("age", func(t *testing.T) { checkBusyCleanup(t, 100, 10) })
	t.Run("count", func(t *testing.T) { checkBusyCleanup(t, 1, 1) })
}

func checkBusyCleanup(t *testing.T, ageDays, limit int) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "busy-cleanup-retry.db")

	store, err := results.New(dbPath, 10)
	if err != nil {
		t.Fatalf(storeNewFmt, err)
	}

	id, err := store.Save(context.Background(), results.Result{DownloadMbps: 10, UploadMbps: 5, LatencyMs: 12, JitterMs: 1})
	if err != nil {
		t.Fatalf(storeSaveSeedFmt, err)
	}
	keep, saveErr := store.Save(t.Context(), results.Result{DownloadMbps: 20})
	store.Close()
	if saveErr != nil {
		t.Fatal(saveErr)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf(storeOpenSQLiteFmt, err)
	}
	old := time.Now().Add(-time.Duration(ageDays) * 24 * time.Hour).UTC()
	if _, err := db.Exec(`UPDATE results SET created_at = ? WHERE id = ?`, old, id); err != nil {
		t.Fatalf("backdate result: %v", err)
	}
	db.Close()

	lockDB := beginExclusiveLock(t, dbPath)

	released := make(chan struct{})
	go func() {
		time.Sleep(storeLockReleaseDelay)
		_, _ = lockDB.Exec(storeCommitSQL)
		close(released)
	}()

	reopenStart := time.Now()
	store2, err := results.New(dbPath, limit)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer store2.Close()
	elapsed := time.Since(reopenStart)
	<-released
	if elapsed < storeMinLockWait {
		t.Fatal("expected cleanup to block on lock and retry")
	}

	trimmed, err := store2.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("get trimmed result: %v", err)
	}
	if trimmed != nil {
		t.Fatal(storeExpectedCleanupDeleteMsg)
	}
	if kept, err := store2.Get(t.Context(), keep); err != nil || kept == nil || kept.DownloadMbps != 20 {
		t.Fatalf("retained result = %+v, error %v", kept, err)
	}
}

func beginExclusiveLock(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	lockDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf(storeOpenLockDBFmt, err)
	}
	t.Cleanup(func() {
		_, _ = lockDB.Exec(storeRollbackSQL)
		_ = lockDB.Close()
	})
	if _, err := lockDB.Exec(storeBusyTimeoutSQL); err != nil {
		t.Fatalf(storeSetBusyTimeoutFmt, err)
	}
	if _, err := lockDB.Exec(storeBeginExclusiveSQL); err != nil {
		t.Fatalf(storeBeginExclusiveFmt, err)
	}
	return lockDB
}
