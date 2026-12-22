// Package art implements the D03 article-management CRUD slice: List, Detail,
// Create and Update on the main `art` table plus the atomic taxonomy/i18n/
// relation write-back, mirroring v11 ArtService
// (app/common/service/ArtService.php).
//
// The rules reproduced here:
//
//   - type_id is required on create (absent → validation_failed) and, when
//     provided, must hit a mid=2 `type` row (art_type_invalid); type_id_1 is
//     derived from the type's pid. On update an absent type_id keeps the
//     current value.
//   - every scalar string field is trimmed, length-checked and
//     FormatCharGuard-checked; pic/pic_thumb/pic_slide/pwd_url are scheme-
//     checked (http/https/mac, or protocol-less), jump_url is URL_OR_EMPTY;
//     the page content is passed through the injected PurifyFunc (HTML
//     sanitizer) and the per-page/combined byte caps are enforced before any
//     sanitizer runs.
//   - name is required; en falls back to pinyin(name) when empty and a
//     transliterator is wired; letter falls back to the uppercased first rune
//     of en; blurb falls back to the whitespace-collapsed page contents.
//   - tags/classes are full-replace on every save: absent → cleared, present →
//     resolved to ids and replaced (mirroring v11 TagService::resolveIds +
//     KlassService::resolveIds + attachIds). i18n and relations are
//     present-replace / absent-keep: a submitted language with null deletes
//     that language; un-submitted languages are kept (v11 ContentI18nRepository
//     issue #790). The main row + content_tag + content_class + art_i18n +
//     content_relation are written in ONE transaction by a ContentStore.
//
// Persistence is expressed through the Store interface (main table) with the
// optional ContentStore extension (taxonomy/i18n/relations read + atomic
// write). A GORM adapter (gorm_store.go) implements both; MemoryStore (store.go)
// backs tests and local dev. The type existence check, tag/class name↔id
// resolution, the pinyin transliteration and the HTML sanitizer are injected as
// hooks so the slice stays self-contained and testable without a database.
//
// Out of scope for this slice and left to other tasks / the integrator:
//   - recycle/restore/physical delete → the shared RecycleBinService
//     (service/catalog/content), already wired by the HTTP adapter;
//   - dedupe/batch/import/export/generate-tags (own routes, D16/14/blocked);
//   - the per-page i18n (`i18n.<lang>.pages`, issue #792) — the simple
//     single-content form is supported, per-page i18n is deferred;
//   - the cloud `uptag` overwrite (AutoTagService) and the real HtmlSanitizer +
//     ContentProtocol::imgSrcToMac content pipeline (the PurifyFunc hook is the
//     boundary), the pic=external|sync_failed and check list filters
//     (cross-domain), and the cache bumpDomain('art') / Meili sync / page-cache
//     invalidation (the WriteInvalidator hook is the boundary).
//
// Tests run against the in-memory store and synthetic hooks only; no database,
// network or real data is involved.
package art

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/article"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/relations"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
)

// MID is the article module id shared by the type / content_tag / content_class
// tables (v11 ArtService::MID = 2).
const MID = 2

// CacheDomain is the cache-version / page-cache domain of the article module
// (v11 CacheKey::bumpDomain('art') / invalidateContent('art', …)).
const CacheDomain = "art"

// Column widths and bounds mirroring v11 ArtService STRING_FIELDS / UINT_FIELDS
// / COUNTER_FIELDS / URL_OR_EMPTY / page caps.
const (
	NameMaxLength        = 255
	SubMaxLength         = 255
	EnMaxLength          = 255
	LetterMaxLength      = 1
	ColorMaxLength       = 6
	SourceNameMaxLength  = 30
	AuthorMaxLength      = 30
	PicMaxLength         = 1024
	RemarksMaxLength     = 100
	TplMaxLength         = 30
	PwdMaxLength         = 10
	PwdURLMaxLength      = 255
	BlurbMaxLength       = 255
	TagMaxLength         = 255
	ClassMaxLength       = 255
	JumpURLMaxLength     = 150
	ScreenshotMaxLength  = 1024
	ScreenshotNameMaxLen = 255

	GroupIDMax      = 65535
	LevelMax        = 9
	IsLockedMax     = 1
	PointsMax       = 65535
	PointsDetailMax = 65535
	// StatusMax is the status switch (0/1).
	StatusMax = 1

	// Counter caps (v11 COUNTER_FIELDS): hits* are int unsigned, up/down/
	// score_all/score_num are mediumint unsigned.
	CounterHitsMax = 4294967295
	CounterMedMax  = 16777215

	// MaxTags / MaxClasses are the tags/classes list length caps.
	MaxTags    = 50
	MaxClasses = 20

	// Page caps (v11 MAX_PAGES / per-page title/note/content / combined bytes).
	MaxPages                = 500
	MaxPageTitleLength      = 255
	MaxPageNoteLength       = 1000
	MaxPageContentBytes     = 1048576  // single page ≤ 1MB pre-sanitize
	MaxCombinedContentBytes = 16777215 // MEDIUMTEXT upper bound
)

// phpTrimChars is PHP trim()'s default character list.
const phpTrimChars = " \t\n\r\x00\x0B"

// imageSchemes is the whitelist for pic/pic_thumb/pic_slide (v11
// UrlSchemeGuard::IMAGE_URL_SCHEMES: http/https + v10 mac:).
var imageSchemes = map[string]bool{"http": true, "https": true, "mac": true}

// genericSchemes is the whitelist for pwd_url/pic_screenshot (v11
// UrlSchemeGuard::GENERIC_URL_SCHEMES: http/https).
var genericSchemes = map[string]bool{"http": true, "https": true}

// httpURLRe matches the v11 URL_OR_EMPTY "https?://\S+" branch (jump_url).
var httpURLRe = regexp.MustCompile(`^https?://\S+$`)

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to responses (validation_failed
// and art_type_invalid are 422; not_found is 404).
const (
	CodeValidationFailed   = "validation_failed"
	CodeArtTypeInvalid     = "art_type_invalid"
	CodeArtContentTooLarge = "art_content_too_large"
	CodeNotFound           = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("art: validation_failed")
	ErrTypeInvalid      = errors.New("art: art_type_invalid")
	ErrContentTooLarge  = errors.New("art: art_content_too_large")
	ErrNotFound         = errors.New("art: not_found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrTypeInvalid):
		return CodeArtTypeInvalid
	case errors.Is(err, ErrContentTooLarge):
		return CodeArtContentTooLarge
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// TypeRef is the minimal `type` row needed by the type_id resolution.
type TypeRef struct {
	ID  int32
	Mid int8
	Pid int32
}

// TypeLookup reports the type row with the given id. A nil hook skips the
// row-existence check (contract/pure-test mode); a (nil, nil) result means the
// type does not exist.
type TypeLookup func(ctx context.Context, id int32) (*TypeRef, error)

// PinyinFunc generates a URL alias from a name (v10 Pinyin::get). A nil hook
// defaults to the ASCII-only fallback (taxonomy.Pinyin with an empty table).
type PinyinFunc func(name string, maxLen int) string

// PurifyFunc sanitizes one raw HTML fragment (v11 HtmlSanitizer::purify +
// ContentProtocol::imgSrcToMac). A nil hook passes content through unchanged
// (the real sanitizer is wired by the integrator).
type PurifyFunc func(s string) string

// TagResolver resolves tag names to tag ids, creating missing tags, mirroring
// v11 TagService::resolveIds. A nil hook resolves nothing (returns an empty
// id list, so tags are cleared — see the save doc).
type TagResolver func(ctx context.Context, names []string) ([]int32, error)

// ClassResolver resolves class names to class ids for a module (mid), creating
// missing classes, mirroring v11 KlassService::resolveIds. A nil hook resolves
// nothing.
type ClassResolver func(ctx context.Context, mid int8, names []string) ([]int32, error)

// TagNames reads the tag names for (mid, rid), mirroring v11
// ContentTaxonomyReader::tagNames. A nil hook yields an empty list.
type TagNames func(ctx context.Context, mid int8, rid int32) ([]string, error)

// ClassNames reads the class names for (mid, rid). A nil hook yields empty.
type ClassNames func(ctx context.Context, mid int8, rid int32) ([]string, error)

// WriteInvalidator is the write-after cache/index invalidation sink for
// create/update, mirroring v11 ArtService::save's tail: bumpDomain('art'),
// invalidateContent('art', id, type_id) and Meili syncOne(MidArt, id). A nil
// sink is a no-op and failures are swallowed (the write is already committed).
type WriteInvalidator interface {
	BumpDomain(ctx context.Context, domain string) error
	InvalidateContent(ctx context.Context, domain string, id int32, categoryID *int32) error
	SyncMeili(ctx context.Context, mid int, ids []int32)
}

// Screenshot is one entry of the pic_screenshot JSON column: either a bare URL
// (Name == "") or a named URL (v10 `name$url`).
type Screenshot struct {
	Name string
	URL  string
}

// Art is the full main-table row. Title/Note/Content hold the $$$-joined page
// columns; RecycledAt is nil for a visible row and non-nil for a recycle-bin
// row.
type Art struct {
	ID            int32
	TypeID        int32
	TypeID1       int32
	GroupID       int32
	Name          string
	Sub           string
	En            string
	Status        int8
	Letter        string
	Color         string
	SourceName    string
	Author        string
	Pic           string
	PicThumb      string
	PicSlide      string
	PicScreenshot []Screenshot
	Blurb         string
	Remarks       string
	JumpURL       string
	Tpl           string
	Level         int8
	IsLocked      int8
	Points        int32
	PointsDetail  int32
	Hits          int32
	HitsDay       int32
	HitsWeek      int32
	HitsMonth     int32
	Up            int32
	Down          int32
	Score         float64
	ScoreAll      int32
	ScoreNum      int32
	Pwd           string
	PwdURL        string
	Title         string
	Note          string
	Content       string
	RecycledAt    *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Recycled reports whether the row is in the recycle bin.
func (a Art) Recycled() bool { return a.RecycledAt != nil }

// PageBody is one page of the article body.
type PageBody struct {
	Title   string
	Note    string
	Content string
}

// Pages splits the $$$-joined title/note/content columns into pages.
func (a Art) Pages() []PageBody {
	bodies := article.Split(a.Title, a.Note, a.Content)
	out := make([]PageBody, len(bodies))
	for i, b := range bodies {
		out[i] = PageBody{Title: b.Title, Note: b.Note, Content: b.Content}
	}
	return out
}

// I18nEntry is one language translation in the article detail view. Only the
// five base translatable columns are modeled — the issue #742 tag/class and
// #792 title/note ALTERs are not merged in the Go schema (service/schema/
// art_i18n), so they are deliberately absent.
type I18nEntry struct {
	Name    string
	Sub     string
	Blurb   string
	Remarks string
	Content string
	Tag     string
	Class   string
	Title   string
	Note    string
}

// Detail is the full article detail view: the main-table row, its pages, and
// the taxonomy/i18n/relations read from the related tables.
type Detail struct {
	Art
	Pages     []PageBody
	Tags      []string
	Classes   []string
	I18n      map[string]I18nEntry
	Relations []relations.Item
}

// ListItem is one row of the admin article list (v11 ArtService::list items).
type ListItem struct {
	ID         int32
	TypeID     int32
	TypeID1    int32
	Name       string
	Sub        string
	Status     int8
	Level      int8
	IsLocked   int8
	Pic        string
	Author     string
	Hits       int32
	HitsDay    int32
	HitsWeek   int32
	HitsMonth  int32
	Score      float64
	PageCount  int
	UpdatedAt  time.Time
	RecycledAt *time.Time
}

// Filter is the admin list filter (ArtListFilter). All fields are optional
// (nil = no constraint). Pic is limited to "empty" here; the "external" /
// "sync_failed" values need cross-table/service wiring (disk image cleaner,
// image_sync_failure) and are left to the integrator.
type Filter struct {
	TypeID    *int32
	Level     *int8
	Status    *int8
	IsLocked  *int8
	HasPoints *int8
	Pic       *string
	Wd        *string
	Recycle   bool
}

// Query is the pagination/ordering part of List.
type Query struct {
	Page    int
	PerPage int
	Order   string
	Repeat  bool
}

// PageInput is one submitted page of a create/update body.
type PageInput struct {
	Title   string
	Note    string
	Content string
}

// I18nInput is one language's submitted translation (the five base translatable
// fields). All fields are optional (default empty).
type I18nInput struct {
	Name    string
	Sub     string
	Blurb   string
	Remarks string
	Content string
	Tag     string
	Class   string
	Title   string
	Note    string
}

// I18nRow is one stored art_i18n row (the five base translatable columns).
type I18nRow struct {
	Name    string
	Sub     string
	Blurb   string
	Remarks string
	Content string
	Tag     string
	Class   string
	Title   string
	Note    string
}

// Links is the taxonomy/i18n/relations payload written atomically with the
// main row. TagIDs/ClassIDs are pre-resolved by the service and always written
// (absent tags/classes → empty → cleared). I18n and Relations are nil when not
// submitted (kept); a non-nil I18n map writes/deletes only the submitted
// languages, and a non-nil Relations slice fully replaces the relations.
type Links struct {
	TagIDs    []int32
	ClassIDs  []int32
	I18n      map[string]*I18nRow // nil = absent (keep); non-nil = present (nil value = delete lang)
	Relations *[]relations.Item   // nil = absent (keep); non-nil = present (replace)
}

// Input is the create/update payload. A nil pointer means "not submitted" (keep
// the current value on update, zero on create); Pages is required on both.
type Input struct {
	TypeID        *int32
	GroupID       *int32
	Name          *string
	Sub           *string
	En            *string
	Letter        *string
	Color         *string
	SourceName    *string
	Author        *string
	Pic           *string
	PicThumb      *string
	PicSlide      *string
	PicScreenshot *[]Screenshot
	Blurb         *string
	Remarks       *string
	JumpURL       *string
	Tpl           *string
	Level         *int8
	IsLocked      *int8
	Points        *int32
	PointsDetail  *int32
	Status        *int8
	Pwd           *string
	PwdURL        *string
	Pages         []PageInput
	Hits          *int32
	HitsDay       *int32
	HitsWeek      *int32
	HitsMonth     *int32
	Up            *int32
	Down          *int32
	Score         *float64
	ScoreAll      *int32
	ScoreNum      *int32
	// Uptime (issue #798): false keeps updated_at on update; nil defaults to true.
	Uptime *bool
	// Tags / Classes are full-replace (absent → cleared).
	Tags    []string
	Classes []string
	// I18n is present-replace / absent-keep. A nil map means "not submitted".
	I18n map[string]*I18nInput
	// Relations is present-replace / absent-keep. nil means "not submitted".
	Relations []relations.Input
}

// Store is the persistence boundary for the main-table CRUD slice. A GORM
// adapter implements it in production against the `art` table; MemoryStore
// backs tests and local dev.
type Store interface {
	Find(ctx context.Context, id int32) (*Art, error)
	List(ctx context.Context, f Filter, q Query) ([]ListItem, int64, error)
	Create(ctx context.Context, a *Art) (*Art, error)
	Update(ctx context.Context, a *Art) (*Art, error)
}

// ContentStore extends Store with the taxonomy/i18n/relation read and the
// atomic main+related write. Adapters that only back the main-table CRUD
// implement Store alone; the service then writes the main table only and
// reports empty tags/classes/i18n/relations on detail (contract-test mode).
type ContentStore interface {
	Store
	// I18n returns the stored art_i18n rows for id, keyed by lang.
	I18n(ctx context.Context, id int32) (map[string]I18nRow, error)
	// Relations returns the content_relation items for (MidArt, id).
	Relations(ctx context.Context, id int32) ([]relations.Item, error)
	// CreateWithLinks inserts the main row plus its content_tag/content_class/
	// art_i18n/content_relation rows in ONE transaction and returns the row.
	CreateWithLinks(ctx context.Context, a *Art, links Links) (*Art, error)
	// UpdateWithLinks rewrites the main row and replaces its related rows in
	// ONE transaction and returns the row.
	UpdateWithLinks(ctx context.Context, a *Art, links Links) (*Art, error)
}

// Service implements the D03 article-management CRUD slice.
type Service struct {
	store       Store
	typeLookup  TypeLookup
	pinyin      PinyinFunc
	purify      PurifyFunc
	tagResolver TagResolver
	classResolv ClassResolver
	tagNames    TagNames
	classNames  ClassNames
	invalidator WriteInvalidator
	now         func() time.Time
}

// Option customizes a Service.
type Option func(*Service)

// WithTypeLookup wires the type existence/mid hook.
func WithTypeLookup(f TypeLookup) Option { return func(s *Service) { s.typeLookup = f } }

// WithPinyin wires the en-fallback transliteration. A nil func keeps the
// default ASCII-only fallback (so New(store, lookup, nil) behaves as before).
func WithPinyin(f PinyinFunc) Option {
	return func(s *Service) {
		if f != nil {
			s.pinyin = f
		}
	}
}

// WithPurify wires the HTML sanitizer. A nil func passes content through.
func WithPurify(f PurifyFunc) Option { return func(s *Service) { s.purify = f } }

// WithTagResolver wires the tag name→id resolver.
func WithTagResolver(f TagResolver) Option { return func(s *Service) { s.tagResolver = f } }

// WithClassResolver wires the class name→id resolver.
func WithClassResolver(f ClassResolver) Option { return func(s *Service) { s.classResolv = f } }

// WithTagNames wires the tag-name reader for detail.
func WithTagNames(f TagNames) Option { return func(s *Service) { s.tagNames = f } }

// WithClassNames wires the class-name reader for detail.
func WithClassNames(f ClassNames) Option { return func(s *Service) { s.classNames = f } }

// WithInvalidator injects the write-after invalidation sink.
func WithInvalidator(w WriteInvalidator) Option { return func(s *Service) { s.invalidator = w } }

// WithNow fixes the clock (deterministic tests).
func WithNow(f func() time.Time) Option {
	return func(s *Service) {
		if f != nil {
			s.now = f
		}
	}
}

// New returns a Service backed by store with the legacy positional wiring.
func New(store Store, typeLookup TypeLookup, pinyin PinyinFunc) *Service {
	return NewService(store, WithTypeLookup(typeLookup), WithPinyin(pinyin))
}

// NewService returns a Service backed by store, applying any options. The
// clock defaults to time.Now and a nil pinyin defaults to the ASCII-only
// fallback.
func NewService(store Store, opts ...Option) *Service {
	s := &Service{
		store:  store,
		now:    time.Now,
		pinyin: func(name string, maxLen int) string { return taxonomy.Pinyin(name, nil, maxLen) },
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// List returns a page of articles.
func (s *Service) List(ctx context.Context, f Filter, q Query) ([]ListItem, int64, error) {
	return s.store.List(ctx, f, q)
}

// Detail returns the full article (recycle-bin rows readable) plus its pages
// and the taxonomy/i18n/relations read from the related tables (empty when the
// store or reader hooks are not wired). A missing id yields ErrNotFound.
func (s *Service) Detail(ctx context.Context, id int32) (*Detail, error) {
	row, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}

	d := &Detail{Art: *row, Pages: row.Pages(), I18n: map[string]I18nEntry{}}

	if s.tagNames != nil {
		if tags, err := s.tagNames(ctx, MID, id); err != nil {
			return nil, err
		} else {
			d.Tags = tags
		}
	}
	if s.classNames != nil {
		if classes, err := s.classNames(ctx, MID, id); err != nil {
			return nil, err
		} else {
			d.Classes = classes
		}
	}
	if cs, ok := s.store.(ContentStore); ok {
		rows, err := cs.I18n(ctx, id)
		if err != nil {
			return nil, err
		}
		for lang, r := range rows {
			d.I18n[lang] = toI18nEntry(r)
		}
		if rels, err := cs.Relations(ctx, id); err != nil {
			return nil, err
		} else {
			d.Relations = rels
		}
	}

	return d, nil
}

// Create persists a new article plus its taxonomy/i18n/relations atomically.
func (s *Service) Create(ctx context.Context, in Input) (*Art, error) {
	return s.save(ctx, nil, in)
}

// Update rewrites the article identified by id. A missing or recycle-bin row
// yields ErrNotFound; an absent type_id keeps the current value.
func (s *Service) Update(ctx context.Context, id int32, in Input) (*Art, error) {
	return s.save(ctx, &id, in)
}

// save implements the shared create/update body: resolve the type, validate
// and merge every field, derive en/letter/blurb, resolve the taxonomy, then
// persist the main row + related rows atomically (when a ContentStore is wired)
// and fire the write-after invalidation.
func (s *Service) save(ctx context.Context, id *int32, in Input) (*Art, error) {
	isNew := id == nil

	var existing *Art
	if !isNew {
		cur, err := s.store.Find(ctx, *id)
		if err != nil {
			return nil, err
		}
		if cur == nil || cur.Recycled() {
			return nil, ErrNotFound
		}
		existing = cur
	}

	typeID, typeID1, err := s.resolveType(ctx, in.TypeID, existing, isNew)
	if err != nil {
		return nil, err
	}

	row, err := s.mergeMain(ctx, in, existing, isNew)
	if err != nil {
		return nil, err
	}
	row.ID = idOf(id, existing)
	row.TypeID = typeID
	row.TypeID1 = typeID1

	links, err := s.resolveLinks(ctx, in)
	if err != nil {
		return nil, err
	}

	if isNew {
		row.CreatedAt = s.now()
		row.UpdatedAt = row.CreatedAt
		var created *Art
		var err error
		if cs, ok := s.store.(ContentStore); ok {
			created, err = cs.CreateWithLinks(ctx, row, links)
		} else {
			created, err = s.store.Create(ctx, row)
		}
		if err != nil {
			return nil, err
		}
		s.afterWrite(ctx, created.ID, created.TypeID)
		return created, nil
	}

	row.UpdatedAt = existing.UpdatedAt
	if in.Uptime == nil || *in.Uptime {
		row.UpdatedAt = s.now()
	}
	row.CreatedAt = existing.CreatedAt
	row.RecycledAt = existing.RecycledAt
	var updated *Art
	if cs, ok := s.store.(ContentStore); ok {
		updated, err = cs.UpdateWithLinks(ctx, row, links)
	} else {
		updated, err = s.store.Update(ctx, row)
	}
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, ErrNotFound
	}
	s.afterWrite(ctx, updated.ID, updated.TypeID)
	return updated, nil
}

// mergeMain validates and merges every main-table field over the existing row.
func (s *Service) mergeMain(ctx context.Context, in Input, existing *Art, isNew bool) (*Art, error) {
	var err error
	row := &Art{
		GroupID: int32Val(in.GroupID, existing, func(a *Art) int32 { return a.GroupID }),
	}

	// Guarded string fields (trim + length + FormatCharGuard).
	if row.Sub, err = s.mergeStr(in.Sub, str(existing, "sub"), existing != nil, SubMaxLength, genericGuard); err != nil {
		return nil, err
	}
	if row.Color, err = s.mergeStr(in.Color, str(existing, "color"), existing != nil, ColorMaxLength, genericGuard); err != nil {
		return nil, err
	}
	if row.SourceName, err = s.mergeStr(in.SourceName, str(existing, "source_name"), existing != nil, SourceNameMaxLength, genericGuard); err != nil {
		return nil, err
	}
	if row.Author, err = s.mergeStr(in.Author, str(existing, "author"), existing != nil, AuthorMaxLength, genericGuard); err != nil {
		return nil, err
	}
	if row.Remarks, err = s.mergeStr(in.Remarks, str(existing, "remarks"), existing != nil, RemarksMaxLength, genericGuard); err != nil {
		return nil, err
	}
	if row.Tpl, err = s.mergeStr(in.Tpl, str(existing, "tpl"), existing != nil, TplMaxLength, genericGuard); err != nil {
		return nil, err
	}
	if row.Pwd, err = s.mergeStr(in.Pwd, str(existing, "pwd"), existing != nil, PwdMaxLength, genericGuard); err != nil {
		return nil, err
	}

	// pic/pic_thumb/pic_slide/pwd_url: guarded + URL scheme whitelist.
	if row.Pic, err = s.mergeStr(in.Pic, str(existing, "pic"), existing != nil, PicMaxLength, imageGuard); err != nil {
		return nil, err
	}
	if row.PicThumb, err = s.mergeStr(in.PicThumb, str(existing, "pic_thumb"), existing != nil, PicMaxLength, imageGuard); err != nil {
		return nil, err
	}
	if row.PicSlide, err = s.mergeStr(in.PicSlide, str(existing, "pic_slide"), existing != nil, PicMaxLength, imageGuard); err != nil {
		return nil, err
	}
	if row.PwdURL, err = s.mergeStr(in.PwdURL, str(existing, "pwd_url"), existing != nil, PwdURLMaxLength, genericGuard); err != nil {
		return nil, err
	}

	// Uint fields.
	if row.Level, err = mergeUint(in.Level, int8Val(existing, "level"), existing != nil, LevelMax); err != nil {
		return nil, err
	}
	if row.IsLocked, err = mergeUint(in.IsLocked, int8Val(existing, "is_locked"), existing != nil, IsLockedMax); err != nil {
		return nil, err
	}
	if row.GroupID, err = mergeUint32(in.GroupID, existing, func(a *Art) int32 { return a.GroupID }, GroupIDMax); err != nil {
		return nil, err
	}
	if row.Points, err = mergeUint32(in.Points, existing, func(a *Art) int32 { return a.Points }, PointsMax); err != nil {
		return nil, err
	}
	if row.PointsDetail, err = mergeUint32(in.PointsDetail, existing, func(a *Art) int32 { return a.PointsDetail }, PointsDetailMax); err != nil {
		return nil, err
	}

	// jump_url: URL_OR_EMPTY.
	if row.JumpURL, err = mergeURL(in.JumpURL, str(existing, "jump_url"), existing != nil, JumpURLMaxLength); err != nil {
		return nil, err
	}

	// pic_screenshot.
	if row.PicScreenshot, err = s.mergeScreenshots(in.PicScreenshot, existing); err != nil {
		return nil, err
	}

	// name (required, non-empty after trim).
	if row.Name, err = s.mergeStr(in.Name, str(existing, "name"), existing != nil, NameMaxLength, genericGuard); err != nil {
		return nil, err
	}
	if strings.Trim(row.Name, phpTrimChars) == "" {
		return nil, ErrValidationFailed
	}

	// en / letter / blurb.
	if row.En, err = s.mergeStr(in.En, str(existing, "en"), existing != nil, EnMaxLength, genericGuard); err != nil {
		return nil, err
	}
	if row.Letter, err = s.mergeStr(in.Letter, str(existing, "letter"), existing != nil, LetterMaxLength, genericGuard); err != nil {
		return nil, err
	}
	if row.Blurb, err = s.mergeStr(in.Blurb, str(existing, "blurb"), existing != nil, BlurbMaxLength, genericGuard); err != nil {
		return nil, err
	}

	// pages (required): validate + sanitize + join.
	pages, err := s.normalizePages(in.Pages)
	if err != nil {
		return nil, err
	}
	row.Title, row.Note, row.Content = joinPages(pages)

	row.En = s.resolveEn(row.En, row.Name)
	row.Letter = resolveLetter(row.Letter, row.En)
	row.Blurb = resolveBlurb(row.Blurb, pages)

	// status.
	if row.Status, err = mergeStatus(in.Status, int8Val(existing, "status"), existing != nil); err != nil {
		return nil, err
	}

	// Counter fields are only written when submitted (issue #2310).
	row.Hits = counterVal(in.Hits, existing, func(a *Art) int32 { return a.Hits })
	row.HitsDay = counterVal(in.HitsDay, existing, func(a *Art) int32 { return a.HitsDay })
	row.HitsWeek = counterVal(in.HitsWeek, existing, func(a *Art) int32 { return a.HitsWeek })
	row.HitsMonth = counterVal(in.HitsMonth, existing, func(a *Art) int32 { return a.HitsMonth })
	row.Up = counterVal(in.Up, existing, func(a *Art) int32 { return a.Up })
	row.Down = counterVal(in.Down, existing, func(a *Art) int32 { return a.Down })
	row.ScoreAll = counterVal(in.ScoreAll, existing, func(a *Art) int32 { return a.ScoreAll })
	row.ScoreNum = counterVal(in.ScoreNum, existing, func(a *Art) int32 { return a.ScoreNum })
	if in.Score != nil {
		if *in.Score < 0 || *in.Score > 10 {
			return nil, ErrValidationFailed
		}
		row.Score = round1(*in.Score)
	} else if existing != nil {
		row.Score = existing.Score
	}

	return row, nil
}

// resolveLinks resolves the submitted tags/classes/i18n/relations into the
// atomic write payload.
func (s *Service) resolveLinks(ctx context.Context, in Input) (Links, error) {
	links := Links{}

	// tags/classes: full replace on every save; absent → empty → cleared
	// (v11 TagService::resolveIds([]) + attachIds([]) clears).
	if s.tagResolver != nil {
		ids, err := s.tagResolver(ctx, in.Tags)
		if err != nil {
			return Links{}, err
		}
		links.TagIDs = ids
	}
	if s.classResolv != nil {
		ids, err := s.classResolv(ctx, MID, in.Classes)
		if err != nil {
			return Links{}, err
		}
		links.ClassIDs = ids
	}

	// i18n: present → normalize; absent (nil map) → keep.
	if in.I18n != nil {
		norm, err := s.normalizeI18n(in.I18n)
		if err != nil {
			return Links{}, err
		}
		links.I18n = norm
	}

	// relations: present → normalize; absent (nil slice) → keep.
	if in.Relations != nil {
		norm, err := relations.Normalize(ctx, in.Relations, []relations.Mid{relations.MidVod, relations.MidArt}, nil)
		if err != nil {
			return Links{}, err
		}
		links.Relations = &norm
	}

	return links, nil
}

// normalizeI18n normalizes the submitted i18n map into stored rows: a nil
// language entry marks deletion; the seven scalar fields are guarded and the
// content is sanitized.
func (s *Service) normalizeI18n(raw map[string]*I18nInput) (map[string]*I18nRow, error) {
	out := make(map[string]*I18nRow, len(raw))
	for lang, in := range raw {
		if in == nil {
			out[lang] = nil
			continue
		}
		row := &I18nRow{}
		var err error
		if row.Name, err = guardString(in.Name, NameMaxLength); err != nil {
			return nil, err
		}
		if row.Sub, err = guardString(in.Sub, SubMaxLength); err != nil {
			return nil, err
		}
		if row.Blurb, err = guardString(in.Blurb, BlurbMaxLength); err != nil {
			return nil, err
		}
		if row.Remarks, err = guardString(in.Remarks, RemarksMaxLength); err != nil {
			return nil, err
		}
		if s.purify != nil {
			row.Content = s.purify(in.Content)
		} else {
			row.Content = in.Content
		}
		if row.Tag, err = guardString(in.Tag, TagMaxLength); err != nil {
			return nil, err
		}
		if row.Class, err = guardString(in.Class, ClassMaxLength); err != nil {
			return nil, err
		}
		// title/note are $$$-joined page translations; v11 normalizePages sums
		// the pre-sanitize bytes of title+note+content across pages against the
		// MEDIUMTEXT ceiling and throws ArtContentTooLarge (422, not 500).
		if len(in.Title)+len(in.Note)+len(in.Content) > MaxCombinedContentBytes {
			return nil, ErrContentTooLarge
		}
		row.Title = in.Title
		row.Note = in.Note
		out[lang] = row
	}
	return out, nil
}

// mergeStr applies a guarded-string merge (trim + length + FormatCharGuard),
// then an optional URL-scheme guard when the submitted value is non-empty.
func (s *Service) mergeStr(p *string, existing string, hasExisting bool, maxLen int, scheme guardKind) (string, error) {
	if p == nil {
		if hasExisting {
			return existing, nil
		}
		return "", nil
	}
	v, err := guardString(*p, maxLen)
	if err != nil {
		return "", err
	}
	if scheme == imageGuard && v != "" && !allowedScheme(v, imageSchemes) {
		return "", ErrValidationFailed
	}
	if scheme == genericGuard && v != "" && !allowedScheme(v, genericSchemes) {
		return "", ErrValidationFailed
	}
	return v, nil
}

// guardKind selects whether a string field gets a URL-scheme guard.
type guardKind int

const (
	noGuard guardKind = iota
	imageGuard
	genericGuard
)

// guardString trims, then rejects an over-long value or a FormatCharGuard
// disallowed character.
func guardString(s string, maxLen int) (string, error) {
	v := strings.Trim(s, phpTrimChars)
	if utf8.RuneCountInString(v) > maxLen || hasDisallowedChar(v) {
		return "", ErrValidationFailed
	}
	return v, nil
}

// mergeUint implements v11 mergeUint for int8 fields.
func mergeUint(p *int8, existing int8, hasExisting bool, max int8) (int8, error) {
	if p == nil {
		if hasExisting {
			return existing, nil
		}
		return 0, nil
	}
	if *p < 0 || *p > max {
		return 0, ErrValidationFailed
	}
	return *p, nil
}

// mergeUint32 implements v11 mergeUint for int32-width unsigned fields.
func mergeUint32(p *int32, existing *Art, get func(*Art) int32, max int32) (int32, error) {
	if p == nil {
		if existing != nil {
			return get(existing), nil
		}
		return 0, nil
	}
	if *p < 0 || *p > max {
		return 0, ErrValidationFailed
	}
	return *p, nil
}

// mergeURL implements v11 mergeUrl (URL_OR_EMPTY).
func mergeURL(p *string, existing string, hasExisting bool, maxLen int) (string, error) {
	if p == nil {
		if hasExisting {
			return existing, nil
		}
		return "", nil
	}
	v := *p
	if utf8.RuneCountInString(v) > maxLen || !jumpURLAllowed(v) {
		return "", ErrValidationFailed
	}
	return v, nil
}

// mergeStatus resolves the 0/1 status switch.
func mergeStatus(p *int8, existing int8, hasExisting bool) (int8, error) {
	if p == nil {
		if hasExisting {
			return existing, nil
		}
		return 0, nil
	}
	if *p < 0 || *p > StatusMax {
		return 0, ErrValidationFailed
	}
	return *p, nil
}

// counterVal returns the submitted counter value, or the existing value when
// absent (zero on create), mirroring issue #2310.
func counterVal(p *int32, existing *Art, get func(*Art) int32) int32 {
	if p != nil {
		return *p
	}
	if existing != nil {
		return get(existing)
	}
	return 0
}

// resolveType implements v11 ArtService::resolveType.
func (s *Service) resolveType(ctx context.Context, typeID *int32, existing *Art, isNew bool) (int32, int32, error) {
	if typeID != nil {
		if *typeID <= 0 {
			return 0, 0, ErrValidationFailed
		}
		t, err := s.lookupType(ctx, *typeID)
		if err != nil {
			return 0, 0, err
		}
		if t == nil || t.Mid != MID {
			return 0, 0, ErrTypeInvalid
		}
		return *typeID, t.Pid, nil
	}
	if isNew {
		return 0, 0, ErrValidationFailed
	}
	return existing.TypeID, existing.TypeID1, nil
}

// lookupType runs the injected type hook (or skips it in contract-test mode).
func (s *Service) lookupType(ctx context.Context, id int32) (*TypeRef, error) {
	if s.typeLookup == nil {
		return &TypeRef{ID: id, Mid: MID}, nil
	}
	return s.typeLookup(ctx, id)
}

// resolveEn falls back to pinyin(name) when en is empty.
func (s *Service) resolveEn(en, name string) string {
	if en == "" {
		return s.pinyin(name, EnMaxLength)
	}
	return en
}

// normalizePages validates the pages (structure, lengths, per-page/combined
// byte caps) and sanitizes each page's content via the injected PurifyFunc.
func (s *Service) normalizePages(pages []PageInput) ([]PageInput, error) {
	if len(pages) < 1 {
		return nil, ErrValidationFailed
	}
	if len(pages) > MaxPages {
		return nil, ErrValidationFailed
	}

	// First pass: structure + lengths + combined pre-sanitize byte count.
	normalized := make([]PageInput, 0, len(pages))
	combined := 0
	for _, p := range pages {
		if strings.Contains(p.Title, article.Separator) ||
			strings.Contains(p.Note, article.Separator) ||
			strings.Contains(p.Content, article.Separator) {
			return nil, ErrValidationFailed
		}
		title := strings.Trim(p.Title, phpTrimChars)
		if utf8.RuneCountInString(title) > MaxPageTitleLength || hasDisallowedChar(title) {
			return nil, ErrValidationFailed
		}
		note := strings.Trim(p.Note, phpTrimChars)
		if utf8.RuneCountInString(note) > MaxPageNoteLength || hasDisallowedChar(note) {
			return nil, ErrValidationFailed
		}
		if len(p.Content) > MaxPageContentBytes {
			return nil, ErrValidationFailed
		}
		combined += len(title) + len(note) + len(p.Content)
		if combined > MaxCombinedContentBytes {
			return nil, ErrContentTooLarge
		}
		normalized = append(normalized, PageInput{Title: title, Note: note, Content: p.Content})
	}

	// Second pass: sanitize content.
	out := make([]PageInput, len(normalized))
	for i, p := range normalized {
		out[i] = p
		if s.purify != nil {
			out[i].Content = s.purify(p.Content)
		}
	}
	return out, nil
}

// mergeScreenshots validates and normalizes pic_screenshot (bare URL or
// {name, url}; name must not contain v10 separators '$'/'#').
func (s *Service) mergeScreenshots(p *[]Screenshot, existing *Art) ([]Screenshot, error) {
	if p == nil {
		if existing != nil {
			return append([]Screenshot(nil), existing.PicScreenshot...), nil
		}
		return nil, nil
	}
	if len(*p) > 50 {
		return nil, ErrValidationFailed
	}
	out := make([]Screenshot, 0, len(*p))
	for _, shot := range *p {
		name := strings.Trim(shot.Name, phpTrimChars)
		if utf8.RuneCountInString(name) > ScreenshotNameMaxLen || strings.ContainsAny(name, "$#") {
			return nil, ErrValidationFailed
		}
		url := strings.Trim(shot.URL, phpTrimChars)
		if utf8.RuneCountInString(url) > ScreenshotMaxLength || hasDisallowedChar(url) {
			return nil, ErrValidationFailed
		}
		if url != "" && !allowedScheme(url, genericSchemes) {
			return nil, ErrValidationFailed
		}
		out = append(out, Screenshot{Name: name, URL: url})
	}
	return out, nil
}

// afterWrite fires the write-after invalidation for a committed create/update.
func (s *Service) afterWrite(ctx context.Context, id, typeID int32) {
	if s.invalidator == nil {
		return
	}
	_ = s.invalidator.BumpDomain(ctx, CacheDomain)
	_ = s.invalidator.InvalidateContent(ctx, CacheDomain, id, &typeID)
	s.invalidator.SyncMeili(ctx, int(MID), []int32{id})
}

// toI18nEntry formats a stored i18n row into the detail view.
func toI18nEntry(r I18nRow) I18nEntry {
	return I18nEntry{
		Name:    r.Name,
		Sub:     r.Sub,
		Blurb:   r.Blurb,
		Remarks: r.Remarks,
		Content: r.Content,
		Tag:     r.Tag,
		Class:   r.Class,
		Title:   r.Title,
		Note:    r.Note,
	}
}

// resolveLetter derives the first-letter index from en.
func resolveLetter(letter, en string) string {
	if letter != "" {
		return letter
	}
	if en == "" {
		return ""
	}
	r, _ := utf8.DecodeRuneInString(en)
	c := unicode.ToUpper(r)
	if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
		return string(c)
	}
	return ""
}

// resolveBlurb falls back to the whitespace-collapsed page contents.
func resolveBlurb(blurb string, pages []PageInput) string {
	if strings.TrimSpace(blurb) != "" {
		return blurb
	}
	var sb strings.Builder
	for i, p := range pages {
		if i > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteString(p.Content)
	}
	plain := strings.Join(strings.Fields(sb.String()), " ")
	return truncateRunes(plain, 100)
}

// joinPages joins the page triples into the $$$-joined columns.
func joinPages(pages []PageInput) (title, note, content string) {
	titles := make([]string, len(pages))
	notes := make([]string, len(pages))
	contents := make([]string, len(pages))
	for i, p := range pages {
		titles[i] = p.Title
		notes[i] = p.Note
		contents[i] = p.Content
	}
	return strings.Join(titles, article.Separator),
		strings.Join(notes, article.Separator),
		strings.Join(contents, article.Separator)
}

// PageCount computes the list page_count from the content column.
func PageCount(content string) int {
	if content == "" {
		return 0
	}
	return strings.Count(content, article.Separator) + 1
}

// hasDisallowedChar is the FormatCharGuard subset.
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r == 0x200C || r == 0x200D || r == 0x00AD {
			continue
		}
		if unicode.In(r, unicode.Cf) {
			return true
		}
	}
	return false
}

// allowedScheme reports whether a URL passes the scheme whitelist: a value
// without a protocol header is always allowed; a value with one is allowed only
// when the lowercased scheme is in allowed.
func allowedScheme(url string, allowed map[string]bool) bool {
	scheme := extractScheme(url)
	if scheme == "" {
		return true
	}
	return allowed[strings.ToLower(scheme)]
}

// extractScheme returns the leading protocol scheme of s (before ':'), or "".
func extractScheme(s string) string {
	if s == "" || !isAlpha(s[0]) {
		return ""
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == ':' {
			return s[:i]
		}
		if !isAlpha(c) && !isDigit(c) && c != '+' && c != '.' && c != '-' {
			return ""
		}
	}
	return ""
}

func isAlpha(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// jumpURLAllowed reports whether v matches URL_OR_EMPTY.
func jumpURLAllowed(v string) bool {
	if v == "" {
		return true
	}
	if httpURLRe.MatchString(v) {
		return true
	}
	if v[0] != '/' {
		return false
	}
	if len(v) >= 2 && (v[1] == '/' || v[1] == '\\') {
		return false
	}
	for _, r := range v[1:] {
		if unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

// truncateRunes truncates s to at most n runes.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// round1 rounds f to one decimal (v11 round(score, 1)).
func round1(f float64) float64 {
	return float64(int(f*10+0.5)) / 10
}

func idOf(id *int32, existing *Art) int32 {
	if id != nil {
		return *id
	}
	if existing != nil {
		return existing.ID
	}
	return 0
}

func str(existing *Art, field string) string {
	if existing == nil {
		return ""
	}
	switch field {
	case "sub":
		return existing.Sub
	case "color":
		return existing.Color
	case "source_name":
		return existing.SourceName
	case "author":
		return existing.Author
	case "remarks":
		return existing.Remarks
	case "tpl":
		return existing.Tpl
	case "pwd":
		return existing.Pwd
	case "pic":
		return existing.Pic
	case "pic_thumb":
		return existing.PicThumb
	case "pic_slide":
		return existing.PicSlide
	case "pwd_url":
		return existing.PwdURL
	case "jump_url":
		return existing.JumpURL
	case "name":
		return existing.Name
	case "en":
		return existing.En
	case "letter":
		return existing.Letter
	case "blurb":
		return existing.Blurb
	default:
		return ""
	}
}

func int8Val(existing *Art, field string) int8 {
	if existing == nil {
		return 0
	}
	switch field {
	case "level":
		return existing.Level
	case "is_locked":
		return existing.IsLocked
	case "status":
		return existing.Status
	default:
		return 0
	}
}

func int32Val(p *int32, existing *Art, get func(*Art) int32) int32 {
	if p != nil {
		return *p
	}
	if existing != nil {
		return get(existing)
	}
	return 0
}
