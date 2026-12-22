package results

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/saveenergy/openbyte/internal/config"
)

// A NULL column inherits its deployment value. Empty legal URLs are explicit
// overrides, so the operator can also turn off an environment-provided link.
func (s *Store) LoadSettings(ctx context.Context, defaults config.ServerSettings) (*config.ServerSettings, error) {
	var saved config.ServerSettings
	err := retryBusy(ctx, time.Now().Add(busyRetryBudget), func() error {
		return s.db.QueryRowContext(ctx, `SELECT
			coalesce(server_name, ?), coalesce(privacy_url, ?), coalesce(impressum_url, ?),
			coalesce(duration_seconds, ?), coalesce(transfers, ?), coalesce(transfers_per_ip, ?),
			coalesce(rate_per_ip, ?), coalesce(global_rate, ?), coalesce(max_results, ?),
			coalesce(retention_days, ?)
			FROM site_settings WHERE id = 1`,
			defaults.ServerName, defaults.PrivacyURL, defaults.ImpressumURL,
			defaults.MaxTestDurationSeconds, defaults.MaxConcurrentTransfers, defaults.MaxConcurrentPerIP,
			defaults.RateLimitPerIP, defaults.GlobalRateLimit, defaults.MaxStoredResults, defaults.ResultRetentionDays).Scan(
			&saved.ServerName, &saved.PrivacyURL, &saved.ImpressumURL,
			&saved.MaxTestDurationSeconds, &saved.MaxConcurrentTransfers, &saved.MaxConcurrentPerIP,
			&saved.RateLimitPerIP, &saved.GlobalRateLimit, &saved.MaxStoredResults, &saved.ResultRetentionDays)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// A new environment limit can invalidate a previously valid rate pair.
	if saved.GlobalRateLimit < saved.RateLimitPerIP {
		saved.GlobalRateLimit, saved.RateLimitPerIP = defaults.GlobalRateLimit, defaults.RateLimitPerIP
	}
	if err := saved.Validate(); err != nil {
		return nil, err
	}
	return &saved, nil
}

func override[T comparable](value, fallback T) any {
	if value == fallback {
		return nil
	}
	return value
}

func (s *Store) SaveSettings(ctx context.Context, active, defaults config.ServerSettings) error {
	return s.retryWrite(ctx, time.Now().Add(busyRetryBudget), func() error {
		if active == defaults {
			_, err := s.db.ExecContext(ctx, "DELETE FROM site_settings WHERE id = 1")
			return err
		}
		_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO site_settings
			(id, server_name, privacy_url, impressum_url, duration_seconds, transfers,
			transfers_per_ip, rate_per_ip, global_rate, max_results, retention_days)
			VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			override(active.ServerName, defaults.ServerName),
			override(active.PrivacyURL, defaults.PrivacyURL),
			override(active.ImpressumURL, defaults.ImpressumURL),
			override(active.MaxTestDurationSeconds, defaults.MaxTestDurationSeconds),
			override(active.MaxConcurrentTransfers, defaults.MaxConcurrentTransfers),
			override(active.MaxConcurrentPerIP, defaults.MaxConcurrentPerIP),
			override(active.RateLimitPerIP, defaults.RateLimitPerIP),
			override(active.GlobalRateLimit, defaults.GlobalRateLimit),
			override(active.MaxStoredResults, defaults.MaxStoredResults),
			override(active.ResultRetentionDays, defaults.ResultRetentionDays))
		return err
	})
}
