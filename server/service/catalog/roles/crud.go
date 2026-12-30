// This file implements the D03 catalog role CRUD slice — list/detail/create/
// update for the `role` table (影视角色, not the admin permission role) — and
// reuses the association validation in roles.go (Resolve/ResolveVodID/
// ResolveActorID) for the vod_id/actor_id links. It mirrors v11
// RoleService::list/detail/create/update/save/persist
// (app/common/service/RoleService.php) with the following deliberate scope
// cuts, each recorded for the integrator:
//
//   - recycle/restore/物理 delete are deferred to T27 (the shared
//     RecycleBinService). This slice only reads `recycled_at` for the list
//     visibility filter (recycle=false hides recycled rows) and for the
//     update guard (an update to a recycled row is not_found).
//   - the i18n write (`i18n` key → role_i18n rows) is deferred to T28; the
//     `i18n` key is not part of this slice's input.
//   - the strict JSON integer form (rejecting 1.5 / "1e3" / "01"), unknown-key
//     rejection and the datetime-string parsing are the decode/validate layer's
//     job (mirroring v11 ConcernsStrictIntegers); this slice consumes typed
//     three-state inputs.
//   - the cache/Meili/page-cache invalidation and the `vod_name`/`vod_link`
//     admin-links enrichment that wrap the full save/read path are cross-domain
//     and left to the integrator.
//
// Persistence is expressed through the RoleStore interface so a GORM adapter
// can plug the `role` table later; MemoryStore backs tests and local dev.
// Tests run against synthetic hooks and in-memory rows only; no database,
// network or real data is involved.
package roles

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/imageurl"
)

// Column widths of the writable `role` fields, mirroring the v11 migration
// (20260910000007_create_actor_topic_website_live_tables.php:78) and
// RoleService::STRING_FIELDS / UINT_FIELDS.
const (
	ActorNameMaxLength = 255
	NameMaxLength      = 255
	EnMaxLength        = 255
	LetterMaxLength    = 1
	ColorMaxLength     = 6
	RemarksMaxLength   = 100
	PicMaxLength       = 1024
	TplMaxLength       = 30
	JumpURLMaxLength   = 150
	// ContentMaxBytes is role.content (and role_i18n.content) — a TEXT column
	// capped at 65535 bytes.
	ContentMaxBytes = 65535
	// SortMax is the smallint-unsigned column width of role.sort.
	SortMax = 65535
	// LevelMax is the tinyint column width of role.level (0..9).
	LevelMax = 9
	// IsLockedMax is the tinyint column width of role.is_locked (0..1).
	IsLockedMax = 1
	// StatusMax is the tinyint column width of role.status (0..1).
	StatusMax = 1
)

// phpTrimChars is PHP trim()'s default character list, used by the
// trim-then-validate string fields.
const phpTrimChars = " \t\n\r\x00\x0B"

// imageSchemes is the scheme whitelist for role.pic (v11
// UrlSchemeGuard::IMAGE_URL_SCHEMES): generic http/https plus v10's `mac:`
// placeholder protocol.
var imageSchemes = map[string]bool{"http": true, "https": true, "mac": true}

// httpURLRe matches the v11 URL_OR_EMPTY "https?://\S+" branch.
var httpURLRe = regexp.MustCompile(`^https?://\S+$`)

// Opt is a three-state optional value for partial-update inputs, mirroring
// v11's `array_key_exists($key, $data)` + `$data[$key] === null` distinction:
// a field is absent (not submitted), null (submitted as explicit null), or a
// concrete value. The association fields (vod_id/actor_id) keep their own ID
// three-state in roles.go; the scalar fields use Opt.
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

// Role is the `role` main-table row. The fields above the read-only marker are
// the writable scalar fields (plus the vod_id/actor_id links resolved from the
// ID inputs); the ones below are maintained elsewhere (hit/score slices, the
// recycle bin, or the database clock) and are read back by list/detail but
// never written by this slice.
type Role struct {
	// writable
	ID        uint32
	VodID     uint32
	ActorID   uint32
	ActorName string
	Name      string
	En        string
	Letter    string
	Color     string
	Remarks   string
	Pic       string
	Sort      uint32
	Level     uint32
	IsLocked  uint32
	Status    uint32
	Tpl       string
	JumpURL   string
	Content   string
	MadeAt    *time.Time
	// read-only
	Hits       uint32
	HitsDay    uint32
	HitsWeek   uint32
	HitsMonth  uint32
	Score      float32
	ScoreAll   uint32
	ScoreNum   uint32
	Up         uint32
	Down       uint32
	HitsAt     *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
	RecycledAt *time.Time
}

// Recycled reports whether the role is currently in the recycle bin.
func (r Role) Recycled() bool { return r.RecycledAt != nil }

// RoleInput is the role create/update request body. The two association fields
// keep the ID three-state from roles.go; the scalar fields use Opt. I18n is
// present-replace / absent-keep (nil map = not submitted; a nil language entry
// deletes that language). Uptime (issue #798) keeps updated_at when false.
type RoleInput struct {
	VodID     ID
	ActorID   ID
	ActorName Opt[string]
	Name      Opt[string]
	En        Opt[string]
	Letter    Opt[string]
	Color     Opt[string]
	Remarks   Opt[string]
	Pic       Opt[string]
	Sort      Opt[uint32]
	Level     Opt[uint32]
	IsLocked  Opt[uint32]
	Status    Opt[uint32]
	Tpl       Opt[string]
	JumpURL   Opt[string]
	Content   Opt[string]
	MadeAt    Opt[time.Time]
	Uptime    *bool
	I18n      map[string]*I18nInput
}

// ListQuery is the role list filter plus pagination. A nil field means "no
// filter" (mirroring v11 RoleListFilter's null-able filters); Pic and Wd are
// intentionally absent here — the pic sync-failure/external checks and the
// ChineseVariants keyword match belong to cross-domain adapters and are left to
// the integrator.
type ListQuery struct {
	// VodID restricts to one film; when set the order is sort ASC, id ASC.
	VodID *uint32
	// Recycle selects recycled rows (true) or visible rows (false).
	Recycle bool
	Status  *uint8
	Level   *uint8
	Page    int
	PerPage int
}

// ListPage is the paginated list result (mirroring v11
// RoleService::list's {items, total}).
type ListPage struct {
	Items []Role
	Total int
}

// RoleStore is the persistence boundary for the role CRUD slice. A GORM
// adapter implements it in production against `role`; MemoryStore backs tests
// and local dev. Find must return recycled rows too (the service applies the
// recycled_at policy), and Insert/Update must persist only the writable fields
// (ID/VodID/ActorID/ActorName/Name/En/Letter/Color/Remarks/Pic/Sort/Level/
// IsLocked/Status/Tpl/JumpURL/Content/MadeAt) plus the created_at/updated_at
// timestamps, leaving the read-only stats untouched.
type RoleStore interface {
	// Find returns the role row with the given id, or (nil, nil) when absent.
	Find(ctx context.Context, id uint32) (*Role, error)
	// List returns the roles matching the filter in v11 order: when VodID is
	// set, sort ASC then id ASC; otherwise updated_at DESC then id DESC.
	List(ctx context.Context, q ListQuery) ([]Role, error)
	// Insert persists a new role (writable fields + created_at/updated_at) and
	// returns its assigned id.
	Insert(ctx context.Context, r Role) (uint32, error)
	// Update persists the writable fields of r onto the row with the given id
	// and refreshes updated_at. It must not change read-only stats, created_at
	// or recycled_at.
	Update(ctx context.Context, id uint32, r Role) error
}

// PinyinFunc transliterates a name into its pinyin/alias bounded to maxLen
// runes, mirroring v11 Pinyin::get (used for the en fallback). A nil func
// means the transliteration dependency is not wired yet and yields "" for
// every name (the integrator wires the real pinyin table).
type PinyinFunc func(name string, maxLen int) string

// PurifyFunc sanitizes one raw HTML fragment, mirroring v11
// HtmlSanitizer::purify (used for content). A nil func means the sanitizer is
// not wired yet and yields the raw value.
type PurifyFunc func(s string) string

// Manager implements the D03 role CRUD slice, reusing Service.Resolve for the
// vod_id/actor_id association validation.
type Manager struct {
	resolve     *Service
	store       RoleStore
	now         func() time.Time
	pinyin      PinyinFunc
	purify      PurifyFunc
	invalidator WriteInvalidator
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

// WithPinyin wires the en-fallback transliteration. A nil func disables it.
func WithPinyin(f PinyinFunc) Option { return func(m *Manager) { m.pinyin = f } }

// WithPurify wires the content sanitizer. A nil func passes content through.
func WithPurify(f PurifyFunc) Option { return func(m *Manager) { m.purify = f } }

// NewManager returns a Manager over the given association Service and store.
// A nil resolve defaults to a Service with no existence hooks (association
// row checks are skipped until the integrator wires them).
func NewManager(resolve *Service, store RoleStore, opts ...Option) *Manager {
	if resolve == nil {
		resolve = New(nil, nil)
	}
	m := &Manager{resolve: resolve, store: store, now: time.Now, pinyin: taxonomy.DefaultPinyin, purify: imageurl.Purify}
	for _, o := range opts {
		o(m)
	}
	return m
}

// List returns the paginated role list filtered by recycle-bin visibility
// (recycle=false hides recycled rows) plus the optional vod_id/status/level
// filters. Page/PerPage are 1-based; zero values default to 1/20.
func (m *Manager) List(ctx context.Context, q ListQuery) (*ListPage, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PerPage < 1 {
		q.PerPage = 20
	}
	rows, err := m.store.List(ctx, q)
	if err != nil {
		return nil, err
	}
	total := len(rows)
	start := (q.Page - 1) * q.PerPage
	if start > total {
		start = total
	}
	end := start + q.PerPage
	if end > total {
		end = total
	}
	items := append([]Role(nil), rows[start:end]...)
	return &ListPage{Items: items, Total: total}, nil
}

// Detail returns the role row with the given id (or ErrNotFound when absent)
// plus its i18n (empty when the store is not a RoleContentStore). A recycled
// row is still returned (v11 detail() does not filter recycled_at).
func (m *Manager) Detail(ctx context.Context, id uint32) (*Detail, error) {
	row, err := m.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}
	d := &Detail{Role: *row, I18n: map[string]I18nEntry{}}
	if cs, ok := m.store.(RoleContentStore); ok {
		rows, err := cs.I18n(ctx, id)
		if err != nil {
			return nil, err
		}
		for lang, r := range rows {
			d.I18n[lang] = toI18nEntry(r)
		}
	}
	return d, nil
}

// Create validates the input and inserts a new role plus its i18n atomically,
// reusing Service.Resolve for the vod_id/actor_id links. It returns the
// persisted role (read back through the store).
func (m *Manager) Create(ctx context.Context, in RoleInput) (*Role, error) {
	attrs, err := m.resolveAttributes(ctx, in, nil)
	if err != nil {
		return nil, err
	}
	i18n, err := m.resolveI18n(in)
	if err != nil {
		return nil, err
	}
	now := m.now()
	attrs.CreatedAt = now
	attrs.UpdatedAt = now

	var id uint32
	if cs, ok := m.store.(RoleContentStore); ok {
		id, err = cs.InsertWithI18n(ctx, attrs, i18n)
	} else {
		id, err = m.store.Insert(ctx, attrs)
	}
	if err != nil {
		return nil, err
	}
	row, err := m.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	m.afterWrite(ctx, id)
	return row, nil
}

// Update validates the input and updates the role with the given id. A missing
// or recycled row is ErrNotFound. Fields absent from the input keep their
// current value; the read-only stats and recycled_at are never touched.
func (m *Manager) Update(ctx context.Context, id uint32, in RoleInput) (*Role, error) {
	existing, err := m.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing == nil || existing.Recycled() {
		return nil, ErrNotFound
	}
	attrs, err := m.resolveAttributes(ctx, in, existing)
	if err != nil {
		return nil, err
	}
	if in.Uptime == nil || *in.Uptime {
		attrs.UpdatedAt = m.now()
	} else {
		attrs.UpdatedAt = existing.UpdatedAt
	}
	i18n, err := m.resolveI18n(in)
	if err != nil {
		return nil, err
	}

	if cs, ok := m.store.(RoleContentStore); ok {
		err = cs.UpdateWithI18n(ctx, id, attrs, i18n)
	} else {
		err = m.store.Update(ctx, id, attrs)
	}
	if err != nil {
		return nil, err
	}
	row, err := m.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	m.afterWrite(ctx, id)
	return row, nil
}

// resolveI18n normalizes the submitted i18n (nil map → absent, so nil is
// returned and the store keeps the prior rows).
func (m *Manager) resolveI18n(in RoleInput) (map[string]*I18nRow, error) {
	if in.I18n == nil {
		return nil, nil
	}
	return m.normalizeI18n(in.I18n)
}

// afterWrite fires the write-after invalidation for a committed create/update
// (v11 RoleService::save tail): bumpDomain('role'), invalidateContent('role',
// id, null) and a best-effort mid=9 Meili sync. A nil invalidator or any
// failure is ignored.
func (m *Manager) afterWrite(ctx context.Context, id uint32) {
	if m.invalidator == nil {
		return
	}
	_ = m.invalidator.BumpDomain(ctx, CacheDomain)
	_ = m.invalidator.InvalidateContent(ctx, CacheDomain, int32(id), nil)
	m.invalidator.SyncMeili(ctx, MID, []int32{int32(id)})
}

// resolveAttributes resolves and validates every writable field in v11
// RoleService::persist order: vod_id/actor_id first, then the guarded strings,
// pic, the uint fields, jump_url, name, en/letter, content, made_at and
// status. existing is nil for create.
func (m *Manager) resolveAttributes(ctx context.Context, in RoleInput, existing *Role) (Role, error) {
	links, err := m.resolve.Resolve(ctx, Input{VodID: in.VodID, ActorID: in.ActorID}, existingLinks(existing))
	if err != nil {
		return Role{}, err
	}

	var r Role
	r.VodID = links.VodID
	r.ActorID = links.ActorID

	if r.ActorName, err = mergeString(in.ActorName, existingString(existing, "actor_name"), existing != nil, ActorNameMaxLength, false); err != nil {
		return Role{}, err
	}
	if r.Color, err = mergeString(in.Color, existingString(existing, "color"), existing != nil, ColorMaxLength, true); err != nil {
		return Role{}, err
	}
	if r.Remarks, err = mergeString(in.Remarks, existingString(existing, "remarks"), existing != nil, RemarksMaxLength, true); err != nil {
		return Role{}, err
	}
	if r.Tpl, err = mergeString(in.Tpl, existingString(existing, "tpl"), existing != nil, TplMaxLength, true); err != nil {
		return Role{}, err
	}

	if r.Pic, err = mergeString(in.Pic, existingString(existing, "pic"), existing != nil, PicMaxLength, true); err != nil {
		return Role{}, err
	}
	if r.Pic != "" && !allowedImageScheme(r.Pic) {
		return Role{}, ErrValidationFailed
	}

	if r.Sort, err = mergeUint(in.Sort, existingUint(existing, "sort"), existing != nil, SortMax); err != nil {
		return Role{}, err
	}
	if r.Level, err = mergeUint(in.Level, existingUint(existing, "level"), existing != nil, LevelMax); err != nil {
		return Role{}, err
	}
	if r.IsLocked, err = mergeUint(in.IsLocked, existingUint(existing, "is_locked"), existing != nil, IsLockedMax); err != nil {
		return Role{}, err
	}

	if r.JumpURL, err = mergeURL(in.JumpURL, existingString(existing, "jump_url"), existing != nil, JumpURLMaxLength); err != nil {
		return Role{}, err
	}

	// name is required: not trimmed, but an all-whitespace name is rejected.
	if r.Name, err = mergeString(in.Name, existingString(existing, "name"), existing != nil, NameMaxLength, false); err != nil {
		return Role{}, err
	}
	if strings.Trim(r.Name, phpTrimChars) == "" {
		return Role{}, ErrValidationFailed
	}

	// en: empty falls back to pinyin(name) when the transliterator is wired.
	if r.En, err = mergeString(in.En, existingString(existing, "en"), existing != nil, EnMaxLength, true); err != nil {
		return Role{}, err
	}
	if r.En == "" && m.pinyin != nil {
		r.En = m.pinyin(r.Name, EnMaxLength)
	}

	// letter: empty derives from the first rune of en, uppercased, [A-Z0-9].
	if r.Letter, err = mergeString(in.Letter, existingString(existing, "letter"), existing != nil, LetterMaxLength, true); err != nil {
		return Role{}, err
	}
	if r.Letter == "" {
		if first, ok := firstRune(r.En); ok {
			up := unicode.ToUpper(first)
			if (up >= 'A' && up <= 'Z') || (up >= '0' && up <= '9') {
				r.Letter = string(up)
			}
		}
	}

	if r.Content, err = mergeContent(in.Content, existingString(existing, "content"), existing != nil, m.purify); err != nil {
		return Role{}, err
	}

	if r.MadeAt, err = mergeNullableTime(in.MadeAt, existingTime(existing, "made_at"), existing != nil); err != nil {
		return Role{}, err
	}

	if r.Status, err = mergeStatus(in.Status, existingUint(existing, "status"), existing != nil); err != nil {
		return Role{}, err
	}

	return r, nil
}

// existingLinks adapts an existing Role to the Links shape Service.Resolve
// expects (nil for create).
func existingLinks(existing *Role) *Links {
	if existing == nil {
		return nil
	}
	return &Links{VodID: existing.VodID, ActorID: existing.ActorID}
}

// existingString returns a field's current value, or "" for create.
func existingString(existing *Role, field string) string {
	if existing == nil {
		return ""
	}
	switch field {
	case "actor_name":
		return existing.ActorName
	case "name":
		return existing.Name
	case "en":
		return existing.En
	case "letter":
		return existing.Letter
	case "color":
		return existing.Color
	case "remarks":
		return existing.Remarks
	case "pic":
		return existing.Pic
	case "tpl":
		return existing.Tpl
	case "jump_url":
		return existing.JumpURL
	case "content":
		return existing.Content
	default:
		return ""
	}
}

// existingUint returns a field's current value, or 0 for create.
func existingUint(existing *Role, field string) uint32 {
	if existing == nil {
		return 0
	}
	switch field {
	case "sort":
		return existing.Sort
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

// existingTime returns a field's current value, or nil for create.
func existingTime(existing *Role, field string) *time.Time {
	if existing == nil {
		return nil
	}
	switch field {
	case "made_at":
		return existing.MadeAt
	default:
		return nil
	}
}

// mergeString implements v11 RoleService::mergeGuardedString: absent keeps the
// existing value (or "" on create); explicit null is rejected; a present value
// is trimmed (when trim) and must not exceed maxLen runes nor contain a
// disallowed format/control character.
func mergeString(opt Opt[string], existing string, hasExisting bool, maxLen int, trim bool) (string, error) {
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
	if trim {
		v = strings.Trim(v, phpTrimChars)
	}
	if utf8.RuneCountInString(v) > maxLen || hasDisallowedChar(v) {
		return "", ErrValidationFailed
	}
	return v, nil
}

// mergeUint implements v11 RoleService::mergeUint: absent keeps the existing
// value (or 0 on create); explicit null is rejected; a present value must be at
// most max (the decode layer already enforced the strict unsigned integer
// form).
func mergeUint(opt Opt[uint32], existing uint32, hasExisting bool, max uint32) (uint32, error) {
	if !opt.Present() {
		if hasExisting {
			return existing, nil
		}
		return 0, nil
	}
	if opt.IsNull() {
		return 0, ErrValidationFailed
	}
	if opt.value > max {
		return 0, ErrValidationFailed
	}
	return opt.value, nil
}

// mergeURL implements v11 RoleService::mergeUrl for jump_url: absent keeps the
// existing value; a present value must be a non-null string at most maxLen
// runes matching the URL_OR_EMPTY pattern.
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

// mergeContent implements v11 RoleService::mergeContent: absent keeps the
// existing value (or "" on create); a present value must be a string at most
// ContentMaxBytes bytes and is passed through the injected sanitizer.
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

// mergeNullableTime implements v11 RoleService::mergeNullableDatetime for
// made_at: absent keeps the existing value (or nil on create); explicit null
// resets to nil; a present value is kept (the datetime-string parsing is the
// decode layer's job).
func mergeNullableTime(opt Opt[time.Time], existing *time.Time, hasExisting bool) (*time.Time, error) {
	if !opt.Present() {
		if hasExisting {
			return existing, nil
		}
		return nil, nil
	}
	if opt.IsNull() {
		return nil, nil
	}
	t := opt.value
	return &t, nil
}

// mergeStatus implements v11 RoleService::persist's status branch: absent keeps
// the existing value (or 0 on create); a present value must be 0 or 1.
func mergeStatus(opt Opt[uint32], existing uint32, hasExisting bool) (uint32, error) {
	if !opt.Present() {
		if hasExisting {
			return existing, nil
		}
		return 0, nil
	}
	if opt.IsNull() {
		return 0, ErrValidationFailed
	}
	if opt.value > StatusMax {
		return 0, ErrValidationFailed
	}
	return opt.value, nil
}

// hasDisallowedChar is the single-line port of v11
// FormatCharGuard::PATTERN: ASCII controls (\x00-\x1F) and DEL (\x7F),
// Unicode line/paragraph separators U+2028/U+2029, and the Unicode Cf (Format)
// category — except the three explicitly allowed code points U+200C (ZWNJ),
// U+200D (ZWJ) and U+00AD (soft hyphen).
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
// protocol header is always allowed (relative path, protocol-relative "//",
// bare ids); a value with a protocol header is allowed only when the
// lowercased scheme is http/https/mac. The full HTML-entity/percent/unicode
// normalization hardening of v11 UrlSchemeGuard is an integration-layer
// concern and is not re-modeled here.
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
	if s == "" {
		return ""
	}
	if !isAlpha(s[0]) {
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

// jumpURLAllowed reports whether v matches v11's URL_OR_EMPTY pattern:
// empty, http(s):// + non-space, or a relative path "/..." whose second char is
// not '/' or '\'. (Go's regexp has no lookahead, so the third branch is
// unrolled.)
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
