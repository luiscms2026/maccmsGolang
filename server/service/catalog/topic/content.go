package topic

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// CacheDomain is the cache-version / page-cache domain of the topic module
// (v11 CacheKey::bumpDomain('topic') / invalidateContent('topic', id, null)).
const CacheDomain = "topic"

// I18nInput is one language's submitted translation. The Go topic_i18n schema
// carries eight translatable columns (name/sub/blurb/seo_key/seo_des/seo_title/
// content/type); the issue-#742 `remarks`/`tag` i18n ALTER is not merged.
type I18nInput struct {
	Name     string
	Sub      string
	Blurb    string
	SeoKey   string
	SeoDes   string
	SeoTitle string
	Content  string
	Type     string
}

// I18nRow is one stored topic_i18n row (the same eight translatable columns).
type I18nRow struct {
	Name     string
	Sub      string
	Blurb    string
	SeoKey   string
	SeoDes   string
	SeoTitle string
	Content  string
	Type     string
}

// I18nEntry is one language translation in the topic detail view.
type I18nEntry struct {
	Name     string
	Sub      string
	Blurb    string
	SeoKey   string
	SeoDes   string
	SeoTitle string
	Content  string
	Type     string
}

// PurifyFunc sanitizes one raw HTML fragment (v11 HtmlSanitizer::purify +
// ContentProtocol::imgSrcToMac). A nil hook passes content through unchanged.
type PurifyFunc func(s string) string

// PinyinFunc transliterates a name into its pinyin/alias bounded to maxLen
// runes (v11 Pinyin::get, used for the en fallback). A nil hook yields "" (the
// integrator wires the real pinyin table).
type PinyinFunc func(name string, maxLen int) string

// TagResolver resolves tag names to tag ids, creating missing tags, mirroring
// v11 TagService::resolveIds. A nil hook resolves nothing (tags cleared).
type TagResolver func(ctx context.Context, names []string) ([]int32, error)

// TagNames reads the tag names for (mid, rid). A nil hook yields empty.
type TagNames func(ctx context.Context, mid int8, rid int32) ([]string, error)

// WriteInvalidator is the write-after cache/index invalidation sink for
// create/update, mirroring v11 TopicService::save's tail: bumpDomain('topic'),
// invalidateContent('topic', id, null) (topic has no category) and Meili
// syncOne(MidTopic, id). A nil sink is a no-op and failures are swallowed.
type WriteInvalidator interface {
	BumpDomain(ctx context.Context, domain string) error
	InvalidateContent(ctx context.Context, domain string, id int32, categoryID *int32) error
	SyncMeili(ctx context.Context, mid int, ids []int32)
}

// ContentStore extends Store with the i18n/tag read and the atomic
// main+i18n+tag write. Adapters that only back the main-table CRUD implement
// Store alone; the service then writes the main table only and reports empty
// tags/i18n on detail (contract-test mode).
type ContentStore interface {
	Store
	// I18n returns the stored topic_i18n rows for id, keyed by lang.
	I18n(ctx context.Context, id int32) (map[string]I18nRow, error)
	// CreateWithContent inserts the main row plus its content_tag and
	// topic_i18n rows in ONE transaction and returns the assigned id.
	CreateWithContent(ctx context.Context, t *Topic, tagIDs []int32, i18n map[string]*I18nRow) (*Topic, error)
	// UpdateWithContent rewrites the main row and replaces its content_tag /
	// topic_i18n rows in ONE transaction.
	UpdateWithContent(ctx context.Context, t *Topic, tagIDs []int32, i18n map[string]*I18nRow) (*Topic, error)
}

// Option customizes a Manager.
type Option func(*Manager)

// WithPurify wires the content sanitizer. A nil func passes content through.
func WithPurify(f PurifyFunc) Option { return func(m *Manager) { m.purify = f } }

// WithPinyin wires the en-fallback transliteration. A nil func disables it.
func WithPinyin(f PinyinFunc) Option { return func(m *Manager) { m.pinyin = f } }

// WithTagResolver wires the tag name→id resolver.
func WithTagResolver(f TagResolver) Option { return func(m *Manager) { m.tagResolver = f } }

// WithTagNames wires the tag-name reader for detail.
func WithTagNames(f TagNames) Option { return func(m *Manager) { m.tagNames = f } }

// WithInvalidator injects the write-after invalidation sink.
func WithInvalidator(w WriteInvalidator) Option { return func(m *Manager) { m.invalidator = w } }

// WithRelationExists wires the relation dst_id vod/art existence hook.
func WithRelationExists(e RelationExists) Option { return func(m *Manager) { m.exists = e } }

// NewManagerWith returns a Manager with the given options (the positional
// NewManager / NewManagerWithExists remain for the existing tests).
func NewManagerWith(store Store, now func() time.Time, opts ...Option) *Manager {
	m := NewManager(store, now)
	for _, o := range opts {
		o(m)
	}
	return m
}

// normalizeI18n normalizes the submitted i18n map into stored rows: a nil
// language entry marks deletion; the eight scalar fields are guarded and the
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
		if row.SeoKey, err = guardString(in.SeoKey, seoMaxLen); err != nil {
			return nil, err
		}
		if row.SeoDes, err = guardString(in.SeoDes, seoMaxLen); err != nil {
			return nil, err
		}
		if row.SeoTitle, err = guardString(in.SeoTitle, seoMaxLen); err != nil {
			return nil, err
		}
		if row.Type, err = guardString(in.Type, midScopeMaxLen); err != nil {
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
// disallowed character.
func guardString(s string, maxLen int) (string, error) {
	v := strings.Trim(s, phpTrimChars)
	if utf8.RuneCountInString(v) > maxLen || hasDisallowedChar(v) {
		return "", ErrValidationFailed
	}
	return v, nil
}

// hasDisallowedChar is the FormatCharGuard subset (ASCII controls, DEL, Unicode
// line/paragraph separators, and the Cf format category minus the three allowed
// code points).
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

// imageSchemes is the whitelist for topic.pic (v11 IMAGE_URL_SCHEMES).
var imageSchemes = map[string]bool{"http": true, "https": true, "mac": true}

// allowedImageScheme reports whether a pic value passes the scheme whitelist.
func allowedImageScheme(url string) bool {
	scheme := extractScheme(url)
	if scheme == "" {
		return true
	}
	return imageSchemes[strings.ToLower(scheme)]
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

// deriveLetter derives the first-letter index from en (v11 resolveLetter).
func deriveLetter(letter, en string) string {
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

// toI18nEntry formats a stored i18n row into the detail view.
func toI18nEntry(r I18nRow) I18nEntry {
	return I18nEntry{
		Name:     r.Name,
		Sub:      r.Sub,
		Blurb:    r.Blurb,
		SeoKey:   r.SeoKey,
		SeoDes:   r.SeoDes,
		SeoTitle: r.SeoTitle,
		Content:  r.Content,
		Type:     r.Type,
	}
}
