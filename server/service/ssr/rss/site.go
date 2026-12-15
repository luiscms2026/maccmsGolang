package rss

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
)

// ErrNotFound mirrors v11's 404 for every rejected RSS request in this slice:
// a malformed :map directory, zero matches, an ambiguous (multi-site) match
// without a trusted current site, or a request whose current site is not among
// the matched set.
var ErrNotFound = errors.New("rss: not_found")

// mapDirRe mirrors v11 RssFeedService::mappedSite()
// `~^[A-Za-z0-9_-]{1,190}$~D`. The D modifier makes `$` match only at the very
// end of text, which Go's default `$` already does.
var mapDirRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,190}$`)

// SiteRow is the minimal site row the :map resolver needs: the site id and its
// map_dir column value.
type SiteRow struct {
	ID     int32
	MapDir string
}

// SiteStore is the persistence boundary for :map resolution. A GORM adapter
// implements it in production by querying enabled sites whose map_dir matches
// mapDir under the storage engine's collation; the service then re-checks the
// exact (case-sensitive, byte-equal) value, mirroring v11's
// `Db::name('site')->where('map_dir', $mapDir)` query plus the PHP
// `(string)$row['map_dir'] === $mapDir` double check.
type SiteStore interface {
	// FindByMapDir returns enabled sites whose map_dir matches mapDir under the
	// storage engine's collation (the adapter owns collation equivalence; the
	// service owns the strict re-check).
	FindByMapDir(ctx context.Context, mapDir string) ([]SiteRow, error)
}

// ResolveMapSite resolves a :map directory to a single site id, mirroring
// v11 RssFeedService::mappedSite(). It is pure over the supplied rows so it is
// testable without any storage:
//
//  1. mapDir must match ^[A-Za-z0-9_-]{1,190}$ — otherwise ErrNotFound.
//  2. Only rows whose MapDir equals mapDir byte-for-byte count (the strict
//     re-check after the storage-level, possibly case-insensitive, query).
//  3. If currentSiteID is set and appears among the matched ids, it wins even
//     when several sites share the directory — the request's own site (from
//     the trusted domain binding) is authoritative.
//  4. Otherwise exactly one site must match; zero or more than one → ErrNotFound.
func ResolveMapSite(mapDir string, currentSiteID *int32, rows []SiteRow) (int32, error) {
	if !mapDirRe.MatchString(mapDir) {
		return 0, ErrNotFound
	}

	ids := make([]int32, 0, len(rows))
	for _, row := range rows {
		if row.MapDir == mapDir {
			ids = append(ids, row.ID)
		}
	}

	if currentSiteID != nil && containsInt32(ids, *currentSiteID) {
		return *currentSiteID, nil
	}
	if len(ids) != 1 {
		return 0, ErrNotFound
	}
	return ids[0], nil
}

// Service resolves RSS :map directories to site ids against a SiteStore.
type Service struct {
	store SiteStore
}

// New returns a Service backed by the given store.
func New(store SiteStore) *Service {
	return &Service{store: store}
}

// ResolveSite validates mapDir, queries enabled sites by map_dir and applies
// the ambiguity rules. It returns ErrNotFound for a malformed directory or any
// non-unique / empty match (unless currentSiteID disambiguates), and passes
// storage errors through untouched.
func (s *Service) ResolveSite(ctx context.Context, mapDir string, currentSiteID *int32) (int32, error) {
	if !mapDirRe.MatchString(mapDir) {
		return 0, ErrNotFound
	}
	rows, err := s.store.FindByMapDir(ctx, mapDir)
	if err != nil {
		return 0, err
	}
	return ResolveMapSite(mapDir, currentSiteID, rows)
}

// MemoryStore is an in-memory SiteStore for tests and local development only.
// Its FindByMapDir matches map_dir case-insensitively (the storage-collation
// analogue of MySQL's ci collation), leaving the strict case-sensitive
// re-check to ResolveMapSite — exactly the split v11 relies on.
type MemoryStore struct {
	mu   sync.RWMutex
	rows []SiteRow
}

// NewMemoryStore returns an in-memory store seeded with the given rows.
func NewMemoryStore(seed ...SiteRow) *MemoryStore {
	rows := make([]SiteRow, len(seed))
	copy(rows, seed)
	return &MemoryStore{rows: rows}
}

// FindByMapDir implements SiteStore with ASCII case-folding. The :map directory
// grammar is ASCII-only ([A-Za-z0-9_-]), so strings.EqualFold is exactly the
// ASCII case-insensitive match the storage collation performs.
func (m *MemoryStore) FindByMapDir(_ context.Context, mapDir string) ([]SiteRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]SiteRow, 0, len(m.rows))
	for _, row := range m.rows {
		if strings.EqualFold(row.MapDir, mapDir) {
			out = append(out, row)
		}
	}
	return out, nil
}

func containsInt32(ids []int32, want int32) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}
