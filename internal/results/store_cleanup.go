package results

import (
	"context"
	"database/sql"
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
	res, err := s.execWrite(ctx, time.Now().Add(busyRetryBudget), `DELETE FROM results WHERE created_at < ?`, cutoff)
	if err != nil {
		slog.Warn("results cleanup (age) failed", "error", err)
	} else {
		s.logCleanupCount("results cleanup: removed expired", "count", res)
	}

	// Count and trim in one SQLite snapshot. Keep the public ID as the
	// tie-breaker, but delete by rowid to avoid a second lookup by text ID.
	// A zero limit skips the ordering step when already within capacity.
	if s.maxResults > 0 {
		res, err = s.execWrite(
			ctx, time.Now().Add(busyRetryBudget),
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
