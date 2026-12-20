package results_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/saveenergy/openbyte/internal/results"
)

const (
	storeNewFmt                   = "New store: %v"
	storeGetFmt                   = "Get: %v"
	storeReopenFmt                = "Reopen: %v"
	storeOpenSQLiteFmt            = "open sqlite: %v"
	storeSaveSeedFmt              = "save seed result: %v"
	storeOpenLockDBFmt            = "open lock db: %v"
	storeSetBusyTimeoutFmt        = "set lock busy_timeout: %v"
	storeBeginExclusiveFmt        = "begin exclusive: %v"
	storeNewErrFmt                = "New: %v"
	storeGetByIDFmt               = "Get %s: %v"
	storeSaveFmt                  = "Save: %v"
	storeExpectedIDLenFmt         = "expected 8-char ID, got %q"
	storeGetReturnedNilMsg        = "Get returned nil"
	storeDownloadMbpsFmt          = "download_mbps = %v, want 123.4"
	storeUploadMbpsFmt            = "upload_mbps = %v, want 56.7"
	storeIPv4Fmt                  = "ipv4 = %q, want 1.2.3.4"
	storeBufferbloatFmt           = "bufferbloat_grade = %q, want A"
	storeExpectedNonEmptyID       = "expected non-empty id"
	storeExpectedResultAfterLock  = "expected result after lock release"
	storeExpectedCleanupDeleteMsg = "expected old result to be deleted by cleanup retry"
	storeSaveResultFmt            = "save result: %v"
	storeBusyTimeoutSQL           = "PRAGMA busy_timeout=5000"
	storeBeginExclusiveSQL        = "BEGIN EXCLUSIVE"
	storeRollbackSQL              = "ROLLBACK"
	storeCommitSQL                = "COMMIT"
	storeLockReleaseDelay         = 80 * time.Millisecond
	storeMinLockWait              = 50 * time.Millisecond
	storeTrimmedErrFmt            = "expected id %s to be trimmed, but found it"
	storeRemainErrFmt             = "expected id %s to remain, but not found"
	storeKeptBBBBMsg              = "expected BBBB0001 kept"
	storeKeptCCCCMsg              = "expected CCCC0001 kept"
)

func tempStore(t *testing.T, maxResults int) *results.Store {
	t.Helper()
	s, err := results.New(filepath.Join(t.TempDir(), "test.db"), maxResults)
	if err != nil {
		t.Fatalf(storeNewFmt, err)
	}
	t.Cleanup(s.Close)
	return s
}
