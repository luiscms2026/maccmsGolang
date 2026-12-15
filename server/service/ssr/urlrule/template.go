// This file mirrors app/common/util/UrlRuleTemplate.php — the pure string
// engine that renders and reverses the url_rule template strings. It supports
// the 10 whitelisted placeholders (id/en/type_id/type_en/year/month/day/
// page/sid/nid), the optional trailing {page} segment (§3.5) and the
// single-placeholder-per-segment structural constraint. The issue #534
// multi-placeholder-per-segment extension (v10 legacy forms such as
// "{id}-{sid}-{nid}") is deliberately out of scope for this slice and is
// rejected by isValidTemplate; the 12 factory templates and every sensible
// url_rule template use one placeholder per segment.
package urlrule

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// placeholderNames is the UrlRuleTemplate::PLACEHOLDERS whitelist, in order.
var placeholderNames = []string{"id", "en", "type_id", "type_en", "year", "month", "day", "page", "sid", "nid"}

var placeholderNamesSet = func() map[string]bool {
	m := make(map[string]bool, len(placeholderNames))
	for _, n := range placeholderNames {
		m[n] = true
	}
	return m
}()

// aliasRe mirrors UrlRuleTemplate::ALIAS_PATTERN `^[A-Za-z0-9_-]+$` — the only
// character set accepted for an {en}/{type_en} alias value.
var aliasRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// placeholderRe matches a single `{name}` placeholder with no nested braces,
// mirroring UrlRuleTemplate::PLACEHOLDER_SYNTAX_PATTERN `\{([^{}]*)\}`.
var placeholderRe = regexp.MustCompile(`\{([^{}]*)\}`)

// IsValidAlias mirrors UrlRuleTemplate::isValidAlias(): whether a string may
// be used as an {en}/{type_en} placeholder value (ASCII letters, digits,
// underscore and hyphen only — never "/", which would cross a segment boundary).
func IsValidAlias(value string) bool {
	return aliasRe.MatchString(value)
}

// IsValidTemplate mirrors UrlRuleTemplate::isValidTemplate(). It accepts only
// site-relative templates: a single leading slash, no trailing-slash form other
// than the one v11 allows for v10 suffix_hide ("/x/"), no "..", "//", "?" or
// "#", the template charset, and one whitelisted, non-repeated placeholder per
// segment with no residual braces. Multi-placeholder segments (issue #534) are
// out of scope and rejected.
func IsValidTemplate(template string) bool {
	if template == "" || template[0] != '/' || template == "/" {
		return false
	}
	if strings.Contains(template, "..") || strings.Contains(template, "//") ||
		strings.Contains(template, "?") || strings.Contains(template, "#") {
		return false
	}
	for i := 0; i < len(template); i++ {
		if !isTemplateChar(template[i]) {
			return false
		}
	}

	segments := strings.Split(template, "/")
	seen := make(map[string]bool, len(placeholderNames))
	last := len(segments) - 1
	for i, seg := range segments {
		if (i == 0 || i == last) && seg == "" {
			continue // leading slash / trailing slash
		}
		if !isValidSegment(seg, seen) {
			return false
		}
	}
	return true
}

func isTemplateChar(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	case c == '.', c == '_', c == '-', c == '/', c == '{', c == '}':
		return true
	}
	return false
}

// isValidSegment validates a single path segment under the one-placeholder
// rule (multi-placeholder segments are rejected as out of scope).
func isValidSegment(segment string, seen map[string]bool) bool {
	matches := placeholderRe.FindAllStringSubmatchIndex(segment, -1)
	if len(matches) > 1 {
		return false
	}
	if len(matches) == 1 {
		name := segment[matches[0][2]:matches[0][3]]
		if !placeholderNamesSet[name] || seen[name] {
			return false
		}
		seen[name] = true
		stripped := segment[:matches[0][0]] + segment[matches[0][1]:]
		return !strings.ContainsAny(stripped, "{}")
	}
	return !strings.ContainsAny(segment, "{}")
}

// buildTemplate mirrors UrlRuleTemplate::build(): it renders a template string
// by substituting every placeholder with its formatted value. The template is
// assumed to have passed IsValidTemplate (the config layer validates on save);
// buildTemplate still checks the placeholder whitelist and value constraints
// and returns an error — never a guessed value — on a programming mistake.
func buildTemplate(template string, params map[string]any) (string, error) {
	if hasOptionalTrailingPage(template) && pageIsOne(params) {
		template = dropTrailingSegment(template)
	}

	var b strings.Builder
	for i := 0; i < len(template); {
		if template[i] != '{' {
			b.WriteByte(template[i])
			i++
			continue
		}
		end := strings.IndexByte(template[i:], '}')
		if end < 0 {
			return "", fmt.Errorf("urlrule: unterminated placeholder in template %q", template)
		}
		end += i
		name := template[i+1 : end]
		if !placeholderNamesSet[name] {
			return "", fmt.Errorf("urlrule: unsupported placeholder: %s", name)
		}
		value, ok := params[name]
		if !ok {
			return "", fmt.Errorf("urlrule: missing param: %s", name)
		}
		formatted, err := formatValue(name, value)
		if err != nil {
			return "", err
		}
		b.WriteString(formatted)
		i = end + 1
	}
	return b.String(), nil
}

// parseTemplate mirrors UrlRuleTemplate::parse(): it reverses a path against a
// template, returning the placeholder→value map or (nil, false) when the path
// does not match. It performs no suffix stripping — the global url_html_suffix
// tolerance is applied by the Service layer before this call.
func parseTemplate(template, path string) (Params, bool) {
	if !IsValidTemplate(template) {
		return nil, false
	}

	tplSegs := strings.Split(template, "/")
	pathSegs := strings.Split(path, "/")

	if hasOptionalTrailingPage(template) && len(pathSegs) == len(tplSegs)-1 {
		short := tplSegs[:len(tplSegs)-1]
		result, ok := parseSegments(short, pathSegs)
		if !ok {
			return nil, false
		}
		result["page"] = int64(1)
		return result, true
	}

	if len(tplSegs) != len(pathSegs) {
		return nil, false
	}
	return parseSegments(tplSegs, pathSegs)
}

func parseSegments(tplSegs, pathSegs []string) (Params, bool) {
	result := make(Params, len(tplSegs))
	for i, tseg := range tplSegs {
		pseg := pathSegs[i]
		if i == 0 && tseg == "" {
			if pseg != "" {
				return nil, false
			}
			continue
		}
		name, value, ok := parseSegment(tseg, pseg)
		if !ok {
			return nil, false
		}
		if name != "" {
			result[name] = value
		}
	}
	return result, true
}

// parseSegment matches a single template segment against a path segment. For a
// literal segment the two must be byte-equal; for a placeholder segment the
// literal prefix/suffix are anchored and the capture is decoded with the
// placeholder's own width/range discipline.
func parseSegment(tseg, pseg string) (string, any, bool) {
	loc := placeholderRe.FindStringSubmatchIndex(tseg)
	if loc == nil {
		if tseg == pseg {
			return "", nil, true
		}
		return "", nil, false
	}

	name := tseg[loc[2]:loc[3]]
	prefix := tseg[:loc[0]]
	suffix := tseg[loc[1]:]

	// Mirror the anchored regex `^prefix(.+)suffix$`: the capture must be at
	// least one character.
	if len(pseg) < len(prefix)+len(suffix)+1 {
		return "", nil, false
	}
	if !strings.HasPrefix(pseg, prefix) || !strings.HasSuffix(pseg, suffix) {
		return "", nil, false
	}
	inner := pseg[len(prefix) : len(pseg)-len(suffix)]
	value, ok := decodeValue(name, inner)
	if !ok {
		return "", nil, false
	}
	return name, value, true
}

func formatValue(name string, value any) (string, error) {
	switch name {
	case "id", "type_id", "page":
		i, ok := intInRange(value, 1, math.MaxInt64)
		if !ok {
			return "", fmt.Errorf("urlrule: param %s must be an integer in [1, MaxInt64]", name)
		}
		return strconv.FormatInt(i, 10), nil
	case "sid", "nid":
		i, ok := intInRange(value, 0, math.MaxInt64)
		if !ok {
			return "", fmt.Errorf("urlrule: param %s must be an integer in [0, MaxInt64]", name)
		}
		return strconv.FormatInt(i, 10), nil
	case "year":
		i, ok := intInRange(value, 0, 9999)
		if !ok {
			return "", fmt.Errorf("urlrule: param year must be an integer in [0, 9999]")
		}
		return fmt.Sprintf("%04d", i), nil
	case "month":
		i, ok := intInRange(value, 1, 12)
		if !ok {
			return "", fmt.Errorf("urlrule: param month must be an integer in [1, 12]")
		}
		return fmt.Sprintf("%02d", i), nil
	case "day":
		i, ok := intInRange(value, 1, 31)
		if !ok {
			return "", fmt.Errorf("urlrule: param day must be an integer in [1, 31]")
		}
		return fmt.Sprintf("%02d", i), nil
	case "en", "type_en":
		s, ok := value.(string)
		if !ok || !IsValidAlias(s) {
			return "", fmt.Errorf("urlrule: param %s must match %s", name, aliasRe.String())
		}
		return s, nil
	}
	return "", fmt.Errorf("urlrule: unsupported placeholder: %s", name)
}

func decodeValue(name, raw string) (any, bool) {
	switch name {
	case "id", "type_id", "page":
		return decodeCanonicalInt(raw, 1, math.MaxInt64)
	case "sid", "nid":
		return decodeCanonicalInt(raw, 0, math.MaxInt64)
	case "year":
		return decodeFixedWidthInt(raw, 4, 0, 9999)
	case "month":
		return decodeFixedWidthInt(raw, 2, 1, 12)
	case "day":
		return decodeFixedWidthInt(raw, 2, 1, 31)
	case "en", "type_en":
		if IsValidAlias(raw) {
			return raw, true
		}
		return nil, false
	}
	return nil, false
}

// decodeCanonicalInt mirrors UrlRuleTemplate::decodeCanonicalInt(): all digits,
// no leading zero (a single "0" is allowed), and within [min, max].
func decodeCanonicalInt(raw string, min, max int64) (int64, bool) {
	if raw == "" || !allDigits(raw) {
		return 0, false
	}
	if len(raw) > 1 && raw[0] == '0' {
		return 0, false
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, false
	}
	if v < min || v > max {
		return 0, false
	}
	return v, true
}

func decodeFixedWidthInt(raw string, width int, min, max int64) (int64, bool) {
	if len(raw) != width || !allDigits(raw) {
		return 0, false
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, false
	}
	if v < min || v > max {
		return 0, false
	}
	return v, true
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

// intInRange mirrors UrlRuleTemplate::intParam(): the value must be a Go
// integer type (PHP is_int excludes floats and numeric strings) within
// [min, max].
func intInRange(value any, min, max int64) (int64, bool) {
	i, ok := asInt64(value)
	if !ok {
		return 0, false
	}
	if i < min || i > max {
		return 0, false
	}
	return i, true
}

// asInt64 accepts the Go integer types that correspond to PHP's is_int() (a
// float or a numeric string is NOT an integer). uint64 values beyond MaxInt64
// are rejected.
func asInt64(value any) (int64, bool) {
	switch v := value.(type) {
	case int:
		return int64(v), true
	case int8:
		return int64(v), true
	case int16:
		return int64(v), true
	case int32:
		return int64(v), true
	case int64:
		return v, true
	case uint:
		if uint64(v) <= math.MaxInt64 {
			return int64(v), true
		}
	case uint8:
		return int64(v), true
	case uint16:
		return int64(v), true
	case uint32:
		return int64(v), true
	case uint64:
		if v <= math.MaxInt64 {
			return int64(v), true
		}
	}
	return 0, false
}

// hasOptionalTrailingPage reports whether the template's last segment is the
// bare {page} placeholder (§3.5).
func hasOptionalTrailingPage(template string) bool {
	segs := strings.Split(template, "/")
	return segs[len(segs)-1] == "{page}"
}

// dropTrailingSegment removes the last "/segment" of a template.
func dropTrailingSegment(template string) string {
	segs := strings.Split(template, "/")
	return strings.Join(segs[:len(segs)-1], "/")
}

// pageIsOne mirrors UrlRuleTemplate::build()'s `($params['page'] ?? 1) === 1`:
// a missing page, or an integer 1, omits the optional trailing {page} segment.
func pageIsOne(params map[string]any) bool {
	value, ok := params["page"]
	if !ok {
		return true
	}
	i, isInt := asInt64(value)
	return isInt && i == 1
}
