// Package tags implements the D03 catalog tag dictionary slice: name
// normalization, slug conflict resolution on create and occupation-blocking
// delete. It mirrors v11 TagService::create()/delete() plus the slug retry
// loop (`app/common/service/TagService.php:81,164,405-455`).
//
// The slice is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `tag` / `content_tag` tables
// without touching this package. Transliteration (v11 `Pinyin::slug`, i.e.
// Han pinyin plus ICU `Any-Latin; Latin-ASCII; Lower`) is injected as SlugFunc,
// because that step needs a pinyin/transliteration dependency and is wired by
// the integrator; this package owns only the conflict/fallback rules around it.
//
// Recount (use_count recalculation) is in scope and mirrors v11
// TagService::recount() / `php think tag:recount`: zero every tag's use_count,
// then apply the content_tag GROUP BY tag_id counts. use_count stays an
// approximation maintained only by that command, exactly like v11, and delete
// protection (ErrTagInUse) keys off actual content_tag rows, never use_count.
//
// Update (rename) and `sync`/`attachIds` (content_tag write-back) are in scope
// alongside create/delete/recount, mirroring v11 TagService::update() and
// TagService::sync()/resolveIds()/attachIds(). Update reuses the same
// numeric-then-hash slug retry as create (updateTagRow), keyed off the store's
// uk_slug conflict; a uk_name conflict maps to tag_name_duplicate. The
// write-back is exposed through a separate SyncStore extension of Store (see
// below), so adapters that only back create/delete/recount keep compiling.
//
// Out of scope for this slice (kept for later slices / cross-domain wiring):
// the `FormatCharGuard` name character check, and the MySQL
// `utf8mb4_0900_ai_ci` name collation (the in-memory store compares names
// exactly; the DB adapter owns collation equivalence).
package tags

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Column/behaviour bounds mirroring v11 TagService constants.
const (
	// slugMaxLength mirrors TagService::SLUG_MAX_LENGTH (tag.slug column width).
	slugMaxLength = 60
	// nameMaxLength mirrors TagService::NAME_MAX_LENGTH (tag.name column width).
	nameMaxLength = 255
	// slugSuffixAttempts mirrors TagService::SLUG_SUFFIX_ATTEMPTS.
	slugSuffixAttempts = 20
)

// Service-level sentinel errors, mapped from v11 ErrorCode machine names.
// Detail is wrapped via fmt.Errorf with %w where needed so callers can use
// errors.Is.
var (
	// ErrValidationFailed corresponds to v11 `validation_failed` (empty or
	// over-long normalized name).
	ErrValidationFailed = errors.New("tags: validation_failed")
	// ErrNameDuplicate corresponds to v11 `tag_name_duplicate`.
	ErrNameDuplicate = errors.New("tags: tag_name_duplicate")
	// ErrTagInUse corresponds to v11 `tag_in_use` (deleting a tag still
	// referenced by content_tag).
	ErrTagInUse = errors.New("tags: tag_in_use")
	// ErrNotFound corresponds to v11 `not_found` (deleting a non-existent id).
	ErrNotFound = errors.New("tags: not_found")
	// ErrInternal corresponds to v11 `internal_error` (slug retry exhausted).
	ErrInternal = errors.New("tags: internal_error")
	// ErrSyncUnsupported reports that the Store does not implement SyncStore,
	// so Update/Sync/AttachIds are unavailable (ResolveIds still works: it
	// only needs FindByName/Insert).
	ErrSyncUnsupported = errors.New("tags: store does not support update/sync")
)

// Store-level constraint conflicts surfaced by Store.Insert so the service can
// tell "retry with another slug suffix" apart from "name already taken". These
// are the in-memory analogue of MySQL's uk_slug / uk_name duplicate-key errors.
var (
	// ErrSlugConflict means a tag already holds the requested slug.
	ErrSlugConflict = errors.New("tags: store uk_slug conflict")
	// ErrNameConflict means a tag already holds the requested name.
	ErrNameConflict = errors.New("tags: store uk_name conflict")
)

// Tag is the minimal view of a tag row needed by the slug/in-use rules.
type Tag struct {
	ID       int32
	Name     string
	Slug     string
	UseCount int32
}

// SlugFunc transliterates a normalized name into its lowercase hyphenated
// slug, already bounded to slugMaxLength, mirroring v11 `Pinyin::slug($name,
// 60)`. It returns "" when the name transliterates to no Latin characters
// (e.g. emoji), in which case the service falls back to a hash slug. A nil
// SlugFunc is treated as "transliterator unavailable" and yields the same
// hash-slug fallback for every name, so wiring can be added later without
// breaking this package.
type SlugFunc func(name string) string

// Store is the persistence boundary for the tag dictionary. A GORM adapter
// implements it in production; MemoryStore backs tests and local dev.
type Store interface {
	// FindByName returns the tag with the given name, or found=false.
	FindByName(ctx context.Context, name string) (*Tag, bool, error)
	// FindByID returns the tag with the given id, or found=false.
	FindByID(ctx context.Context, id int32) (*Tag, bool, error)
	// Insert creates a tag row, enforcing the unique constraints: a name
	// collision returns ErrNameConflict and a slug collision returns
	// ErrSlugConflict.
	Insert(ctx context.Context, name, slug string) (*Tag, error)
	// Referenced reports whether any content_tag row references one of ids.
	Referenced(ctx context.Context, ids []int32) (bool, error)
	// CountReferences returns the number of content_tag rows per tag_id,
	// omitting tag ids with zero references (the GROUP BY tag_id result of
	// v11 recount). The returned map is owned by the caller.
	CountReferences(ctx context.Context) (map[int32]int32, error)
	// SetUseCounts zeroes every tag's use_count, then writes each entry in
	// counts to its tag (mirroring v11 recount's zero-out-then-apply order).
	// Tag ids absent from counts stay 0; counts entries whose id no longer
	// exists are ignored (matching v11 UPDATE affecting zero rows).
	SetUseCounts(ctx context.Context, counts map[int32]int32) error
	// Delete removes the tags with the given ids.
	Delete(ctx context.Context, ids []int32) error
}

// SyncStore extends Store with the rename and content_tag write-back
// capabilities used by Update, Sync and AttachIds. Adapters that only back
// Create/Delete/Recount (e.g. the read/recount integration slice) implement
// Store alone and keep compiling; Update/Sync/AttachIds then report
// ErrSyncUnsupported. MemoryStore implements SyncStore.
type SyncStore interface {
	Store
	// Update rewrites name/slug of the tag id, enforcing the unique
	// constraints like Insert: a name collision returns ErrNameConflict, a
	// slug collision returns ErrSlugConflict, and an unknown id returns
	// ErrNotFound.
	Update(ctx context.Context, id int32, name, slug string) (*Tag, error)
	// SetRefs replaces the content_tag rows for (mid, rid) with tagIDs in
	// order, assigning sort = index+1 (mirroring v11 attachIds'
	// remove-extras-then-upsert). The adapter owns the transaction.
	SetRefs(ctx context.Context, mid int8, rid int32, tagIDs []int32) error
}

// Service implements the D03 tag slug-conflict and in-use-delete slice.
type Service struct {
	store Store
	slug  SlugFunc
}

// New returns a Service backed by the given store. slug is the transliteration
// step and may be nil (see SlugFunc).
func New(store Store, slug SlugFunc) *Service {
	return &Service{store: store, slug: slug}
}

// phpTrimChars is PHP trim()'s default character list.
const phpTrimChars = " \t\n\r\x00\x0B"

// NormalizeName mirrors v11 TagService::normalizeName(): PHP trim() (only the
// default ASCII charlist) followed by preg_replace('/\s+/u', ' ', ...), which
// collapses every run of Unicode whitespace into one ASCII space. Leading or
// trailing Unicode whitespace not covered by trim() therefore stays as a
// single space (e.g. "\u3000好\u3000" -> " 好 "), exactly as in v11.
func NormalizeName(name string) string {
	name = strings.Trim(name, phpTrimChars)
	var b strings.Builder
	b.Grow(len(name))
	space := false
	for _, r := range name {
		if unicode.IsSpace(r) {
			if !space {
				b.WriteByte(' ')
				space = true
			}
			continue
		}
		b.WriteRune(r)
		space = false
	}
	return b.String()
}

// Create normalizes and validates the name, rejects a duplicate name, then
// inserts a tag with slug-conflict resolution: the base slug gets `-2`, `-3`,
// ... numeric suffixes on uk_slug conflicts (up to slugSuffixAttempts), then a
// hash suffix as a second bounded pass. A name taken by a concurrent writer
// (uk_name conflict after the pre-check passed) is mapped to ErrNameDuplicate,
// not a 500.
func (s *Service) Create(ctx context.Context, name string) (*Tag, error) {
	name = NormalizeName(name)
	if err := validateName(name); err != nil {
		return nil, err
	}
	if err := s.assertNameAvailable(ctx, name, nil); err != nil {
		return nil, err
	}

	tag, err := s.insertTagRow(ctx, name)
	if errors.Is(err, ErrNameConflict) {
		return nil, ErrNameDuplicate
	}
	return tag, err
}

// Update renames a tag, mirroring v11 TagService::update(): the id must exist
// (else ErrNotFound), the normalized name must be valid and not already taken
// by another tag (else ErrNameDuplicate), then the row is rewritten with
// slug-conflict retry — the same numeric-then-hash suffix pass as create
// (updateTagRow). A concurrent writer's uk_name conflict after the pre-check
// is also mapped to ErrNameDuplicate, not a 500. The Store must implement
// SyncStore (ErrSyncUnsupported otherwise).
func (s *Service) Update(ctx context.Context, id int32, name string) (*Tag, error) {
	ss, err := s.syncStore()
	if err != nil {
		return nil, err
	}
	if _, found, err := ss.FindByID(ctx, id); err != nil {
		return nil, err
	} else if !found {
		return nil, ErrNotFound
	}

	name = NormalizeName(name)
	if err := validateName(name); err != nil {
		return nil, err
	}
	if err := s.assertNameAvailable(ctx, name, &id); err != nil {
		return nil, err
	}

	tag, err := s.updateTagRow(ctx, ss, id, name)
	if errors.Is(err, ErrNameConflict) {
		return nil, ErrNameDuplicate
	}
	return tag, err
}

// Delete removes unreferenced tags. If any id is unknown the whole batch is
// rejected with ErrNotFound; if any id is still referenced by content_tag the
// whole batch is rejected with ErrTagInUse (same "all-or-nothing" language as
// the v11 type_has_content check). Duplicate ids are collapsed first.
func (s *Service) Delete(ctx context.Context, ids []int32) error {
	ids = dedupe(ids)
	for _, id := range ids {
		if _, found, err := s.store.FindByID(ctx, id); err != nil {
			return err
		} else if !found {
			return ErrNotFound
		}
	}
	inUse, err := s.store.Referenced(ctx, ids)
	if err != nil {
		return err
	}
	if inUse {
		return ErrTagInUse
	}
	return s.store.Delete(ctx, ids)
}

// Recount recalculates every tag's use_count from content_tag references,
// mirroring v11 TagService::recount() / `php think tag:recount`: zero every
// tag's use_count, then apply the per-tag reference counts. use_count is only
// guaranteed accurate after this call; delete protection keys off actual
// content_tag rows, so a stale non-zero use_count never blocks Delete.
func (s *Service) Recount(ctx context.Context) error {
	counts, err := s.store.CountReferences(ctx)
	if err != nil {
		return err
	}
	return s.store.SetUseCounts(ctx, counts)
}

// Sync normalizes the names, find-or-creates each tag, then writes back the
// content_tag rows for (mid, rid) via AttachIds — mirroring v11
// TagService::sync() (attachIds(resolveIds(names))). It is idempotent:
// re-syncing the same names leaves identical rows. Names that normalize to
// empty are dropped; an over-long name is rejected with ErrValidationFailed.
// The Store must implement SyncStore (ErrSyncUnsupported otherwise).
func (s *Service) Sync(ctx context.Context, mid int8, rid int32, names []string) error {
	ids, err := s.ResolveIds(ctx, names)
	if err != nil {
		return err
	}
	return s.AttachIds(ctx, mid, rid, ids)
}

// ResolveIds is sync()'s first stage, mirroring v11 TagService::resolveIds():
// normalize (dropping empties), find-or-create each name (sorted for a stable
// lock order), then de-duplicate by resolved tag_id preserving first-seen
// order — not by normalized string, because under the DB's utf8mb4_0900_ai_ci
// collation distinct strings can resolve to one tag_id. Only FindByName/Insert
// are required, so any Store backs it.
func (s *Service) ResolveIds(ctx context.Context, names []string) ([]int32, error) {
	normalized := make([]string, 0, len(names))
	for _, name := range names {
		if v := NormalizeName(name); v != "" {
			normalized = append(normalized, v)
		}
	}

	sorted := append([]string(nil), normalized...)
	sort.Strings(sorted)

	idByName := make(map[string]int32, len(sorted))
	for _, name := range sorted {
		if _, ok := idByName[name]; ok {
			continue
		}
		id, err := s.findOrCreateTagID(ctx, name)
		if err != nil {
			return nil, err
		}
		idByName[name] = id
	}

	tagIDs := make([]int32, 0, len(normalized))
	seen := make(map[int32]struct{}, len(normalized))
	for _, name := range normalized {
		id := idByName[name]
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		tagIDs = append(tagIDs, id)
	}
	return tagIDs, nil
}

// AttachIds is sync()'s second stage, mirroring v11 TagService::attachIds():
// replace the content_tag rows for (mid, rid) with tagIDs in order, sort
// numbered from 1. The Store owns the transaction (remove-extras-then-upsert).
// The Store must implement SyncStore (ErrSyncUnsupported otherwise).
func (s *Service) AttachIds(ctx context.Context, mid int8, rid int32, tagIDs []int32) error {
	ss, err := s.syncStore()
	if err != nil {
		return err
	}
	return ss.SetRefs(ctx, mid, rid, tagIDs)
}

// syncStore returns the SyncStore capability of the backing Store, or
// ErrSyncUnsupported when the adapter only implements the read/create/delete/
// recount half of the boundary.
func (s *Service) syncStore() (SyncStore, error) {
	ss, ok := s.store.(SyncStore)
	if !ok {
		return nil, ErrSyncUnsupported
	}
	return ss, nil
}

// updateTagRow mirrors v11 TagService::updateTagRow(): rewrite name/slug with
// the same numeric-suffix then hash-suffix retry loop as insertTagRow, keyed
// off the store's ErrSlugConflict. A non-slug conflict (ErrNameConflict) is
// returned untouched for Update to map to ErrNameDuplicate.
func (s *Service) updateTagRow(ctx context.Context, ss SyncStore, id int32, name string) (*Tag, error) {
	base := s.baseSlug(name)

	for attempt := 0; attempt <= slugSuffixAttempts; attempt++ {
		slug := base
		if attempt > 0 {
			slug = slugWithSuffix(base, strconv.Itoa(attempt+1))
		}
		tag, err := ss.Update(ctx, id, name, slug)
		if err == nil {
			return tag, nil
		}
		if !errors.Is(err, ErrSlugConflict) {
			return nil, err
		}
	}

	for attempt := 0; attempt < slugSuffixAttempts; attempt++ {
		slug := slugWithHashSuffix(base, name+"#"+strconv.Itoa(attempt))
		tag, err := ss.Update(ctx, id, name, slug)
		if err == nil {
			return tag, nil
		}
		if !errors.Is(err, ErrSlugConflict) {
			return nil, err
		}
	}

	return nil, ErrInternal
}

// findOrCreateTagID mirrors v11 TagService::findOrCreateTagId(): return the
// existing tag id, or insert a new row with slug-conflict resolution. On a
// concurrent writer's ErrNameConflict it re-queries and returns the winner's
// id (the row that beat us), mirroring v11's lock(true) current-read re-find.
func (s *Service) findOrCreateTagID(ctx context.Context, name string) (int32, error) {
	if err := validateName(name); err != nil {
		return 0, err
	}
	if tag, found, err := s.store.FindByName(ctx, name); err != nil {
		return 0, err
	} else if found {
		return tag.ID, nil
	}

	tag, err := s.insertTagRow(ctx, name)
	if errors.Is(err, ErrNameConflict) {
		existing, found, err := s.store.FindByName(ctx, name)
		if err != nil {
			return 0, err
		}
		if !found {
			return 0, ErrInternal
		}
		return existing.ID, nil
	}
	if err != nil {
		return 0, err
	}
	return tag.ID, nil
}

// assertNameAvailable enforces name uniqueness, excluding selfID for updates
// (mirroring v11 TagService::assertNameAvailable).
func (s *Service) assertNameAvailable(ctx context.Context, name string, selfID *int32) error {
	existing, found, err := s.store.FindByName(ctx, name)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	if selfID != nil && existing.ID == *selfID {
		return nil
	}
	return ErrNameDuplicate
}

// insertTagRow resolves the slug and inserts, running the numeric-suffix then
// hash-suffix retry loops against the store's unique constraints. It returns
// ErrNameConflict untouched (create maps it to ErrNameDuplicate) and any other
// non-slug error untouched; only ErrSlugConflict triggers the next attempt.
func (s *Service) insertTagRow(ctx context.Context, name string) (*Tag, error) {
	base := s.baseSlug(name)

	for attempt := 0; attempt <= slugSuffixAttempts; attempt++ {
		slug := base
		if attempt > 0 {
			slug = slugWithSuffix(base, strconv.Itoa(attempt+1))
		}
		tag, err := s.store.Insert(ctx, name, slug)
		if err == nil {
			return tag, nil
		}
		if !errors.Is(err, ErrSlugConflict) {
			return nil, err
		}
	}

	for attempt := 0; attempt < slugSuffixAttempts; attempt++ {
		slug := slugWithHashSuffix(base, name+"#"+strconv.Itoa(attempt))
		tag, err := s.store.Insert(ctx, name, slug)
		if err == nil {
			return tag, nil
		}
		if !errors.Is(err, ErrSlugConflict) {
			return nil, err
		}
	}

	return nil, ErrInternal
}

// baseSlug computes the slug for a name, falling back to `t-<sha1[:10]>` when
// transliteration produces nothing (mirroring v11 TagService::slugFor()).
func (s *Service) baseSlug(name string) string {
	slug := ""
	if s.slug != nil {
		slug = s.slug(name)
	}
	if slug == "" {
		slug = "t-" + sha1Hex(name)[:10]
	}
	return slug
}

// validateName enforces the normalized-name bounds: non-empty and at most
// nameMaxLength runes.
func validateName(name string) error {
	if name == "" || utf8.RuneCountInString(name) > nameMaxLength {
		return ErrValidationFailed
	}
	return nil
}

// dedupe collapses duplicate ids, preserving first-seen order (mirroring v11
// `array_values(array_unique($ids))`).
func dedupe(ids []int32) []int32 {
	seen := make(map[int32]struct{}, len(ids))
	out := make([]int32, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// slugWithSuffix appends `-<suffix>` to the base slug, truncating the base so
// the result never exceeds slugMaxLength (mirroring v11 TagService::
// slugWithSuffix()).
func slugWithSuffix(base, suffix string) string {
	suffix = "-" + suffix
	keep := slugMaxLength - utf8.RuneCountInString(suffix)
	if keep < 1 {
		keep = 1
	}
	return truncateRunes(base, keep) + suffix
}

// slugWithHashSuffix appends a deterministic 8-hex sha1 suffix (mirroring v11
// TagService::slugWithHashSuffix()).
func slugWithHashSuffix(base, seed string) string {
	return slugWithSuffix(base, sha1Hex(seed)[:8])
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func sha1Hex(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// MemoryStore is an in-memory Store (and SyncStore). It is intended for tests
// and local development only; it is not shared across processes and must not
// be used to persist real data. Names and slugs are compared exactly (no
// collation), so case/accent equivalence is deliberately not emulated here.
type MemoryStore struct {
	mu     sync.RWMutex
	tags   map[int32]*Tag
	byName map[string]int32
	bySlug map[string]int32
	refs   map[refKey]int16
	refSeq int32
	nextID int32
}

// refKey is one content_tag row key: the (mid, rid, tag_id) primary key; the
// map value is that row's sort.
type refKey struct {
	mid   int8
	rid   int32
	tagID int32
}

// refHelperMid is the synthetic mid used by the Attach/AttachN test helpers; it
// never collides with a real content module mid (1/2/12).
const refHelperMid int8 = -1

// Compile-time contract: MemoryStore backs both the read/create/delete/recount
// half (Store) and the rename/write-back half (SyncStore).
var _ SyncStore = (*MemoryStore)(nil)

// NewMemoryStore returns an in-memory store seeded with the given tags.
func NewMemoryStore(seed ...Tag) *MemoryStore {
	m := &MemoryStore{
		tags:   make(map[int32]*Tag, len(seed)),
		byName: make(map[string]int32, len(seed)),
		bySlug: make(map[string]int32, len(seed)),
		refs:   make(map[refKey]int16),
	}
	for _, t := range seed {
		if t.ID > m.nextID {
			m.nextID = t.ID
		}
		m.put(t)
	}
	return m
}

// put stores a defensive copy of t.
func (m *MemoryStore) put(t Tag) {
	cp := t
	m.tags[cp.ID] = &cp
	m.byName[cp.Name] = cp.ID
	m.bySlug[cp.Slug] = cp.ID
}

// Attach records that one content_tag row references tagID, simulating the
// in-use condition Delete must reject. It is a test/dev helper.
func (m *MemoryStore) Attach(tagID int32) {
	m.AttachN(tagID, 1)
}

// AttachN records n content_tag rows referencing tagID. It is a test/dev
// helper for shaping reference counts before Recount/Delete. Each synthetic row
// gets a fresh (refHelperMid, refSeq) key so it never collides with real sync
// write-back rows.
func (m *MemoryStore) AttachN(tagID int32, n int32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := int32(0); i < n; i++ {
		m.refSeq++
		m.refs[refKey{mid: refHelperMid, rid: m.refSeq, tagID: tagID}] = 0
	}
}

// FindByName implements Store.
func (m *MemoryStore) FindByName(_ context.Context, name string) (*Tag, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id, ok := m.byName[name]
	if !ok {
		return nil, false, nil
	}
	return copyTag(m.tags[id]), true, nil
}

// FindByID implements Store.
func (m *MemoryStore) FindByID(_ context.Context, id int32) (*Tag, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.tags[id]
	if !ok {
		return nil, false, nil
	}
	return copyTag(t), true, nil
}

// Insert implements Store, enforcing name then slug uniqueness under a single
// lock so the check-and-insert is atomic.
func (m *MemoryStore) Insert(_ context.Context, name, slug string) (*Tag, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byName[name]; ok {
		return nil, ErrNameConflict
	}
	if _, ok := m.bySlug[slug]; ok {
		return nil, ErrSlugConflict
	}
	m.nextID++
	t := &Tag{ID: m.nextID, Name: name, Slug: slug}
	m.tags[t.ID] = t
	m.byName[name] = t.ID
	m.bySlug[slug] = t.ID
	return copyTag(t), nil
}

// Update implements SyncStore, enforcing name then slug uniqueness (excluding
// the row itself) under a single lock so check-and-rewrite is atomic.
func (m *MemoryStore) Update(_ context.Context, id int32, name, slug string) (*Tag, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.tags[id]
	if !ok {
		return nil, ErrNotFound
	}
	if other, ok := m.byName[name]; ok && other != id {
		return nil, ErrNameConflict
	}
	if other, ok := m.bySlug[slug]; ok && other != id {
		return nil, ErrSlugConflict
	}
	delete(m.byName, cur.Name)
	delete(m.bySlug, cur.Slug)
	cur.Name = name
	cur.Slug = slug
	m.byName[name] = id
	m.bySlug[slug] = id
	return copyTag(cur), nil
}

// Referenced implements Store.
func (m *MemoryStore) Referenced(_ context.Context, ids []int32) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	seen := make(map[int32]struct{}, len(ids))
	for _, id := range ids {
		seen[id] = struct{}{}
	}
	for k := range m.refs {
		if _, ok := seen[k.tagID]; ok {
			return true, nil
		}
	}
	return false, nil
}

// CountReferences implements Store.
func (m *MemoryStore) CountReferences(_ context.Context) (map[int32]int32, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[int32]int32)
	for k := range m.refs {
		out[k.tagID]++
	}
	return out, nil
}

// SetRefs implements SyncStore: replace the content_tag rows for (mid, rid)
// with tagIDs in order, sort numbered from 1 (v11 attachIds' remove-then-
// upsert).
func (m *MemoryStore) SetRefs(_ context.Context, mid int8, rid int32, tagIDs []int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.refs {
		if k.mid == mid && k.rid == rid {
			delete(m.refs, k)
		}
	}
	for i, tagID := range tagIDs {
		m.refs[refKey{mid: mid, rid: rid, tagID: tagID}] = int16(i + 1)
	}
	return nil
}

// Refs returns the tag_ids attached to (mid, rid) in ascending sort order. It
// is a test/dev helper for asserting the content_tag write-back result.
func (m *MemoryStore) Refs(mid int8, rid int32) []int32 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	type row struct {
		sort  int16
		tagID int32
	}
	rows := make([]row, 0)
	for k, s := range m.refs {
		if k.mid == mid && k.rid == rid {
			rows = append(rows, row{sort: s, tagID: k.tagID})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].sort < rows[j].sort })
	out := make([]int32, len(rows))
	for i, r := range rows {
		out[i] = r.tagID
	}
	return out
}

// SetUseCounts implements Store: zero every tag's use_count, then apply counts.
// ids in counts that no longer exist are ignored (v11 UPDATE affects zero rows).
func (m *MemoryStore) SetUseCounts(_ context.Context, counts map[int32]int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.tags {
		t.UseCount = 0
	}
	for id, n := range counts {
		if t, ok := m.tags[id]; ok {
			t.UseCount = n
		}
	}
	return nil
}

// Delete implements Store.
func (m *MemoryStore) Delete(_ context.Context, ids []int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		t, ok := m.tags[id]
		if !ok {
			continue
		}
		delete(m.tags, id)
		delete(m.byName, t.Name)
		delete(m.bySlug, t.Slug)
	}
	return nil
}

func copyTag(t *Tag) *Tag {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}
