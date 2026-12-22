package results

import (
	"context"
	"database/sql"
	"database/sql/driver"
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

// Update existing rows in place. REPLACE would delete and reinsert them,
// writing even an unchanged palette or an identical pair of logos to WAL.
const putThemeSQL = `INSERT INTO site_theme
	(id, name, primary_dark, primary_light, secondary_dark, secondary_light)
	VALUES (1, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET name=excluded.name,
		primary_dark=excluded.primary_dark, primary_light=excluded.primary_light,
		secondary_dark=excluded.secondary_dark, secondary_light=excluded.secondary_light`

// SQLite can skip unchanged overflow pages when the record size stays the same.
const putLogoSQL = `INSERT INTO site_logo (id, mode, light, dark) VALUES (1, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET mode=excluded.mode, light=excluded.light, dark=excluded.dark`

func (s *Store) LoadTheme(ctx context.Context) (*SavedTheme, error) {
	return s.LoadThemeWithDefaults(ctx, nil, nil)
}

// LoadThemeWithDefaults omits images identical to the supplied deployment
// defaults. The matchers may inspect the driver's bytes only during the call.
func (s *Store) LoadThemeWithDefaults(ctx context.Context, light, dark func([]byte) bool) (*SavedTheme, error) {
	var theme SavedTheme
	var l, d any = &theme.LogoLight, &theme.LogoDark
	if light != nil {
		l = logoColumn{&theme.LogoLight, &theme.LogoMode, light, false}
	}
	if dark != nil {
		d = logoColumn{&theme.LogoDark, &theme.LogoMode, dark, true}
	}
	err := retryBusy(ctx, time.Now().Add(busyRetryBudget), func() error {
		return s.db.QueryRowContext(ctx, `SELECT name, primary_dark, primary_light,
			secondary_dark, secondary_light, COALESCE(mode, ''), light, dark
			FROM site_theme LEFT JOIN site_logo USING (id) WHERE id = 1`).Scan(
			&theme.Name, &theme.PrimaryDark, &theme.PrimaryLight, &theme.SecondaryDark, &theme.SecondaryLight,
			&theme.LogoMode, l, d)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &theme, err
}

type logoColumn struct {
	dst     *[]byte
	mode    *string
	matches func([]byte) bool
	dark    bool
}

func (c logoColumn) Scan(src any) error {
	// Mode is scanned first. Never hide an unexpected image in a malformed
	// row, such as a dark image in single mode.
	if *c.mode == "pair" || (*c.mode == "single" && !c.dark) {
		if data, ok := src.([]byte); ok && len(data) > 0 && c.matches(data) {
			*c.dst = nil
			return nil
		}
	}
	// Preserve the normal owned copy and conversions for all other values.
	return sql.ConvertAssign(driver.ScanContext{}, c.dst, src)
}

// SaveTheme commits artwork with the palette, without rewriting either image
// for color-only edits. A nil theme restores all deployment defaults.
func (s *Store) SaveTheme(ctx context.Context, theme *SavedTheme, replaceLogo bool) error {
	return s.retryWrite(ctx, time.Now().Add(busyRetryBudget), func() error {
		if err := s.prepareThemeWrites(ctx, theme, replaceLogo); err != nil {
			return err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if theme == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM site_theme WHERE id = 1")
		} else {
			_, err = tx.StmtContext(ctx, s.putTheme).ExecContext(ctx, theme.Name,
				theme.PrimaryDark, theme.PrimaryLight, theme.SecondaryDark, theme.SecondaryLight)
		}
		if err != nil {
			return err
		}
		if theme == nil || (replaceLogo && theme.LogoMode == "") {
			_, err = tx.ExecContext(ctx, "DELETE FROM site_logo WHERE id = 1")
		} else if replaceLogo {
			_, err = tx.StmtContext(ctx, s.putLogo).ExecContext(ctx,
				theme.LogoMode, theme.LogoLight, theme.LogoDark)
		}
		if err != nil {
			return err
		}
		return tx.Commit()
	})
}

// The write slot serializes first use. Prepare before BeginTx so a save
// never holds one connection while waiting for another. DB.Close releases
// these statements with their connections even if shutdown races a save.
func (s *Store) prepareThemeWrites(ctx context.Context, theme *SavedTheme, replaceLogo bool) error {
	if theme == nil {
		return nil
	}
	if s.putTheme == nil {
		stmt, err := s.db.PrepareContext(ctx, putThemeSQL)
		if err != nil {
			return err
		}
		s.putTheme = stmt
	}
	if replaceLogo && theme.LogoMode != "" && s.putLogo == nil {
		stmt, err := s.db.PrepareContext(ctx, putLogoSQL)
		if err != nil {
			return err
		}
		s.putLogo = stmt
	}
	return nil
}
