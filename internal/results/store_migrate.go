package results

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

const (
	// Four direct readers can run without queueing for a connection.
	// Larger pools add page caches and slowed saves in mixed workloads.
	sqliteMaxOpenConns = 4
	sqliteBusyTimeout  = 0 // Go owns busy retries so request cancellation stays responsive.
)

type execContexter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func migrate(db *sql.DB) error {
	if err := createTables(db); err != nil {
		return err
	}
	if err := addColumn(db, "site_settings", "retention_days", retentionColumn); err != nil {
		return err
	}
	return addColumn(db, "results", "jitter_unavailable", jitterColumn)
}

// All identifiers and definitions come from the schema constants below.
func addColumn(db *sql.DB, table, column, definition string) error {
	ctx := context.Background()
	return retryBusy(ctx, time.Now().Add(busyRetryBudget), func() error {
		var exists bool
		const probe = `SELECT EXISTS(SELECT 1 FROM pragma_table_info(?) WHERE name = ?)`
		if err := db.QueryRowContext(ctx, probe, table, column).Scan(&exists); err != nil || exists {
			return err
		}
		_, err := db.ExecContext(ctx, `ALTER TABLE `+table+` ADD COLUMN `+definition)
		// Another process may have added the same column after the probe.
		if err != nil && db.QueryRowContext(ctx, probe, table, column).Scan(&exists) == nil && exists {
			return nil
		}
		return err
	})
}

const jitterColumn = `jitter_unavailable INTEGER CHECK(jitter_unavailable IN (0,1))`
const retentionColumn = `retention_days INTEGER CHECK(retention_days > 0)`

func createTables(execer execContexter) error {
	ctx := context.Background()
	_, err := execWithBusyRetry(ctx, execer, `CREATE TABLE IF NOT EXISTS results (
		id TEXT PRIMARY KEY,
		download_mbps REAL NOT NULL,
		upload_mbps REAL NOT NULL,
		latency_ms REAL NOT NULL,
		jitter_ms REAL NOT NULL,
		`+jitterColumn+`,
		loaded_latency_ms REAL NOT NULL DEFAULT 0,
		bufferbloat_grade TEXT NOT NULL DEFAULT '',
		ipv4 TEXT NOT NULL DEFAULT '',
		ipv6 TEXT NOT NULL DEFAULT '',
		server_name TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`)
	if err != nil {
		return err
	}
	// Match the complete trim order, including ties. The leading column
	// still supports expiry. Build the replacement first so an interrupted
	// upgrade can safely resume with the old index intact.
	_, err = execWithBusyRetry(
		ctx,
		execer,
		`CREATE INDEX IF NOT EXISTS idx_results_retention ON results(created_at, id)`,
	)
	if err != nil {
		return err
	}
	if _, err = execWithBusyRetry(ctx, execer, `DROP INDEX IF EXISTS idx_results_created_at`); err != nil {
		return err
	}
	_, err = execWithBusyRetry(ctx, execer, `CREATE TABLE IF NOT EXISTS site_theme (
		id INTEGER PRIMARY KEY CHECK(id = 1),
		name TEXT NOT NULL,
		primary_dark TEXT NOT NULL, primary_light TEXT NOT NULL,
		secondary_dark TEXT NOT NULL, secondary_light TEXT NOT NULL
	)`)
	if err != nil {
		return err
	}
	// Keep each image and its padding together so a small resize can
	// leave the other image on the same overflow pages. Reserve space
	// only next to a large sibling. Padding of 65–8064 bytes keeps its
	// SQLite record header entry at two bytes throughout an 8000-byte band.
	// Generated columns leave reads and writes compatible with older tables.
	_, err = execWithBusyRetry(ctx, execer, `CREATE TABLE IF NOT EXISTS site_logo (
		id INTEGER PRIMARY KEY CHECK(id = 1),
		mode TEXT NOT NULL,
		light BLOB,
		light_pad BLOB AS (CASE WHEN mode = 'pair' AND length(dark) >= 16000
			THEN zeroblob(8064 - length(light) % 8000) END) STORED,
		dark BLOB,
		dark_pad BLOB AS (CASE WHEN mode = 'pair' AND length(light) >= 16000
			THEN zeroblob(8064 - length(dark) % 8000) END) STORED
	)`)
	if err != nil {
		return err
	}
	_, err = execWithBusyRetry(ctx, execer, `CREATE TABLE IF NOT EXISTS site_settings (
		id INTEGER PRIMARY KEY CHECK(id = 1),
		server_name TEXT, privacy_url TEXT, impressum_url TEXT,
		duration_seconds INTEGER, transfers INTEGER, transfers_per_ip INTEGER,
		rate_per_ip INTEGER, global_rate INTEGER, max_results INTEGER CHECK(max_results > 0),
		`+retentionColumn+`
	)`)
	return err
}

func configureSQLitePool(db *sql.DB, dbPath string) error {
	ctx := context.Background()
	plainFile := dbPath != "" && dbPath != ":memory:" &&
		!strings.HasPrefix(dbPath, "file:") && !strings.Contains(dbPath, "?")
	conns := make([]*sql.Conn, 0, sqliteMaxOpenConns)
	defer func() {
		for _, conn := range conns {
			if conn != nil {
				_ = conn.Close()
			}
		}
	}()
	for i := range sqliteMaxOpenConns {
		conn, err := db.Conn(ctx)
		if err != nil {
			return fmt.Errorf("open sqlite connection %d: %w", i+1, err)
		}
		conns = append(conns, conn)
		// Each small insert writes full pages to the WAL. Set the size
		// before the first connection enables WAL. SQLite keeps the page
		// size of existing files. Leave URI and driver options alone.
		if i == 0 && plainFile {
			if _, err := execWithBusyRetry(ctx, conn, "PRAGMA page_size=2048"); err != nil {
				return fmt.Errorf("set sqlite page size: %w", err)
			}
		}
		if err := configureSQLitePragmas(ctx, conn); err != nil {
			return err
		}
	}
	return nil
}

func configureSQLitePragmas(ctx context.Context, execer execContexter) error {
	if _, err := execer.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout=%d", sqliteBusyTimeout)); err != nil {
		return fmt.Errorf("set busy_timeout: %w", err)
	}
	if _, err := execWithBusyRetry(ctx, execer, "PRAGMA journal_mode=WAL"); err != nil {
		return fmt.Errorf("set WAL mode: %w", err)
	}
	if _, err := execWithBusyRetry(ctx, execer, "PRAGMA synchronous=NORMAL"); err != nil {
		return fmt.Errorf("set synchronous mode: %w", err)
	}
	return nil
}
