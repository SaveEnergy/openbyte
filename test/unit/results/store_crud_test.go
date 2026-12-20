package results_test

import (
	"context"
	"strings"
	"testing"

	"github.com/saveenergy/openbyte/internal/results"
)

func TestStoreSaveAndGet(t *testing.T) {
	store := tempStore(t, 100)

	r := results.Result{
		DownloadMbps:     123.4,
		UploadMbps:       56.7,
		LatencyMs:        12.3,
		JitterMs:         1.5,
		LoadedLatencyMs:  25.0,
		BufferbloatGrade: "A",
		IPv4:             "1.2.3.4",
		IPv6:             "::1",
		ServerName:       "Test Server",
	}

	id, err := store.Save(context.Background(), r)
	if err != nil {
		t.Fatalf(storeSaveFmt, err)
	}
	if len(id) != 8 {
		t.Fatalf(storeExpectedIDLenFmt, id)
	}

	got, err := store.Get(context.Background(), id)
	if err != nil {
		t.Fatalf(storeGetFmt, err)
	}
	if got == nil {
		t.Fatal(storeGetReturnedNilMsg)
	}
	if got.DownloadMbps != 123.4 {
		t.Errorf(storeDownloadMbpsFmt, got.DownloadMbps)
	}
	if got.UploadMbps != 56.7 {
		t.Errorf(storeUploadMbpsFmt, got.UploadMbps)
	}
	if got.IPv4 != "1.2.3.4" {
		t.Errorf(storeIPv4Fmt, got.IPv4)
	}
	if got.BufferbloatGrade != "A" {
		t.Errorf(storeBufferbloatFmt, got.BufferbloatGrade)
	}
}

func TestStoreGetNotFound(t *testing.T) {
	store := tempStore(t, 100)

	got, err := store.Get(context.Background(), "abcd1234")
	if err != nil {
		t.Fatalf(storeGetFmt, err)
	}
	if got != nil {
		t.Fatalf("expected nil for missing ID, got %+v", got)
	}
}

func TestStoreConcurrentResultBindings(t *testing.T) {
	store := tempStore(t, 100)
	for i := 1; i <= 8; i++ {
		t.Run("reader", func(t *testing.T) {
			t.Parallel()
			want := results.Result{DownloadMbps: float64(i), ServerName: t.Name()}
			id, err := store.Save(t.Context(), want)
			if err != nil {
				t.Fatal(err)
			}
			// A miss must release its bindings before another ID uses the statement.
			for range 8 {
				if got, err := store.Get(t.Context(), "missing"); err != nil || got != nil {
					t.Fatalf("unexpected result for missing ID: %+v, %v", got, err)
				}
				got, err := store.Get(t.Context(), id)
				if err != nil || got == nil || got.ID != id || got.ServerName != want.ServerName || got.DownloadMbps != want.DownloadMbps {
					t.Fatalf("result for %s: %+v, %v", id, got, err)
				}
			}
		})
	}
}

func TestStoreCloseIdempotent(t *testing.T) {
	store := tempStore(t, 100)

	store.Close()
	store.Close()
}

func TestGenerateIDUsesValidCharset(t *testing.T) {
	store := tempStore(t, 10000)

	const samples = 2000
	const idCharset = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	seen := make(map[rune]struct{})

	for range samples {
		id, err := store.Save(context.Background(), results.Result{
			DownloadMbps: 1, UploadMbps: 1, LatencyMs: 1, JitterMs: 1,
		})
		if err != nil {
			t.Fatalf(storeSaveResultFmt, err)
		}
		for _, ch := range id {
			if !strings.ContainsRune(idCharset, ch) {
				t.Fatalf("id has invalid char %q in %q", ch, id)
			}
			seen[ch] = struct{}{}
		}
	}

	if len(seen) != len(idCharset) {
		t.Fatalf("seen charset size = %d, want %d", len(seen), len(idCharset))
	}
}
