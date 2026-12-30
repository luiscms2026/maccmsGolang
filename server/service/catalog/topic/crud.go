// Package topic — management CRUD slice (List/Detail/Create/Update).
//
// This file implements the D03 topic-management read/write paths on top of the
// related-content slice in related.go/service.go. It mirrors v11 TopicService
// (app/common/service/TopicService.php) for the create/update/detail/list
// rules:
//
//   - List filters by recycle state (`recycled_at` IS NULL / IS NOT NULL, the
//     same soft-delete column the recycle slice in T27 moves), optional status
//     and a name/sub/en keyword, ordered `updated_at DESC, id DESC` with
//     pagination.
//   - Detail returns the row plus its content_relation targets, read through
//     the existing relation model (Relation) and ordered by SortRelations —
//     the same "content_relation 读" the related-content slice already uses.
//   - Create/Update validate the submitted fields and the relations
//     (full-replace semantics), write the row and delete-then-insert the
//     content_relation targets in one logical save.
//
// topic has no `type_id` column (v10 专题没有分类): `type_id`, `type_id_1`
// and `classes` are not part of the allowed key set, so a create/update that
// submits them fails with validation_failed — mirroring v11's
// assertNoUnknownKeys (TopicService.php) which rejects those keys as unknown.
//
// The package is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `topic` / `content_relation`
// tables without touching this package. The dst_id existence check is expressed
// through the injected RelationExists hook (a nil hook skips that lookup,
// matching the relations/roles packages' contract-test mode). Tests run against
// the in-memory store and synthetic hooks only; no database, network or real
// data is involved.
//
// Out of scope for this slice and left to other tasks:
//   - recycle/restore/physical-delete are deferred to T27 (shared
//     RecycleBinService); this package only keeps the List recycle filter;
//   - i18n (topic_i18n read/write, fallback) is deferred to T28;
//   - the tag name list is accepted but the content_tag write-back
//     (TagService::resolveIds/attachIds) is not wired — deferred to the tags
//     slice; Detail returns no tags for now;
//   - the en pinyin fallback and letter derivation from en, the FormatCharGuard
//     control-character check, the content HtmlSanitizer/ContentProtocol
//     rewrite, the pic UrlSchemeGuard check, and the cache/Meili/page-cache
//     invalidation that v11 fires after a successful save are left to the
//     integrator;
//   - the strict JSON integer form (rejecting 1.5 / "1e3" / "01") is enforced
//     here at the decode boundary for the uint/relation fields, mirroring v11
//     ConcernsStrictIntegers.
package topic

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
	"unicode/utf8"
)

// Field width limits mirrored from v11 TopicService (the `topic` table column
// widths). phpTrimChars is PHP trim()'s default character list.
const (
	nameMaxLen     = 255
	enMaxLen       = 255
	subMaxLen      = 255
	letterMaxLen   = 1
	colorMaxLen    = 6
	tplMaxLen      = 30
	midScopeMaxLen = 255
	picMaxLen      = 1024
	seoMaxLen      = 255 // seo_key / seo_des / seo_title
	blurbMaxLen    = 255
	remarksMaxLen  = 100

	levelMax = 9
	sortMax  = 65535

	contentMaxBytes = 65535

	hitsMax    = 4294967295 // hits / hits_day / hits_week / hits_month
	counterMax = 16777215   // up / down / score_all / score_num

	maxRelations = 500
	maxTags      = 50

	phpTrimChars = " \t\n\r\x00\x0B"
)

// allowedTopLevelKeys mirrors v11 TopicService::ALLOWED_TOP_LEVEL_KEYS. It is
// the only place the accepted create/update key set lives; `type_id`,
// `type_id_1` and `classes` are intentionally absent.
var allowedTopLevelKeys = map[string]struct{}{
	"name": {}, "en": {}, "sub": {}, "letter": {}, "color": {}, "tpl": {},
	"mid_scope": {}, "pic": {}, "pic_thumb": {}, "pic_slide": {},
	"seo_key": {}, "seo_des": {}, "seo_title": {}, "blurb": {}, "remarks": {},
	"level": {}, "sort": {}, "content": {}, "extend": {}, "made_at": {},
	"status": {}, "tags": {}, "relations": {}, "i18n": {},
	"up": {}, "down": {}, "score": {}, "score_all": {}, "score_num": {},
	"hits": {}, "hits_day": {}, "hits_week": {}, "hits_month": {},
}

// extendFields mirrors v11 TopicService::EXTEND_FIELDS — the fixed key set of
// the v10 topic_extend serialized structure.
var extendFields = []string{"type", "area", "lang", "year", "star", "director", "state", "version"}

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 (validation_failed → 422,
// not_found → 404). topic has no type_id, so there is no topic_type_invalid.
const (
	CodeValidationFailed = "validation_failed"
	CodeNotFound         = "not_found"
)

// Sentinel errors. They are returned (possibly wrapped with %w) so callers can
// use errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("topic: validation_failed")
	ErrNotFound         = errors.New("topic: not_found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// Topic is the full topic row (management view). A nil RecycledAt means the
// row is visible (`recycled_at IS NULL`); a non-nil RecycledAt means the row
// is in the recycle bin.
type Topic struct {
	ID         int32
	Name       string
	En         string
	Sub        string
	Status     int8
	Sort       int32
	Letter     string
	Color      string
	Tpl        string
	MidScope   string
	Pic        string
	PicThumb   string
	PicSlide   string
	SeoKey     string
	SeoDes     string
	SeoTitle   string
	Blurb      string
	Remarks    string
	Level      int8
	Up         int64
	Down       int64
	Score      float64
	ScoreAll   int64
	ScoreNum   int64
	Hits       int64
	HitsDay    int64
	HitsWeek   int64
	HitsMonth  int64
	Content    string
	Extend     map[string]string
	HitsAt     *time.Time
	MadeAt     *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
	RecycledAt *time.Time
}

// Recycled reports whether the topic is currently in the recycle bin.
func (t Topic) Recycled() bool {
	return t.RecycledAt != nil
}

// ListItem is the list projection, mirroring v11 TopicService::list's field
// subset.
type ListItem struct {
	ID         int32
	Name       string
	En         string
	Status     int8
	Sort       int32
	Level      int8
	Pic        string
	Hits       int64
	HitsDay    int64
	HitsWeek   int64
	HitsMonth  int64
	UpdatedAt  time.Time
	RecycledAt *time.Time
}

// Filter is the list filter (v11 TopicListFilter).
type Filter struct {
	// Recycle selects the recycle-bin half: false = visible rows
	// (`recycled_at IS NULL`), true = recycled rows (`recycled_at IS NOT NULL`).
	Recycle bool
	// Status, when non-nil, filters to the exact status.
	Status *int8
	// Wd is a keyword matched (case-insensitive substring) against name/sub/en.
	// The v11 simplified/traditional variant expansion (ChineseVariants) is not
	// modelled here.
	Wd string
}

// ListResult is one page of topics.
type ListResult struct {
	Items []ListItem
	Total int64
}

// RelationRef is one content_relation target in the wire form {dst_mid,
// dst_id}, mirroring v11 TopicService's relation items. DstMid is 1 (vod) or 2
// (art).
type RelationRef struct {
	DstMid int8
	DstID  int32
}

// Detail is the management detail: the row plus its ordered relations, tags
// and i18n.
type Detail struct {
	Topic
	Relations []RelationRef
	Tags      []string
	I18n      map[string]I18nEntry
}

// Input is the raw create/update payload keyed by the v11 field name. Values
// are JSON raw messages so Create/Update reproduce v11's assertNoUnknownKeys
// (rejecting `type_id` and friends) and the per-field type rules directly.
// A key present with JSON `null` is, where v11 distinguishes it, treated as
// that null; for plain string/uint fields a null is rejected like any other
// non-matching type.
type Input map[string]json.RawMessage

// RelationExists reports whether dstMid (1=vod, 2=art) has a row with the
// given dstID. A nil hook skips the existence check (contract-test mode); the
// DB adapter supplies the real vod/art lookup.
type RelationExists func(ctx context.Context, dstMid int8, dstID int32) (bool, error)

// Store is the persistence boundary for the topic management CRUD. A GORM
// adapter implements it in production; MemoryStore backs tests and local dev.
// The adapter owns the surrounding transaction and row lock (v11 wraps the
// save in Db::transaction with lock(true)); it must apply ReplaceRelations in
// the same transaction as Create/Update.
type Store interface {
	// List returns the topics matching f, ordered updated_at DESC, id DESC,
	// paginated to page/perPage. It also returns the total matching count.
	List(ctx context.Context, f Filter, page, perPage int) ([]ListItem, int64, error)
	// Find returns the topic with the given id (regardless of recycle state),
	// or nil when it does not exist.
	Find(ctx context.Context, id int32) (*Topic, error)
	// Create inserts a new topic row and returns the persisted row with its
	// assigned id.
	Create(ctx context.Context, t *Topic) (*Topic, error)
	// Update persists changes to the topic row identified by t.ID and returns
	// the persisted row. It is only called for rows the service has already
	// loaded via Find; adapters should still report a missing row as nil.
	Update(ctx context.Context, t *Topic) (*Topic, error)
	// ReplaceRelations deletes all content_relation rows owned by the topic
	// (src_mid=MID, src_id=topicID) and inserts rels in order, assigning sort
	// from the slice index. It mirrors v11 TopicService::writeRelations.
	ReplaceRelations(ctx context.Context, topicID int32, rels []Relation) error
	// Relations returns the topic's content_relation rows. Ordering is not
	// required: the service sorts them (SortRelations).
	Relations(ctx context.Context, topicID int32) ([]Relation, error)
}

// Manager implements the D03 topic management CRUD slice.
type Manager struct {
	store       Store
	now         func() time.Time
	exists      RelationExists
	purify      PurifyFunc
	pinyin      PinyinFunc
	tagResolver TagResolver
	tagNames    TagNames
	invalidator WriteInvalidator
}

// NewManager returns a Manager backed by the given store with no relation
// existence hook wired (contract-test mode: dst_id is validated for positivity
// but the vod/art row existence check is skipped). A nil now defaults to
// time.Now.
func NewManager(store Store, now func() time.Time) *Manager {
	if now == nil {
		now = time.Now
	}
	return &Manager{store: store, now: now}
}

// NewManagerWithExists returns a Manager that also validates each relation's
// dst_id against the injected vod/art lookup. A nil exists behaves like
// NewManager.
func NewManagerWithExists(store Store, now func() time.Time, exists RelationExists) *Manager {
	m := NewManager(store, now)
	m.exists = exists
	return m
}

// List returns one page of topics matching the filter. page/perPage are clamped
// to sane bounds (v11 defaults page=1, perPage=20); the store owns the exact
// ordering and pagination.
func (m *Manager) List(ctx context.Context, f Filter, page, perPage int) (*ListResult, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	items, total, err := m.store.List(ctx, f, page, perPage)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []ListItem{}
	}
	return &ListResult{Items: items, Total: total}, nil
}

// Detail returns the topic with the given id plus its ordered relations, or
// ErrNotFound when it does not exist. It reads the row regardless of recycle
// state (matching v11 TopicService::detail) and reads relations through the
// content_relation read model (Store.Relations) ordered by SortRelations.
func (m *Manager) Detail(ctx context.Context, id int32) (*Detail, error) {
	return m.detail(ctx, id)
}

// Create validates the input and inserts a new topic. name must be present and
// non-empty after trimming; an unknown key (including type_id) or any invalid
// field/relation fails with validation_failed. It returns the persisted detail.
func (m *Manager) Create(ctx context.Context, in Input) (*Detail, error) {
	return m.save(ctx, 0, in)
}

// Update applies a change to the topic identified by id. A missing or recycled
// row returns ErrNotFound; an unknown key (including type_id) or invalid field
// fails with validation_failed. Relations follow v11 full-replace semantics:
// a submitted relations list replaces the topic's targets, and an absent
// relations key clears them (exactly as v11 TopicService::save writes an empty
// list). It returns the persisted detail.
func (m *Manager) Update(ctx context.Context, id int32, in Input) (*Detail, error) {
	return m.save(ctx, id, in)
}

// save is the single write entry, mirroring v11 TopicService::save/persist.
func (m *Manager) save(ctx context.Context, id int32, in Input) (*Detail, error) {
	if err := assertNoUnknownKeys(in); err != nil {
		return nil, err
	}

	isNew := id == 0
	now := m.now()

	var existing *Topic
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

	// Relations are resolved (and existence-checked) before the write, mirroring
	// v11's "resolve relations before entering the transaction".
	rels, err := m.normalizeRelations(ctx, in)
	if err != nil {
		return nil, err
	}

	// tags (full-replace: absent → cleared) and i18n (present-replace /
	// absent-keep) are resolved before the write.
	tagIDs, err := m.resolveTags(ctx, in)
	if err != nil {
		return nil, err
	}
	i18n, err := m.resolveI18nInput(in)
	if err != nil {
		return nil, err
	}

	topic, err := m.resolveTopic(in, existing, isNew, now)
	if err != nil {
		return nil, err
	}

	var persisted *Topic
	if cs, ok := m.store.(ContentStore); ok {
		if isNew {
			persisted, err = cs.CreateWithContent(ctx, topic, tagIDs, i18n)
		} else {
			persisted, err = cs.UpdateWithContent(ctx, topic, tagIDs, i18n)
		}
	} else if isNew {
		persisted, err = m.store.Create(ctx, topic)
	} else {
		persisted, err = m.store.Update(ctx, topic)
	}
	if err != nil {
		return nil, err
	}
	if persisted == nil {
		return nil, ErrNotFound
	}

	if err := m.store.ReplaceRelations(ctx, persisted.ID, rels); err != nil {
		return nil, err
	}

	m.afterWrite(ctx, persisted.ID)
	return m.detail(ctx, persisted.ID)
}

// resolveTags resolves the submitted tag names to ids (full-replace: absent →
// empty → cleared). A nil resolver leaves the id list nil (tags not managed).
func (m *Manager) resolveTags(ctx context.Context, in Input) ([]int32, error) {
	if m.tagResolver == nil {
		return nil, nil
	}
	names := []string{}
	if raw, ok := in["tags"]; ok {
		var list []string
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, ErrValidationFailed
		}
		if len(list) > maxTags {
			return nil, ErrValidationFailed
		}
		names = list
	}
	return m.tagResolver(ctx, names)
}

// resolveI18nInput normalizes the submitted i18n (nil map → absent → keep).
func (m *Manager) resolveI18nInput(in Input) (map[string]*I18nRow, error) {
	raw, ok := in["i18n"]
	if !ok {
		return nil, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, ErrValidationFailed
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
			return nil, ErrValidationFailed
		}
		for k := range fields {
			switch k {
			case "name", "sub", "blurb", "seo_key", "seo_des", "seo_title", "content", "type":
			default:
				return nil, ErrValidationFailed
			}
		}
		for _, k := range []string{"name", "sub", "blurb", "seo_key", "seo_des", "seo_title", "content", "type"} {
			if v, present := fields[k]; present {
				s, err := stringVal(v)
				if err != nil {
					return nil, err
				}
				switch k {
				case "name":
					entry.Name = s
				case "sub":
					entry.Sub = s
				case "blurb":
					entry.Blurb = s
				case "seo_key":
					entry.SeoKey = s
				case "seo_des":
					entry.SeoDes = s
				case "seo_title":
					entry.SeoTitle = s
				case "content":
					entry.Content = s
				case "type":
					entry.Type = s
				}
			}
		}
		out[lang] = entry
	}
	return m.normalizeI18n(out)
}

// afterWrite fires the write-after invalidation (bumpDomain('topic') +
// invalidateContent('topic', id, null) + mid=3 Meili sync).
func (m *Manager) afterWrite(ctx context.Context, id int32) {
	if m.invalidator == nil {
		return
	}
	_ = m.invalidator.BumpDomain(ctx, CacheDomain)
	_ = m.invalidator.InvalidateContent(ctx, CacheDomain, id, nil)
	m.invalidator.SyncMeili(ctx, MID, []int32{id})
}

// detail reads the row and its relations/tags/i18n and assembles the Detail
// view.
func (m *Manager) detail(ctx context.Context, id int32) (*Detail, error) {
	t, err := m.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, ErrNotFound
	}
	rels, err := m.store.Relations(ctx, id)
	if err != nil {
		return nil, err
	}
	SortRelations(rels)
	refs := make([]RelationRef, 0, len(rels))
	for _, r := range rels {
		refs = append(refs, RelationRef{DstMid: r.DstMid, DstID: r.DstID})
	}

	d := &Detail{Topic: *t, Relations: refs, I18n: map[string]I18nEntry{}}
	if m.tagNames != nil {
		if tags, err := m.tagNames(ctx, MID, id); err != nil {
			return nil, err
		} else {
			d.Tags = tags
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

// resolveTopic merges and validates the submitted fields against the existing
// row (nil for create), producing the row to persist. It mirrors v11
// TopicService::persist's per-field merge helpers.
func (m *Manager) resolveTopic(in Input, existing *Topic, isNew bool, now time.Time) (*Topic, error) {
	t := &Topic{}
	if existing != nil {
		*t = cloneTopic(*existing)
	}

	// name (required non-empty after trim, ≤255).
	name, err := mergeStringField(in, existing, "name", nameMaxLen)
	if err != nil {
		return nil, err
	}
	if strings.Trim(name, phpTrimChars) == "" {
		return nil, ErrValidationFailed
	}
	t.Name = name

	// Plain string fields (trim + rune-length guard; the en pinyin fallback and
	// letter derivation are not modelled).
	for _, f := range []struct {
		key string
		max int
	}{
		{"en", enMaxLen}, {"sub", subMaxLen}, {"color", colorMaxLen}, {"tpl", tplMaxLen},
		{"pic", picMaxLen}, {"pic_thumb", picMaxLen}, {"pic_slide", picMaxLen},
		{"seo_key", seoMaxLen}, {"seo_des", seoMaxLen}, {"seo_title", seoMaxLen},
		{"blurb", blurbMaxLen}, {"remarks", remarksMaxLen}, {"letter", letterMaxLen},
	} {
		v, err := mergeStringField(in, existing, f.key, f.max)
		if err != nil {
			return nil, err
		}
		setStringField(t, f.key, v)
	}

	// en pinyin fallback + letter derivation (v11 resolveEn / resolveLetter).
	if t.En == "" && m.pinyin != nil {
		t.En = m.pinyin(t.Name, enMaxLen)
	}
	t.Letter = deriveLetter(t.Letter, t.En)

	// pic scheme whitelist (v11 UrlSchemeGuard::IMAGE_URL_SCHEMES).
	if t.Pic != "" && !allowedImageScheme(t.Pic) {
		return nil, ErrValidationFailed
	}

	// mid_scope: string (or integer coerced to decimal string), ≤255.
	midScope, err := resolveMidScope(in, existing)
	if err != nil {
		return nil, err
	}
	t.MidScope = midScope

	// content: string ≤65535 bytes, passed through the injected sanitizer.
	content, err := mergeContent(in, existing)
	if err != nil {
		return nil, err
	}
	if m.purify != nil {
		content = m.purify(content)
	}
	t.Content = content

	// blurb: when empty, fall back to the first 100 chars of stripped content.
	if strings.Trim(t.Blurb, phpTrimChars) == "" {
		t.Blurb = truncateRunes(strings.TrimSpace(stripTags(t.Content)), 100)
	}

	// extend: full-replace — absent yields the 8 empty defaults.
	extend, err := resolveExtend(in)
	if err != nil {
		return nil, err
	}
	t.Extend = extend

	// made_at: nullable datetime.
	madeAt, err := resolveMadeAt(in, existing)
	if err != nil {
		return nil, err
	}
	t.MadeAt = madeAt

	// status (0..1), default 1 on create.
	status, err := resolveStatus(in, existing, isNew)
	if err != nil {
		return nil, err
	}
	t.Status = status

	// level (0..9) and sort (0..65535).
	for _, f := range []struct {
		key   string
		max   int64
		apply func(v int64)
	}{
		{"level", levelMax, func(v int64) { t.Level = int8(v) }},
		{"sort", sortMax, func(v int64) { t.Sort = int32(v) }},
	} {
		v, err := mergeUintField(in, existing, f.key, f.max, getUintField)
		if err != nil {
			return nil, err
		}
		f.apply(v)
	}

	// score: 0..10, rounded to one decimal, only when submitted.
	if raw, ok := in["score"]; ok {
		score, err := numberVal(raw)
		if err != nil || score < 0 || score > 10 {
			return nil, ErrValidationFailed
		}
		t.Score = math.Round(score*10) / 10
	}

	// Counter fields (issue #798): written only when the key is present, so an
	// absent key keeps the current value instead of resetting a concurrent
	// counter increment.
	for _, f := range []struct {
		key   string
		max   int64
		apply func(v int64)
	}{
		{"hits", hitsMax, func(v int64) { t.Hits = v }},
		{"hits_day", hitsMax, func(v int64) { t.HitsDay = v }},
		{"hits_week", hitsMax, func(v int64) { t.HitsWeek = v }},
		{"hits_month", hitsMax, func(v int64) { t.HitsMonth = v }},
		{"up", counterMax, func(v int64) { t.Up = v }},
		{"down", counterMax, func(v int64) { t.Down = v }},
		{"score_all", counterMax, func(v int64) { t.ScoreAll = v }},
		{"score_num", counterMax, func(v int64) { t.ScoreNum = v }},
	} {
		if raw, ok := in[f.key]; ok {
			v, err := strictUint64(raw)
			if err != nil || v > f.max {
				return nil, ErrValidationFailed
			}
			f.apply(v)
		}
	}

	// Timestamps.
	if isNew {
		t.CreatedAt = now
		t.UpdatedAt = now
	} else {
		t.UpdatedAt = now
	}

	return t, nil
}

// normalizeRelations decodes and validates the relations field (full-replace
// semantics), mirroring v11 TopicService::normalizeRelations. A missing
// relations key returns an empty list (which clears the topic's relations).
func (m *Manager) normalizeRelations(ctx context.Context, in Input) ([]Relation, error) {
	raw, ok := in["relations"]
	if !ok {
		return []Relation{}, nil
	}

	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, ErrValidationFailed
	}
	if len(items) > maxRelations {
		return nil, ErrValidationFailed
	}

	seen := make(map[[2]int64]struct{}, len(items))
	out := make([]Relation, 0, len(items))
	for _, item := range items {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(item, &obj); err != nil {
			return nil, ErrValidationFailed
		}
		midRaw, hasMid := obj["dst_mid"]
		idRaw, hasID := obj["dst_id"]
		if !hasMid || !hasID || len(obj) != 2 {
			return nil, ErrValidationFailed
		}

		mid, err := strictUint64(midRaw)
		if err != nil || mid != MIDVod && mid != MIDArt {
			return nil, ErrValidationFailed
		}
		id, err := strictUint64(idRaw)
		if err != nil || id < 1 || id > math.MaxInt32 {
			return nil, ErrValidationFailed
		}

		if m.exists != nil {
			found, err := m.exists(ctx, int8(mid), int32(id))
			if err != nil {
				return nil, err
			}
			if !found {
				return nil, ErrValidationFailed
			}
		}

		key := [2]int64{mid, id}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, Relation{DstMid: int8(mid), DstID: int32(id)})
	}
	return out, nil
}

// assertNoUnknownKeys rejects any key outside allowedTopLevelKeys, mirroring
// v11 TopicService::assertNoUnknownKeys. type_id / type_id_1 / classes are
// therefore rejected with validation_failed (topic has no type_id).
func assertNoUnknownKeys(in Input) error {
	for key := range in {
		if _, ok := allowedTopLevelKeys[key]; !ok {
			return fmt.Errorf("%w: unknown field %q", ErrValidationFailed, key)
		}
	}
	return nil
}

// mergeStringField merges one plain string field: absent keeps the existing
// value ("" for create), present is trimmed and rune-length checked.
func mergeStringField(in Input, existing *Topic, key string, max int) (string, error) {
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

// resolveMidScope merges the mid_scope field: absent keeps existing ("" for
// create); an integer is stored as its decimal string; a string is stored
// verbatim (≤255 runes).
func resolveMidScope(in Input, existing *Topic) (string, error) {
	raw, ok := in["mid_scope"]
	if !ok {
		if existing != nil {
			return existing.MidScope, nil
		}
		return "", nil
	}

	t := bytes.TrimSpace(raw)
	if len(t) > 0 && t[0] == '"' {
		s, err := stringVal(raw)
		if err != nil {
			return "", err
		}
		if utf8.RuneCountInString(s) > midScopeMaxLen {
			return "", ErrValidationFailed
		}
		return s, nil
	}
	v, err := strictUint64(raw)
	if err != nil {
		return "", ErrValidationFailed
	}
	return strconv.FormatInt(v, 10), nil
}

// mergeContent merges the content field: absent keeps existing ("" for
// create), present must be a string within the TEXT byte cap.
func mergeContent(in Input, existing *Topic) (string, error) {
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

// resolveExtend implements the full-replace extend semantics: absent → all 8
// keys empty; present → an object (or the PHP `[]` empty-list quirk) whose keys
// must be within extendFields and whose values are strings ≤255.
func resolveExtend(in Input) (map[string]string, error) {
	defaults := emptyExtend()

	raw, ok := in["extend"]
	if !ok {
		return defaults, nil
	}

	t := bytes.TrimSpace(raw)
	if len(t) > 0 && t[0] == '[' {
		// PHP collapses `{}` and `[]` to the same empty array; an empty list is
		// treated as the default object, a non-empty list is invalid.
		if isEmptyList(raw) {
			return defaults, nil
		}
		return nil, ErrValidationFailed
	}

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, ErrValidationFailed
	}
	for key := range obj {
		if !contains(extendFields, key) {
			return nil, ErrValidationFailed
		}
	}
	for _, field := range extendFields {
		if vraw, ok := obj[field]; ok {
			s, err := stringVal(vraw)
			if err != nil {
				return nil, err
			}
			if utf8.RuneCountInString(s) > 255 {
				return nil, ErrValidationFailed
			}
			defaults[field] = s
		}
	}
	return defaults, nil
}

// resolveMadeAt merges the nullable made_at datetime: absent keeps existing
// (nil for create), JSON null clears it, a datetime string is parsed into the
// v11 storage format.
func resolveMadeAt(in Input, existing *Topic) (*time.Time, error) {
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

// resolveStatus merges the status field (0..1): absent defaults to 1 on create
// and keeps existing on update.
func resolveStatus(in Input, existing *Topic, isNew bool) (int8, error) {
	raw, ok := in["status"]
	if !ok {
		if existing != nil {
			return existing.Status, nil
		}
		return 1, nil
	}
	v, err := strictUint64(raw)
	if err != nil || v > 1 {
		return 0, ErrValidationFailed
	}
	return int8(v), nil
}

// getUintField reads one uint field's current value for the merge (0 when the
// row is new). It is a small shim so mergeUintField stays field-name driven.
func getUintField(existing *Topic, key string) int64 {
	if existing == nil {
		return 0
	}
	switch key {
	case "level":
		return int64(existing.Level)
	case "sort":
		return int64(existing.Sort)
	default:
		return 0
	}
}

// mergeUintField merges one uint field: absent keeps existing (0 for create),
// present must be a strict non-negative integer within max.
func mergeUintField(in Input, existing *Topic, key string, max int64, get func(*Topic, string) int64) (int64, error) {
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

// getStringField returns the named string field from a Topic (0 value for a
// nil row), mirroring the field-name-driven string merge.
func getStringField(t *Topic, key string) string {
	if t == nil {
		return ""
	}
	switch key {
	case "name":
		return t.Name
	case "en":
		return t.En
	case "sub":
		return t.Sub
	case "color":
		return t.Color
	case "tpl":
		return t.Tpl
	case "pic":
		return t.Pic
	case "pic_thumb":
		return t.PicThumb
	case "pic_slide":
		return t.PicSlide
	case "seo_key":
		return t.SeoKey
	case "seo_des":
		return t.SeoDes
	case "seo_title":
		return t.SeoTitle
	case "blurb":
		return t.Blurb
	case "remarks":
		return t.Remarks
	case "letter":
		return t.Letter
	default:
		return ""
	}
}

// setStringField writes the named string field, the inverse of getStringField.
func setStringField(t *Topic, key, v string) {
	switch key {
	case "name":
		t.Name = v
	case "en":
		t.En = v
	case "sub":
		t.Sub = v
	case "color":
		t.Color = v
	case "tpl":
		t.Tpl = v
	case "pic":
		t.Pic = v
	case "pic_thumb":
		t.PicThumb = v
	case "pic_slide":
		t.PicSlide = v
	case "seo_key":
		t.SeoKey = v
	case "seo_des":
		t.SeoDes = v
	case "seo_title":
		t.SeoTitle = v
	case "blurb":
		t.Blurb = v
	case "remarks":
		t.Remarks = v
	case "letter":
		t.Letter = v
	}
}

// emptyExtend returns the 8-key extend object with all values empty.
func emptyExtend() map[string]string {
	m := make(map[string]string, len(extendFields))
	for _, f := range extendFields {
		m[f] = ""
	}
	return m
}

// cloneTopic returns a defensive copy of t (including a fresh RecycledAt /
// MadeAt / HitsAt value) so callers cannot mutate stored state through a
// shared pointer.
func cloneTopic(t Topic) Topic {
	cp := t
	if t.RecycledAt != nil {
		v := *t.RecycledAt
		cp.RecycledAt = &v
	}
	if t.MadeAt != nil {
		v := *t.MadeAt
		cp.MadeAt = &v
	}
	if t.HitsAt != nil {
		v := *t.HitsAt
		cp.HitsAt = &v
	}
	if t.Extend != nil {
		cp.Extend = make(map[string]string, len(t.Extend))
		for k, v := range t.Extend {
			cp.Extend[k] = v
		}
	}
	return cp
}

// stringVal decodes a JSON string, rejecting any other JSON kind (including
// null), mirroring v11's is_string checks.
func stringVal(raw json.RawMessage) (string, error) {
	if isNull(raw) || bytes.TrimSpace(raw)[0] != '"' {
		return "", ErrValidationFailed
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", ErrValidationFailed
	}
	return s, nil
}

// numberVal decodes a JSON number (int or float), rejecting strings and other
// kinds. It mirrors v11's score is_int/is_float check.
func numberVal(raw json.RawMessage) (float64, error) {
	if isNull(raw) {
		return 0, ErrValidationFailed
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil {
		return 0, ErrValidationFailed
	}
	return f, nil
}

// strictUint64 decodes a JSON integer as a non-negative int64, rejecting
// strings, negative values, fractions/exponents and leading zeros (except "0"
// itself), mirroring v11 ConcernsStrictIntegers::strictUint for the uint
// fields and strictPosInt for the positive ones.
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

// isNull reports whether raw is the JSON literal null.
func isNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// isEmptyList reports whether raw is an empty JSON array `[]`.
func isEmptyList(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("[]"))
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

// contains reports whether s is present in list.
func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// stripTags removes `<...>` sequences from s — the minimal analogue of PHP
// strip_tags for the blurb fallback (v11 mb_substr(trim(strip_tags(content)),
// 0, 100)). Full HTML handling is deferred.
func stripTags(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	in := false
	for _, r := range s {
		switch {
		case r == '<':
			in = true
		case r == '>':
			in = false
		case !in:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// truncateRunes truncates s to at most n runes (PHP mb_substr semantics).
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
