package rss

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestResolveMapSiteValidatesDirectory(t *testing.T) {
	for _, dir := range []string{
		"", " ", "a.b", "a/b", "..", "-", "_", "a\nb", "a b",
		strings.Repeat("a", 191), // over the 190 rune cap
		"a%2fb", "a%2eb",
	} {
		if _, err := ResolveMapSite(dir, nil, nil); !errors.Is(err, ErrNotFound) {
			t.Errorf("ResolveMapSite(%q) error = %v, want ErrNotFound", dir, err)
		}
	}

	// Boundary: exactly 190 [A-Za-z0-9_-] runes is valid.
	long := strings.Repeat("a", 190)
	if _, err := ResolveMapSite(long, nil, []SiteRow{{ID: 1, MapDir: long}}); err != nil {
		t.Errorf("ResolveMapSite(%d runes) error = %v, want nil", len(long), err)
	}
}

func TestResolveMapSiteSingleMatch(t *testing.T) {
	id, err := ResolveMapSite("shared", nil, []SiteRow{{ID: 7, MapDir: "shared"}})
	if err != nil {
		t.Fatalf("ResolveMapSite error = %v", err)
	}
	if id != 7 {
		t.Fatalf("id = %d, want 7", id)
	}
}

func TestResolveMapSiteNoMatch(t *testing.T) {
	if _, err := ResolveMapSite("missing", nil, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ResolveMapSite(missing) error = %v, want ErrNotFound", err)
	}
}

func TestResolveMapSiteCaseSensitiveExactRecheck(t *testing.T) {
	// The storage-level query is case-insensitive (MySQL ci collation), so a
	// request for "Shared" returns the "shared" row; the strict byte re-check
	// then drops it, producing a 404 — v11 `(string)$row['map_dir'] === $mapDir`.
	rows := []SiteRow{{ID: 1, MapDir: "shared"}}
	if _, err := ResolveMapSite("Shared", nil, rows); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ResolveMapSite(Shared) error = %v, want ErrNotFound", err)
	}
	if id, err := ResolveMapSite("shared", nil, rows); err != nil || id != 1 {
		t.Fatalf("ResolveMapSite(shared) = %d, %v; want 1, nil", id, err)
	}
}

func TestResolveMapSiteAmbiguousWithoutCurrentSite(t *testing.T) {
	rows := []SiteRow{{ID: 1, MapDir: "shared"}, {ID: 2, MapDir: "shared"}}
	if _, err := ResolveMapSite("shared", nil, rows); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ambiguous without current site: error = %v, want ErrNotFound", err)
	}
}

func TestResolveMapSiteAmbiguousDisambiguatedByCurrentSite(t *testing.T) {
	rows := []SiteRow{{ID: 1, MapDir: "shared"}, {ID: 2, MapDir: "shared"}}

	first := int32(1)
	if id, err := ResolveMapSite("shared", &first, rows); err != nil || id != 1 {
		t.Fatalf("current=1: = %d, %v; want 1, nil", id, err)
	}
	second := int32(2)
	if id, err := ResolveMapSite("shared", &second, rows); err != nil || id != 2 {
		t.Fatalf("current=2: = %d, %v; want 2, nil", id, err)
	}
}

func TestResolveMapSiteCurrentSiteNotMatchedFallsThroughToUnique(t *testing.T) {
	// A trusted current site that does not match the directory is ignored: the
	// unique matched site still wins (v11 only short-circuits when the current
	// id is *among* the matched ids).
	rows := []SiteRow{{ID: 1, MapDir: "a"}}
	other := int32(99)
	if id, err := ResolveMapSite("a", &other, rows); err != nil || id != 1 {
		t.Fatalf("current=99: = %d, %v; want 1, nil", id, err)
	}
}

func TestServiceResolveSiteViaMemoryStore(t *testing.T) {
	svc := New(NewMemoryStore(
		SiteRow{ID: 1, MapDir: "shared"},
		SiteRow{ID: 2, MapDir: "shared"},
		SiteRow{ID: 3, MapDir: "unique"},
	))
	ctx := context.Background()

	// Unique directory resolves without a site context.
	if id, err := svc.ResolveSite(ctx, "unique", nil); err != nil || id != 3 {
		t.Fatalf("ResolveSite(unique) = %d, %v; want 3, nil", id, err)
	}

	// Ambiguous directory needs the trusted current site.
	if _, err := svc.ResolveSite(ctx, "shared", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ResolveSite(shared, nil) error = %v, want ErrNotFound", err)
	}
	second := int32(2)
	if id, err := svc.ResolveSite(ctx, "shared", &second); err != nil || id != 2 {
		t.Fatalf("ResolveSite(shared, current=2) = %d, %v; want 2, nil", id, err)
	}

	// The store matches case-insensitively but the strict re-check rejects.
	if _, err := svc.ResolveSite(ctx, "Shared", &second); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ResolveSite(Shared) error = %v, want ErrNotFound", err)
	}

	// Malformed directory is rejected before touching the store.
	if _, err := svc.ResolveSite(ctx, "", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ResolveSite(\"\") error = %v, want ErrNotFound", err)
	}
}

// failingSiteStore returns a fixed error, simulating a storage failure
// (e.g. DB unreachable) for the error-propagation contract.
type failingSiteStore struct {
	err error
}

func (f failingSiteStore) FindByMapDir(context.Context, string) ([]SiteRow, error) {
	return nil, f.err
}

func TestServiceResolveSitePropagatesStoreError(t *testing.T) {
	boom := errors.New("store unavailable")
	svc := New(failingSiteStore{err: boom})
	if _, err := svc.ResolveSite(context.Background(), "a", nil); !errors.Is(err, boom) {
		t.Fatalf("ResolveSite error = %v, want %v", err, boom)
	}
}

// spySiteStore records whether the persistence boundary was consulted.
type spySiteStore struct {
	calls int
	err   error
}

func (s *spySiteStore) FindByMapDir(context.Context, string) ([]SiteRow, error) {
	s.calls++
	return nil, s.err
}

// TestServiceResolveSiteRejectsMalformedBeforeStore mirrors v11
// RssFeedService::mappedSite(): the directory syntax is checked before any
// database query, so a malformed :map segment is a 404 even when storage is
// unavailable and never reaches SQL.
func TestServiceResolveSiteRejectsMalformedBeforeStore(t *testing.T) {
	store := &spySiteStore{err: errors.New("must not query")}
	svc := New(store)
	for _, dir := range []string{"", "a/b", "..", "a.b", strings.Repeat("a", 191), "a\n"} {
		if _, err := svc.ResolveSite(context.Background(), dir, nil); !errors.Is(err, ErrNotFound) {
			t.Errorf("ResolveSite(%q) error = %v, want ErrNotFound", dir, err)
		}
	}
	if store.calls != 0 {
		t.Fatalf("FindByMapDir called %d times for malformed directories, want 0", store.calls)
	}
}
