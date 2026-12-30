package website

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"
)

// CacheDomain is the cache-version / page-cache domain of the website module
// (v11 CacheKey::bumpDomain('website') / invalidateContent('website', id,
// type_id)).
const CacheDomain = "website"

// I18nInput is one language's submitted translation. The Go website_i18n
// schema carries nine translatable columns (name/sub/blurb/content/area/
// language/tag/class/remarks).
type I18nInput struct {
	Name     string
	Sub      string
	Blurb    string
	Content  string
	Area     string
	Language string
	Tag      string
	Class    string
	Remarks  string
}

// I18nRow is one stored website_i18n row (the same nine columns).
type I18nRow struct {
	Name     string
	Sub      string
	Blurb    string
	Content  string
	Area     string
	Language string
	Tag      string
	Class    string
	Remarks  string
}

// I18nEntry is one language translation in the website detail view.
type I18nEntry struct {
	Name     string
	Sub      string
	Blurb    string
	Content  string
	Area     string
	Language string
	Tag      string
	Class    string
	Remarks  string
}

// Detail is the full website detail view: the main-table row plus its tags,
// classes and i18n.
type Detail struct {
	Website
	Tags    []string
	Classes []string
	I18n    map[string]I18nEntry
}

// PurifyFunc sanitizes one raw HTML fragment (v11 HtmlSanitizer::purify +
// ContentProtocol::allToMac). A nil hook passes content through unchanged.
type PurifyFunc func(s string) string

// PinyinFunc transliterates a name into its pinyin/alias bounded to maxLen
// runes (v11 Pinyin::get, used for the en fallback). A nil hook yields "".
type PinyinFunc func(name string, maxLen int) string

// TagResolver resolves tag names to tag ids, creating missing tags (v11
// TagService::resolveIds). A nil hook resolves nothing (tags cleared).
type TagResolver func(ctx context.Context, names []string) ([]int32, error)

// ClassResolver resolves class names to class ids for a module (v11
// KlassService::resolveIds). A nil hook resolves nothing.
type ClassResolver func(ctx context.Context, mid int8, names []string) ([]int32, error)

// TagNames reads the tag names for (mid, rid). A nil hook yields empty.
type TagNames func(ctx context.Context, mid int8, rid int32) ([]string, error)

// ClassNames reads the class names for (mid, rid). A nil hook yields empty.
type ClassNames func(ctx context.Context, mid int8, rid int32) ([]string, error)

// WriteInvalidator is the write-after cache/index invalidation sink for
// create/update, mirroring v11 WebsiteService::save's tail: bumpDomain
// ('website'), invalidateContent('website', id, type_id) and Meili syncOne
// (MidWebsite, id). A nil sink is a no-op and failures are swallowed.
type WriteInvalidator interface {
	BumpDomain(ctx context.Context, domain string) error
	InvalidateContent(ctx context.Context, domain string, id int32, categoryID *int32) error
	SyncMeili(ctx context.Context, mid int, ids []int32)
}

// ContentStore extends Repository with the i18n/tag/class read and the atomic
// main+i18n+tag+class write. Adapters that only back the main-table CRUD
// implement Repository alone; the service then writes the main table only and
// reports empty tags/classes/i18n on detail (contract-test mode).
type ContentStore interface {
	Repository
	// I18n returns the stored website_i18n rows for id, keyed by lang.
	I18n(ctx context.Context, id int32) (map[string]I18nRow, error)
	// CreateWithContent inserts the main row plus its content_tag /
	// content_class / website_i18n rows in ONE transaction.
	CreateWithContent(ctx context.Context, w *Website, tagIDs, classIDs []int32, i18n map[string]*I18nRow) (*Website, error)
	// UpdateWithContent rewrites the main row and replaces its content_tag /
	// content_class / website_i18n rows in ONE transaction.
	UpdateWithContent(ctx context.Context, w *Website, tagIDs, classIDs []int32, i18n map[string]*I18nRow) (*Website, error)
}

// Option customizes a Manager.
type Option func(*Manager)

// WithPurify wires the content sanitizer. A nil func passes content through.
func WithPurify(f PurifyFunc) Option { return func(m *Manager) { m.purify = f } }

// WithPinyin wires the en-fallback transliteration. A nil func disables it.
func WithPinyin(f PinyinFunc) Option { return func(m *Manager) { m.pinyin = f } }

// WithTagResolver wires the tag name→id resolver.
func WithTagResolver(f TagResolver) Option { return func(m *Manager) { m.tagResolver = f } }

// WithClassResolver wires the class name→id resolver.
func WithClassResolver(f ClassResolver) Option { return func(m *Manager) { m.classResolver = f } }

// WithTagNames wires the tag-name reader for detail.
func WithTagNames(f TagNames) Option { return func(m *Manager) { m.tagNames = f } }

// WithClassNames wires the class-name reader for detail.
func WithClassNames(f ClassNames) Option { return func(m *Manager) { m.classNames = f } }

// WithInvalidator injects the write-after invalidation sink.
func WithInvalidator(w WriteInvalidator) Option { return func(m *Manager) { m.invalidator = w } }

// NewManagerWith returns a Manager with the given options (the positional
// NewManager remains for the existing tests).
func NewManagerWith(store Repository, now func() time.Time, opts ...Option) *Manager {
	m := NewManager(store, now)
	for _, o := range opts {
		o(m)
	}
	return m
}

// normalizeI18n normalizes the submitted i18n map into stored rows: a nil
// language entry marks deletion; the nine scalar fields are guarded and the
// content is sanitized via the Manager's purify hook.
func (m *Manager) normalizeI18n(raw map[string]*I18nInput) (map[string]*I18nRow, error) {
	out := make(map[string]*I18nRow, len(raw))
	for lang, in := range raw {
		if in == nil {
			out[lang] = nil
			continue
		}
		row := &I18nRow{}
		var err error
		if row.Name, err = guardString(in.Name, nameMaxLen); err != nil {
			return nil, err
		}
		if row.Sub, err = guardString(in.Sub, subMaxLen); err != nil {
			return nil, err
		}
		if row.Blurb, err = guardString(in.Blurb, blurbMaxLen); err != nil {
			return nil, err
		}
		if row.Area, err = guardString(in.Area, areaMaxLen); err != nil {
			return nil, err
		}
		if row.Language, err = guardString(in.Language, langMaxLen); err != nil {
			return nil, err
		}
		if row.Tag, err = guardString(in.Tag, 255); err != nil {
			return nil, err
		}
		if row.Class, err = guardString(in.Class, 255); err != nil {
			return nil, err
		}
		if row.Remarks, err = guardString(in.Remarks, 255); err != nil {
			return nil, err
		}
		if len(in.Content) > contentMaxBytes {
			return nil, ErrValidationFailed
		}
		if m.purify != nil {
			row.Content = m.purify(in.Content)
		} else {
			row.Content = in.Content
		}
		out[lang] = row
	}
	return out, nil
}

// guardString trims, then rejects an over-long value or a FormatCharGuard
// disallowed character (shared by the i18n normalization).
func guardString(s string, maxLen int) (string, error) {
	v := strings.Trim(s, phpTrimChars)
	if utf8.RuneCountInString(v) > maxLen || hasDisallowedChar(v) {
		return "", ErrValidationFailed
	}
	return v, nil
}

// toI18nEntry formats a stored i18n row into the detail view.
func toI18nEntry(r I18nRow) I18nEntry {
	return I18nEntry{
		Name:     r.Name,
		Sub:      r.Sub,
		Blurb:    r.Blurb,
		Content:  r.Content,
		Area:     r.Area,
		Language: r.Language,
		Tag:      r.Tag,
		Class:    r.Class,
		Remarks:  r.Remarks,
	}
}
