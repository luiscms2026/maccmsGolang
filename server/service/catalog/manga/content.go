package manga

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"
)

// CacheDomain is the cache-version / page-cache domain of the manga module
// (v11 CacheKey::bumpDomain('manga') / invalidateContent('manga', id, type_id)).
const CacheDomain = "manga"

// I18nInput is one language's submitted translation. The Go manga_i18n schema
// carries five translatable columns (name/sub/blurb/remarks/content); the
// issue-#742 tag/class ALTER is not merged.
type I18nInput struct {
	Name    string
	Sub     string
	Blurb   string
	Remarks string
	Content string
}

// I18nRow is one stored manga_i18n row.
type I18nRow struct {
	Name    string
	Sub     string
	Blurb   string
	Remarks string
	Content string
}

// I18nEntry is one language translation in the manga detail view.
type I18nEntry struct {
	Name    string
	Sub     string
	Blurb   string
	Remarks string
	Content string
}

// Screenshot is one entry of the pic_screenshot JSON column (bare URL or
// {name, url}).
type Screenshot struct {
	Name string
	URL  string
}

// Detail is the full manga detail view: the main-table row plus its chapters,
// tags, classes, i18n and relations.
type Detail struct {
	Manga
	Chapters  []ChapterRow
	Tags      []string
	Classes   []string
	I18n      map[string]I18nEntry
	Relations []RelationRef
}

// RelationRef is one content_relation target {dst_mid, dst_id} (1=vod, 2=art).
type RelationRef struct {
	DstMid int8
	DstID  int32
}

// PurifyFunc sanitizes one raw HTML fragment (v11 HtmlSanitizer::purify +
// ContentProtocol::imgSrcToMac). A nil hook passes content through.
type PurifyFunc func(s string) string

// PinyinFunc transliterates a name into its pinyin/alias bounded to maxLen
// runes (v11 Pinyin::get, used for the en fallback). A nil hook yields "".
type PinyinFunc func(name string, maxLen int) string

// TagResolver resolves tag names to tag ids, creating missing tags (v11
// TagService::resolveIds). A nil hook resolves nothing.
type TagResolver func(ctx context.Context, names []string) ([]int32, error)

// ClassResolver resolves class names to class ids for a module (v11
// KlassService::resolveIds). A nil hook resolves nothing.
type ClassResolver func(ctx context.Context, mid int8, names []string) ([]int32, error)

// TagNames reads the tag names for (mid, rid). A nil hook yields empty.
type TagNames func(ctx context.Context, mid int8, rid int32) ([]string, error)

// ClassNames reads the class names for (mid, rid). A nil hook yields empty.
type ClassNames func(ctx context.Context, mid int8, rid int32) ([]string, error)

// RelationExists reports whether dstMid (1=vod, 2=art) has a row with dstID. A
// nil hook skips the check (contract-test mode).
type RelationExists func(ctx context.Context, dstMid int8, dstID int32) (bool, error)

// WriteInvalidator is the write-after cache/index invalidation sink for
// create/update, mirroring v11 MangaService::save's tail: bumpDomain('manga'),
// invalidateContent('manga', id, type_id) and Meili syncOne(MidManga, id). A
// nil sink is a no-op and failures are swallowed.
type WriteInvalidator interface {
	BumpDomain(ctx context.Context, domain string) error
	InvalidateContent(ctx context.Context, domain string, id int32, categoryID *int32) error
	SyncMeili(ctx context.Context, mid int, ids []int32)
}

// ContentStore extends MangaStore with the i18n/tag/class/relation read and the
// atomic main+i18n+tag+class+relation write (chapters are already owned by
// MangaStore). Adapters that only back the main+chapter CRUD implement
// MangaStore alone; the service then writes the main table only and reports
// empty tags/classes/i18n/relations on detail.
type ContentStore interface {
	MangaStore
	// I18n returns the stored manga_i18n rows for id, keyed by lang.
	I18n(ctx context.Context, id int32) (map[string]I18nRow, error)
	// Relations returns the content_relation items for (MidManga, id).
	Relations(ctx context.Context, id int32) ([]RelationRef, error)
	// Chapters returns the manga's chapter rows (sid/nid ordered), for the
	// detail read-back.
	Chapters(ctx context.Context, id int32) ([]ChapterRow, error)
	// CreateWithContent inserts the main row plus its chapter rows and its
	// content_tag / content_class / manga_i18n / content_relation rows in ONE
	// transaction.
	CreateWithContent(ctx context.Context, f MangaFields, chapters []ChapterRow, links Links) (*Manga, error)
	// UpdateWithContent rewrites the main row and replaces its chapter rows and
	// its content_tag / content_class / manga_i18n / content_relation rows in
	// ONE transaction.
	UpdateWithContent(ctx context.Context, id int32, f MangaFields, chapters []ChapterRow, links Links) (*Manga, error)
}

// Links is the taxonomy/i18n/relations payload written atomically with the main
// row. TagIDs/ClassIDs are pre-resolved and always written (absent → cleared);
// I18n and Relations are nil when not submitted (kept).
type Links struct {
	TagIDs    []int32
	ClassIDs  []int32
	I18n      map[string]*I18nRow
	Relations *[]RelationRef
}

// Option customizes a MangaService.
type Option func(*MangaService)

// WithPurify wires the content sanitizer.
func WithPurify(f PurifyFunc) Option { return func(s *MangaService) { s.purify = f } }

// WithPinyin wires the en-fallback transliteration.
func WithPinyin(f PinyinFunc) Option { return func(s *MangaService) { s.pinyin = f } }

// WithTagResolver wires the tag name→id resolver.
func WithTagResolver(f TagResolver) Option { return func(s *MangaService) { s.tagResolver = f } }

// WithClassResolver wires the class name→id resolver.
func WithClassResolver(f ClassResolver) Option { return func(s *MangaService) { s.classResolver = f } }

// WithTagNames wires the tag-name reader for detail.
func WithTagNames(f TagNames) Option { return func(s *MangaService) { s.tagNames = f } }

// WithClassNames wires the class-name reader for detail.
func WithClassNames(f ClassNames) Option { return func(s *MangaService) { s.classNames = f } }

// WithRelationExists wires the relation dst_id vod/art existence hook.
func WithRelationExists(e RelationExists) Option {
	return func(s *MangaService) { s.relationExists = e }
}

// WithInvalidator injects the write-after invalidation sink.
func WithInvalidator(w WriteInvalidator) Option { return func(s *MangaService) { s.invalidator = w } }

// NewMangaServiceWith returns a MangaService with the given options (the
// positional NewMangaService remains for the existing tests).
func NewMangaServiceWith(store MangaStore, lookupType TypeLookup, opts ...Option) *MangaService {
	s := NewMangaService(store, lookupType)
	for _, o := range opts {
		o(s)
	}
	return s
}

// normalizeI18n normalizes the submitted i18n map into stored rows (nil entry
// deletes; the five scalar fields are guarded and content is sanitized).
func (s *MangaService) normalizeI18n(raw map[string]*I18nInput) (map[string]*I18nRow, error) {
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
		if row.Remarks, err = guardString(in.Remarks, remarksMaxLen); err != nil {
			return nil, err
		}
		if len(in.Content) > contentMaxBytes {
			return nil, ErrValidationFailed
		}
		if s.purify != nil {
			row.Content = s.purify(in.Content)
		} else {
			row.Content = in.Content
		}
		out[lang] = row
	}
	return out, nil
}

// guardString trims, then rejects an over-long value or a FormatCharGuard
// disallowed character.
func guardString(v string, maxLen int) (string, error) {
	s := strings.Trim(v, phpTrimChars)
	if utf8.RuneCountInString(s) > maxLen || hasDisallowedChar(s) {
		return "", ErrValidationFailed
	}
	return s, nil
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

// imageSchemes is the whitelist for manga.pic* (v11 IMAGE_URL_SCHEMES).
var imageSchemes = map[string]bool{"http": true, "https": true, "mac": true}

// genericSchemes is the whitelist for pwd_url/pic_screenshot (v11 GENERIC).
var genericSchemes = map[string]bool{"http": true, "https": true}

// allowedScheme reports whether a URL passes the scheme whitelist.
func allowedScheme(url string, allowed map[string]bool) bool {
	scheme := extractScheme(url)
	if scheme == "" {
		return true
	}
	return allowed[strings.ToLower(scheme)]
}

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

func toI18nEntry(r I18nRow) I18nEntry {
	return I18nEntry{Name: r.Name, Sub: r.Sub, Blurb: r.Blurb, Remarks: r.Remarks, Content: r.Content}
}
