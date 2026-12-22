package results

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
)

// Open test store without long-lived cleanup noise for microbenches.
func benchOpenStore(b *testing.B) *Store {
	b.Helper()
	s, err := New(":memory:", 100_000)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { s.Close() })
	return s
}

// Keep a large light image while alternating two different dark images.
// Only the storage layer is timed, so the blobs need no image encoding.
func BenchmarkStoreSaveTheme(b *testing.B) {
	for _, tc := range []struct {
		name string
		size int
	}{
		{"same-length", 1024},
		{"resized", 2048},
		{"cross-band", 16384},
	} {
		b.Run(tc.name, func(b *testing.B) {
			s, err := New(filepath.Join(b.TempDir(), "theme.db"), 10)
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(s.Close)
			theme := SavedTheme{
				Theme: Theme{Name: "classic"}, LogoMode: "pair",
				LogoLight: make([]byte, 1<<20), LogoDark: make([]byte, 1024),
			}
			next := make([]byte, tc.size)
			next[0] = 1
			if err := s.SaveTheme(b.Context(), &theme, true); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				theme.LogoDark, next = next, theme.LogoDark
				if err := s.SaveTheme(b.Context(), &theme, true); err != nil {
					b.Fatal(err)
				}
			}
			got, err := s.LoadTheme(b.Context())
			if err != nil || got == nil || !bytes.Equal(got.LogoLight, theme.LogoLight) || !bytes.Equal(got.LogoDark, theme.LogoDark) {
				b.Fatalf("saved logo pair mismatch: %v", err)
			}
		})
	}
}

// BenchmarkStoreSave is INSERT throughput on the results SQLite path (:memory:).
func BenchmarkStoreSave(b *testing.B) {
	s := benchOpenStore(b)
	ctx := context.Background()
	r := Result{
		DownloadMbps:     100,
		UploadMbps:       20,
		LatencyMs:        10,
		JitterMs:         0.5,
		LoadedLatencyMs:  12,
		BufferbloatGrade: "A",
		IPv4:             "192.0.2.1",
		ServerName:       "bench",
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := s.Save(ctx, r); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkStoreGetByID is repeated SELECT for a fixed row (Save once outside the timer).
func BenchmarkStoreGetByID(b *testing.B) {
	s := benchOpenStore(b)
	ctx := context.Background()
	id, err := s.Save(ctx, Result{
		DownloadMbps:     200,
		UploadMbps:       40,
		LatencyMs:        8,
		JitterMs:         0.2,
		LoadedLatencyMs:  9,
		BufferbloatGrade: "B",
		IPv4:             "192.0.2.2",
		ServerName:       "bench-get",
	})
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got, err := s.Get(ctx, id)
		if err != nil || got == nil {
			b.Fatalf("get: err=%v got=%v", err, got)
		}
	}
}

// Exercise the file-backed connection pool with different share IDs and
// cancellable request contexts, in addition to the single-row memory case.
func BenchmarkStoreGetParallel(b *testing.B) {
	s, err := New(filepath.Join(b.TempDir(), "results.db"), 10_000)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(s.Close)
	ctx := b.Context()
	var ids [256]string
	for i := range ids {
		ids[i], err = s.Save(ctx, Result{DownloadMbps: float64(i), ServerName: "bench"})
		if err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	waits := s.db.Stats().WaitCount
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			row, err := s.Get(ctx, ids[i])
			if err != nil || row == nil || row.DownloadMbps != float64(i) {
				b.Errorf("unexpected result for %q: %+v, %v", ids[i], row, err)
				return
			}
			i = (i + 1) % len(ids)
		}
	})
	b.StopTimer()
	b.ReportMetric(float64(s.db.Stats().WaitCount-waits)/float64(b.N), "waits/op")
}
