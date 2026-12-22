package results

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log/slog"
	"time"

	"github.com/saveenergy/openbyte/internal/config"
)

const (
	cleanupInterval = 1 * time.Hour
	// At this capacity a full count can outgrow SQLite's page cache.
	// Avoid the extra query for small stores that need frequent trims.
	rowIDCheckThreshold = 100_000
)

// Resolve the cap in the same SQLite snapshot as the DELETE. This also
// protects startup cleanup, which runs before the HTTP router exists.
const resultLimitSQL = `coalesce((SELECT max_results FROM site_settings WHERE id = 1), ?)`

func (s *Store) cleanup() {
	ctx := context.Background()
	res, err := s.expireResults(ctx)
	if err != nil {
		slog.Warn("results cleanup (age) failed", "error", err)
	} else {
		s.logCleanupCount("results cleanup: removed expired", "count", res)
	}

	if s.maxResults >= rowIDCheckThreshold && s.rowIDSpanFits(ctx) {
		return
	}

	// Count and trim in one SQLite snapshot. Keep the public ID as the
	// tie-breaker, but delete by rowid to avoid a second lookup by text ID.
	// A zero limit skips the ordering step when already within capacity.
	if s.maxResults > 0 {
		res, err = s.execCleanup(ctx,
			`SELECT (SELECT count(*) FROM results) > `+resultLimitSQL,
			`DELETE FROM results
			WHERE rowid IN (
				SELECT rowid FROM results
				ORDER BY created_at, id
				LIMIT max(0, (SELECT count(*) FROM results) - `+resultLimitSQL+`)
			)`, s.maxResults)
		if err != nil {
			slog.Warn("results cleanup (count) failed", "error", err)
		} else {
			n, rowsErr := res.RowsAffected()
			if rowsErr != nil {
				slog.Warn("results cleanup (count): rows affected failed", "error", rowsErr)
			} else if n > 0 {
				slog.Info("results cleanup: trimmed to max", "removed", n)
			}
		}
	}
}

func (s *Store) expireResults(ctx context.Context) (sql.Result, error) {
	const daysSQL = `coalesce((SELECT retention_days FROM site_settings WHERE id = 1), ?)`
	var days int
	err := retryBusy(ctx, time.Now().Add(busyRetryBudget), func() error {
		return s.db.QueryRowContext(ctx, `SELECT `+daysSQL, s.retentionDays).Scan(&days)
	})
	if err != nil {
		return nil, err
	}
	if days < 1 || days > config.MaxResultRetentionDays {
		return nil, errors.New("invalid result retention period")
	}

	// Bind a time.Time as before so SQLite uses the creation-time index and
	// the driver's timestamp format. If the policy changes while we wait for
	// a writer, skip this pass instead of deleting against a stale cutoff.
	cutoff := time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour)
	const expired = `created_at < ? AND ` + daysSQL + ` = ?`
	return s.execCleanup(ctx,
		`SELECT EXISTS(SELECT 1 FROM results WHERE `+expired+`)`,
		`DELETE FROM results WHERE `+expired, cutoff, s.retentionDays, days)
}

// Distinct integer rowids give an upper bound on the number of rows.
// Separate min and max queries let SQLite seek to the two endpoints.
// Gaps can only widen the span. An inconclusive or failed check falls
// back to counting and trimming in the DELETE itself.
func (s *Store) rowIDSpanFits(ctx context.Context) bool {
	var fits bool
	err := s.db.QueryRowContext(ctx, `SELECT
		coalesce(max(rowid) - (SELECT min(rowid) FROM results), 0) < `+resultLimitSQL+` AS fits
		FROM results`, s.maxResults).Scan(&fits)
	return err == nil && fits
}

// A DELETE needs the SQLite writer lock even if it would remove nothing.
// On the first busy response, check the committed WAL snapshot without
// holding the local write slot. Only skip a confirmed no-op. Retries run
// the original DELETE, which re-evaluates the limit against current data.
func (s *Store) execCleanup(ctx context.Context, pending, deletion string, args ...any) (sql.Result, error) {
	var result sql.Result
	checked := false
	err := retryBusy(ctx, time.Now().Add(busyRetryBudget), func() error {
		err := s.withWriteSlot(ctx, func() error {
			var err error
			result, err = s.db.ExecContext(ctx, deletion, args...)
			return err
		})
		if err == nil || checked || !isBusyError(err) {
			return err
		}
		checked = true
		var needed bool
		if readErr := s.db.QueryRowContext(ctx, pending, args...).Scan(&needed); readErr == nil && !needed {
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
