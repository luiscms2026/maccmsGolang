// Package config implements the D07 plugin configuration slice behind
// GET/PUT /admin/plugins/:slug/config (v11 PluginConfigSchemaService::show and
// the plugin-scope branch of ConfigService::update, domain 07-plugin.md §A2).
//
// The scope of a plugin is "plugin.<slug>", read/written through the existing
// scope store; the field definitions come from the plugin's configFields()
// declaration and their `type` is restricted to the eight
// PluginRegistry::CONFIG_FIELD_TYPES vocabulary (PluginRegistry.php:111).
// Secret fields are masked on the admin read (a fixed placeholder that never
// leaks the value or its length) and a submit carrying the placeholder is
// treated as "unchanged" so it never overwrites the real value; the empty
// string is a legitimate value that clears the secret. Only the declared
// fields are written: a patch key outside the field set is rejected before
// anything is persisted. A successful update invalidates
// the whole default-site page cache afterwards (v11 Plugin.php:154 tail call to
// TemplateCacheInvalidationService::invalidateDefaultSite).
//
// The package is self-contained: persistence is expressed through the Store
// interface, the field declarations through the FieldProvider interface, and
// the page-cache invalidation through the CacheInvalidator interface, so the
// concrete GORM config-table adapter, the plugin registry and the template
// cache service can be wired in without touching this package. Tests run
// against in-memory fixtures with synthetic values only; no database, network
// or real credential is involved.
package config

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"
)

// SecretMask is the fixed placeholder returned for non-empty secret fields,
// mirroring v11 SecretMask::MASK ("********"). It is constant-length and never
// leaks the original value's length. Empty secret fields are returned as the
// empty string so callers can distinguish "configured" from "not configured".
const SecretMask = "********"

// FieldType is the declared type of a config field. The set is exactly the
// eight PluginRegistry::CONFIG_FIELD_TYPES values; any other value is rejected
// when the field declaration is loaded.
type FieldType string

const (
	TypeString     FieldType = "string"
	TypeInt        FieldType = "int"
	TypeBool       FieldType = "bool"
	TypeStringList FieldType = "string_list"
	TypeURL        FieldType = "url"
	TypeEnum       FieldType = "enum"
	TypeTypeID     FieldType = "type_id"
	TypeMediaRows  FieldType = "media_rows"
)

// ConfigFieldTypes is the vocabulary v11 PluginRegistry::CONFIG_FIELD_TYPES
// allows a plugin field to declare. Plugin fields deliberately exclude the
// ConfigService-only types multiline_string/seo_template.
var ConfigFieldTypes = []FieldType{
	TypeString,
	TypeInt,
	TypeBool,
	TypeStringList,
	TypeURL,
	TypeEnum,
	TypeTypeID,
	TypeMediaRows,
}

// IsKnownFieldType reports whether t is one of the eight plugin config field
// types.
func IsKnownFieldType(t FieldType) bool {
	switch t {
	case TypeString, TypeInt, TypeBool, TypeStringList, TypeURL, TypeEnum, TypeTypeID, TypeMediaRows:
		return true
	default:
		return false
	}
}

// MaxItemsUnlimited is the MaxItems sentinel for "no business limit"
// (v11 `max_items => 0`). The defensive hard cap (1000) still applies.
const MaxItemsUnlimited = -1

// Field declares one config key inside a plugin's configFields(). It carries
// both the validation-relevant attributes (mirroring ConfigService::assertType)
// and the schema attributes the admin read returns (mirroring
// PluginConfigSchemaService::describe).
type Field struct {
	Key    string
	Type   FieldType
	Secret bool // masked on admin read; mask/empty write keeps the stored value

	Default any
	// Required rejects a blank string on string-like fields.
	Required bool

	// Min/Max are inclusive bounds for int and type_id. nil means unbounded
	// for int, and 0 for a single type_id (v11 `min` defaults to 0 there).
	Min *int64
	Max *int64

	// MaxLen is the max character length for string and url fields, measured
	// in Unicode code points (v11 ConfigService::isValidString uses mb_strlen,
	// not strlen, so a multibyte value counts its characters, not its bytes).
	MaxLen int
	// Options is the allowed-value whitelist for enum, and for string_list the
	// optional per-item whitelist (v11 string_list + options: dedupe + each in
	// options).
	Options []string

	// Multiple selects the comma-separated string form for type_id (a list of
	// positive ids, "" = none).
	Multiple bool
	// Mid is the type_id module id, schema-only.
	Mid int64
	// MaxItems caps type_id-multiple / media_rows item counts; string_list uses
	// it as an optional item cap. 0 = type default (20 for type_id-multiple,
	// 12 for media_rows, unlimited for string_list); MaxItemsUnlimited = no
	// business limit (1000 hard cap).
	MaxItems int
	// ItemMaxLen caps each string item for string_list and media_rows.
	ItemMaxLen int

	// Schema metadata only.
	Label        string
	Help         string
	Group        string
	Pair         string
	OptionLabels map[string]string
}

// Sentinel errors. Detail (key/type) is wrapped via fmt.Errorf with %w so
// callers can use errors.Is; Code maps them to v11 machine codes for the HTTP
// adapter.
var (
	ErrUnknownPlugin    = errors.New("config: not_found")
	ErrUnknownKey       = errors.New("config: unknown key")
	ErrUnknownFieldType = errors.New("config: unknown field type")
	ErrTypeMismatch     = errors.New("config: type mismatch")
	ErrInvalidEnum      = errors.New("config: invalid enum value")
	ErrTooLong          = errors.New("config: value too long")
	ErrOutOfRange       = errors.New("config: value out of range")
	ErrInvalidURL       = errors.New("config: invalid url")
	ErrInvalidTypeID    = errors.New("config: invalid type_id")
	ErrInvalidMediaRow  = errors.New("config: invalid media_rows")
)

const (
	// CodeNotFound is the v11 machine code for an unknown plugin slug (HTTP 404).
	CodeNotFound = "not_found"
	// CodeValidation is the v11 machine code for every validation failure (HTTP
	// 422). v11 ConfigService rejects unknown keys, unknown declared types and
	// type/range/enum/url mismatches all as ValidationFailed.
	CodeValidation = "validation_failed"
)

// Code returns the v11 machine code for err: "not_found" for an unknown slug,
// "validation_failed" for every validation error, and "" when err is not one
// of this package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrUnknownPlugin):
		return CodeNotFound
	case errors.Is(err, ErrUnknownKey),
		errors.Is(err, ErrUnknownFieldType),
		errors.Is(err, ErrTypeMismatch),
		errors.Is(err, ErrInvalidEnum),
		errors.Is(err, ErrTooLong),
		errors.Is(err, ErrOutOfRange),
		errors.Is(err, ErrInvalidURL),
		errors.Is(err, ErrInvalidTypeID),
		errors.Is(err, ErrInvalidMediaRow):
		return CodeValidation
	default:
		return ""
	}
}

// validateField checks a submitted value against the field schema and returns
// its canonical stored form, mirroring v11 ConfigService::assertType plus the
// string_list options whitelist and dedupe.
func validateField(f Field, raw any) (any, error) {
	switch f.Type {
	case TypeString:
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("%w: expected string", ErrTypeMismatch)
		}
		if f.Required && strings.TrimSpace(s) == "" {
			return nil, fmt.Errorf("%w: required", ErrTypeMismatch)
		}
		if f.MaxLen > 0 && utf8.RuneCountInString(s) > f.MaxLen {
			return nil, fmt.Errorf("%w: max %d characters", ErrTooLong, f.MaxLen)
		}
		return s, nil
	case TypeURL:
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("%w: expected string", ErrTypeMismatch)
		}
		if f.MaxLen > 0 && utf8.RuneCountInString(s) > f.MaxLen {
			return nil, fmt.Errorf("%w: max %d characters", ErrTooLong, f.MaxLen)
		}
		if !isURLOrEmpty(s) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidURL, s)
		}
		return s, nil
	case TypeInt:
		n, ok := normalizeInt(raw)
		if !ok {
			return nil, fmt.Errorf("%w: expected int", ErrTypeMismatch)
		}
		if f.Min != nil && n < *f.Min {
			return nil, fmt.Errorf("%w: %d below min %d", ErrOutOfRange, n, *f.Min)
		}
		if f.Max != nil && n > *f.Max {
			return nil, fmt.Errorf("%w: %d above max %d", ErrOutOfRange, n, *f.Max)
		}
		return n, nil
	case TypeBool:
		b, ok := raw.(bool)
		if !ok {
			return nil, fmt.Errorf("%w: expected bool", ErrTypeMismatch)
		}
		return b, nil
	case TypeEnum:
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("%w: expected string", ErrTypeMismatch)
		}
		for _, e := range f.Options {
			if s == e {
				return s, nil
			}
		}
		return nil, fmt.Errorf("%w: %q", ErrInvalidEnum, s)
	case TypeStringList:
		list, ok := toStringList(raw)
		if !ok {
			return nil, fmt.Errorf("%w: expected string list", ErrTypeMismatch)
		}
		if f.MaxItems > 0 && len(list) > f.MaxItems {
			return nil, fmt.Errorf("%w: max %d items", ErrTooLong, f.MaxItems)
		}
		seen := make(map[string]struct{}, len(list))
		out := make([]string, 0, len(list))
		for _, item := range list {
			if f.ItemMaxLen > 0 && len(item) > f.ItemMaxLen {
				return nil, fmt.Errorf("%w: item max %d bytes", ErrTooLong, f.ItemMaxLen)
			}
			if len(f.Options) > 0 && !contains(f.Options, item) {
				return nil, fmt.Errorf("%w: %q", ErrInvalidEnum, item)
			}
			if _, dup := seen[item]; dup {
				continue
			}
			seen[item] = struct{}{}
			out = append(out, item)
		}
		return out, nil
	case TypeTypeID:
		if f.Multiple {
			return validateTypeIDList(raw, f)
		}
		n, ok := normalizeInt(raw)
		if !ok {
			return nil, fmt.Errorf("%w: expected int", ErrTypeMismatch)
		}
		min := int64(0)
		if f.Min != nil {
			min = *f.Min
		}
		if n < min {
			return nil, fmt.Errorf("%w: %d below min %d", ErrOutOfRange, n, min)
		}
		if f.Max != nil && n > *f.Max {
			return nil, fmt.Errorf("%w: %d above max %d", ErrOutOfRange, n, *f.Max)
		}
		return n, nil
	case TypeMediaRows:
		return validateMediaRows(raw, f)
	default:
		// loadFields rejects unknown declared types before any value is seen;
		// this branch is the defensive backstop for a Field assembled by hand.
		return nil, fmt.Errorf("%w: %q", ErrUnknownFieldType, f.Type)
	}
}

// typeIDListRe matches a comma-separated list of positive integers with no
// empty segments (v11 ConfigService::isTypeIdList `^\d+(,\d+)*$`).
var typeIDListRe = regexp.MustCompile(`^\d+(,\d+)*$`)

// validateTypeIDList validates the multiple type_id form: a comma-separated
// string of positive ids, "" = none, capped by MaxItems (default 20, 0/negative
// = 1000 hard cap).
func validateTypeIDList(raw any, f Field) (any, error) {
	s, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("%w: expected comma-separated string", ErrTypeMismatch)
	}
	if s == "" {
		return "", nil
	}
	if !typeIDListRe.MatchString(s) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidTypeID, s)
	}
	ids := strings.Split(s, ",")
	limit := f.MaxItems
	if limit == 0 {
		limit = 20
	} else if limit < 0 {
		limit = 1000
	}
	if len(ids) > limit {
		return nil, fmt.Errorf("%w: max %d items", ErrTooLong, limit)
	}
	for _, id := range ids {
		if id == "" || id == "0" {
			return nil, fmt.Errorf("%w: %q", ErrInvalidTypeID, s)
		}
	}
	return s, nil
}

// mediaRowKeys is the allowed key set of a media_rows row (v11 isMediaRows
// array_diff against ['id','image','link','text','note']).
var mediaRowKeys = map[string]struct{}{
	"id": {}, "image": {}, "link": {}, "text": {}, "note": {},
}

// validateMediaRows validates a media_rows value: a list of rows whose keys are
// a subset of id/image/link/text/note; image and link must be strings and
// url-or-empty; text and note default to ""; every string is capped at
// ItemMaxLen (default 500); an optional id must be a positive integer.
func validateMediaRows(raw any, f Field) (any, error) {
	rows, ok := toMapList(raw)
	if !ok {
		return nil, fmt.Errorf("%w: expected row list", ErrTypeMismatch)
	}
	limit := f.MaxItems
	if limit == 0 {
		limit = 12
	} else if limit < 0 {
		limit = 1000
	}
	if len(rows) > limit {
		return nil, fmt.Errorf("%w: max %d items", ErrTooLong, limit)
	}
	maxLen := f.ItemMaxLen
	if maxLen == 0 {
		maxLen = 500
	}
	out := make([]map[string]any, 0, len(rows))
	for i, row := range rows {
		for k := range row {
			if _, ok := mediaRowKeys[k]; !ok {
				return nil, fmt.Errorf("%w: row %d key %q", ErrInvalidMediaRow, i, k)
			}
		}
		// Build a normalized copy so the caller's map is never mutated.
		cp := make(map[string]any, len(row))
		for k, v := range row {
			cp[k] = cloneValue(v)
		}
		if id, present := cp["id"]; present {
			n, ok := normalizeInt(id)
			if !ok || n <= 0 {
				return nil, fmt.Errorf("%w: row %d id must be a positive int", ErrInvalidMediaRow, i)
			}
			cp["id"] = n
		}
		image, link := cp["image"], cp["link"]
		imageStr, ok1 := image.(string)
		linkStr, ok2 := link.(string)
		if !ok1 || !ok2 {
			return nil, fmt.Errorf("%w: row %d image/link must be strings", ErrInvalidMediaRow, i)
		}
		if len(imageStr) > maxLen || len(linkStr) > maxLen {
			return nil, fmt.Errorf("%w: row %d image/link too long", ErrTooLong, i)
		}
		if !isURLOrEmpty(imageStr) || !isURLOrEmpty(linkStr) {
			return nil, fmt.Errorf("%w: row %d image/link", ErrInvalidURL, i)
		}
		text, okText := cp["text"].(string)
		if cp["text"] != nil && !okText {
			return nil, fmt.Errorf("%w: row %d text must be a string", ErrInvalidMediaRow, i)
		}
		note, okNote := cp["note"].(string)
		if cp["note"] != nil && !okNote {
			return nil, fmt.Errorf("%w: row %d note must be a string", ErrInvalidMediaRow, i)
		}
		if len(text) > maxLen || len(note) > maxLen {
			return nil, fmt.Errorf("%w: row %d text/note too long", ErrTooLong, i)
		}
		out = append(out, cp)
	}
	return out, nil
}

// cloneRowMap deep-copies a single media_rows row so the stored value never
// aliases the caller's map.
func cloneRowMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneValue(v)
	}
	return out
}

// normalizeInt accepts the integer shapes produced by JSON decoding (float64)
// and native Go code; fractional or non-finite floats are rejected.
func normalizeInt(raw any) (int64, bool) {
	switch v := raw.(type) {
	case int:
		return int64(v), true
	case int32:
		return int64(v), true
	case int64:
		return v, true
	case float64:
		if !math.IsInf(v, 0) && !math.IsNaN(v) && v == math.Trunc(v) {
			return int64(v), true
		}
	}
	return 0, false
}

// toStringList accepts the list shapes produced by JSON decoding ([]any of
// string) and native Go code ([]string), returning the canonical []string.
func toStringList(raw any) ([]string, bool) {
	switch v := raw.(type) {
	case []string:
		return append([]string(nil), v...), true
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	default:
		return nil, false
	}
}

// toMapList accepts a list of row maps in the JSON-decoded form ([]any of
// map[string]any) and the native Go form ([]map[string]any).
func toMapList(raw any) ([]map[string]any, bool) {
	switch v := raw.(type) {
	case []map[string]any:
		return v, true
	case []any:
		out := make([]map[string]any, 0, len(v))
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, false
			}
			out = append(out, m)
		}
		return out, true
	default:
		return nil, false
	}
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// urlRelPathRe matches the bare-relative-path branch of v11
// ConfigService::URL_OR_EMPTY; the empty, absolute-URL and /-path branches are
// handled in isURLOrEmpty.
var urlRelPathRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

// isURLOrEmpty validates a value for a url field per v11 isUrlOrEmptyField:
// empty ok; reject path traversal ("..") and javascript:/data: pseudo-schemes;
// otherwise an http(s) absolute URL, a single-slash internal absolute path, or
// a bare relative path. Format validation only — SSRF protection belongs to the
// outbound driver, not here.
func isURLOrEmpty(s string) bool {
	if s == "" {
		return true
	}
	if strings.Contains(s, "..") {
		return false
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "data:") {
		return false
	}
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		rest := s[strings.Index(s, "://")+3:]
		return rest != "" && !strings.ContainsAny(rest, " \t\r\n")
	}
	if strings.HasPrefix(s, "/") {
		if strings.HasPrefix(s, "//") || strings.HasPrefix(s, `/\`) {
			return false
		}
		return !strings.ContainsAny(s, " \t\r\n")
	}
	return urlRelPathRe.MatchString(s)
}

// cloneValue deep-copies the supported value shapes so stored data is never
// shared with callers.
func cloneValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, vv := range t {
			out[k] = cloneValue(vv)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, vv := range t {
			out[i] = cloneValue(vv)
		}
		return out
	case []string:
		out := make([]string, len(t))
		copy(out, t)
		return out
	case []map[string]any:
		out := make([]map[string]any, len(t))
		for i, vv := range t {
			out[i] = cloneRowMap(vv)
		}
		return out
	default:
		return v
	}
}
