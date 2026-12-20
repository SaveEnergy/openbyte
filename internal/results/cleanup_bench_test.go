package results

import (
	"path/filepath"
	"testing"
)

// Exercise the startup/hourly retention pass on a full store with no new
// shares since the last pass. Setup and initial seeding are outside the timer.
func BenchmarkStoreCleanupAtCapacity(b *testing.B) {
	const capacity = 10_000
	s, err := New(filepath.Join(b.TempDir(), "cleanup.db"), capacity)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(s.Close)
	_, err = s.db.Exec(`WITH RECURSIVE seq(n) AS (
		VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n < ?
	)
	INSERT INTO results (id, download_mbps, upload_mbps, latency_ms, jitter_ms, created_at)
	SELECT printf('%08d', n), 100, 20, 10, 0.5, datetime('now', '-' || n || ' seconds') FROM seq`, capacity)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		s.cleanup()
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM results").Scan(&count); err != nil || count != capacity {
		b.Fatalf("retained %d of %d results: %v", count, capacity, err)
	}
}
