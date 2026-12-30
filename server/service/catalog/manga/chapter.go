// Package manga implements the D03 catalog manga chapter slice: line (sid) and
// episode (nid) number validation, allocation of missing numbers and duplicate
// rejection. It mirrors v11 MangaService::normalizeChapterSources /
// normalizeChapters and the shared SequenceNumberAllocator rules, plus the
// `(manga_id, sid, nid)` unique key as the last-resort duplicate guard.
//
// The package is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `manga_chapter` table without
// touching this package. Tests run against the in-memory store with synthetic
// values only; no database, network or real data is involved.
package manga

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// MaxSID is the maximum line (source) number: manga_chapter.sid is an unsigned
// tinyint, so valid explicit values are 1..255.
const MaxSID = 255

// MaxNID is the maximum episode number: manga_chapter.nid is an unsigned
// smallint, so valid explicit values are 1..65535.
const MaxNID = 65535

// ErrDuplicateChapter is returned by the Store when an insert would violate the
// `(manga_id, sid, nid)` unique key — the last-resort guard against duplicate
// chapters. It maps to v11 `validation_failed` (422).
var ErrDuplicateChapter = errors.New("manga: duplicate chapter (manga_id, sid, nid)")

// Chapter is one episode submitted under a source. NID is the explicit episode
// number; nil means "allocate the next free number". The HTTP adapter must
// reject non-integer JSON (string, float or null) for sid/nid at binding time,
// so a non-nil pointer always holds a native integer — matching v11's strict
// JSON-int semantics (v11 rejects `"1"`, `1.0` and `null` as non-native-int).
type Chapter struct {
	NID   *int
	Name  string
	URL   string
	Pages []string
}

// Source is one chapter source (line). SID is the explicit line number; nil
// means "allocate the next free number". The same strict-integer binding note
// applies as for Chapter.NID.
type Source struct {
	SID      *int
	Name     string
	Chapters []Chapter
}

// ChapterRow is a resolved chapter ready for the manga_chapter table. SID and
// NID are the final (allocated or preserved) numbers; together with manga_id
// they form the unique key.
type ChapterRow struct {
	SID   int
	NID   int
	Name  string
	URL   string
	Pages []string
}

// Normalize validates line/episode numbers, allocates missing ones and flattens
// the sources into chapter rows. Rules (mirroring v11 normalizeChapterSources /
// normalizeChapters):
//
//   - an explicit sid must be in [1, MaxSID] and an explicit nid in
//     [1, MaxNID], otherwise ErrSequenceOutOfRange;
//   - explicit sid values must be unique across the request and explicit nid
//     values unique within one source, otherwise ErrDuplicateSequence;
//   - missing numbers are allocated in order (see Allocate); overflow yields
//     ErrSequenceOverflow;
//   - rows are returned in source order then chapter order.
func Normalize(sources []Source) ([]ChapterRow, error) {
	sidGiven := make([]*int, len(sources))
	nids := make([][]int, len(sources))

	for i, src := range sources {
		if src.SID != nil && (*src.SID < 1 || *src.SID > MaxSID) {
			return nil, fmt.Errorf("%w: sid %d", ErrSequenceOutOfRange, *src.SID)
		}
		sidGiven[i] = src.SID

		nidGiven := make([]*int, len(src.Chapters))
		for j, ch := range src.Chapters {
			if ch.NID != nil && (*ch.NID < 1 || *ch.NID > MaxNID) {
				return nil, fmt.Errorf("%w: nid %d", ErrSequenceOutOfRange, *ch.NID)
			}
			nidGiven[j] = ch.NID
		}
		resolved, err := Allocate(nidGiven, MaxNID)
		if err != nil {
			return nil, err
		}
		nids[i] = resolved
	}

	sids, err := Allocate(sidGiven, MaxSID)
	if err != nil {
		return nil, err
	}

	var rows []ChapterRow
	for i, src := range sources {
		for j, ch := range src.Chapters {
			rows = append(rows, ChapterRow{
				SID:   sids[i],
				NID:   nids[i][j],
				Name:  ch.Name,
				URL:   ch.URL,
				Pages: append([]string(nil), ch.Pages...),
			})
		}
	}
	return rows, nil
}

// Store is the persistence boundary for manga chapter rows. A GORM adapter
// implements it in production and maps the MySQL `(manga_id, sid, nid)` unique
// key violation to ErrDuplicateChapter; MemoryStore backs tests and local dev.
type Store interface {
	// Insert appends chapter rows for a manga. It must be atomic: if any row
	// would violate the `(manga_id, sid, nid)` unique key, nothing is inserted
	// and ErrDuplicateChapter is returned.
	Insert(ctx context.Context, mangaID int32, rows []ChapterRow) error
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu   sync.RWMutex
	rows map[int32]map[chapterKey]ChapterRow
}

type chapterKey struct {
	sid int
	nid int
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{rows: make(map[int32]map[chapterKey]ChapterRow)}
}

// Insert implements Store. It enforces the `(manga_id, sid, nid)` unique key:
// the whole batch is validated before any row is written, so a duplicate
// rejects the batch atomically.
func (m *MemoryStore) Insert(_ context.Context, mangaID int32, rows []ChapterRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	set := m.rows[mangaID]
	if set == nil {
		set = make(map[chapterKey]ChapterRow)
	}

	seen := make(map[chapterKey]ChapterRow, len(rows))
	for _, r := range rows {
		k := chapterKey{sid: r.SID, nid: r.NID}
		if _, dup := set[k]; dup {
			return fmt.Errorf("%w: manga %d sid %d nid %d", ErrDuplicateChapter, mangaID, r.SID, r.NID)
		}
		if _, dup := seen[k]; dup {
			return fmt.Errorf("%w: manga %d sid %d nid %d", ErrDuplicateChapter, mangaID, r.SID, r.NID)
		}
		seen[k] = r
	}

	for k, r := range seen {
		set[k] = r
	}
	m.rows[mangaID] = set
	return nil
}

// Replace atomically removes the manga's existing chapter rows and installs
// the new set (v11 writeChapters: delete-then-insert). It still enforces the
// (manga_id, sid, nid) unique key within the new set.
func (m *MemoryStore) Replace(_ context.Context, mangaID int32, rows []ChapterRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	set := make(map[chapterKey]ChapterRow, len(rows))
	for _, r := range rows {
		k := chapterKey{sid: r.SID, nid: r.NID}
		if _, dup := set[k]; dup {
			return fmt.Errorf("%w: manga %d sid %d nid %d", ErrDuplicateChapter, mangaID, r.SID, r.NID)
		}
		set[k] = r
	}
	if len(set) == 0 {
		delete(m.rows, mangaID)
		return nil
	}
	m.rows[mangaID] = set
	return nil
}

// Get returns the manga's chapter rows ordered by sid ASC then nid ASC.
func (m *MemoryStore) Get(_ context.Context, mangaID int32) ([]ChapterRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	set := m.rows[mangaID]
	out := make([]ChapterRow, 0, len(set))
	for _, r := range set {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SID != out[j].SID {
			return out[i].SID < out[j].SID
		}
		return out[i].NID < out[j].NID
	})
	return out, nil
}

// Service implements the D03 manga chapter write slice: it normalizes the
// submitted sources (validation + allocation) and persists the resulting rows,
// relying on the store's unique key for last-resort duplicate rejection.
type Service struct {
	store Store
}

// New returns a Service backed by the given store.
func New(store Store) *Service {
	return &Service{store: store}
}

// SaveChapters normalizes the given sources and inserts the resulting chapter
// rows for the manga. Validation failures are returned before anything is
// written; a duplicate chapter (same manga, line and episode number) is
// rejected by the store with ErrDuplicateChapter. It returns the persisted
// rows.
func (s *Service) SaveChapters(ctx context.Context, mangaID int32, sources []Source) ([]ChapterRow, error) {
	rows, err := Normalize(sources)
	if err != nil {
		return nil, err
	}
	if err := s.store.Insert(ctx, mangaID, rows); err != nil {
		return nil, err
	}
	return rows, nil
}
