package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeGHCR struct {
	ownerType    string
	pages        [][]packageVersion
	manifests    map[string]manifestDoc
	manifestCode map[string]int
	expireOnce   atomic.Bool

	mu           sync.Mutex
	deletedIDs   []int64
	tokenFetches int
}

func (f *fakeGHCR) start(t *testing.T) (*httptest.Server, *httptest.Server) {
	t.Helper()
	if f.ownerType == "" {
		f.ownerType = "User"
	}

	var apiSrv *httptest.Server
	apiSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/users/") && !strings.Contains(r.URL.Path, "/packages/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"type": f.ownerType})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/versions"):
			pageNum := 1
			if p := r.URL.Query().Get("page"); p != "" {
				var err error
				pageNum, err = strconv.Atoi(p)
				if err != nil || pageNum < 1 {
					http.Error(w, "bad page", http.StatusBadRequest)
					return
				}
			}
			if pageNum > len(f.pages) {
				_ = json.NewEncoder(w).Encode([]packageVersion{})
				return
			}
			if pageNum < len(f.pages) {
				next := fmt.Sprintf("%s%s?per_page=100&state=active&page=%d", apiSrv.URL, r.URL.Path, pageNum+1)
				w.Header().Set("Link", fmt.Sprintf(`<%s>; rel="next"`, next))
			}
			_ = json.NewEncoder(w).Encode(f.pages[pageNum-1])
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/versions/"):
			parts := strings.Split(r.URL.Path, "/")
			id, err := strconv.ParseInt(parts[len(parts)-1], 10, 64)
			if err != nil {
				http.Error(w, "bad id", http.StatusBadRequest)
				return
			}
			f.mu.Lock()
			f.deletedIDs = append(f.deletedIDs, id)
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "not found: "+r.URL.Path, http.StatusNotFound)
		}
	}))
	t.Cleanup(apiSrv.Close)

	regSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			user, pass, ok := r.BasicAuth()
			if !ok || user == "" || pass != "test-token" {
				http.Error(w, "bad basic auth", http.StatusUnauthorized)
				return
			}
			f.mu.Lock()
			f.tokenFetches++
			tok := fmt.Sprintf("reg-token-%d", f.tokenFetches)
			f.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]string{"token": tok})
		case strings.HasPrefix(r.URL.Path, "/v2/"):
			if f.expireOnce.Swap(false) {
				http.Error(w, "expired", http.StatusUnauthorized)
				return
			}
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer reg-token-") {
				http.Error(w, "missing bearer", http.StatusUnauthorized)
				return
			}
			idx := strings.LastIndex(r.URL.Path, "/manifests/")
			if idx < 0 {
				http.Error(w, "bad manifest path", http.StatusBadRequest)
				return
			}
			digest := r.URL.Path[idx+len("/manifests/"):]
			if code, ok := f.manifestCode[digest]; ok {
				http.Error(w, "forced error", code)
				return
			}
			doc, ok := f.manifests[digest]
			if !ok {
				http.Error(w, "manifest unknown", http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(doc)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	t.Cleanup(regSrv.Close)

	return apiSrv, regSrv
}

func makeVersion(id int64, digest string, updated time.Time, tags ...string) packageVersion {
	if tags == nil {
		tags = []string{}
	}
	return packageVersion{
		ID:        id,
		Name:      digest,
		CreatedAt: updated,
		UpdatedAt: updated,
		Metadata: &versionMetadata{
			PackageType: "container",
			Container:   &containerMetadata{Tags: tags},
		},
	}
}

func shaTag(n int) string {
	return fmt.Sprintf("%040x", n)
}

func TestRunPreservesReleaseEdgeKeptSHAAndChildren(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	old := now.Add(-72 * time.Hour)
	young := now.Add(-2 * time.Hour)

	const (
		relIndex  = "sha256:rel-index"
		relAMD64  = "sha256:rel-amd64"
		relARM64  = "sha256:rel-arm64"
		relAtt1   = "sha256:rel-att-1"
		relAtt2   = "sha256:rel-att-2"
		edgeIndex = "sha256:edge-index"
		edgeAMD64 = "sha256:edge-amd64"
		sha1Index = "sha256:sha1-index"
		sha1AMD64 = "sha256:sha1-amd64"
		sha2Index = "sha256:sha2-index"
		sha2AMD64 = "sha256:sha2-amd64"
		sha3Index = "sha256:sha3-index"
		sha3AMD64 = "sha256:sha3-amd64"
		sharedCh  = "sha256:shared-child"
		youngOrph = "sha256:young-orphan"
		oldOrph   = "sha256:old-orphan"
	)

	fake := &fakeGHCR{
		pages: [][]packageVersion{
			{
				// Release index is much older than all SHA images and must still be kept.
				makeVersion(1, relIndex, old.Add(-60*24*time.Hour), "0.11.0", "0.11", "0", "latest"),
				makeVersion(2, relAMD64, old.Add(-60*24*time.Hour)),
				makeVersion(3, relARM64, old.Add(-60*24*time.Hour)),
				makeVersion(4, relAtt1, old.Add(-60*24*time.Hour)),
				makeVersion(5, relAtt2, old.Add(-60*24*time.Hour)),
				// Edge index carries both "edge" and commit SHA.
				makeVersion(6, edgeIndex, now.Add(-30*time.Hour), "edge", shaTag(100)),
				makeVersion(7, edgeAMD64, now.Add(-30*time.Hour)),
				// Custom non-SHA tag must also be preserved.
				makeVersion(8, "sha256:custom", old, "0.12.0-rc.1"),
			},
			{
				// Three SHA-only versions with keepSHA=1: keep sha1 (i=0, newest) and sha2 (i=1, young < 24h), delete sha3 (old).
				makeVersion(10, sha1Index, now.Add(-1*time.Hour), shaTag(1)),
				makeVersion(11, sha1AMD64, now.Add(-1*time.Hour)),
				makeVersion(12, sha2Index, young, shaTag(2)),
				makeVersion(13, sha2AMD64, young),
				makeVersion(14, sha3Index, old, shaTag(3)),
				makeVersion(15, sha3AMD64, old),
				// Shared child referenced by both kept release and deleted sha3 must be kept.
				makeVersion(16, sharedCh, old),
				// Young untagged orphan (in-flight build) must be kept; old orphan must be deleted.
				makeVersion(17, youngOrph, young),
				makeVersion(18, oldOrph, old),
			},
		},
		manifests: map[string]manifestDoc{
			relIndex: {
				MediaType: "application/vnd.oci.image.index.v1+json",
				Manifests: []manifestDescriptor{
					{Digest: relAMD64},
					{Digest: relARM64},
					{Digest: relAtt1},
					{Digest: relAtt2},
					{Digest: sharedCh},
				},
			},
			relAMD64:        {},
			relARM64:        {},
			relAtt1:         {},
			relAtt2:         {},
			sharedCh:        {},
			edgeIndex:       {Manifests: []manifestDescriptor{{Digest: edgeAMD64}}},
			edgeAMD64:       {},
			"sha256:custom": {},
			sha1Index:       {Manifests: []manifestDescriptor{{Digest: sha1AMD64}}},
			sha1AMD64:       {},
			sha2Index:       {Manifests: []manifestDescriptor{{Digest: sha2AMD64}}},
			sha2AMD64:       {},
			sha3Index:       {Manifests: []manifestDescriptor{{Digest: sha3AMD64}, {Digest: sharedCh}}},
			sha3AMD64:       {},
		},
	}
	fake.expireOnce.Store(true)

	apiSrv, regSrv := fake.start(t)
	var out bytes.Buffer
	err := run(context.Background(), config{
		owner:       "SaveEnergy",
		pkg:         "openbyte",
		token:       "test-token",
		apiURL:      apiSrv.URL,
		registryURL: regSrv.URL,
		keepSHA:     1,
		minAge:      24 * time.Hour,
		now:         func() time.Time { return now },
		out:         &out,
	})
	if err != nil {
		t.Fatalf("run() failed: %v\noutput:\n%s", err, out.String())
	}

	// Tagged parent sha3 (id=14) must be deleted before untagged orphans sha3AMD64 (15) and oldOrph (18).
	wantDeleted := []int64{14, 18, 15}
	if !slices.Equal(fake.deletedIDs, wantDeleted) {
		// Compare parent-first ordering and exact set.
		if len(fake.deletedIDs) != 3 || fake.deletedIDs[0] != 14 {
			t.Fatalf("deletedIDs = %v, want parent 14 first and set {14, 15, 18}", fake.deletedIDs)
		}
		got := slices.Clone(fake.deletedIDs)
		slices.Sort(got)
		if !slices.Equal(got, []int64{14, 15, 18}) {
			t.Fatalf("deletedIDs set = %v, want [14 15 18]", got)
		}
	}
	if fake.tokenFetches != 2 {
		t.Fatalf("tokenFetches = %d, want 2 (initial + 401 refresh)", fake.tokenFetches)
	}
}

func TestRunAbortsFailClosedOnManifestError(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	old := now.Add(-72 * time.Hour)

	fake := &fakeGHCR{
		pages: [][]packageVersion{
			{
				makeVersion(1, "sha256:rel", old, "0.11.0", "latest"),
				makeVersion(2, "sha256:sha1", old, shaTag(1)),
				makeVersion(3, "sha256:sha2", old.Add(-time.Hour), shaTag(2)),
				makeVersion(4, "sha256:orphan", old),
			},
		},
		manifests: map[string]manifestDoc{
			"sha256:sha1": {},
		},
		manifestCode: map[string]int{
			"sha256:rel": http.StatusInternalServerError,
		},
	}
	apiSrv, regSrv := fake.start(t)

	err := run(context.Background(), config{
		owner:       "SaveEnergy",
		pkg:         "openbyte",
		token:       "test-token",
		apiURL:      apiSrv.URL,
		registryURL: regSrv.URL,
		keepSHA:     1,
		minAge:      24 * time.Hour,
		now:         func() time.Time { return now },
	})
	if err == nil {
		t.Fatal("expected error when kept manifest fetch fails, got nil")
	}
	if len(fake.deletedIDs) != 0 {
		t.Fatalf("deletedIDs = %v, want none on manifest error", fake.deletedIDs)
	}
}

func TestRunDryRunDeletesNothing(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	old := now.Add(-72 * time.Hour)

	fake := &fakeGHCR{
		ownerType: "Organization",
		pages: [][]packageVersion{
			{
				makeVersion(1, "sha256:sha1", old, shaTag(1)),
				makeVersion(2, "sha256:sha2", old.Add(-time.Hour), shaTag(2)),
				makeVersion(3, "sha256:orphan", old),
			},
		},
		manifests: map[string]manifestDoc{
			"sha256:sha1": {},
		},
	}
	apiSrv, regSrv := fake.start(t)

	var out bytes.Buffer
	err := run(context.Background(), config{
		owner:       "ExampleOrg",
		pkg:         "openbyte",
		token:       "test-token",
		apiURL:      apiSrv.URL,
		registryURL: regSrv.URL,
		keepSHA:     1,
		minAge:      24 * time.Hour,
		dryRun:      true,
		now:         func() time.Time { return now },
		out:         &out,
	})
	if err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if len(fake.deletedIDs) != 0 {
		t.Fatalf("dry-run deleted %v, want none", fake.deletedIDs)
	}
	if !strings.Contains(out.String(), "dry-run delete id=2") || !strings.Contains(out.String(), "dry-run delete id=3") {
		t.Fatalf("dry-run output missing planned deletions:\n%s", out.String())
	}
}

func TestParseNextLinkRejectsCrossOrigin(t *testing.T) {
	base, err := newGHCRClient(config{
		owner:       "SaveEnergy",
		pkg:         "openbyte",
		token:       "test-token",
		apiURL:      "https://api.github.com",
		registryURL: "https://ghcr.io",
		keepSHA:     1,
	})
	if err != nil {
		t.Fatalf("newGHCRClient: %v", err)
	}
	if _, err := parseNextLink(`<https://evil.example/versions?page=2>; rel="next"`, base.apiBase); err == nil {
		t.Fatal("expected error for cross-origin next link")
	}
	got, err := parseNextLink(`<https://api.github.com/users/SaveEnergy/packages/container/openbyte/versions?page=2>; rel="next"`, base.apiBase)
	if err != nil || !strings.HasSuffix(got, "page=2") {
		t.Fatalf("got=(%q, %v), want page=2 URL", got, err)
	}
}

func TestRunAbortsOnMissingContainerMetadata(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	old := now.Add(-72 * time.Hour)

	fake := &fakeGHCR{
		pages: [][]packageVersion{
			{
				{ID: 1, Name: "sha256:bad", CreatedAt: old, UpdatedAt: old},
			},
		},
	}
	apiSrv, regSrv := fake.start(t)

	err := run(context.Background(), config{
		owner:       "SaveEnergy",
		pkg:         "openbyte",
		token:       "test-token",
		apiURL:      apiSrv.URL,
		registryURL: regSrv.URL,
		keepSHA:     1,
		minAge:      24 * time.Hour,
		now:         func() time.Time { return now },
	})
	if err == nil {
		t.Fatal("expected error for missing container metadata, got nil")
	}
	if len(fake.deletedIDs) != 0 {
		t.Fatalf("deletedIDs = %v, want none", fake.deletedIDs)
	}
}

func TestIsCommitSHATag(t *testing.T) {
	cases := []struct {
		tag  string
		want bool
	}{
		{shaTag(42), true},
		{"466edfd43cdcf7c091bb538b583bec2729596046", true},
		{"0.11.0", false},
		{"0.11", false},
		{"0", false},
		{"latest", false},
		{"edge", false},
		{"466EDFD43CDCF7C091BB538B583BEC2729596046", false},  // uppercase not pushed by ci.yml
		{"466edfd43cdcf7c091bb538b583bec272959604", false},   // 39 chars
		{"466edfd43cdcf7c091bb538b583bec27295960460", false}, // 41 chars
	}
	for _, tc := range cases {
		if got := isCommitSHATag(tc.tag); got != tc.want {
			t.Errorf("isCommitSHATag(%q) = %v, want %v", tc.tag, got, tc.want)
		}
	}
}
