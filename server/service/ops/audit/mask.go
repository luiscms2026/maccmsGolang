package audit

import (
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"
)

// SecretMask is the fixed placeholder substituted for a known secret field
// value (v11 SecretMask::MASK). It is constant-length and never leaks the
// original value's length.
const SecretMask = "********"

// Omitted is the placeholder for a field not on the safe/secret allowlist
// (v11 AuditFieldMasker::OMITTED). An unlisted field is recorded as this marker
// — neither its value nor its existence of sensitive content is leaked, and it
// never reveals the original value's length (no half-masking).
const Omitted = "[已省略]"

// maxValueLength caps a recorded safe-field value, mirroring v11
// AuditFieldMasker::MAX_VALUE_LENGTH (measured in runes, like mb_strlen).
const maxValueLength = 200

// safeFields is the v11 AuditFieldMasker::SAFE_FIELDS allowlist: only these
// field names are recorded verbatim (truncated). Anything else defaults to
// Omitted so a future sensitive field is never silently recorded.
var safeFields = map[string]struct{}{
	"id": {}, "mid": {}, "rid": {}, "tid": {}, "pid": {}, "uid": {},
	"name": {}, "title": {}, "en": {}, "en_name": {},
	"status": {}, "sort": {}, "type": {}, "lang": {}, "level": {}, "weight": {},
	"remark": {}, "note": {}, "description": {}, "url": {}, "code": {}, "scope": {}, "class": {}, "sub": {},
	"page": {}, "per_page": {}, "days": {}, "enabled": {}, "driver": {},
	"dir": {}, "version": {}, "action": {}, "scan_id": {}, "all": {},
}

// secretFields is the v11 AuditFieldMasker::SECRET_FIELDS allowlist: these
// field names are recorded as SecretMask (their existence, never their value).
var secretFields = map[string]struct{}{
	"password": {}, "new_password": {}, "old_password": {}, "confirm_password": {},
	"secret": {}, "secret_key": {}, "client_secret": {}, "app_secret": {},
	"token": {}, "access_token": {}, "refresh_token": {},
	"appkey": {}, "app_key": {}, "api_key": {}, "apikey": {}, "access_key": {}, "access_key_secret": {},
	"private_key": {}, "vapid_private_key": {},
	"sign": {}, "signature": {}, "authorization": {}, "credential": {},
}

// Mask returns the de-identified request summary (v11 AuditFieldMasker::mask).
// Each top-level field is classified: a known secret field, or any field whose
// lowercased name contains one of extraContains, becomes SecretMask (extra
// fragments override the safe allowlist); a safe field is recorded verbatim
// (truncated); any other field becomes Omitted. Nested structures (maps/slices)
// are never recursed into and are recorded as Omitted.
func Mask(data map[string]any, extraContains []string) map[string]string {
	result := make(map[string]string, len(data))
	for key, value := range data {
		keyStr := key
		lower := strings.ToLower(keyStr)
		if _, ok := secretFields[keyStr]; ok || containsAny(lower, extraContains) {
			result[keyStr] = SecretMask
			continue
		}
		if _, ok := safeFields[keyStr]; ok {
			result[keyStr] = stringifySafeValue(value)
			continue
		}
		result[keyStr] = Omitted
	}
	return result
}

// MaskURI de-identifies the query string of uri (v11 AuditFieldMasker::maskUri):
// the path and fragment are kept verbatim, and any query parameter whose name
// (bracket-stripped, lowercased) is a known secret field or contains one of
// extraContains has its value replaced by SecretMask.
func MaskURI(uri string, extraContains []string) string {
	pos := strings.IndexByte(uri, '?')
	if pos < 0 {
		return uri
	}

	query := uri[pos+1:]
	fragment := ""
	if h := strings.IndexByte(query, '#'); h >= 0 {
		fragment = query[h:]
		query = query[:h]
	}

	pairs := make([]string, 0)
	for _, pair := range strings.Split(query, "&") {
		eq := strings.IndexByte(pair, '=')
		rawKey := pair
		if eq >= 0 {
			rawKey = pair[:eq]
		}
		decoded, err := url.QueryUnescape(strings.ReplaceAll(rawKey, "+", " "))
		if err != nil {
			decoded = rawKey
		}
		key := strings.ToLower(decoded)
		base := key
		if b := strings.IndexByte(key, '['); b >= 0 {
			base = key[:b]
		}
		if eq >= 0 && (contains(secretFields, base) || containsAny(base, extraContains)) {
			pairs = append(pairs, pair[:eq]+"="+url.QueryEscape(SecretMask))
		} else {
			pairs = append(pairs, pair)
		}
	}

	return uri[:pos] + "?" + strings.Join(pairs, "&") + fragment
}

// ExtraRedact parses the admin_audit_extra_redact config into fragments
// (v11 AdminAuditRecorder::extraRedact): split on whitespace, comma or pipe,
// trim, lowercase, drop empty fragments and any fragment longer than 64 bytes,
// and deduplicate preserving first-seen order.
func ExtraRedact(raw string) []string {
	var words []string
	seen := make(map[string]struct{})
	for _, word := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '|' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	}) {
		word = strings.ToLower(strings.TrimSpace(word))
		if word == "" || len(word) > 64 {
			continue
		}
		if _, dup := seen[word]; dup {
			continue
		}
		seen[word] = struct{}{}
		words = append(words, word)
	}
	return words
}

// stringifySafeValue records one safe-field value (v11
// AuditFieldMasker::stringifySafeValue): arrays are Omitted, bools are "1"/"0",
// other scalars are stringified, and strings are truncated at maxValueLength
// runes with a "..." suffix.
func stringifySafeValue(value any) string {
	switch v := value.(type) {
	case bool:
		if v {
			return "1"
		}
		return "0"
	case string:
		return truncateRunes(v)
	case nil:
		return ""
	case map[string]any, []any, []string, []map[string]any, []int64, []float64:
		return Omitted
	default:
		// Remaining JSON scalars (int64, float64, json.Number, …) mirror PHP's
		// (string) cast via fmt.Sprint.
		return truncateRunes(fmt.Sprint(v))
	}
}

func truncateRunes(s string) string {
	if utf8.RuneCountInString(s) <= maxValueLength {
		return s
	}
	r := []rune(s)
	return string(r[:maxValueLength]) + "..."
}

func contains(set map[string]struct{}, key string) bool {
	_, ok := set[key]
	return ok
}

// containsAny reports whether key contains any non-empty needle (v11
// AuditFieldMasker::containsAny).
func containsAny(key string, needles []string) bool {
	for _, n := range needles {
		if n != "" && strings.Contains(key, n) {
			return true
		}
	}
	return false
}
