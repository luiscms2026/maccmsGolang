// Package actor implements the D03 catalog actor CRUD slice — List/Detail/
// Create/Update on the `actor` table (演员/人物) — mirroring v11 ActorService
// (app/common/service/ActorService.php) and the admin list filter
// (app/common/service/ActorListFilter.php). It replaces the earlier
// visibility-only slice with the full v11 write/read field set.
//
// The rules reproduced here are the ones the MOD01 task's acceptance surface
// requires:
//
//   - List filters by recycle-bin visibility (recycle=false hides recycled
//     rows) plus the type_id (type_id OR type_id_1), status, level, pic
//     ("empty" only) and wd (name/en/alias substring) filters, and returns a
//     `updated_at DESC, id DESC` page with a total count.
//   - type_id is required on create (absent → validation_failed) and, when
//     provided, must be a positive id that hits the `type` table with
//     mid == MID (otherwise actor_type_invalid); type_id_1 is derived from the
//     type's pid. On update an absent type_id keeps the current value and
//     type_id_1, so re-submitting the same type_id is idempotent.
//   - name is required (trimmed non-empty); en falls back to pinyin(name) when
//     empty and a transliterator is wired; letter falls back to the uppercased
//     first rune of en; blurb falls back to the whitespace-collapsed content
//     truncated to 100 runes.
//   - the scalar string fields are trimmed and FormatCharGuard-checked; pic is
//     additionally scheme-checked (http/https/mac); jump_url is URL_OR_EMPTY;
//     content is byte-length capped at 65535 and passed through the injected
//     sanitizer; made_at is a three-state nullable datetime; level/is_locked/
//     status are strict-uint ranges.
//
// Persistence is expressed through the Store interface so a GORM adapter
// (gorm_store.go) can plug the real `actor` table; MemoryStore (store.go)
// backs tests and local dev. The type existence check is injected as
// TypeLookup; the en transliteration as PinyinFunc; the content sanitizer as
// PurifyFunc. A nil hook skips that concern (contract-test / no-dependency
// mode), matching the sibling catalog slices.
//
// Out of scope for this slice and left to other tasks / the integrator:
//   - recycle/restore/physical delete → the shared RecycleBinService
//     (service/catalog/content), already wired by the HTTP adapter;
//   - tags/classes write-back (TagService/KlassService, mid=8) and the actor_i18n
//     read/write (ContentI18nRepository) — the `tags`/`classes`/`i18n` request
//     keys are not accepted here and the HTTP adapter rejects them as unknown
//     keys (422) rather than silently dropping them;
//   - the cloud `uptag` overwrite (issue #277) needs the AutoTagService and is
//     not accepted;
//   - the pic=external/sync_failed list filters (disk image cleaner /
//     image_sync_failure) and the ChineseVariants 繁简变体 expansion of `wd`
//     (here a plain case-insensitive substring match) — cross-domain concerns;
//   - the cache bumpDomain('actor') / Meili sync / page-cache invalidation that
//     v11 fires after a successful save, plus the full HtmlSanitizer +
//     ContentProtocol::imgSrcToMac content pipeline (the PurifyFunc hook is the
//     boundary) — left to the integrator.
//
// Tests run against the in-memory store and synthetic hooks only; no database,
// network or real data is involved.
package actor

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/i18n"
	"github.com/flipped-aurora/gin-vue-admin/server/service/imageurl"
	"gorm.io/gorm"
)

// MID is the actor module id shared by the type / content_tag / content_class
// tables (v11 ActorService::MID = 8).
const MID int8 = 8

// MaxTags / MaxClasses cap the v11 tags/classes name lists (ActorService::
// MAX_TAGS / MAX_CLASSES).
const (
	MaxTags    = 50
	MaxClasses = 20
)

// CacheDomain is the cache-version / page-cache domain of the actor module
// (v11 calls RecycleBinService / CacheKey::bumpDomain with 'actor').
const CacheDomain = "actor"

// Column widths of the writable `actor` fields, mirroring the v11 migration
// (20260910000007_create_actor_topic_website_live_tables.php:15) and
// ActorService::STRING_FIELDS / UINT_FIELDS / URL_OR_EMPTY.
const (
	NameMaxLength      = 255
	EnMaxLength        = 255
	AliasMaxLength     = 255
	LetterMaxLength    = 1
	SexMaxLength       = 1
	ColorMaxLength     = 6
	PicMaxLength       = 1024
	BlurbMaxLength     = 255
	RemarksMaxLength   = 100
	AreaMaxLength      = 20
	HeightMaxLength    = 10
	WeightMaxLength    = 10
	BirthdayMaxLength  = 10
	BirthAreaMaxLength = 20
	BloodMaxLength     = 10
	StarsignMaxLength  = 10
	SchoolMaxLength    = 20
	WorksMaxLength     = 255
	TplMaxLength       = 30
	JumpURLMaxLength   = 150
	// ContentMaxBytes is actor.content (and actor_i18n.content) — a TEXT column
	// capped at 65535 bytes (not MEDIUMTEXT like art/vod).
	ContentMaxBytes = 65535
	// LevelMax is the tinyint column width of actor.level (0..9).
	LevelMax = 9
	// IsLockedMax is the tinyint column width of actor.is_locked (0..1).
	IsLockedMax = 1
	// StatusMax is the tinyint column width of actor.status (0..1).
	StatusMax = 1
)

// phpTrimChars is PHP trim()'s default character list, used by the
// trim-then-validate string fields.
const phpTrimChars = " \t\n\r\x00\x0B"

// imageSchemes is the scheme whitelist for actor.pic (v11
// UrlSchemeGuard::IMAGE_URL_SCHEMES): generic http/https plus v10's `mac:`
// placeholder protocol.
var imageSchemes = map[string]bool{"http": true, "https": true, "mac": true}

// httpURLRe matches the v11 URL_OR_EMPTY "https?://\S+" branch (jump_url).
var httpURLRe = regexp.MustCompile(`^https?://\S+$`)

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to responses (validation_failed
// and actor_type_invalid are 422; not_found is 404).
const (
	CodeValidationFailed = "validation_failed"
	CodeActorTypeInvalid = "actor_type_invalid"
	CodeNotFound         = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("actor: validation_failed")
	ErrTypeInvalid      = errors.New("actor: actor_type_invalid")
	ErrNotFound         = errors.New("actor: not_found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrTypeInvalid):
		return CodeActorTypeInvalid
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// Opt is a three-state optional value for partial-update inputs, mirroring
// v11's `array_key_exists($key, $data)` + `$data[$key] === null` distinction:
// a field is absent (not submitted), null (submitted as explicit null), or a
// concrete value.
type Opt[T any] struct {
	set   bool
	valid bool
	value T
}

// Absent returns an Opt marking the field "not submitted".
func Absent[T any]() Opt[T] { return Opt[T]{} }

// Null returns an Opt marking the field "submitted as explicit null".
func Null[T any]() Opt[T] { return Opt[T]{set: true} }

// Some returns an Opt carrying a concrete value.
func Some[T any](v T) Opt[T] { return Opt[T]{set: true, valid: true, value: v} }

// Present reports whether the field was submitted (as null or a value).
func (o Opt[T]) Present() bool { return o.set }

// IsNull reports whether the field was submitted as explicit null.
func (o Opt[T]) IsNull() bool { return o.set && !o.valid }

// Value returns the concrete value and whether one is present.
func (o Opt[T]) Value() (T, bool) { return o.value, o.valid }

// TypeRef is the minimal `type` row needed by the type_id resolution: the
// identity, the module (mid) and the parent (pid, used to derive type_id_1).
type TypeRef struct {
	ID  int32
	Mid int8
	Pid int32
}

// TypeLookup reports the type row with the given id. A nil hook skips the
// row-existence/mid check (contract-test mode); a (nil, nil) result means the
// type does not exist. The DB-backed integration layer (gorm_store.go) supplies
// the real `type` table lookup.
type TypeLookup func(ctx context.Context, id int32) (*TypeRef, error)

// PinyinFunc transliterates a name into its pinyin/alias bounded to maxLen
// runes, mirroring v11 Pinyin::get (used for the en fallback). A nil func means
// the transliteration dependency is not wired yet and yields "" for every name
// (the integrator wires the real pinyin table).
type PinyinFunc func(name string, maxLen int) string

// PurifyFunc sanitizes one raw HTML fragment, mirroring v11
// HtmlSanitizer::purify (used for content). A nil func means the sanitizer is
// not wired yet and yields the raw value.
type PurifyFunc func(s string) string

// WriteInvalidator is the write-after cache/index invalidation sink for actor
// create/update, mirroring v11 ActorService::save's tail:
//
//   - CacheKey::bumpDomain('actor') — bumps the actor content-list cache
//     version (the domain here is always CacheDomain);
//   - PageCacheInvalidator::invalidateContent('actor', id, type_id) — drops
//     content:actor:{id}, category:actor:{type_id} and home page-cache tags;
//   - MeiliSyncService::syncOne(MeiliMid::ACTOR, id) — best-effort mid=8
//     incremental sync.
//
// The real Valkey domain bumper, page-cache invalidator and Meili client are
// wired by the integrator (待联调); a nil WriteInvalidator is a no-op and a
// failed invalidation is swallowed here (the write is already committed and
// must not be undone by a cache failure — the public read path degrades to a
// direct query).
type WriteInvalidator interface {
	// BumpDomain bumps the named cache-version domain (v11 CacheKey::bumpDomain).
	BumpDomain(ctx context.Context, domain string) error
	// InvalidateContent drops the content/category/home page-cache tags for one
	// content id (v11 PageCacheInvalidator::invalidateContent). categoryID may
	// be nil when no category is known.
	InvalidateContent(ctx context.Context, domain string, id int32, categoryID *int32) error
	// SyncMeili triggers the best-effort incremental Meili sync for the given
	// module and ids (v11 MeiliSyncService::syncOne/syncMany). It never fails.
	SyncMeili(ctx context.Context, mid int, ids []int32)
}

// Actor is the full `actor` main-table row. The writable scalar fields are
// grouped first; the statistics and timestamps are read-only to this slice
// (maintained by hit/score jobs, the recycle bin or the database clock).
type Actor struct {
	// writable (plus type_id_1, derived from the type's pid)
	ID        int32
	TypeID    int32
	TypeID1   int32
	Name      string
	En        string
	Alias     string
	Sex       string
	Color     string
	Pic       string
	Blurb     string
	Remarks   string
	Area      string
	Height    string
	Weight    string
	Birthday  string
	BirthArea string
	Blood     string
	Starsign  string
	School    string
	Works     string
	Level     int8
	IsLocked  int8
	Letter    string
	Tpl       string
	JumpURL   string
	Content   string
	MadeAt    *time.Time
	Status    int8
	// read-only
	Hits       uint32
	HitsDay    int32
	HitsWeek   int32
	HitsMonth  int32
	Score      float64
	ScoreAll   int32
	ScoreNum   int32
	Up         int32
	Down       int32
	HitsAt     *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
	RecycledAt *time.Time
	// cross-table (populated by Detail via the taxonomy reader when wired)
	Tags    []string
	Classes []string
	I18n    []I18nRow
}

// Recycled reports whether the actor is currently in the recycle bin.
func (a Actor) Recycled() bool { return a.RecycledAt != nil }

// ListItem is one row of the admin actor list, matching v11 ActorService::list
// `items` (reduced: no blurb/content/etc.).
type ListItem struct {
	ID         int32
	TypeID     int32
	TypeID1    int32
	Name       string
	En         string
	Status     int8
	Level      int8
	IsLocked   int8
	Pic        string
	Hits       uint32
	HitsDay    int32
	HitsWeek   int32
	HitsMonth  int32
	UpdatedAt  time.Time
	RecycledAt *time.Time
}

// Filter is the admin list filter (ActorListFilter). All fields are optional
// (nil = no constraint). Recycle switches between the visible (false) and
// recycle-bin (true) sets. Pic is limited to "empty" here; the "external" /
// "sync_failed" values need cross-table/service wiring (disk image cleaner,
// image_sync_failure) and are rejected by the HTTP adapter.
type Filter struct {
	TypeID  *int32
	Status  *int8
	Level   *int8
	Pic     *string
	Wd      *string
	Recycle bool
}

// Query is the pagination part of List. Actor list has no order/repeat params
// (ActorListValidate only declares page/per_page/recycle).
type Query struct {
	Page    int
	PerPage int
}

// Input is the create/update payload for the writable `actor` fields (v11
// ActorWriteRequest minus tags/classes/i18n/uptag, which are cross-service and
// not accepted). A nil pointer/Opt.Absent means "not submitted" (keep the
// current value on update, use the zero value on create). Uptime mirrors
// issue #798: when false on update, updated_at is not refreshed.
type Input struct {
	Uptime    *bool
	TypeID    Opt[int32]
	Name      Opt[string]
	En        Opt[string]
	Alias     Opt[string]
	Sex       Opt[string]
	Color     Opt[string]
	Pic       Opt[string]
	Blurb     Opt[string]
	Remarks   Opt[string]
	Area      Opt[string]
	Height    Opt[string]
	Weight    Opt[string]
	Birthday  Opt[string]
	BirthArea Opt[string]
	Blood     Opt[string]
	Starsign  Opt[string]
	School    Opt[string]
	Works     Opt[string]
	Level     Opt[int8]
	IsLocked  Opt[int8]
	Letter    Opt[string]
	Tpl       Opt[string]
	JumpURL   Opt[string]
	Content   Opt[string]
	MadeAt    Opt[time.Time]
	Status    Opt[int8]
	// Tags / Classes are the v11 normalized name lists (mid=8), attached to
	// content_tag / content_class after the actor row is written.
	Tags    []string
	Classes []string
	// I18n is the raw actor_i18n payload (map[lang] -> fields map or null),
	// normalized and validated by Manager.save (v11 ContentI18nRepository::
	// normalize). A nil/absent value means no translation rows are touched.
	I18n map[string]any
}

// I18nRow is one actor_i18n row for a language (v11 ActorService::I18N_FIELDS).
// Only the fields present in the map are written. Delete marks an explicit
// "remove this language translation" (v11 i18n[lang] = null, issue #790).
type I18nRow struct {
	Lang      string
	Delete    bool
	Name      string
	Alias     string
	Blurb     string
	Content   string
	Area      string
	BirthArea string
	Starsign  string
	School    string
	Remarks   string
	Works     string
	Tag       string
	Class     string
}

// Store is the persistence boundary for the actor CRUD slice. A GORM adapter
// (gorm_store.go) implements it in production against the `actor` table;
// MemoryStore (store.go) backs tests and local dev.
type Store interface {
	// Find returns the full actor row by id, or nil when it does not exist.
	// Recycle-bin rows are returned too (detail reads them and the update guard
	// rejects them).
	Find(ctx context.Context, id int32) (*Actor, error)
	// List returns the page of list items matching f and q, plus the total
	// count. Visibility (recycled_at) and all filters are applied by the store
	// (the SQL concern) in `updated_at DESC, id DESC` order.
	List(ctx context.Context, f Filter, q Query) ([]ListItem, int64, error)
	// Create inserts a new row (writable fields + created_at/updated_at) and
	// returns the persisted row with its assigned id.
	Create(ctx context.Context, a *Actor) (*Actor, error)
	// Update persists the writable fields of a onto the row identified by a.ID
	// and refreshes updated_at (when the service set it). It must not change
	// the read-only stats, created_at or recycled_at. It is only called for a
	// visible row the service already loaded via Find; a missing row yields
	// (nil, nil).
	Update(ctx context.Context, a *Actor) (*Actor, error)
}

// Manager implements the D03 actor CRUD slice.
type Manager struct {
	store          Store
	typeLookup     TypeLookup
	pinyin         PinyinFunc
	purify         PurifyFunc
	taxonomy       TaxonomyWriter
	taxonomyReader TaxonomyReader
	txDB           *gorm.DB
	now            func() time.Time
	invalidator    WriteInvalidator
}

// Option customizes a Manager.
type Option func(*Manager)

// WithNow sets the clock used for created_at/updated_at (deterministic tests).
func WithNow(f func() time.Time) Option {
	return func(m *Manager) {
		if f != nil {
			m.now = f
		}
	}
}

// WithTypes wires the type_id existence/mid hook. A nil func disables it.
func WithTypes(f TypeLookup) Option { return func(m *Manager) { m.typeLookup = f } }

// WithPinyin wires the en-fallback transliteration. A nil func disables it.
func WithPinyin(f PinyinFunc) Option { return func(m *Manager) { m.pinyin = f } }

// WithPurify wires the content sanitizer. A nil func passes content through.
func WithPurify(f PurifyFunc) Option { return func(m *Manager) { m.purify = f } }

// StoreTx is the optional atomic-save capability: a GORM store that can run its
// create/update within a caller-supplied transaction (used by the production
// wiring so the actor row and the taxonomy/i18n write commit together, matching
// v11 ActorService::save's single Db::transaction).
type StoreTx interface {
	CreateTx(ctx context.Context, tx *gorm.DB, a *Actor) (*Actor, error)
	UpdateTx(ctx context.Context, tx *gorm.DB, a *Actor) (*Actor, error)
}

// TaxonomyWriter writes the actor's tags / classes (content_tag / content_class
// for mid=8) and actor_i18n rows after the actor row. A nil writer skips the
// cross-service taxonomy/i18n write (contract-test mode).
type TaxonomyWriter interface {
	WriteActorTaxonomy(ctx context.Context, actorID int32, tags, classes []string, i18n []I18nRow) error
}

// TaxonomyWriterTx is the optional atomic-save capability of a GORM taxonomy
// writer.
type TaxonomyWriterTx interface {
	WriteActorTaxonomyTx(ctx context.Context, tx *gorm.DB, actorID int32, tags, classes []string, i18n []I18nRow) error
}

// TaxonomyReader reads the actor's persisted tags / classes / i18n rows (used
// by Detail to return the v11 detail contract). A nil reader leaves the
// cross-table fields empty.
type TaxonomyReader interface {
	ReadActorTaxonomy(ctx context.Context, actorID int32) (tags, classes []string, i18n []I18nRow, err error)
}

// WithInvalidator injects the write-after cache/index invalidation sink. A nil
// sink is a no-op.
func WithInvalidator(w WriteInvalidator) Option {
	return func(m *Manager) { m.invalidator = w }
}

// WithTaxonomy wires the tags/classes/i18n write-after sink. A nil writer skips
// it (the actor row itself is still persisted). When the writer also implements
// TaxonomyReader, the same object serves the Detail read path.
func WithTaxonomy(w TaxonomyWriter) Option {
	return func(m *Manager) {
		m.taxonomy = w
		if r, ok := w.(TaxonomyReader); ok {
			m.taxonomyReader = r
		}
	}
}

// WithTxDB wires the optional atomic-save database. When set and both the store
// and the taxonomy writer support transaction-scoped writes (StoreTx /
// TaxonomyWriterTx), Create/Update commit the actor row and the tags/classes/
// i18n in a single transaction (v11 ActorService::save's Db::transaction).
func WithTxDB(db *gorm.DB) Option {
	return func(m *Manager) { m.txDB = db }
}

// NewManager returns a Manager over the given store. A nil store must not be
// passed; the clock defaults to time.Now and the hooks default to un-wired
// (contract-test mode).
func NewManager(store Store, opts ...Option) *Manager {
	m := &Manager{store: store, now: time.Now}
	for _, o := range opts {
		o(m)
	}
	return m
}

// List returns a page of actors. With f.Recycle false (the default) only
// visible rows (recycled_at IS NULL) are returned; with f.Recycle true only
// recycle-bin rows are returned. Page/PerPage are 1-based; zero values default
// to 1/20.
func (m *Manager) List(ctx context.Context, f Filter, q Query) ([]ListItem, int64, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PerPage < 1 {
		q.PerPage = 20
	}
	return m.store.List(ctx, f, q)
}

// Detail returns the full actor row with the given id, or ErrNotFound when it
// does not exist. It does not filter recycled rows, matching v11
// ActorService::detail.
func (m *Manager) Detail(ctx context.Context, id int32) (*Actor, error) {
	a, err := m.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, ErrNotFound
	}
	if m.taxonomyReader != nil {
		tags, classes, i18n, rerr := m.taxonomyReader.ReadActorTaxonomy(ctx, id)
		if rerr != nil {
			return nil, rerr
		}
		a.Tags, a.Classes, a.I18n = tags, classes, i18n
	}
	return a, nil
}

// Create validates the input and inserts a new actor row, returning the
// persisted row. type_id must hit a mid=8 `type` row; name must be non-empty
// after trim.
func (m *Manager) Create(ctx context.Context, in Input) (*Actor, error) {
	return m.save(ctx, nil, in)
}

// Update applies a partial change to the actor identified by id. A missing or
// recycled row is ErrNotFound; only the fields present in the input change.
// Re-applying the same input is idempotent (the persisted fields do not
// change).
func (m *Manager) Update(ctx context.Context, id int32, in Input) (*Actor, error) {
	return m.save(ctx, &id, in)
}

// save implements the shared create/update body: resolve the type, merge every
// submitted field over the existing row, derive en/letter/blurb, and persist.
// id is nil for create.
func (m *Manager) save(ctx context.Context, id *int32, in Input) (*Actor, error) {
	isNew := id == nil

	var existing *Actor
	if !isNew {
		cur, err := m.store.Find(ctx, *id)
		if err != nil {
			return nil, err
		}
		if cur == nil || cur.Recycled() {
			return nil, ErrNotFound
		}
		existing = cur
	}

	typeID, typeID1, err := m.resolveType(ctx, in.TypeID, existing, isNew)
	if err != nil {
		return nil, err
	}

	row := &Actor{ID: idOf(id, existing), TypeID: typeID, TypeID1: typeID1}

	if row.Alias, err = mergeString(in.Alias, str(existing, "alias"), existing != nil, AliasMaxLength); err != nil {
		return nil, err
	}
	if row.Sex, err = mergeString(in.Sex, str(existing, "sex"), existing != nil, SexMaxLength); err != nil {
		return nil, err
	}
	if row.Color, err = mergeString(in.Color, str(existing, "color"), existing != nil, ColorMaxLength); err != nil {
		return nil, err
	}
	if row.Blurb, err = mergeString(in.Blurb, str(existing, "blurb"), existing != nil, BlurbMaxLength); err != nil {
		return nil, err
	}
	if row.Remarks, err = mergeString(in.Remarks, str(existing, "remarks"), existing != nil, RemarksMaxLength); err != nil {
		return nil, err
	}
	if row.Area, err = mergeString(in.Area, str(existing, "area"), existing != nil, AreaMaxLength); err != nil {
		return nil, err
	}
	if row.Height, err = mergeString(in.Height, str(existing, "height"), existing != nil, HeightMaxLength); err != nil {
		return nil, err
	}
	if row.Weight, err = mergeString(in.Weight, str(existing, "weight"), existing != nil, WeightMaxLength); err != nil {
		return nil, err
	}
	if row.Birthday, err = mergeString(in.Birthday, str(existing, "birthday"), existing != nil, BirthdayMaxLength); err != nil {
		return nil, err
	}
	if row.BirthArea, err = mergeString(in.BirthArea, str(existing, "birth_area"), existing != nil, BirthAreaMaxLength); err != nil {
		return nil, err
	}
	if row.Blood, err = mergeString(in.Blood, str(existing, "blood"), existing != nil, BloodMaxLength); err != nil {
		return nil, err
	}
	if row.Starsign, err = mergeString(in.Starsign, str(existing, "starsign"), existing != nil, StarsignMaxLength); err != nil {
		return nil, err
	}
	if row.School, err = mergeString(in.School, str(existing, "school"), existing != nil, SchoolMaxLength); err != nil {
		return nil, err
	}
	if row.Works, err = mergeString(in.Works, str(existing, "works"), existing != nil, WorksMaxLength); err != nil {
		return nil, err
	}
	if row.Tpl, err = mergeString(in.Tpl, str(existing, "tpl"), existing != nil, TplMaxLength); err != nil {
		return nil, err
	}

	if row.Pic, err = mergeString(in.Pic, str(existing, "pic"), existing != nil, PicMaxLength); err != nil {
		return nil, err
	}
	if row.Pic != "" && !allowedImageScheme(row.Pic) {
		return nil, ErrValidationFailed
	}

	if row.Level, err = mergeUint(in.Level, uint8Val(existing, "level"), existing != nil, LevelMax); err != nil {
		return nil, err
	}
	if row.IsLocked, err = mergeUint(in.IsLocked, uint8Val(existing, "is_locked"), existing != nil, IsLockedMax); err != nil {
		return nil, err
	}

	if row.JumpURL, err = mergeURL(in.JumpURL, str(existing, "jump_url"), existing != nil, JumpURLMaxLength); err != nil {
		return nil, err
	}

	// name is required: trimmed by mergeString, then an all-whitespace value is
	// rejected.
	if row.Name, err = mergeString(in.Name, str(existing, "name"), existing != nil, NameMaxLength); err != nil {
		return nil, err
	}
	if strings.Trim(row.Name, phpTrimChars) == "" {
		return nil, ErrValidationFailed
	}

	// en: empty falls back to pinyin(name) when the transliterator is wired.
	if row.En, err = mergeString(in.En, str(existing, "en"), existing != nil, EnMaxLength); err != nil {
		return nil, err
	}
	if row.En == "" && m.pinyin != nil {
		row.En = m.pinyin(row.Name, EnMaxLength)
	}

	// letter: empty derives from the uppercased first rune of en when [A-Z0-9].
	if row.Letter, err = mergeString(in.Letter, str(existing, "letter"), existing != nil, LetterMaxLength); err != nil {
		return nil, err
	}
	if row.Letter == "" {
		if first, ok := firstRune(row.En); ok {
			up := unicode.ToUpper(first)
			if (up >= 'A' && up <= 'Z') || (up >= '0' && up <= '9') {
				row.Letter = string(up)
			}
		}
	}

	if row.Content, err = mergeContent(in.Content, str(existing, "content"), existing != nil, m.purify); err != nil {
		return nil, err
	}

	if row.MadeAt, err = mergeNullableTime(in.MadeAt, existingTime(existing), existing != nil); err != nil {
		return nil, err
	}

	if row.Status, err = mergeStatus(in.Status, uint8Val(existing, "status"), existing != nil); err != nil {
		return nil, err
	}

	// issue #798: blurb empty → whitespace-collapsed content truncated to 100
	// runes. The rich-text purifier retains images; their attributes aren't text.
	if strings.Trim(row.Blurb, phpTrimChars) == "" {
		text := row.Content
		if m.purify != nil {
			text = imageurl.Text(text)
		}
		row.Blurb = truncateRunes(strings.Join(strings.Fields(text), " "), 100)
	}

	i18nRows, err := m.normalizeI18n(in.I18n)
	if err != nil {
		return nil, err
	}

	if isNew {
		row.CreatedAt = m.now()
		row.UpdatedAt = row.CreatedAt
	} else {
		row.CreatedAt = existing.CreatedAt
		row.RecycledAt = existing.RecycledAt
		row.UpdatedAt = existing.UpdatedAt
		if in.Uptime == nil || *in.Uptime {
			row.UpdatedAt = m.now()
		}
	}

	persisted, err := m.persistRow(ctx, isNew, row, in.Tags, in.Classes, i18nRows)
	if err != nil {
		return nil, err
	}
	if persisted == nil {
		return nil, ErrNotFound
	}
	if err := m.readTaxonomy(ctx, persisted); err != nil {
		return nil, err
	}
	m.afterWrite(ctx, persisted.ID, persisted.TypeID)
	return persisted, nil
}

// persistRow commits the actor row and the taxonomy/i18n write. When a tx DB is
// wired and both the store and the taxonomy writer support transaction-scoped
// writes, the two are committed in ONE transaction (v11 ActorService::save's
// Db::transaction); otherwise they fall back to the separate-commit path used
// by the in-memory/contract test stores.
func (m *Manager) persistRow(ctx context.Context, isNew bool, row *Actor, tags, classes []string, i18n []I18nRow) (*Actor, error) {
	storeTx, storeTxOK := m.store.(StoreTx)
	taxTx, taxTxOK := m.taxonomy.(TaxonomyWriterTx)
	if m.txDB == nil || !storeTxOK || !taxTxOK {
		return m.persistRowNonAtomic(ctx, isNew, row, tags, classes, i18n)
	}

	var persisted *Actor
	err := m.txDB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		if isNew {
			persisted, err = storeTx.CreateTx(ctx, tx, row)
		} else {
			persisted, err = storeTx.UpdateTx(ctx, tx, row)
		}
		if err != nil || persisted == nil {
			return err
		}
		return taxTx.WriteActorTaxonomyTx(ctx, tx, persisted.ID, tags, classes, i18n)
	})
	if err != nil {
		return nil, err
	}
	return persisted, nil
}

func (m *Manager) persistRowNonAtomic(ctx context.Context, isNew bool, row *Actor, tags, classes []string, i18n []I18nRow) (*Actor, error) {
	if isNew {
		created, err := m.store.Create(ctx, row)
		if err != nil {
			return nil, err
		}
		if err := m.writeTaxonomy(ctx, created.ID, tags, classes, i18n); err != nil {
			return nil, err
		}
		return created, nil
	}
	updated, err := m.store.Update(ctx, row)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, ErrNotFound
	}
	if err := m.writeTaxonomy(ctx, updated.ID, tags, classes, i18n); err != nil {
		return nil, err
	}
	return updated, nil
}

// readTaxonomy reads the persisted tags/classes/i18n back into a returned actor
// row (v11 ActorService::save returns detail($actorId), so the write response
// already carries the resolved taxonomy rather than an empty projection).
func (m *Manager) readTaxonomy(ctx context.Context, a *Actor) error {
	if m.taxonomyReader == nil {
		return nil
	}
	tags, classes, i18n, err := m.taxonomyReader.ReadActorTaxonomy(ctx, a.ID)
	if err != nil {
		return err
	}
	a.Tags, a.Classes, a.I18n = tags, classes, i18n
	return nil
}

// writeTaxonomy writes the actor's tags/classes/i18n after the row is persisted
// (v11 ActorService::persist tail: tagService.attachIds + klassService.attachIds
// + i18nRepository.write). A nil writer is a no-op; a configured writer is
// always called so tags/classes empty lists clear existing rows (v11 replace
// semantics).
func (m *Manager) writeTaxonomy(ctx context.Context, id int32, tags, classes []string, i18n []I18nRow) error {
	if m.taxonomy == nil {
		return nil
	}
	return m.taxonomy.WriteActorTaxonomy(ctx, id, tags, classes, i18n)
}

// actorI18nFields is the actor_i18n translatable field whitelist (v11
// ActorService::I18N_FIELDS).
var actorI18nFields = map[string]bool{
	"name": true, "alias": true, "blurb": true, "content": true,
	"area": true, "birth_area": true, "starsign": true, "school": true,
	"remarks": true, "works": true, "tag": true, "class": true,
}

// actorContentMaxBytes caps actor_i18n.content at TEXT (65535 bytes, v11
// ActorService::CONTENT_MAX_BYTES). All other fields are VARCHAR(255) (remarks
// included via I18N_MAX_LENGTH_OVERRIDES).
const actorContentMaxBytes = 65535

// normalizeI18n validates and normalizes the raw actor_i18n payload
// (map[lang] -> fields map or null), mirroring v11 ContentI18nRepository::
// normalize for actor_i18n. A null entry becomes a Delete-marked row (issue
// #790); a non-default, unsupported language, an unknown field, a non-string
// value, a length overrun or a disallowed format character is rejected. The
// default language (zh-Hans) is never stored in actor_i18n.
func (m *Manager) normalizeI18n(raw map[string]any) ([]I18nRow, error) {
	if raw == nil {
		return nil, nil
	}
	out := make([]I18nRow, 0, len(raw))
	for lang, entry := range raw {
		if !i18n.IsSupported(lang) || lang == i18n.LangDefault {
			return nil, ErrValidationFailed
		}
		if entry == nil {
			out = append(out, I18nRow{Lang: lang, Delete: true})
			continue
		}
		fields, ok := entry.(map[string]any)
		if !ok {
			return nil, ErrValidationFailed
		}
		for key := range fields {
			if !actorI18nFields[key] {
				return nil, ErrValidationFailed
			}
		}

		row := I18nRow{Lang: lang}
		for _, f := range []struct {
			key string
			dst *string
		}{
			{"name", &row.Name}, {"alias", &row.Alias}, {"blurb", &row.Blurb},
			{"content", &row.Content}, {"area", &row.Area}, {"birth_area", &row.BirthArea},
			{"starsign", &row.Starsign}, {"school", &row.School}, {"remarks", &row.Remarks},
			{"works", &row.Works}, {"tag", &row.Tag}, {"class", &row.Class},
		} {
			rawVal := presentOrDefault(fields, f.key)
			s, ok := rawVal.(string)
			if !ok {
				return nil, ErrValidationFailed
			}
			if f.key == "content" {
				if len(s) > actorContentMaxBytes {
					return nil, ErrValidationFailed
				}
				if m.purify != nil {
					s = m.purify(s)
					if len(s) > actorContentMaxBytes {
						return nil, ErrValidationFailed
					}
				}
			} else {
				s = strings.Trim(s, phpTrimChars)
				if utf8.RuneCountInString(s) > 255 || hasDisallowedChar(s) {
					return nil, ErrValidationFailed
				}
			}
			*f.dst = s
		}
		out = append(out, row)
	}
	return out, nil
}

// presentOrDefault mirrors v11 ContentI18nRepository::presentOrDefault: an
// absent key yields the empty string; a key present with an explicit null
// (JSON null → nil) is rejected.
func presentOrDefault(fields map[string]any, key string) any {
	v, present := fields[key]
	if !present {
		return ""
	}
	if v == nil {
		return nil
	}
	return v
}

// afterWrite fires the write-after invalidation for a committed create/update
// (v11 ActorService::save tail): bumpDomain('actor'), invalidateContent and a
// best-effort mid=8 Meili sync. A nil invalidator or any failure is ignored.
func (m *Manager) afterWrite(ctx context.Context, id, typeID int32) {
	if m.invalidator == nil {
		return
	}
	_ = m.invalidator.BumpDomain(ctx, CacheDomain)
	_ = m.invalidator.InvalidateContent(ctx, CacheDomain, id, &typeID)
	m.invalidator.SyncMeili(ctx, int(MID), []int32{id})
}

// resolveType implements v11 ActorService::resolveType. On create an absent
// type_id is validation_failed; an explicit null or non-positive value is
// validation_failed; a positive id that misses the type table or has
// mid != MID is actor_type_invalid. On update an absent type_id keeps the
// current type_id/type_id_1 (idempotent).
func (m *Manager) resolveType(ctx context.Context, typeID Opt[int32], existing *Actor, isNew bool) (int32, int32, error) {
	if typeID.IsNull() {
		return 0, 0, ErrValidationFailed
	}
	if v, ok := typeID.Value(); ok {
		if v <= 0 {
			return 0, 0, ErrValidationFailed
		}
		t, err := m.lookupType(ctx, v)
		if err != nil {
			return 0, 0, err
		}
		if t == nil || t.Mid != MID {
			return 0, 0, ErrTypeInvalid
		}
		return v, t.Pid, nil
	}
	if isNew {
		return 0, 0, ErrValidationFailed
	}
	return existing.TypeID, existing.TypeID1, nil
}

// lookupType runs the injected type hook when one is wired. A nil hook skips
// the existence/mid check (contract-test mode) and reports an artificial
// mid=MID row so type_id_1 stays 0.
func (m *Manager) lookupType(ctx context.Context, id int32) (*TypeRef, error) {
	if m.typeLookup == nil {
		return &TypeRef{ID: id, Mid: MID}, nil
	}
	return m.typeLookup(ctx, id)
}

// mergeString implements v11 ActorService::mergeGuardedString: absent keeps the
// existing value (or "" on create); explicit null is rejected; a present value
// is trimmed and must not exceed maxLen runes nor contain a disallowed format
// or control character.
func mergeString(opt Opt[string], existing string, hasExisting bool, maxLen int) (string, error) {
	if !opt.Present() {
		if hasExisting {
			return existing, nil
		}
		return "", nil
	}
	if opt.IsNull() {
		return "", ErrValidationFailed
	}
	v := strings.Trim(opt.value, phpTrimChars)
	if utf8.RuneCountInString(v) > maxLen || hasDisallowedChar(v) {
		return "", ErrValidationFailed
	}
	return v, nil
}

// mergeUint implements v11 ActorService::mergeUint: absent keeps the existing
// value (or 0 on create); explicit null is rejected; a present value must be at
// most max (the decode layer already enforced the strict unsigned form).
func mergeUint(opt Opt[int8], existing int8, hasExisting bool, max int8) (int8, error) {
	if !opt.Present() {
		if hasExisting {
			return existing, nil
		}
		return 0, nil
	}
	if opt.IsNull() {
		return 0, ErrValidationFailed
	}
	if opt.value < 0 || opt.value > max {
		return 0, ErrValidationFailed
	}
	return opt.value, nil
}

// mergeURL implements v11 ActorService::mergeUrl for jump_url: absent keeps the
// existing value; a present value must be a non-null string at most maxLen
// runes matching the URL_OR_EMPTY pattern (empty, http(s)://…, or a
// root-relative path whose second char is not '/' or '\').
func mergeURL(opt Opt[string], existing string, hasExisting bool, maxLen int) (string, error) {
	if !opt.Present() {
		if hasExisting {
			return existing, nil
		}
		return "", nil
	}
	if opt.IsNull() {
		return "", ErrValidationFailed
	}
	v := opt.value
	if utf8.RuneCountInString(v) > maxLen || !jumpURLAllowed(v) {
		return "", ErrValidationFailed
	}
	return v, nil
}

// mergeContent implements v11 ActorService::mergeContent: absent keeps the
// existing value (or "" on create); explicit null is rejected; a present value
// must be a string at most ContentMaxBytes bytes and is passed through the
// injected sanitizer.
func mergeContent(opt Opt[string], existing string, hasExisting bool, purify PurifyFunc) (string, error) {
	if !opt.Present() {
		if hasExisting {
			return existing, nil
		}
		return "", nil
	}
	if opt.IsNull() {
		return "", ErrValidationFailed
	}
	v := opt.value
	if len(v) > ContentMaxBytes {
		return "", ErrValidationFailed
	}
	if purify != nil {
		v = purify(v)
		if len(v) > ContentMaxBytes {
			return "", ErrValidationFailed
		}
	}
	return v, nil
}

// mergeNullableTime implements v11 ActorService::mergeNullableDatetime for
// made_at: absent keeps the existing value (or nil on create); explicit null
// resets to nil; a present value is kept (the datetime-string parsing is the
// decode layer's job).
func mergeNullableTime(opt Opt[time.Time], existing *time.Time, hasExisting bool) (*time.Time, error) {
	if !opt.Present() {
		if hasExisting {
			return cloneTime(existing), nil
		}
		return nil, nil
	}
	if opt.IsNull() {
		return nil, nil
	}
	t := opt.value
	return &t, nil
}

// mergeStatus implements v11 ActorService::persist's status branch: absent keeps
// the existing value (or 0 on create); explicit null is rejected; a present
// value must be 0 or 1.
func mergeStatus(opt Opt[int8], existing int8, hasExisting bool) (int8, error) {
	if !opt.Present() {
		if hasExisting {
			return existing, nil
		}
		return 0, nil
	}
	if opt.IsNull() {
		return 0, ErrValidationFailed
	}
	if opt.value < 0 || opt.value > StatusMax {
		return 0, ErrValidationFailed
	}
	return opt.value, nil
}

// ——— value helpers ———

func idOf(id *int32, existing *Actor) int32 {
	if id != nil {
		return *id
	}
	if existing != nil {
		return existing.ID
	}
	return 0
}

// str returns a field's current value, or "" for create.
func str(existing *Actor, field string) string {
	if existing == nil {
		return ""
	}
	switch field {
	case "alias":
		return existing.Alias
	case "sex":
		return existing.Sex
	case "color":
		return existing.Color
	case "pic":
		return existing.Pic
	case "blurb":
		return existing.Blurb
	case "remarks":
		return existing.Remarks
	case "area":
		return existing.Area
	case "height":
		return existing.Height
	case "weight":
		return existing.Weight
	case "birthday":
		return existing.Birthday
	case "birth_area":
		return existing.BirthArea
	case "blood":
		return existing.Blood
	case "starsign":
		return existing.Starsign
	case "school":
		return existing.School
	case "works":
		return existing.Works
	case "tpl":
		return existing.Tpl
	case "jump_url":
		return existing.JumpURL
	case "name":
		return existing.Name
	case "en":
		return existing.En
	case "letter":
		return existing.Letter
	case "content":
		return existing.Content
	default:
		return ""
	}
}

// uint8Val returns a uint field's current value, or 0 for create.
func uint8Val(existing *Actor, field string) int8 {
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

// existingTime returns the existing made_at value, or nil for create.
func existingTime(existing *Actor) *time.Time {
	if existing == nil {
		return nil
	}
	return existing.MadeAt
}

// cloneTime returns a defensive copy of t.
func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}

// hasDisallowedChar is the single-line port of v11 FormatCharGuard::PATTERN:
// ASCII controls (\x00-\x1F) and DEL (\x7F), Unicode line/paragraph separators
// U+2028/U+2029, and the Unicode Cf (Format) category — except the three
// explicitly allowed code points U+200C (ZWNJ), U+200D (ZWJ) and U+00AD (soft
// hyphen).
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

// firstRune returns the first rune of s and whether one exists.
func firstRune(s string) (rune, bool) {
	for _, r := range s {
		return r, true
	}
	return 0, false
}

// allowedImageScheme reports whether a pic value passes v11
// UrlSchemeGuard::isAllowedScheme(IMAGE_URL_SCHEMES): a value without a
// protocol header is always allowed; a value with one is allowed only when the
// lowercased scheme is http/https/mac. The full HTML-entity/percent/unicode
// normalization hardening of v11 UrlSchemeGuard is an integration-layer concern.
func allowedImageScheme(url string) bool {
	scheme := extractScheme(url)
	if scheme == "" {
		return true
	}
	return imageSchemes[strings.ToLower(scheme)]
}

// extractScheme returns the leading protocol scheme of s (before ':') when it
// matches v11's SCHEME_PATTERN ^([A-Za-z][A-Za-z0-9+.-]*):, or "" otherwise.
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

// jumpURLAllowed reports whether v matches v11's URL_OR_EMPTY pattern: empty,
// http(s):// + non-space, or a relative path "/..." whose second char is not
// '/' or '\'.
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
