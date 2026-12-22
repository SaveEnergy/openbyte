package results

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const (
	busyRetryInitialBackoff = 25 * time.Millisecond
	busyRetryMaxBackoff     = 250 * time.Millisecond
	// Preserve the previous tolerance of four SQLite attempts at five seconds each.
	busyRetryBudget = 20 * time.Second
)

var errBusyRetryBudget = errors.New("busy retry budget exhausted")

// retryBusy owns the retry policy for reads, writes, and maintenance. The caller
// supplies the deadline so ID collisions cannot restart a save's busy budget.
func retryBusy(ctx context.Context, deadline time.Time, operation func() error) error {
	for attempt := 0; ; attempt++ {
		err := operation()
		if err == nil || !isBusyError(err) {
			return err
		}
		if waitErr := waitForBusyRetry(ctx, deadline, attempt); waitErr != nil {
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

func (s *Store) execWrite(ctx context.Context, deadline time.Time, query string, args ...any) (sql.Result, error) {
	var result sql.Result
	err := s.retryWrite(ctx, deadline, func() error {
		var err error
		result, err = s.db.ExecContext(ctx, query, args...)
		return err
	})
	return result, err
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

func waitForBusyRetry(ctx context.Context, deadline time.Time, busyAttempt int) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	remaining := time.Until(deadline)
	if remaining <= 0 {
		return errBusyRetryBudget
	}

	delay := busyRetryDelay(busyAttempt)
	budgetExpires := delay >= remaining
	if budgetExpires {
		delay = remaining
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		if err := ctx.Err(); err != nil {
			return err
		}
		if budgetExpires {
			return errBusyRetryBudget
		}
		return nil
	}
}

func busyRetryDelay(busyAttempt int) time.Duration {
	if busyAttempt >= 4 {
		return busyRetryMaxBackoff
	}
	return busyRetryInitialBackoff << busyAttempt
}
