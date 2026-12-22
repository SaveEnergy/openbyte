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

const cleanupInterval = time.Hour

// Each deletion rechecks the relevant limit in its own SQLite snapshot.
const (
	resultLimitSQL   = `coalesce((SELECT max_results FROM site_settings WHERE id = 1), ?)`
	retentionDaysSQL = `coalesce((SELECT retention_days FROM site_settings WHERE id = 1), ?)`
)

func (s *Store) cleanup() {
	ctx := context.Background()
	days, err := s.cleanupDays(ctx)
	if err != nil {
		slog.Warn("results cleanup (age) failed", "error", err)
	} else {
		// Use the driver's timestamp encoding for both the probe and the DELETE.
		cutoff := time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour)
		expired, mayExceedCap := s.cleanupNeeded(ctx, cutoff)
		if expired {
			// Skip expiry if the policy changed while waiting for a writer.
			const predicate = `created_at < ? AND ` + retentionDaysSQL + ` = ?`
			res, err := s.execCleanup(ctx,
				`SELECT EXISTS(SELECT 1 FROM results WHERE `+predicate+`)`,
				`DELETE FROM results WHERE `+predicate, cutoff, s.retentionDays, days)
			if err != nil {
				slog.Warn("results cleanup (age) failed", "error", err)
			} else {
				s.logCleanupCount("results cleanup: removed expired", "count", res)
			}
		}
		if !mayExceedCap {
			return
		}
	}

	// Count and trim in one SQLite snapshot. Keep the public ID as the
	// tie-breaker, but delete by rowid to avoid a second lookup by text ID.
	// A zero limit skips the ordering step when already within capacity.
	if s.maxResults > 0 {
		res, err := s.execCleanup(ctx,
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

func (s *Store) cleanupDays(ctx context.Context) (int, error) {
	var days int
	err := retryBusy(ctx, time.Now().Add(busyRetryBudget), func() error {
		return s.db.QueryRowContext(ctx, `SELECT `+retentionDaysSQL, s.retentionDays).Scan(&days)
	})
	if err != nil {
		return 0, err
	}
	if days < 1 || days > config.MaxResultRetentionDays {
		return 0, errors.New("invalid result retention period")
	}
	return days, nil
}

// Check both limits in one read snapshot before competing with saves for
// the writer. Separate rowid seeks bound the count even with gaps, and the
// retention index answers the age check. Uncertain cases use the full cleanup.
func (s *Store) cleanupNeeded(ctx context.Context, cutoff time.Time) (expired, mayExceedCap bool) {
	err := s.db.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM results WHERE created_at < ?),
		coalesce(max(rowid) - (SELECT min(rowid) FROM results), 0) >= `+resultLimitSQL+`
		FROM results`, cutoff, s.maxResults).Scan(&expired, &mayExceedCap)
	if err != nil {
		return true, true
	}
	return expired, mayExceedCap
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
