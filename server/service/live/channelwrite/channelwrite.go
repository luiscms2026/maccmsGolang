// Package channelwrite implements the D13 live-channel write slice (v11
// LiveService create/update/delete/batch,
// app/common/service/LiveService.php).
//
// It owns exactly the rules named in the task — the top-level write whitelist
// (cate_id/name/sub/en/pic/status/is_locked/sort/level/blurb/content/urls/i18n),
// the cate_id existence rule (required on create; 0 = 无分类; a positive id must
// hit live_category regardless of its status), content/i18n-content
// purification (HtmlSanitizer::purify), the urls full-replace write (delegated
// to the sibling channels slice, then delete-then-insert through the Store under
// the (live_id,sort) UK), the i18n field whitelist (name/sub/blurb/content), the
// physical cascade delete of live_url/live_i18n, and the batch write restricted
// to status/is_locked/sort/cate_id — and nothing else.
//
// The write path is split in two layers, mirroring v11's controller→service
// flow (and the sibling category slice):
//
//   - Decode / DecodeBatch validate a raw JSON payload strictly: unknown keys
//     (incl. derived fields like id/hits/letter) are rejected; scalar fields
//     must be strings trimmed with PHP's default charlist, capped at their
//     column widths in runes and free of format/control characters (content is
//     a raw string capped in bytes, never trimmed/format-guarded); uint fields
//     must pass ConcernsStrictIntegers::strictUint within their ranges; pic,
//     when non-empty, must carry an IMAGE_URL_SCHEMES scheme. Every rejection
//     carries the single machine code validation_failed (HTTP 422).
//   - Service applies the create/update merge semantics, the cate_id existence
//     check, the en slug fallback (Pinyin::slug, injected), content purification
//     (HtmlSanitizer::purify, injected), and the urls/i18n normalization, then
//     persists through the Store. urls have full-replace semantics (an absent
//     urls key clears, matching v11 "数组缺省视为清空"); i18n has keep-if-absent
//     semantics (only the languages present in the i18n key are upserted or
//     deleted).
//
// Persistence is expressed through the Store interface so a later GORM adapter
// can plug the live / live_category / live_url / live_i18n tables without
// touching this package; the adapter owns each transaction and row lock (v11
// DeadlockRetry + Db::transaction). MemoryStore backs tests with synthetic
// values only. The Store is the single writer of live_url rows (delete-then-
// insert under the (live_id,sort) unique key) and live_i18n rows.
//
// Out of scope for this slice (left to the integrator / sibling slices): the
// public read/detail assembly (hits* columns, timestamps, ordering), the
// page-cache invalidation (bumpDomain('live') / invalidateContent), the
// DiskImageCleaner attachment cleanup, and the HTTP/route 401/403/404/422
// mapping. The lang allow-list / default-language gate for i18n is injected as
// LangGate because it is a config dependency (v11 Config::get('lang.*')).
package channelwrite

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/channels"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/sources"
)

// CodeValidationFailed is the generic 422 machine code for every write
// validation rejection in this slice (v11 ErrorCode::ValidationFailed). It is
// aliased from the shared vod/sources guard package to keep one definition.
const CodeValidationFailed = sources.CodeValidationFailed

// ValidationError is a structured write-validation failure carrying the single
// machine code CodeValidationFailed.
type ValidationError = sources.ValidationError

// ValidationCode returns the machine code of a ValidationError, or "" if err is
// not one. It is the cheap assertion hook for tests and HTTP adapters.
func ValidationCode(err error) string {
	return sources.ValidationCode(err)
}

// CodeNotFound is the v11 machine code for the 404 raised when an update
// targets a missing channel id (ErrorCode::NotFound → HTTP 404).
const CodeNotFound = "not_found"

// ErrNotFound mirrors v11 ErrorCode::NotFound (404) for Update on a missing id.
var ErrNotFound = errors.New("live_channelwrite: not_found")

// Code returns the v11 machine code for err: "validation_failed" for a
// ValidationError, "not_found" for ErrNotFound, and "" otherwise.
func Code(err error) string {
	if c := ValidationCode(err); c != "" {
		return c
	}
	if errors.Is(err, ErrNotFound) {
		return CodeNotFound
	}
	return ""
}

// Column-width, range and list-size caps mirroring v11 LiveService constants.
const (
	// NameMaxLength is NAME_MAX_LENGTH (live.name varchar(255)).
	NameMaxLength = 255
	// SubMaxLength is SUB_MAX_LENGTH (live.sub varchar(255)).
	SubMaxLength = 255
	// EnMaxLength is EN_MAX_LENGTH (live.en varchar(255)).
	EnMaxLength = 255
	// PicMaxLength is PIC_MAX_LENGTH (live.pic varchar(1024)).
	PicMaxLength = 1024
	// BlurbMaxLength is BLURB_MAX_LENGTH (live.blurb varchar(255)).
	BlurbMaxLength = 255
	// ContentMaxBytes is CONTENT_MAX_BYTES: live.content and live_i18n.content
	// are un-limited TEXT columns (65535 bytes).
	ContentMaxBytes = 65535
	// SortMax is the smallint-unsigned column width of live.sort.
	SortMax = 65535
	// LevelMax is the tinyint column width of live.level (0..9).
	LevelMax = 9
	// MaxID is the integer-unsigned column width of live.id / live_category.id.
	MaxID = 4294967295
	// MaxBatchIDs is the cap on batch/delete ids (v11 ids max:1000).
	MaxBatchIDs = 1000
)

// ImageSchemes is the scheme whitelist for live.pic (v11
// UrlSchemeGuard::IMAGE_URL_SCHEMES): generic http/https plus v10's `mac:`
// placeholder protocol (issue #701).
var ImageSchemes = []string{"http", "https", "mac"}

// Channel is the minimal view of a live row the write slice persists: the
// twelve whitelisted scalar fields plus the assigned id. hits*/timestamps are
// out of scope (owned by the read/hit slices and the adapter).
type Channel struct {
	ID       uint32
	CateID   uint32
	Name     string
	Sub      string
	En       string
	Pic      string
	Status   uint8
	IsLocked uint8
	Sort     uint32
	Level    uint8
	Blurb    string
	Content  string
}

// URL is one live_url row (alias of channels.URL: Sort, Quality, Protocol, URL).
type URL = channels.URL

// I18nEntry is one live_i18n write instruction. Delete=true is the v11 explicit
// delete (i18n key mapped to null); otherwise the fields carry the upsert
// values. name/sub/blurb/content are the i18n field whitelist (status/source are
// row metadata written by the adapter, not by this slice).
type I18nEntry struct {
	Lang    string
	Name    string
	Sub     string
	Blurb   string
	Content string
	Delete  bool
}

// Detail is the persisted channel plus its urls (sort ASC, matching v11
// LiveService::detail) and its i18n rows (lang ASC), returned by Create/Update.
type Detail struct {
	Channel
	URLs []URL
	I18n []I18nEntry
}

// SlugFunc transliterates a name into its lowercase hyphenated alias, bounded
// to maxLen runes, mirroring v11 Pinyin::slug. It returns "" when the name
// transliterates to nothing. A nil SlugFunc means the transliteration dependency
// is not wired yet and yields "" for every name (the integrator wires the real
// pinyin step later).
type SlugFunc func(name string, maxLen int) string

// PurifyFunc sanitizes one raw HTML fragment, mirroring v11 HtmlSanitizer::purify.
// A nil PurifyFunc means the sanitizer is not wired yet and yields the raw value
// (the integrator injects the real sanitizer).
type PurifyFunc func(s string) string

// LangGate reports whether a language code is a translatable (non-default)
// language, mirroring v11 ContentI18nRepository::normalize's allow_lang_list +
// default-language exclusion. A nil LangGate accepts every language (the
// integrator wires the config-derived gate).
type LangGate func(lang string) bool

// Store is the persistence boundary for the live-channel write slice. A GORM
// adapter implements it in production against live / live_category / live_url /
// live_i18n; MemoryStore backs tests and local dev. Each method owns its
// transaction and row lock (v11 DeadlockRetry + Db::transaction); the service
// never composes multiple Store calls into one business unit that must be atomic.
type Store interface {
	// FindLive returns the live row with the given id, or (nil, nil) when it does
	// not exist.
	FindLive(ctx context.Context, id uint32) (*Channel, error)
	// CategoryExists reports whether a live_category row with the given id exists
	// (any status, v11 does not require status=1).
	CategoryExists(ctx context.Context, id uint32) (bool, error)
	// Save persists the channel (create when ch.ID==0, update otherwise),
	// atomically replacing its live_url rows (delete-then-insert under the
	// (live_id,sort) UK) and applying its live_i18n changes (upsert/delete only
	// the listed languages, keep the rest), and returns the persisted detail.
	Save(ctx context.Context, ch *Channel, urls []URL, i18n []I18nEntry) (*Detail, error)
	// Delete physically deletes the channels whose ids exist and, in the same
	// transaction, all their live_url and live_i18n rows, returning the number of
	// deleted channels (missing ids are ignored, v11 whereIn semantics).
	Delete(ctx context.Context, ids []uint32) (int, error)
	// BatchUpdate applies the batch columns to the channels whose ids exist.
	// Missing ids are ignored (v11 UPDATE ... WHERE id IN). It is only called
	// after the service has validated the batch payload and the cate_id existence.
	BatchUpdate(ctx context.Context, ids []uint32, set BatchSet) error
}

// Service implements the D13 live-channel write slice.
type Service struct {
	store  Store
	slug   SlugFunc
	purify PurifyFunc
	lang   LangGate
}

// New returns a Service backed by the given store. slug/purify/lang are the
// injected dependencies for the en fallback, content sanitization and i18n
// language gate; any may be nil (see their doc comments).
func New(store Store, slug SlugFunc, purify PurifyFunc, lang LangGate) *Service {
	return &Service{store: store, slug: slug, purify: purify, lang: lang}
}

// Create validates and persists a new channel from the decoded patch. It applies
// the v11 create defaults (status=1; is_locked/sort/level=0; content/sub/en/pic/
// blurb=""), requires a non-blank name, resolves cate_id (required) and en
// (slug fallback), and writes urls (full-replace) + i18n.
func (s *Service) Create(ctx context.Context, p Patch) (*Detail, error) {
	return s.save(ctx, nil, p)
}

// Update validates and persists changes to the channel identified by id, keeping
// existing values for fields absent from the patch. A missing id is ErrNotFound.
func (s *Service) Update(ctx context.Context, id uint32, p Patch) (*Detail, error) {
	existing, err := s.store.FindLive(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, ErrNotFound
	}
	return s.save(ctx, existing, p)
}

// Delete physically deletes the channels whose ids exist and, in the same store
// transaction, all their live_url/live_i18n rows, returning the number of
// deleted channels. Missing ids are ignored (v11 LiveService::delete).
func (s *Service) Delete(ctx context.Context, ids []uint32) (int, error) {
	return s.store.Delete(ctx, ids)
}

// Batch applies the batch columns to the channels whose ids exist. The ids and
// set are the already-decoded/validated BatchSet (see DecodeBatch); the cate_id
// existence check runs here because it needs the store (v11 normalizeBatchSet).
// The result mirrors v11 LiveService::batch: matched and updated both equal the
// number of ids (v11 counts the passed ids, not the actually-affected rows).
func (s *Service) Batch(ctx context.Context, ids []uint32, set BatchSet) (BatchResult, error) {
	if set.CateID != nil {
		exists, err := s.store.CategoryExists(ctx, *set.CateID)
		if err != nil {
			return BatchResult{}, err
		}
		if !exists {
			return BatchResult{}, &ValidationError{Code: CodeValidationFailed}
		}
	}
	if err := s.store.BatchUpdate(ctx, ids, set); err != nil {
		return BatchResult{}, err
	}
	return BatchResult{Matched: len(ids), Updated: len(ids)}, nil
}

// save is the shared create/update path, mirroring v11 LiveService::save.
func (s *Service) save(ctx context.Context, existing *Channel, p Patch) (*Detail, error) {
	isNew := existing == nil

	// urls — full replace: an absent urls key clears (v11 "数组缺省视为清空").
	urls := []URL{}
	if p.URLs != nil {
		var err error
		urls, err = channels.NormalizeURLs(*p.URLs)
		if err != nil {
			return nil, err
		}
	}

	// i18n — keep-if-absent: only languages present in the i18n key are touched.
	i18n := []I18nEntry{}
	if p.I18n != nil {
		var err error
		i18n, err = s.normalizeI18n(*p.I18n)
		if err != nil {
			return nil, err
		}
	}

	cateID, err := s.resolveCateID(ctx, p.CateID, existing, isNew)
	if err != nil {
		return nil, err
	}

	// Merge each field: present wins; otherwise keep the existing value (with the
	// v11 create defaults when there is no existing row).
	name := ""
	if p.Name != nil {
		name = *p.Name
	} else if existing != nil {
		name = existing.Name
	}
	if name == "" {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}

	sub := ""
	if p.Sub != nil {
		sub = *p.Sub
	} else if existing != nil {
		sub = existing.Sub
	}

	en := ""
	if p.En != nil {
		en = *p.En
	} else if existing != nil {
		en = existing.En
	}
	if en == "" && s.slug != nil {
		en = s.slug(name, EnMaxLength)
	}

	pic := ""
	if p.Pic != nil {
		pic = *p.Pic
	} else if existing != nil {
		pic = existing.Pic
	}

	status := uint8(1) // v11 create default 启用
	if p.Status != nil {
		status = *p.Status
	} else if existing != nil {
		status = existing.Status
	}

	isLocked := uint8(0)
	if p.IsLocked != nil {
		isLocked = *p.IsLocked
	} else if existing != nil {
		isLocked = existing.IsLocked
	}

	sortVal := uint32(0)
	if p.Sort != nil {
		sortVal = *p.Sort
	} else if existing != nil {
		sortVal = existing.Sort
	}

	level := uint8(0)
	if p.Level != nil {
		level = *p.Level
	} else if existing != nil {
		level = existing.Level
	}

	blurb := ""
	if p.Blurb != nil {
		blurb = *p.Blurb
	} else if existing != nil {
		blurb = existing.Blurb
	}

	// content — present is purified (v11 HtmlSanitizer::purify); absent keeps the
	// existing value (create default "").
	content := ""
	if p.Content != nil {
		content = s.purifyContent(*p.Content)
	} else if existing != nil {
		content = existing.Content
	}

	ch := &Channel{
		CateID:   cateID,
		Name:     name,
		Sub:      sub,
		En:       en,
		Pic:      pic,
		Status:   status,
		IsLocked: isLocked,
		Sort:     sortVal,
		Level:    level,
		Blurb:    blurb,
		Content:  content,
	}
	if !isNew {
		ch.ID = existing.ID
	}

	return s.store.Save(ctx, ch, urls, i18n)
}

// resolveCateID mirrors v11 LiveService::resolveCateId: cate_id is required on
// create; 0 means 无分类; a positive id must hit live_category (any status).
func (s *Service) resolveCateID(ctx context.Context, present *uint32, existing *Channel, isNew bool) (uint32, error) {
	if present != nil {
		if *present == 0 {
			return 0, nil
		}
		exists, err := s.store.CategoryExists(ctx, *present)
		if err != nil {
			return 0, err
		}
		if !exists {
			return 0, &ValidationError{Code: CodeValidationFailed}
		}
		return *present, nil
	}
	if isNew {
		return 0, &ValidationError{Code: CodeValidationFailed}
	}
	return existing.CateID, nil
}

func (s *Service) purifyContent(v string) string {
	if s.purify == nil {
		return v
	}
	return s.purify(v)
}

// i18nKeys is the live_i18n field whitelist (v11 LiveService::I18N_FIELDS).
var i18nKeys = map[string]struct{}{
	"name": {}, "sub": {}, "blurb": {}, "content": {},
}

// i18nFieldMaxRunes is the column width of the non-content i18n fields.
const (
	i18nNameMax  = 255
	i18nSubMax   = 255
	i18nBlurbMax = 255
)

// normalizeI18n validates and normalizes the raw i18n field value, mirroring
// v11 ContentI18nRepository::normalize for the live whitelist
// (name/sub/blurb/content, content max 65535 bytes):
//
//   - an empty JSON object or empty JSON array is a valid no-op (v11 decodes both
//     to PHP [] and returns []);
//   - a non-empty JSON array, a scalar or null is invalid;
//   - each key is a language code (gated by LangGate when wired);
//   - a null value is the explicit delete of that language;
//   - a non-null value must be a non-empty object whose keys ⊆ the whitelist;
//     content is a raw string within the byte cap then purified; name/sub/blurb
//     are trimmed, format-guarded strings within their column widths.
//
// The result is sorted by language for deterministic persistence/assertions.
func (s *Service) normalizeI18n(raw json.RawMessage) ([]I18nEntry, error) {
	obj, err := decodeI18nObject(raw)
	if err != nil {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}
	entries := make([]I18nEntry, 0, len(obj))
	for lang, entryRaw := range obj {
		if s.lang != nil && !s.lang(lang) {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		if isJSONNull(entryRaw) {
			entries = append(entries, I18nEntry{Lang: lang, Delete: true})
			continue
		}
		entry, err := decodeI18nEntryObject(entryRaw)
		if err != nil {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		for k := range entry {
			if _, ok := i18nKeys[k]; !ok {
				return nil, &ValidationError{Code: CodeValidationFailed}
			}
		}

		e := I18nEntry{Lang: lang}

		content, err := i18nContent(entry)
		if err != nil {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		e.Content = s.purifyContent(content)

		for _, f := range []struct {
			key string
			max int
			dst *string
		}{
			{"name", i18nNameMax, &e.Name},
			{"sub", i18nSubMax, &e.Sub},
			{"blurb", i18nBlurbMax, &e.Blurb},
		} {
			v, err := i18nFieldString(entry, f.key)
			if err != nil {
				return nil, &ValidationError{Code: CodeValidationFailed}
			}
			if utf8.RuneCountInString(v) > f.max {
				return nil, &ValidationError{Code: CodeValidationFailed}
			}
			*f.dst = v
		}

		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Lang < entries[j].Lang })
	return entries, nil
}

// i18nContent mirrors ContentI18nRepository::presentOrDefault for the content
// field: absent → ""; present null → invalid; present must be a string within
// ContentMaxBytes (purification is applied by the caller). No trim/format guard,
// matching v11 (content is HTML, sanitized instead).
func i18nContent(obj map[string]json.RawMessage) (string, error) {
	raw, ok := obj["content"]
	if !ok {
		return "", nil
	}
	if isJSONNull(raw) {
		return "", errors.New("content must not be null")
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", errors.New("content must be a string")
	}
	if len(s) > ContentMaxBytes {
		return "", errors.New("content too long")
	}
	return s, nil
}

// i18nFieldString mirrors ContentI18nRepository::presentOrDefault + guardedString
// for the name/sub/blurb fields: absent → ""; present null → invalid; present
// must be a string trimmed with PHP's default charlist and free of format/control
// chars (the rune-length cap is applied by the caller).
func i18nFieldString(obj map[string]json.RawMessage, key string) (string, error) {
	raw, ok := obj[key]
	if !ok {
		return "", nil
	}
	if isJSONNull(raw) {
		return "", errors.New("field must not be null")
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", errors.New("field must be a string")
	}
	s = strings.Trim(s, phpTrimChars)
	if hasDisallowedChar(s) {
		return "", errors.New("disallowed character")
	}
	return s, nil
}

// decodeI18nObject decodes the raw i18n field value into a lang→entry map. An
// empty JSON object and an empty JSON array both decode to an empty map (v11
// `$raw === []` early return); a non-empty JSON array, a scalar or null is
// invalid.
func decodeI18nObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return nil, errors.New("not a JSON object")
	}
	switch t[0] {
	case '[':
		var arr []json.RawMessage
		if err := json.Unmarshal(t, &arr); err != nil {
			return nil, err
		}
		if len(arr) != 0 {
			return nil, errors.New("not a JSON object")
		}
		return map[string]json.RawMessage{}, nil
	case '{':
		var m map[string]json.RawMessage
		if err := json.Unmarshal(t, &m); err != nil {
			return nil, err
		}
		return m, nil
	default:
		return nil, errors.New("not a JSON object")
	}
}

// decodeI18nEntryObject decodes one language entry. An empty object is invalid
// (v11 decodes {} to PHP [] and array_is_list([]) is true → rejected), matching
// the channels slice's entry-object rule.
func decodeI18nEntryObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '{' {
		return nil, errors.New("not a JSON object")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(t, &m); err != nil {
		return nil, err
	}
	if len(m) == 0 {
		return nil, errors.New("empty object is a list")
	}
	return m, nil
}
