package results

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/saveenergy/openbyte/internal/config"

	_ "modernc.org/sqlite" // Registers sqlite driver used by sql.Open("sqlite", ...).
)

var ErrStoreRetryable = errors.New("results store retryable")

type Result struct {
	ID                string    `json:"id"`
	DownloadMbps      float64   `json:"download_mbps"`
	UploadMbps        float64   `json:"upload_mbps"`
	LatencyMs         float64   `json:"latency_ms"`
	JitterMs          float64   `json:"jitter_ms"`
	LoadedLatencyMs   float64   `json:"loaded_latency_ms"`
	JitterUnavailable bool      `json:"jitter_unavailable,omitempty"`
	BufferbloatGrade  string    `json:"bufferbloat_grade"`
	IPv4              string    `json:"ipv4"`
	IPv6              string    `json:"ipv6"`
	ServerName        string    `json:"server_name"`
	CreatedAt         time.Time `json:"created_at"`
}

type Store struct {
	db            *sql.DB
	insert        *sql.Stmt
	insertMetrics *sql.Stmt
	lookup        *sql.Stmt
	separateText  bool
	putTheme      *sql.Stmt
	putLogo       *sql.Stmt
	writeSlot     chan struct{}
	inserts       chan resultInsert
	lookups       chan resultLookup
	activeInserts atomic.Int64
	insertBusy    atomic.Pointer[insertConflict]
	maxResults    int
	retentionDays int
	stopCh        chan struct{}
	wg            sync.WaitGroup
	closeOnce     sync.Once
}

func New(dbPath string, maxResults int) (*Store, error) {
	return NewWithRetention(dbPath, maxResults, config.DefaultResultRetentionDays)
}

// NewWithRetention opens a store with deployment defaults. Startup cleanup
// applies any saved overrides before the first request can arrive.
func NewWithRetention(dbPath string, maxResults, retentionDays int) (*Store, error) {
	if retentionDays < 1 || retentionDays > config.MaxResultRetentionDays {
		return nil, errors.New("invalid result retention period")
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	db.SetMaxOpenConns(sqliteMaxOpenConns)
	db.SetMaxIdleConns(sqliteMaxOpenConns)

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	if err := configureSQLitePool(db, dbPath); err != nil {
		db.Close()
		return nil, err
	}

	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}

	// Database-level statements can run concurrently. database/sql prepares
	// each one on additional pooled connections as needed.
	insert, err := prepareWithBusyRetry(db, insertResultSQL)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("prepare result insert: %w", err)
	}
	// octet_length measures bytes in the database encoding, but the
	// driver returns UTF-8. Also keep typed columns for DSN options such
	// as _texttotime, which can interpret untyped strings as dates.
	var encoding string
	separateText := strings.Contains(dbPath, "?") ||
		db.QueryRow("PRAGMA encoding").Scan(&encoding) != nil || encoding != "UTF-8"
	query := lookupResultSQL
	if separateText {
		query = lookupSeparateSQL
	}
	lookup, err := prepareWithBusyRetry(db, query)
	if err != nil {
		insert.Close()
		db.Close()
		return nil, fmt.Errorf("prepare result lookup: %w", err)
	}

	s := &Store{
		db:            db,
		insert:        insert,
		lookup:        lookup,
		separateText:  separateText,
		writeSlot:     make(chan struct{}, 1),
		inserts:       make(chan resultInsert),
		lookups:       make(chan resultLookup),
		maxResults:    maxResults,
		retentionDays: retentionDays,
		stopCh:        make(chan struct{}),
	}

	s.cleanup()

	s.wg.Go(s.insertLoop)
	// Allow a second stream to read while one query stalls, without
	// occupying the entire pool with HTTP/2 lookups.
	for range 2 {
		s.wg.Go(s.lookupLoop)
	}
	s.wg.Add(1)
	go s.cleanupLoop()

	return s, nil
}

func (s *Store) Close() {
	s.closeOnce.Do(func() {
		close(s.stopCh)
		// Closing the pool wakes workers waiting for a connection.
		// Waiting for them or their statements first can deadlock.
		if err := s.db.Close(); err != nil {
			slog.Warn("results store: close failed", "error", err)
		}
		s.wg.Wait()
		s.insert.Close()
		s.lookup.Close()
	})
}
