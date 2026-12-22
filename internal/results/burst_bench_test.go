package results

import (
	"path/filepath"
	"testing"
)

// One operation ends when all eight clients get their share IDs. A steady
// RunParallel loop would hide slow retries behind the other clients' saves.
func BenchmarkStoreSaveBurst(b *testing.B) {
	benchmarkStoreSaveBurst(b, 1)
}

// Independent stores have separate write queues and can contend for the
// SQLite writer lock even when each queue is working as intended.
func BenchmarkStoreSaveCompetingWriters(b *testing.B) {
	benchmarkStoreSaveBurst(b, 4)
}

func benchmarkStoreSaveBurst(b *testing.B, writers int) {
	path := filepath.Join(b.TempDir(), "burst.db")
	stores := make([]*Store, writers)
	for i := range stores {
		s, err := New(path, 100_000)
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(s.Close)
		stores[i] = s
	}
	ctx := b.Context()
	result := Result{DownloadMbps: 100, UploadMbps: 20, LatencyMs: 10, JitterMs: 0.5}
	const clients = 8
	done := make(chan error, clients)
	b.ReportAllocs()
	for b.Loop() {
		start := make(chan struct{})
		for i := range clients {
			s := stores[i%writers]
			go func() {
				<-start
				_, err := s.Save(ctx, result)
				done <- err
			}()
		}
		close(start)
		for range clients {
			if err := <-done; err != nil {
				b.Fatal(err)
			}
		}
	}
}
