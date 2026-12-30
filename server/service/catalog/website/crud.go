package website

// Management CRUD slice (List/Detail/Create/Update) for the D03 website
// directory (网址导航), built alongside the recycle slice in website.go. It
// mirrors v11 WebsiteService (app/common/service/WebsiteService.php) for the
// create/update/detail/list rules:
//
//   - Create/Update validate type_id against the `type` table (mid must be
//     MID=11, otherwise website_type_invalid; a missing/null/non-positive id
//     on create is validation_failed), then guard the single-line string
//     fields (trim + FormatCharGuard + column width, name required non-empty),
//     the pic/logo/pic_screenshot items (UrlSchemeGuard against
//     ImageURLSchemes / GenericURLSchemes), jump_url (the URL_OR_EMPTY shape)
//     and the uint fields (level/is_locked/sort).
//   - List filters by recycle state (the same `recycled_at` soft-delete column
//     the recycle slice in website.go moves), the audit status (website.status
//     — 审核态 0=待审/1=已审), type_id (type_id OR type_id_1), level,
//     is_locked, pic and a name/sub keyword, ordered by an explicit column
//     (id/hits/hits_day/hits_week/hits_month/updated_at) DESC, id DESC, with
//     pagination. The default scope excludes recycled rows.
//   - Update is idempotent: an absent key keeps the current value, so
//     re-applying the same payload is a no-op with respect to the stored row.
//
// The package stays self-contained: persistence is expressed through the
// Repository interface so a later GORM adapter can plug the `website` /
// `website_i18n` / `content_tag` / `content_class` / `type` tables without
// touching this package. Tests run against the in-memory repository with
// synthetic values only; no database, network or real data is involved.
//
// Out of scope for this slice and left to other tasks:
//   - i18n (website_i18n read/write, fallback) is deferred to T28; the i18n
//     key is accepted but not written and Detail returns no i18n;
//   - tags/classes name lists are accepted but their resolveIds/attachIds
//     write-back (TagService/KlassService, mid=11) is not wired; Detail
//     returns no tags/classes;
//   - the en pinyin fallback (Pinyin::get) is not modelled — en is kept as
//     submitted (trimmed + guarded), and letter is derived from en's first
//     character when empty;
//   - repeat/delete and batch are blocked for this slice;
//   - the cache/Meili/page-cache invalidation that v11 fires after a
//     successful save, the content HtmlSanitizer/ContentProtocol rewrite, and
//     the wd simplified/traditional variant expansion (ChineseVariants) are
//     left to the integrator.
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Column/behaviour bounds mirrored from v11 WebsiteService constants. The
// website.name / website_i18n.name column is only 60 wide (not actor.name's
// 255); website.sort is a signed integer capped at its positive upper bound
// 2147483647; website/website_i18n.content is MEDIUMTEXT (16777215 bytes).
const (
	nameMaxLen    = 60
	subMaxLen     = 255
	enMaxLen      = 255
	letterMaxLen  = 1
	colorMaxLen   = 6
	areaMaxLen    = 20
	langMaxLen    = 20
	remarksMaxLen = 100
	tplMaxLen     = 30
	blurbMaxLen   = 255
	logoMaxLen    = 255
	picMaxLen     = 1024
	jumpURLMaxLen = 255

	levelMax    = 9
	isLockedMax = 1
	sortMax     = 2147483647

	contentMaxBytes = 16777215

	maxPicScreenshot = 50
	maxTags          = 50
	maxClasses       = 20

	phpTrimChars = " \t\n\r\x00\x0B"
)

// allowedTopLevelKeys mirrors v11 WebsiteService::ALLOWED_TOP_LEVEL_KEYS. It
// is the only place the accepted create/update key set lives. The read-only
// counter columns (hits/hits_*、referer/score/up/down) are intentionally
// absent: submitting them is an unknown key (validation_failed), matching v11.
var allowedTopLevelKeys = map[string]struct{}{
	"type_id": {}, "name": {}, "en": {}, "sub": {}, "letter": {}, "color": {},
	"is_locked": {}, "sort": {}, "jump_url": {}, "pic": {}, "pic_screenshot": {},
	"logo": {}, "area": {}, "lang": {}, "level": {}, "remarks": {}, "tpl": {},
	"blurb": {}, "content": {}, "made_at": {}, "status": {}, "tags": {},
	"classes": {}, "i18n": {},
}

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 (validation_failed /
// website_type_invalid → 422, not_found → 404).
const (
	CodeValidationFailed    = "validation_failed"
	CodeWebsiteTypeInvalid  = "website_type_invalid"
	CodeWebsiteNotInRecycle = "website_not_in_recycle"
	CodeNotFound            = "not_found"
)

// Sentinel errors. They are returned (possibly wrapped with %w) so callers can
// use errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed   = errors.New("website: validation_failed")
	ErrWebsiteTypeInvalid = errors.New("website: website_type_invalid")
	ErrNotFound           = errors.New("website: not_found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. The recycle slice's ErrNotInRecycle (website.go)
// maps to website_not_in_recycle here so one Code() covers the whole package.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrWebsiteTypeInvalid):
		return CodeWebsiteTypeInvalid
	case errors.Is(err, ErrNotInRecycle):
		return CodeWebsiteNotInRecycle
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// Website is the full website row (management view). A nil RecycledAt means
// the row is visible (`recycled_at IS NULL`); a non-nil RecycledAt means the
// row is in the recycle bin.
type Website struct {
	ID            int32
	TypeID        int32
	TypeID1       int32
	Name          string
	Sub           string
	En            string
	Letter        string
	Color         string
	IsLocked      int8
	Sort          int32
	JumpURL       string
	Pic           string
	PicScreenshot []string
	Logo          string
	Area          string
	Lang          string
	Level         int8
	Hits          int64
	HitsDay       int64
	HitsWeek      int64
	HitsMonth     int64
	Remarks       string
	Tpl           string
	Blurb         string
	Content       string
	Status        Status
	MadeAt        *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
	RecycledAt    *time.Time
}

// Recycled reports whether the website is currently in the recycle bin.
func (w Website) Recycled() bool {
	return w.RecycledAt != nil
}

// ListItem is the list projection, mirroring v11 WebsiteService::list's field
// subset.
type ListItem struct {
	ID         int32
	TypeID     int32
	TypeID1    int32
	Name       string
	En         string
	Status     Status
	Sort       int32
	Level      int8
	IsLocked   int8
	JumpURL    string
	Pic        string
	Hits       int64
	HitsDay    int64
	HitsWeek   int64
	HitsMonth  int64
	UpdatedAt  time.Time
	RecycledAt *time.Time
}

// Filter is the list filter (v11 WebsiteListFilter). The audit-status half is
// the "status 审核态" the task names; it filters website.status (0=待审,
// 1=已审). Locked filters website.is_locked — v11's confusingly-named `status`
// query parameter maps here, its `audit` parameter maps to Audit.
type Filter struct {
	// Recycle selects the recycle-bin half: false = visible rows
	// (`recycled_at IS NULL`), true = recycled rows (`recycled_at IS NOT NULL`).
	Recycle bool
	// TypeID, when non-nil, matches rows whose type_id OR type_id_1 equals it
	// (list scope; the batch scope uses exact type_id only).
	TypeID *int32
	// Level filters to the exact recommendation level (0..9).
	Level *int8
	// Locked filters website.is_locked (v11 `status` query parameter).
	Locked *int8
	// Audit filters website.status, the audit/collection state (v11 `audit`
	// query parameter). The zero Status is a valid filter value, so this is a
	// pointer like the others.
	Audit *Status
	// Pic is "", "empty" (pic == '') or "external" (pic LIKE http(s)://...).
	// "sync_failed" (image_sync_failure lookup) is not modelled by the
	// in-memory repository and matches nothing.
	Pic string
	// Wd is a keyword matched (case-insensitive substring) against name/sub.
	// The v11 simplified/traditional variant expansion is not modelled.
	Wd string
}

// ListResult is one page of websites.
type ListResult struct {
	Items []ListItem
	Total int64
}

// TypeRef is the minimal `type` row needed to validate a website's type_id:
// its module (mid) and parent (pid). The parent is back-filled into
// website.type_id_1.
type TypeRef struct {
	ID  int32
	Mid int8
	Pid int32
}

// Input is the raw create/update payload keyed by the v11 field name. Values
// are JSON raw messages so Create/Update reproduce v11's assertNoUnknownKeys
// (rejecting hits/referer/score and friends) and the per-field type rules
// directly. A key present with JSON `null` is, where v11 distinguishes it,
// treated as that null; for plain string/uint fields a null is rejected like
// any other non-matching type.
type Input map[string]json.RawMessage

// Repository is the persistence boundary for the website management CRUD. A
// GORM adapter implements it in production; MemRepo backs tests and local dev.
// The adapter owns the surrounding transaction and row lock (v11 wraps the
// save in Db::transaction with lock(true)).
type Repository interface {
	// List returns the websites matching f, ordered by the given column DESC,
	// id DESC, paginated to page/perPage. It also returns the total matching
	// count. order is already validated by the Manager (one of id/hits/
	// hits_day/hits_week/hits_month/updated_at).
	List(ctx context.Context, f Filter, page, perPage int, order string) ([]ListItem, int64, error)
	// Find returns the website with the given id (regardless of recycle
	// state), or nil when it does not exist.
	Find(ctx context.Context, id int32) (*Website, error)
	// FindType returns the `type` row with the given id, or nil when it does
	// not exist.
	FindType(ctx context.Context, typeID int32) (*TypeRef, error)
	// Create inserts a new website row and returns the persisted row with its
	// assigned id.
	Create(ctx context.Context, w *Website) (*Website, error)
	// Update persists changes to the website row identified by w.ID and
	// returns the persisted row. It is only called for rows the service has
	// already loaded via Find; adapters should still report a missing row as
	// nil.
	Update(ctx context.Context, w *Website) (*Website, error)
}

// Manager implements the D03 website management CRUD slice.
type Manager struct {
	store         Repository
	now           func() time.Time
	purify        PurifyFunc
	pinyin        PinyinFunc
	tagResolver   TagResolver
	classResolver ClassResolver
	tagNames      TagNames
	classNames    ClassNames
	invalidator   WriteInvalidator
}

// NewManager returns a Manager backed by the given store. A nil now defaults
// to time.Now.
func NewManager(store Repository, now func() time.Time) *Manager {
	if now == nil {
		now = time.Now
	}
	return &Manager{store: store, now: now}
}

// List returns one page of websites matching the filter. page/perPage are
// clamped to sane bounds (v11 defaults page=1, perPage=20); an unknown order
// fails with validation_failed.
func (m *Manager) List(ctx context.Context, f Filter, page, perPage int, order string) (*ListResult, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	o, err := normalizeOrder(order)
	if err != nil {
		return nil, err
	}
	items, total, err := m.store.List(ctx, f, page, perPage, o)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []ListItem{}
	}
	return &ListResult{Items: items, Total: total}, nil
}

// Detail returns the website with the given id (or ErrNotFound when absent)
// plus its tags/classes/i18n. It reads the row regardless of recycle state.
func (m *Manager) Detail(ctx context.Context, id int32) (*Detail, error) {
	w, err := m.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if w == nil {
		return nil, ErrNotFound
	}
	d := &Detail{Website: *w, I18n: map[string]I18nEntry{}}
	if m.tagNames != nil {
		if tags, err := m.tagNames(ctx, MID, id); err != nil {
			return nil, err
		} else {
			d.Tags = tags
		}
	}
	if m.classNames != nil {
		if classes, err := m.classNames(ctx, MID, id); err != nil {
			return nil, err
		} else {
			d.Classes = classes
		}
	}
	if cs, ok := m.store.(ContentStore); ok {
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

// Create validates the input and inserts a new website plus its tags/classes/
// i18n atomically. name and type_id must be present; a type_id that does not
// hit a `type` row with mid=11 fails with website_type_invalid. It returns the
// persisted detail.
func (m *Manager) Create(ctx context.Context, in Input) (*Detail, error) {
	return m.save(ctx, 0, in)
}

// Update applies a change to the website identified by id. A missing or
// recycled row returns ErrNotFound; an invalid field/URL fails with
// validation_failed. It returns the persisted detail.
func (m *Manager) Update(ctx context.Context, id int32, in Input) (*Detail, error) {
	return m.save(ctx, id, in)
}

// save is the single write entry, mirroring v11 WebsiteService::save/persist.
func (m *Manager) save(ctx context.Context, id int32, in Input) (*Detail, error) {
	if err := assertNoUnknownKeys(in); err != nil {
		return nil, err
	}

	isNew := id == 0
	now := m.now()

	var existing *Website
	if !isNew {
		cur, err := m.store.Find(ctx, id)
		if err != nil {
			return nil, err
		}
		if cur == nil || cur.RecycledAt != nil {
			return nil, ErrNotFound
		}
		existing = cur
	}

	tagIDs, classIDs, i18n, err := m.resolveContent(ctx, in)
	if err != nil {
		return nil, err
	}

	w, err := m.resolve(ctx, in, existing, isNew, now)
	if err != nil {
		return nil, err
	}

	var persisted *Website
	if cs, ok := m.store.(ContentStore); ok {
		if isNew {
			persisted, err = cs.CreateWithContent(ctx, w, tagIDs, classIDs, i18n)
		} else {
			persisted, err = cs.UpdateWithContent(ctx, w, tagIDs, classIDs, i18n)
		}
	} else if isNew {
		persisted, err = m.store.Create(ctx, w)
	} else {
		persisted, err = m.store.Update(ctx, w)
	}
	if err != nil {
		return nil, err
	}
	if persisted == nil {
		return nil, ErrNotFound
	}

	m.afterWrite(ctx, persisted.ID, persisted.TypeID)
	return m.Detail(ctx, persisted.ID)
}

// resolveContent resolves the submitted tags/classes/i18n into the atomic write
// payload (tags/classes full-replace → absent cleared; i18n present-replace /
// absent-keep).
func (m *Manager) resolveContent(ctx context.Context, in Input) (tagIDs, classIDs []int32, i18n map[string]*I18nRow, err error) {
	if m.tagResolver != nil {
		names := []string{}
		if raw, ok := in["tags"]; ok {
			var list []string
			if err := json.Unmarshal(raw, &list); err != nil {
				return nil, nil, nil, ErrValidationFailed
			}
			if len(list) > maxTags {
				return nil, nil, nil, ErrValidationFailed
			}
			names = list
		}
		tagIDs, err = m.tagResolver(ctx, names)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	if m.classResolver != nil {
		names := []string{}
		if raw, ok := in["classes"]; ok {
			var list []string
			if err := json.Unmarshal(raw, &list); err != nil {
				return nil, nil, nil, ErrValidationFailed
			}
			if len(list) > maxClasses {
				return nil, nil, nil, ErrValidationFailed
			}
			names = list
		}
		classIDs, err = m.classResolver(ctx, MID, names)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	if raw, ok := in["i18n"]; ok {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			return nil, nil, nil, ErrValidationFailed
		}
		out := make(map[string]*I18nInput, len(obj))
		for lang, v := range obj {
			if isNull(v) {
				out[lang] = nil
				continue
			}
			entry := &I18nInput{}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(v, &fields); err != nil {
				return nil, nil, nil, ErrValidationFailed
			}
			for k := range fields {
				switch k {
				case "name", "sub", "blurb", "content", "area", "language", "tag", "class", "remarks":
				default:
					return nil, nil, nil, ErrValidationFailed
				}
			}
			for _, k := range []string{"name", "sub", "blurb", "content", "area", "language", "tag", "class", "remarks"} {
				if v, present := fields[k]; present {
					s, err := stringVal(v)
					if err != nil {
						return nil, nil, nil, err
					}
					switch k {
					case "name":
						entry.Name = s
					case "sub":
						entry.Sub = s
					case "blurb":
						entry.Blurb = s
					case "content":
						entry.Content = s
					case "area":
						entry.Area = s
					case "language":
						entry.Language = s
					case "tag":
						entry.Tag = s
					case "class":
						entry.Class = s
					case "remarks":
						entry.Remarks = s
					}
				}
			}
			out[lang] = entry
		}
		i18n, err = m.normalizeI18n(out)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	return tagIDs, classIDs, i18n, nil
}

// afterWrite fires the write-after invalidation (bumpDomain('website') +
// invalidateContent('website', id, type_id) + mid=11 Meili sync).
func (m *Manager) afterWrite(ctx context.Context, id, typeID int32) {
	if m.invalidator == nil {
		return
	}
	_ = m.invalidator.BumpDomain(ctx, CacheDomain)
	_ = m.invalidator.InvalidateContent(ctx, CacheDomain, id, &typeID)
	m.invalidator.SyncMeili(ctx, MID, []int32{id})
}

// resolve merges and validates the submitted fields against the existing row
// (nil for create), producing the row to persist. It mirrors v11
// WebsiteService::persist's per-field merge helpers and their order.
func (m *Manager) resolve(ctx context.Context, in Input, existing *Website, isNew bool, now time.Time) (*Website, error) {
	w := &Website{}
	if existing != nil {
		*w = cloneWebsite(*existing)
	}

	typeID, typeID1, err := m.resolveType(ctx, in, existing, isNew)
	if err != nil {
		return nil, err
	}
	w.TypeID = typeID
	w.TypeID1 = typeID1

	// Plain string fields (trim + FormatCharGuard + rune-length guard).
	for _, f := range []struct {
		key string
		max int
	}{
		{"sub", subMaxLen}, {"color", colorMaxLen}, {"area", areaMaxLen},
		{"lang", langMaxLen}, {"remarks", remarksMaxLen}, {"tpl", tplMaxLen},
		{"blurb", blurbMaxLen},
	} {
		v, err := mergeStringField(in, existing, f.key, f.max)
		if err != nil {
			return nil, err
		}
		setStringField(w, f.key, v)
	}

	// pic (≤1024 + scheme guard) and logo (≤255 + scheme guard).
	pic, err := mergeStringField(in, existing, "pic", picMaxLen)
	if err != nil {
		return nil, err
	}
	if _, ok := in["pic"]; ok && pic != "" && !isAllowedScheme(pic, ImageURLSchemes) {
		return nil, ErrValidationFailed
	}
	w.Pic = pic

	logo, err := mergeStringField(in, existing, "logo", logoMaxLen)
	if err != nil {
		return nil, err
	}
	if _, ok := in["logo"]; ok && logo != "" && !isAllowedScheme(logo, ImageURLSchemes) {
		return nil, ErrValidationFailed
	}
	w.Logo = logo

	// UINT fields: level (0..9), is_locked (0..1), sort (0..2147483647).
	for _, f := range []struct {
		key   string
		max   int64
		apply func(v int64)
	}{
		{"level", levelMax, func(v int64) { w.Level = int8(v) }},
		{"is_locked", isLockedMax, func(v int64) { w.IsLocked = int8(v) }},
		{"sort", sortMax, func(v int64) { w.Sort = int32(v) }},
	} {
		v, err := mergeUintField(in, existing, f.key, f.max, getUintField)
		if err != nil {
			return nil, err
		}
		f.apply(v)
	}

	// jump_url (≤255, URL_OR_EMPTY shape).
	jumpURL, err := mergeURLField(in, existing, "jump_url", jumpURLMaxLen)
	if err != nil {
		return nil, err
	}
	w.JumpURL = jumpURL

	// pic_screenshot (full-replace list of guarded URLs, ≤50).
	screenshot, err := resolvePicScreenshot(in, existing)
	if err != nil {
		return nil, err
	}
	w.PicScreenshot = screenshot

	// name (required non-empty after trim, ≤60).
	name, err := mergeStringField(in, existing, "name", nameMaxLen)
	if err != nil {
		return nil, err
	}
	if strings.Trim(name, phpTrimChars) == "" {
		return nil, ErrValidationFailed
	}
	w.Name = name

	// en (≤255; falls back to pinyin(name) when empty and wired).
	en, err := mergeStringField(in, existing, "en", enMaxLen)
	if err != nil {
		return nil, err
	}
	if en == "" && m.pinyin != nil {
		en = m.pinyin(w.Name, enMaxLen)
	}
	w.En = en

	// letter (≤1; derived from en's first character when empty).
	letter, err := mergeStringField(in, existing, "letter", letterMaxLen)
	if err != nil {
		return nil, err
	}
	if letter == "" {
		letter = deriveLetter(en)
	}
	w.Letter = letter

	// content (string ≤ MEDIUMTEXT bytes, passed through the injected sanitizer).
	content, err := mergeContent(in, existing)
	if err != nil {
		return nil, err
	}
	if m.purify != nil {
		content = m.purify(content)
	}
	w.Content = content

	// made_at (nullable datetime).
	madeAt, err := resolveMadeAt(in, existing)
	if err != nil {
		return nil, err
	}
	w.MadeAt = madeAt

	// status (0..1, default 0 = 待审 on create).
	status, err := resolveStatus(in, existing, isNew)
	if err != nil {
		return nil, err
	}
	w.Status = status

	if isNew {
		w.CreatedAt = now
		w.UpdatedAt = now
	} else {
		w.UpdatedAt = now
	}

	return w, nil
}

// resolveType validates and resolves type_id, mirroring v11
// WebsiteService::resolveType: absent on create or a null/non-positive value
// is validation_failed; a type row that does not exist or whose mid is not 11
// is website_type_invalid. It returns (type_id, type_id_1 = type.pid).
func (m *Manager) resolveType(ctx context.Context, in Input, existing *Website, isNew bool) (int32, int32, error) {
	raw, ok := in["type_id"]
	if !ok {
		if isNew {
			return 0, 0, ErrValidationFailed
		}
		return existing.TypeID, existing.TypeID1, nil
	}
	if isNull(raw) {
		return 0, 0, ErrValidationFailed
	}
	v, err := strictPosInt64(raw)
	if err != nil || v > math.MaxInt32 {
		return 0, 0, ErrValidationFailed
	}
	typeID := int32(v)

	ref, err := m.store.FindType(ctx, typeID)
	if err != nil {
		return 0, 0, err
	}
	if ref == nil || ref.Mid != MID {
		return 0, 0, ErrWebsiteTypeInvalid
	}
	return typeID, ref.Pid, nil
}

// assertNoUnknownKeys rejects any key outside allowedTopLevelKeys, mirroring
// v11 WebsiteService::assertNoUnknownKeys. hits/referer/score/up/down are
// therefore rejected with validation_failed (they are read-only).
func assertNoUnknownKeys(in Input) error {
	for key := range in {
		if _, ok := allowedTopLevelKeys[key]; !ok {
			return fmt.Errorf("%w: unknown field %q", ErrValidationFailed, key)
		}
	}
	return nil
}

// mergeStringField merges one guarded string field: absent keeps the existing
// value ("" for create), present is decoded as a JSON string, trimmed, checked
// for disallowed format/control characters and rune-length bounded.
func mergeStringField(in Input, existing *Website, key string, max int) (string, error) {
	raw, ok := in[key]
	if !ok {
		if existing != nil {
			return getStringField(existing, key), nil
		}
		return "", nil
	}
	s, err := stringVal(raw)
	if err != nil {
		return "", err
	}
	s = strings.Trim(s, phpTrimChars)
	if utf8.RuneCountInString(s) > max || hasDisallowedChar(s) {
		return "", ErrValidationFailed
	}
	return s, nil
}

// mergeURLField merges jump_url: absent keeps existing; present is a JSON
// string within max runes matching the URL_OR_EMPTY shape (v11 mergeUrl — no
// FormatCharGuard, no trim).
func mergeURLField(in Input, existing *Website, key string, max int) (string, error) {
	raw, ok := in[key]
	if !ok {
		if existing != nil {
			return getStringField(existing, key), nil
		}
		return "", nil
	}
	s, err := stringVal(raw)
	if err != nil {
		return "", err
	}
	if utf8.RuneCountInString(s) > max || !urlOrEmptyRe.MatchString(s) {
		return "", ErrValidationFailed
	}
	return s, nil
}

// resolvePicScreenshot implements the full-replace pic_screenshot semantics:
// absent keeps the existing list (empty for create); present must be a JSON
// list of at most 50 strings, each trimmed, format-char guarded, ≤1024 runes
// and scheme-guarded (GenericURLSchemes).
func resolvePicScreenshot(in Input, existing *Website) ([]string, error) {
	raw, ok := in["pic_screenshot"]
	if !ok {
		if existing != nil {
			return append([]string(nil), existing.PicScreenshot...), nil
		}
		return []string{}, nil
	}
	if isNull(raw) {
		return nil, ErrValidationFailed
	}

	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, ErrValidationFailed
	}
	if len(items) > maxPicScreenshot {
		return nil, ErrValidationFailed
	}

	out := make([]string, 0, len(items))
	for _, item := range items {
		s, err := stringVal(item)
		if err != nil {
			return nil, err
		}
		s = strings.Trim(s, phpTrimChars)
		if utf8.RuneCountInString(s) > picMaxLen || hasDisallowedChar(s) {
			return nil, ErrValidationFailed
		}
		if s != "" && !isAllowedScheme(s, GenericURLSchemes) {
			return nil, ErrValidationFailed
		}
		out = append(out, s)
	}
	return out, nil
}

// mergeContent merges the content field: absent keeps existing ("" for
// create), present must be a JSON string within the MEDIUMTEXT byte cap.
func mergeContent(in Input, existing *Website) (string, error) {
	raw, ok := in["content"]
	if !ok {
		if existing != nil {
			return existing.Content, nil
		}
		return "", nil
	}
	s, err := stringVal(raw)
	if err != nil {
		return "", err
	}
	if len(s) > contentMaxBytes {
		return "", ErrValidationFailed
	}
	return s, nil
}

// resolveMadeAt merges the nullable made_at datetime: absent keeps existing
// (nil for create), JSON null clears it, a datetime string is parsed into the
// v11 storage format.
func resolveMadeAt(in Input, existing *Website) (*time.Time, error) {
	raw, ok := in["made_at"]
	if !ok {
		if existing != nil {
			return existing.MadeAt, nil
		}
		return nil, nil
	}
	if isNull(raw) {
		return nil, nil
	}
	s, err := stringVal(raw)
	if err != nil {
		return nil, err
	}
	if s == "" {
		return nil, ErrValidationFailed
	}
	t, err := time.Parse("2006-01-02 15:04:05", s)
	if err != nil {
		return nil, ErrValidationFailed
	}
	return &t, nil
}

// resolveStatus merges the audit status field (0..1): absent defaults to 0
// (待审) on create and keeps existing on update.
func resolveStatus(in Input, existing *Website, isNew bool) (Status, error) {
	raw, ok := in["status"]
	if !ok {
		if existing != nil {
			return existing.Status, nil
		}
		return StatusPending, nil
	}
	v, err := strictUint64(raw)
	if err != nil || v > 1 {
		return 0, ErrValidationFailed
	}
	return Status(v), nil
}

// normalizeOrder validates and defaults the list order column, mirroring v11
// WebsiteListValidate's order rule (id/hits/hits_day/hits_week/hits_month/
// updated_at; default updated_at).
func normalizeOrder(order string) (string, error) {
	if order == "" {
		return "updated_at", nil
	}
	switch order {
	case "id", "hits", "hits_day", "hits_week", "hits_month", "updated_at":
		return order, nil
	default:
		return "", ErrValidationFailed
	}
}

// deriveLetter mirrors v11 WebsiteService::resolveLetter's fallback: the
// uppercased first character of en when it is [A-Z0-9], else empty.
func deriveLetter(en string) string {
	if en == "" {
		return ""
	}
	r, _ := utf8.DecodeRuneInString(en)
	upper := unicode.ToUpper(r)
	if (upper >= 'A' && upper <= 'Z') || (upper >= '0' && upper <= '9') {
		return string(upper)
	}
	return ""
}

// getUintField reads one uint field's current value for the merge (0 when the
// row is new).
func getUintField(existing *Website, key string) int64 {
	if existing == nil {
		return 0
	}
	switch key {
	case "level":
		return int64(existing.Level)
	case "is_locked":
		return int64(existing.IsLocked)
	case "sort":
		return int64(existing.Sort)
	default:
		return 0
	}
}

// mergeUintField merges one uint field: absent keeps existing (0 for create),
// present must be a strict non-negative integer within max.
func mergeUintField(in Input, existing *Website, key string, max int64, get func(*Website, string) int64) (int64, error) {
	raw, ok := in[key]
	if !ok {
		return get(existing, key), nil
	}
	v, err := strictUint64(raw)
	if err != nil || v > max {
		return 0, ErrValidationFailed
	}
	return v, nil
}

// getStringField returns the named string field from a Website ("" for a nil
// row), mirroring the field-name-driven string merge.
func getStringField(w *Website, key string) string {
	if w == nil {
		return ""
	}
	switch key {
	case "sub":
		return w.Sub
	case "color":
		return w.Color
	case "area":
		return w.Area
	case "lang":
		return w.Lang
	case "remarks":
		return w.Remarks
	case "tpl":
		return w.Tpl
	case "blurb":
		return w.Blurb
	case "pic":
		return w.Pic
	case "logo":
		return w.Logo
	case "name":
		return w.Name
	case "en":
		return w.En
	case "letter":
		return w.Letter
	case "jump_url":
		return w.JumpURL
	default:
		return ""
	}
}

// setStringField writes the named string field, the inverse of getStringField.
func setStringField(w *Website, key, v string) {
	switch key {
	case "sub":
		w.Sub = v
	case "color":
		w.Color = v
	case "area":
		w.Area = v
	case "lang":
		w.Lang = v
	case "remarks":
		w.Remarks = v
	case "tpl":
		w.Tpl = v
	case "blurb":
		w.Blurb = v
	case "pic":
		w.Pic = v
	case "logo":
		w.Logo = v
	}
}

// cloneWebsite returns a defensive copy of w (including a fresh RecycledAt /
// MadeAt value and a copied PicScreenshot slice) so callers cannot mutate
// stored state through a shared pointer.
func cloneWebsite(w Website) Website {
	cp := w
	if w.RecycledAt != nil {
		t := *w.RecycledAt
		cp.RecycledAt = &t
	}
	if w.MadeAt != nil {
		t := *w.MadeAt
		cp.MadeAt = &t
	}
	if w.PicScreenshot != nil {
		cp.PicScreenshot = append([]string(nil), w.PicScreenshot...)
	}
	return cp
}

// stringVal decodes a JSON string, rejecting any other JSON kind (including
// null), mirroring v11's is_string checks.
func stringVal(raw json.RawMessage) (string, error) {
	if isNull(raw) || len(bytes.TrimSpace(raw)) == 0 || bytes.TrimSpace(raw)[0] != '"' {
		return "", ErrValidationFailed
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", ErrValidationFailed
	}
	return s, nil
}

// strictUint64 decodes a JSON integer as a non-negative int64, rejecting
// strings, negative values, fractions/exponents and leading zeros (except "0"
// itself), mirroring v11 ConcernsStrictIntegers::strictUint.
func strictUint64(raw json.RawMessage) (int64, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return 0, ErrValidationFailed
	}
	switch t[0] {
	case '"', '-', '.', '+':
		return 0, ErrValidationFailed
	}
	s := string(t)
	if !isDigits(s) {
		return 0, ErrValidationFailed
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, ErrValidationFailed
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, ErrValidationFailed
	}
	return v, nil
}

// strictPosInt64 decodes a strictly positive JSON integer (>= 1), mirroring
// v11 ConcernsStrictIntegers::strictPosInt.
func strictPosInt64(raw json.RawMessage) (int64, error) {
	v, err := strictUint64(raw)
	if err != nil || v < 1 {
		return 0, ErrValidationFailed
	}
	return v, nil
}

// isNull reports whether raw is the JSON literal null.
func isNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// isDigits reports whether s is non-empty and every byte is an ASCII digit.
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
