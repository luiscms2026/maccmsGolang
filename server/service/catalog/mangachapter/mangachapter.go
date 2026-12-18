// Package mangachapter implements the D03 catalog manga chapter public read
// model: locating a chapter by (sid, nid), the chapter list ordered by sid ASC
// then nid ASC, and the prev/next neighbors within the same line (sid). It
// mirrors v11 MangaPublicService::chapter / chapterFromDetail
// (app/common/service/MangaPublicService.php:153,243).
//
// Visibility rule (v11 visibleQuery): the manga must be publicly visible —
// status=1 AND recycled_at IS NULL — for any chapter to be returned. A missing
// or invisible manga, or a (sid, nid) that does not exist, all yield a nil
// page (nil *ChapterPage), which the HTTP adapter maps to 404; the two cases
// are not distinguished (v11: "两种情况不区分").
//
// The package is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `manga` / `manga_chapter`
// tables (relying on the `(manga_id, sid, nid)` unique key) without touching
// this package. Tests run against the in-memory store with synthetic values
// only; no database, network or real data is involved.
//
// Out of scope for this slice and left to cross-domain wiring / later slices:
//
//   - the HTTP handler (the public API slice GET /api/mangas/{id}/chapters/
//     {sid}/{nid} — trace.tsv V17350) and its 503 dependency_unavailable
//     mapping for a failed Valkey read-through;
//   - the access restriction that empties url/pages for member-group / points /
//     password-locked chapters (v11 isBlocked) — D08 member / D09 trade;
//   - the per-source display name (source_name) derived from manga.chapter_from
//     (a manga main-table column, belongs to the detail read slice);
//   - the Valkey read-through cache (v11 cachedDetail) — the integrator's
//     concern.
package mangachapter

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Chapter is one manga_chapter row view for the public read model. SID and NID
// are the line and episode numbers; together with manga_id they form the
// `(manga_id, sid, nid)` unique key.
type Chapter struct {
	SID   int
	NID   int
	Name  string
	URL   string
	Pages []string
}

// ChapterRef is the compact neighbor reference returned as prev/next, matching
// v11 chapterFromDetail's ['nid' => .., 'name' => ..] shape. A nil *ChapterRef
// means there is no previous/next chapter in the same line (sid).
type ChapterRef struct {
	NID  int
	Name string
}

// ChapterPage is the public chapter page payload (v11 MangaPublicService::
// chapter): the located chapter's name/url/pages plus its prev/next neighbors
// within the same line (sid).
type ChapterPage struct {
	SID   int
	NID   int
	Name  string
	URL   string
	Pages []string
	Prev  *ChapterRef
	Next  *ChapterRef
}

// ErrDuplicateChapter is returned by the in-memory store when an insert would
// violate the `(manga_id, sid, nid)` unique key. It is a test/dev invariant,
// not a v11 machine code — the production GORM adapter surfaces the MySQL
// unique-key violation on the write path instead.
var ErrDuplicateChapter = errors.New("mangachapter: duplicate chapter (manga_id, sid, nid)")

// Store is the persistence boundary for the public chapter read model. A GORM
// adapter implements it in production against the `manga` and `manga_chapter`
// tables; MemoryStore backs tests and local dev.
type Store interface {
	// MangaVisible reports whether the manga is publicly visible for chapter
	// reads: the manga row exists with status=1 and recycled_at IS NULL. A
	// missing, disabled (status != 1) or recycled manga is "not visible"; the
	// service maps all three to a nil page (404) without distinguishing them.
	MangaVisible(ctx context.Context, mangaID int32) (bool, error)
	// Chapters returns the manga's chapter rows ordered by sid ASC then nid ASC.
	Chapters(ctx context.Context, mangaID int32) ([]Chapter, error)
}

// Service implements the D03 manga chapter public read model.
type Service struct {
	store Store
}

// New returns a Service backed by store.
func New(store Store) *Service {
	return &Service{store: store}
}

// Chapter returns the public chapter page for (sid, nid), or nil when the manga
// is not publicly visible or the (sid, nid) does not exist. The two cases are
// indistinguishable — both map to HTTP 404 (v11 not_found). A non-nil error
// reports a store failure only.
func (s *Service) Chapter(ctx context.Context, mangaID int32, sid, nid int) (*ChapterPage, error) {
	visible, err := s.store.MangaVisible(ctx, mangaID)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, nil
	}

	chapters, err := s.store.Chapters(ctx, mangaID)
	if err != nil {
		return nil, err
	}

	index := indexOf(chapters, sid, nid)
	if index < 0 {
		return nil, nil
	}

	ch := chapters[index]
	return &ChapterPage{
		SID:   ch.SID,
		NID:   ch.NID,
		Name:  ch.Name,
		URL:   ch.URL,
		Pages: append([]string(nil), ch.Pages...),
		Prev:  neighbor(chapters, index, sid, -1),
		Next:  neighbor(chapters, index, sid, +1),
	}, nil
}

// List returns the manga's chapters ordered by sid ASC then nid ASC. A manga
// that is not publicly visible yields a nil list (mapped to 404 by the caller),
// matching Chapter's visibility gate; a visible manga with no chapters yields
// an empty non-nil list.
func (s *Service) List(ctx context.Context, mangaID int32) ([]Chapter, error) {
	visible, err := s.store.MangaVisible(ctx, mangaID)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, nil
	}
	chapters, err := s.store.Chapters(ctx, mangaID)
	if err != nil {
		return nil, err
	}
	// A visible manga with no chapters yields an empty (non-nil) list, while an
	// invisible manga already returned nil above (v11 buildChapterSources('', [])
	// produces an empty chapter_sources array).
	if chapters == nil {
		chapters = []Chapter{}
	}
	return chapters, nil
}

// indexOf returns the index of the chapter matching (sid, nid) in the
// sid-ASC/nid-ASC ordered slice, or -1 when absent.
func indexOf(chapters []Chapter, sid, nid int) int {
	for i, ch := range chapters {
		if ch.SID == sid && ch.NID == nid {
			return i
		}
	}
	return -1
}

// neighbor returns the adjacent chapter within the same line (sid) in the given
// direction (dir = -1 previous, +1 next), or nil when there is none. It matches
// v11 chapterFromDetail, which walks only the current source's chapters by nid
// order and never crosses into another line.
func neighbor(chapters []Chapter, index, sid, dir int) *ChapterRef {
	for i := index + dir; i >= 0 && i < len(chapters); i += dir {
		if chapters[i].SID == sid {
			return &ChapterRef{NID: chapters[i].NID, Name: chapters[i].Name}
		}
	}
	return nil
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu       sync.RWMutex
	manga    map[int32]bool
	chapters map[int32][]Chapter
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		manga:    make(map[int32]bool),
		chapters: make(map[int32][]Chapter),
	}
}

// SetMangaVisible records the manga's public visibility (status=1 AND
// recycled_at IS NULL). It is a test/dev helper. An unset manga is "not
// visible" (missing, disabled or recycled) — all three are indistinguishable
// for the read model, mirroring v11.
func (m *MemoryStore) SetMangaVisible(mangaID int32, visible bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.manga[mangaID] = visible
}

// Insert adds chapter rows for a manga, enforcing the `(manga_id, sid, nid)`
// unique key: a duplicate rejects the whole call with ErrDuplicateChapter. It
// is a test/dev helper; rows are kept ordered by sid ASC then nid ASC.
func (m *MemoryStore) Insert(mangaID int32, chapters ...Chapter) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	existing := make(map[chapterKey]struct{}, len(m.chapters[mangaID]))
	for _, ch := range m.chapters[mangaID] {
		existing[chapterKey{sid: ch.SID, nid: ch.NID}] = struct{}{}
	}

	seen := make(map[chapterKey]struct{}, len(chapters))
	for _, ch := range chapters {
		k := chapterKey{sid: ch.SID, nid: ch.NID}
		if _, dup := existing[k]; dup {
			return fmt.Errorf("%w: manga %d sid %d nid %d", ErrDuplicateChapter, mangaID, ch.SID, ch.NID)
		}
		if _, dup := seen[k]; dup {
			return fmt.Errorf("%w: manga %d sid %d nid %d", ErrDuplicateChapter, mangaID, ch.SID, ch.NID)
		}
		seen[k] = struct{}{}
	}

	m.chapters[mangaID] = append(m.chapters[mangaID], chapters...)
	sortChapters(m.chapters[mangaID])
	return nil
}

type chapterKey struct {
	sid int
	nid int
}

// sortChapters orders chapters by sid ASC, nid ASC in place (v11 order('sid')
// ->order('nid')).
func sortChapters(chapters []Chapter) {
	sort.SliceStable(chapters, func(i, j int) bool {
		if chapters[i].SID != chapters[j].SID {
			return chapters[i].SID < chapters[j].SID
		}
		return chapters[i].NID < chapters[j].NID
	})
}

// MangaVisible implements Store.
func (m *MemoryStore) MangaVisible(_ context.Context, mangaID int32) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.manga[mangaID], nil
}

// Chapters implements Store. It returns a defensive copy so callers cannot
// mutate stored state through the shared slice.
func (m *MemoryStore) Chapters(_ context.Context, mangaID int32) ([]Chapter, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return cloneChapters(m.chapters[mangaID]), nil
}

// cloneChapters returns a deep-enough copy of in: the slice is fresh and each
// Pages field is copied, so callers cannot mutate stored chapter state.
func cloneChapters(in []Chapter) []Chapter {
	if in == nil {
		return nil
	}
	out := make([]Chapter, len(in))
	for i, ch := range in {
		out[i] = ch
		out[i].Pages = append([]string(nil), ch.Pages...)
	}
	return out
}
