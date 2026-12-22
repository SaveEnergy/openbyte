package results

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"log/slog"
	"time"
)

const (
	retentionDays   = 90
	cleanupInterval = 1 * time.Hour
)

func (s *Store) cleanup() {
	ctx := context.Background()
	cutoff := time.Now().UTC().Add(-retentionDays * 24 * time.Hour)
	res, err := s.execCleanup(ctx,
		`SELECT EXISTS(SELECT 1 FROM results WHERE created_at < ?)`,
		`DELETE FROM results WHERE created_at < ?`, cutoff)
	if err != nil {
		slog.Warn("results cleanup (age) failed", "error", err)
	} else {
		s.logCleanupCount("results cleanup: removed expired", "count", res)
	}

	// Count and trim in one SQLite snapshot. Keep the public ID as the
	// tie-breaker, but delete by rowid to avoid a second lookup by text ID.
	// A zero limit skips the ordering step when already within capacity.
	if s.maxResults > 0 {
		res, err = s.execCleanup(ctx,
			`SELECT (SELECT count(*) FROM results) > ?`,
			`DELETE FROM results
			WHERE rowid IN (
				SELECT rowid FROM results
				ORDER BY created_at, id
				LIMIT max(0, (SELECT count(*) FROM results) - ?)
			)`, s.maxResults)
		if err != nil {
			slog.Warn("results cleanup (count) failed", "error", err)
		} else {
			n, rowsErr := res.RowsAffected()
			if rowsErr != nil {
				slog.Warn("results cleanup (count): rows affected failed", "error", rowsErr)
			} else if n > 0 {
				slog.Info("results cleanup: trimmed to max", "removed", n, "max", s.maxResults)
			}
		}
	}
}

// A DELETE needs the SQLite writer lock even if it would remove nothing.
// On the first busy response, check the committed WAL snapshot without
// holding the local write slot. Only skip a confirmed no-op. Retries run
// the original DELETE, which re-evaluates the limit against current data.
func (s *Store) execCleanup(ctx context.Context, pending, deletion string, arg any) (sql.Result, error) {
	var result sql.Result
	checked := false
	err := retryBusy(ctx, time.Now().Add(busyRetryBudget), func() error {
		err := s.withWriteSlot(ctx, func() error {
			var err error
			result, err = s.db.ExecContext(ctx, deletion, arg)
			return err
		})
		if err == nil || checked || !isBusyError(err) {
			return err
		}
		checked = true
		var needed bool
		if readErr := s.db.QueryRowContext(ctx, pending, arg).Scan(&needed); readErr == nil && !needed {
			result = driver.RowsAffected(0)
			return nil
		}
		return err
	})
	return result, err
}

func (s *Store) logCleanupCount(msg string, field string, res sql.Result) {
	n, rowsErr := res.RowsAffected()
	if rowsErr != nil {
		slog.Warn(msg+": rows affected failed", "error", rowsErr)
		return
	}
	if n > 0 {
		slog.Info(msg, field, n)
	}
}

func (s *Store) cleanupLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(cleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			s.cleanup()
		}
	}
}
