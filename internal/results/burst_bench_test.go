package results

import (
	"path/filepath"
	"testing"
)

// One operation ends when all eight clients get their share IDs. A steady
// RunParallel loop would hide slow retries behind the other clients' saves.
func BenchmarkStoreSaveBurst(b *testing.B) {
	s, err := New(filepath.Join(b.TempDir(), "burst.db"), 100_000)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(s.Close)
	ctx := b.Context()
	result := Result{DownloadMbps: 100, UploadMbps: 20, LatencyMs: 10, JitterMs: 0.5}
	const clients = 8
	done := make(chan error, clients)
	b.ReportAllocs()
	for b.Loop() {
		start := make(chan struct{})
		for range clients {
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
