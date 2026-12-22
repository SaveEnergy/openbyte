package results

import (
	"io"
	"log"
	"path/filepath"
	"testing"
)

// Exercise the startup/hourly retention pass on a full store with no new
// shares since the last pass. Setup and initial seeding are outside the timer.
func BenchmarkStoreCleanupAtCapacity(b *testing.B) {
	benchmarkStoreCleanup(b, 10_000, false)
}

func BenchmarkStoreCleanupLargeAtCapacity(b *testing.B) {
	benchmarkStoreCleanup(b, 100_000, false)
}

func BenchmarkStoreCleanupOverCapacity(b *testing.B) {
	benchmarkStoreCleanup(b, 10_000, true)
}

func benchmarkStoreCleanup(b *testing.B, capacity int, overCapacity bool) {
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
	if overCapacity {
		// Avoid printing one successful trim per iteration.
		output := log.Writer()
		log.SetOutput(io.Discard)
		b.Cleanup(func() { log.SetOutput(output) })
	}
	b.ReportAllocs()
	for b.Loop() {
		if overCapacity {
			// Restore the same 2,000 older rows outside the timed cleanup.
			b.StopTimer()
			_, err := s.db.Exec(`INSERT INTO results
				(id, download_mbps, upload_mbps, latency_ms, jitter_ms, created_at)
				SELECT 'x' || substr(id, 2), 100, 20, 10, 0.5, datetime(created_at, '-1 day')
				FROM results WHERE id <= '00002000'`)
			if err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
		}
		s.cleanup()
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM results").Scan(&count); err != nil || count != capacity {
		b.Fatalf("retained %d of %d results: %v", count, capacity, err)
	}
}
