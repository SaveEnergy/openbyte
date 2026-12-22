package results

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"
)

const (
	busyRetryMaxBackoff = 250 * time.Millisecond
	// Preserve the previous tolerance of four SQLite attempts at five seconds each.
	busyRetryBudget = 20 * time.Second
)

var errBusyRetryBudget = errors.New("busy retry budget exhausted")

func retryBusy(ctx context.Context, deadline time.Time, operation func() error) error {
	return new(busyBackoff).retry(ctx, deadline, operation)
}

// The caller supplies the deadline so ID collisions cannot restart a save's
// busy budget. Inserts also use the timer's timestamp to share conflicts.
func (b *busyBackoff) retry(ctx context.Context, deadline time.Time, operation func() error) error {
	for {
		err := operation()
		if err == nil {
			return nil
		}
		busy, ok := err.(*insertConflict)
		if ok {
			err = busy.error
		} else if !isBusyError(err) {
			return err
		}
		if waitErr := b.wait(ctx, deadline, busy); waitErr != nil {
			if errors.Is(waitErr, errBusyRetryBudget) {
				return fmt.Errorf("%w: %w", ErrStoreRetryable, err)
			}
			return waitErr
		}
	}
}

// SQLite WAL allows concurrent readers but only one writer. Queue local
// writes before acquiring a pooled connection so they cannot make each
// other sleep through a busy retry. External locks still use the same
// budget and backoff. Release the slot before sleeping or retrying.
func (s *Store) retryWrite(ctx context.Context, deadline time.Time, operation func() error) error {
	return retryBusy(ctx, deadline, func() error {
		return s.withWriteSlot(ctx, operation)
	})
}

func (s *Store) withWriteSlot(ctx context.Context, operation func() error) error {
	select {
	case s.writeSlot <- struct{}{}:
		defer func() { <-s.writeSlot }()
	case <-ctx.Done():
		return ctx.Err()
	case <-s.stopCh:
		return sql.ErrConnDone
	}
	return operation()
}

func prepareWithBusyRetry(db *sql.DB, query string) (*sql.Stmt, error) {
	var stmt *sql.Stmt
	err := retryBusy(context.Background(), time.Now().Add(busyRetryBudget), func() error {
		var err error
		stmt, err = db.Prepare(query)
		return err
	})
	return stmt, err
}

func execWithBusyRetry(ctx context.Context, execer execContexter, query string, args ...any) (sql.Result, error) {
	var res sql.Result
	err := retryBusy(ctx, time.Now().Add(busyRetryBudget), func() error {
		var err error
		res, err = execer.ExecContext(ctx, query, args...)
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

type busyBackoff struct {
	timer   *time.Timer
	attempt int
	retryAt time.Time
	shared  bool
}

func (b *busyBackoff) wait(ctx context.Context, deadline time.Time, busy *insertConflict) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	remaining := time.Until(deadline)
	if remaining <= 0 {
		return errBusyRetryBudget
	}

	delay := busyRetryDelay(b.attempt)
	b.attempt++
	budgetExpires := delay >= remaining
	if budgetExpires {
		delay = remaining
	}
	var ready <-chan struct{}
	if busy != nil {
		ready = busy.ready
		// Spread overlapping retries across the second half of the wait.
		// Keep the full interval for sustained locks and the final budget.
		if (busy.concurrent || b.shared) && !budgetExpires && delay < busyRetryMaxBackoff {
			delay -= rand.N(delay / 2)
		}
	}
	if b.timer == nil {
		b.timer = time.NewTimer(delay)
	} else {
		// The previous wait consumed the tick or stopped the timer.
		b.timer.Reset(delay)
	}

	select {
	case <-ctx.Done():
		b.timer.Stop()
		return ctx.Err()
	case <-ready:
		b.timer.Stop()
		b.retryAt = time.Time{}
		budgetExpires = !time.Now().Before(deadline)
	case b.retryAt = <-b.timer.C:
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if budgetExpires {
		return errBusyRetryBudget
	}
	return nil
}

func busyRetryDelay(busyAttempt int) time.Duration {
	// Retry short WAL conflicts early. Split the old 25, 50, 100 and
	// 200 ms waits so a longer lock still reaches the cap after 375 ms.
	delaysMS := [...]uint8{1, 2, 4, 6, 12, 25, 25, 50, 50, 100, 100}
	if busyAttempt >= len(delaysMS) {
		return busyRetryMaxBackoff
	}
	return time.Duration(delaysMS[busyAttempt]) * time.Millisecond
}
