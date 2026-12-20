package results

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Theme is the single published presentation override. It has no relationship
// to individual measurements or their retention period.
type Theme struct {
	Name           string `json:"name"`
	PrimaryDark    string `json:"primaryDark"`
	PrimaryLight   string `json:"primaryLight"`
	SecondaryDark  string `json:"secondaryDark"`
	SecondaryLight string `json:"secondaryLight"`
}

// SavedTheme keeps binary data out of the editor's JSON settings. An empty
// LogoMode inherits the current deployment's logo on every startup.
type SavedTheme struct {
	Theme
	LogoMode            string
	LogoLight, LogoDark []byte
}

func (s *Store) LoadTheme(ctx context.Context) (*SavedTheme, error) {
	var theme SavedTheme
	err := retryBusy(ctx, time.Now().Add(busyRetryBudget), func() error {
		return s.db.QueryRowContext(ctx, `SELECT name, primary_dark, primary_light,
			secondary_dark, secondary_light, COALESCE(mode, ''), light, dark
			FROM site_theme LEFT JOIN site_logo USING (id) WHERE id = 1`).Scan(
			&theme.Name, &theme.PrimaryDark, &theme.PrimaryLight, &theme.SecondaryDark, &theme.SecondaryLight,
			&theme.LogoMode, &theme.LogoLight, &theme.LogoDark)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &theme, err
}

// SaveTheme commits artwork with the palette, without rewriting either image
// for color-only edits. A nil theme restores all deployment defaults.
func (s *Store) SaveTheme(ctx context.Context, theme *SavedTheme, replaceLogo bool) error {
	return s.retryWrite(ctx, time.Now().Add(busyRetryBudget), func() error {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if theme == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM site_theme WHERE id = 1")
		} else {
			_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO site_theme
				(id, name, primary_dark, primary_light, secondary_dark, secondary_light)
				VALUES (1, ?, ?, ?, ?, ?)`, theme.Name, theme.PrimaryDark, theme.PrimaryLight,
				theme.SecondaryDark, theme.SecondaryLight)
		}
		if err != nil {
			return err
		}
		if theme == nil || (replaceLogo && theme.LogoMode == "") {
			_, err = tx.ExecContext(ctx, "DELETE FROM site_logo WHERE id = 1")
		} else if replaceLogo {
			_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO site_logo (id, mode, light, dark)
				VALUES (1, ?, ?, ?)`, theme.LogoMode, theme.LogoLight, theme.LogoDark)
		}
		if err != nil {
			return err
		}
		return tx.Commit()
	})
}
