package results_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/saveenergy/openbyte/internal/results"
)

func TestStoreSaveAndGet(t *testing.T) {
	store := tempStore(t, 100)

	metrics := results.Result{
		DownloadMbps:    123.4,
		UploadMbps:      56.7,
		LatencyMs:       12.345678901234567,
		JitterMs:        0.000000000123456789,
		LoadedLatencyMs: 25.0,
	}
	full := metrics
	full.BufferbloatGrade = "A"
	full.IPv4 = "1.2.3.4"
	full.IPv6 = "::1"
	full.ServerName = "Test Server"

	// Either statement must preserve all measurements. Any single text
	// field must select the full insert, even between metrics-only saves.
	for _, r := range []results.Result{
		full, metrics, {BufferbloatGrade: "B"}, {IPv4: full.IPv4},
		{IPv6: full.IPv6}, {ServerName: full.ServerName}, metrics,
	} {
		checkSavedResult(t, store, r)
	}
}

func checkSavedResult(t *testing.T, store *results.Store, r results.Result) {
	t.Helper()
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
	if got.CreatedAt.IsZero() {
		t.Fatal("missing creation time")
	}
	r.ID, r.CreatedAt = id, got.CreatedAt
	if *got != r {
		t.Errorf("result changed on round trip: got %+v, want %+v", *got, r)
	}
}

func TestStoreGetPreservesTextBoundaries(t *testing.T) {
	store := tempStore(t, 100)
	for _, r := range []results.Result{
		{BufferbloatGrade: "A+", IPv4: "192.0.2.1", IPv6: "2001:db8::1", ServerName: "München, 東京"},
		{BufferbloatGrade: "\x00", IPv4: "a\x00b", IPv6: "\t\n", ServerName: "\x00North\x00"},
		{BufferbloatGrade: `","`, IPv4: `\u0000`, IPv6: `\`, ServerName: `["a","b","c","d"]`},
		{ServerName: "invalid \xff with a quote \""},
		{ServerName: "\x00\x01\x02\x03ABCDEFNorth"},
		{ServerName: "North\x00West"},
		{BufferbloatGrade: "å", IPv4: "München", IPv6: "東京", ServerName: "🛰"},
		{BufferbloatGrade: strings.Repeat("x", 128), IPv4: "after"},
		{IPv4: strings.Repeat("ü", 64), IPv6: "after"},
		{IPv6: strings.Repeat("ü", 63) + "x", ServerName: "\x00after"},
		{IPv6: strings.Repeat("x", 128), ServerName: "after"},
		{IPv4: strings.Repeat("x", 45), IPv6: strings.Repeat("y", 45), ServerName: strings.Repeat("ü", 100)},
	} {
		r.DownloadMbps = 12.345678901234567
		checkSavedResult(t, store, r)
	}
}

func TestStoreGetPreservesCreationTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "timestamps.db")
	store, err := results.New(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	row := results.Result{DownloadMbps: 12.345678901234567, BufferbloatGrade: "A+", ServerName: "München"}
	row.ID, err = store.Save(t.Context(), row)
	if err != nil {
		t.Fatal(err)
	}

	// Compare against the driver's typed column, including legacy values.
	for _, raw := range []any{
		time.Date(2024, 2, 29, 23, 59, 59, 123456789, time.UTC),
		"2024-02-29 23:59:59 +0000 UTC", "2024-02-29 23:59:59.01 +0000 UTC",
		"2024-02-29 23:59:59", "2024-02-29T23:59:59.001-03:30",
		"2024-02-29 23:59:59.01+05:30", "2024-02-29 23:59:59 +0100 CET",
		"2024-02-30 23:59:59 +0000 UTC", []byte("2024-02-29 23:59:59"),
	} {
		if _, err := db.Exec("UPDATE results SET created_at = ? WHERE id = ?", raw, row.ID); err != nil {
			t.Fatal(err)
		}
		scanErr := db.QueryRow("SELECT created_at FROM results WHERE id = ?", row.ID).Scan(&row.CreatedAt)
		got, err := store.Get(t.Context(), row.ID)
		if scanErr != nil {
			if err == nil || got != nil {
				t.Fatalf("accepted invalid timestamp %q", raw)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, &row) {
			t.Fatalf("timestamp %q: got %+v, error %v, want %+v", raw, got, err, row)
		}
	}
}

func TestStoreGetExistingUTF16Database(t *testing.T) {
	path := filepath.Join(t.TempDir(), "utf16.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	// SQLite fixes the encoding when the first table is created.
	_, err = db.Exec(`PRAGMA encoding='UTF-16le'; CREATE TABLE existing (value TEXT)`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	store, err := results.New(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	checkSavedResult(t, store, results.Result{BufferbloatGrade: "A", IPv4: "192.0.2.1", IPv6: "::1", ServerName: "München / 東京"})
}

func TestStoreGetPreservesDateLikeText(t *testing.T) {
	for _, options := range []string{"", "?_texttotime=1"} {
		store, err := results.New(filepath.Join(t.TempDir(), "test.db")+options, 10)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(store.Close)
		want := results.Result{ServerName: "2026-02-01 12:34:56", IPv4: "192.0.2.1", IPv6: "2001:db8::1"}
		id, err := store.Save(t.Context(), want)
		if err != nil {
			t.Fatal(err)
		}
		got, err := store.Get(t.Context(), id)
		if err != nil || got == nil || got.ServerName != want.ServerName || got.CreatedAt.IsZero() {
			t.Fatalf("options %q: got %+v, error %v", options, got, err)
		}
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
			for j := range 8 {
				get := store.Get
				if (i+j)%2 == 0 {
					get = store.GetQueued
				}
				if got, err := get(t.Context(), "missing"); err != nil || got != nil {
					t.Fatalf("unexpected result for missing ID: %+v, %v", got, err)
				}
				got, err := get(t.Context(), id)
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
