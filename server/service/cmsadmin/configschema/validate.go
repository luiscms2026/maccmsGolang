package configschema

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/mail"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/sms"
)

// mailDrivers is v11 MailDriverRegistry::DRIVERS (only `smtp` today). The mail
// service package has no exported driver registry, so this package owns the
// one-entry list; it must stay in lock-step with any future mail driver.
var mailDrivers = []string{"smtp"}

// validateLang ports v11 ConfigService::assertLangConsistent: enabled must be a
// non-empty, duplicate-free subset of the 9-language ceiling and default must be
// in both the ceiling and the enabled set. It reads the effective (merged)
// scope so a partial patch is judged against the declared defaults.
func validateLang(eff map[string]any) error {
	enabled := toStringSlice(eff["enabled"])
	def := toString(eff["default"])

	if len(enabled) == 0 {
		return fmt.Errorf("%w: lang.enabled must not be empty", ErrValidationFailed)
	}
	seen := make(map[string]struct{}, len(enabled))
	for _, l := range enabled {
		if !inStringSlice(l, langCeiling) {
			return fmt.Errorf("%w: lang %q not in allow_lang_list", ErrValidationFailed, l)
		}
		if _, dup := seen[l]; dup {
			return fmt.Errorf("%w: duplicate lang %q", ErrValidationFailed, l)
		}
		seen[l] = struct{}{}
	}
	if !inStringSlice(def, langCeiling) {
		return fmt.Errorf("%w: lang.default %q not in allow_lang_list", ErrValidationFailed, def)
	}
	if !inStringSlice(def, enabled) {
		return fmt.Errorf("%w: lang.default %q not enabled", ErrValidationFailed, def)
	}
	return nil
}

// validatePublish ports v11's two site-scope publish checks:
//
//   - assertPublishGroupsValid: a submitted publish_groups that is neither empty
//     nor "[]" must parse to at least one valid group — invalid JSON, a
//     non-array, or a value whose groups are all structurally invalid is
//     rejected regardless of publish_status (v11 rejects it the moment
//     publish_groups is submitted);
//   - assertPublishConsistent: when the gate is switched on
//     (publish_status == true) there must be at least one valid domain group.
//     publish_links (the legacy plain-text group list) is intentionally not
//     counted, matching v10 System.php:216-219.
func validatePublish(eff map[string]any) error {
	raw := toString(eff["publish_groups"])
	trimmed := strings.TrimSpace(raw)

	if trimmed != "" && trimmed != "[]" && len(parseGroups(trimmed)) == 0 {
		return fmt.Errorf("%w: publish_groups must parse to at least one valid group", ErrValidationFailed)
	}
	if toBool(eff["publish_status"]) && len(parseGroups(trimmed)) == 0 {
		return fmt.Errorf("%w: publish_status enabled requires at least one valid publish_groups entry", ErrValidationFailed)
	}
	return nil
}

// validateMailDriver ports v11 assertMailDriverRegistered: an empty driver is
// "not configured" (legal); a non-empty driver must be registered (`smtp`).
func validateMailDriver(eff map[string]any) error {
	d := toString(eff["driver"])
	if d != "" && !inStringSlice(d, mailDrivers) {
		return fmt.Errorf("%w: %q", ErrMailDriverInvalid, d)
	}
	return nil
}

// validateMailHost ports the static (no-DNS) half of v11 assertMailHostAllowed:
// a literal loopback/private/link-local/reserved IP — canonical, a
// non-canonical spelling, or a zoned IPv6 literal — is rejected at save time.
// An empty host is allowed (not configured); a hostname is passed through (the
// send path re-resolves and re-checks). It reuses the mail package's SsrfGuard
// tables so the blacklist never drifts. A zoned IPv6 literal (e.g. `::1%lo`,
// `fe80::1%eth0`) is rejected explicitly: netip.ParseAddr accepts the zone
// suffix, but netip.Prefix.Contains strips zones, so without this check a
// scoped loopback/link-local address would sail past IsBlockedIP (the ai path
// already rejects zones via its own rejectZonedLiteral; mail has no such gate).
func validateMailHost(eff map[string]any) error {
	host := strings.TrimSpace(toString(eff["host"]))
	if host == "" {
		return nil
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" {
			return fmt.Errorf("%w: mail.host", ErrMailHostBlocked)
		}
		if mail.IsBlockedIP(addr) {
			return fmt.Errorf("%w: mail.host", ErrMailHostBlocked)
		}
		return nil
	}
	if mail.IsNonCanonicalIPLiteral(host) {
		return fmt.Errorf("%w: mail.host", ErrMailHostBlocked)
	}
	return nil
}

// validateSmsDriver ports v11 assertSmsDriverRegistered: an empty driver is
// "not configured" (legal); a non-empty driver must be one of the three codes
// registered in the sms package (aliyun/tencent/tencent_v5). The list is built
// from the sms package's exported constants so it cannot drift from the
// registry.
func validateSmsDriver(eff map[string]any) error {
	d := toString(eff["driver"])
	if d == "" {
		return nil
	}
	switch d {
	case sms.DriverAliyun, sms.DriverTencent, sms.DriverTencentV5:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrSmsDriverInvalid, d)
	}
}

// validateAiDriver ports v11 assertAiDriverRegistered: the ai driver is always
// required (no "empty = not configured" escape hatch) and must be one of the
// codes in the ai/driver registry.
func validateAiDriver(eff map[string]any) error {
	d := toString(eff["driver"])
	if !driver.IsRegistered(d) {
		return fmt.Errorf("%w: %q", ErrAiDriverInvalid, d)
	}
	return nil
}

// validateAiEndpoints ports v11 assertAiEndpointAllowed's static (no-DNS) gate
// for the two outbound URL fields the ai scope owns (endpoint, asr_endpoint):
// protocol must be http/https and a literal loopback/private/link-local/reserved
// IP is rejected. An empty value is allowed (not configured); a hostname is
// passed through (the send path re-resolves). It reuses the ai/driver package's
// AssertNotObviouslyBlocked so the protocol whitelist and CIDR tables never
// drift.
func validateAiEndpoints(eff map[string]any) error {
	for _, key := range []string{"endpoint", "asr_endpoint"} {
		u := strings.TrimSpace(toString(eff[key]))
		if u == "" {
			continue
		}
		if err := driver.AssertNotObviouslyBlocked(u); err != nil {
			return fmt.Errorf("%w: ai.%s", ErrAiEndpointBlocked, key)
		}
	}
	return nil
}

// toString coerces a settings value to its string form, defaulting to "".
func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// toBool coerces a settings value to bool, defaulting to false.
func toBool(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return false
}

// toStringSlice coerces a settings value to []string. It accepts the two shapes
// JSON decoding and native Go code produce for a string_list field: []any and
// []string. Non-string elements are skipped (the field-level type validation is
// the settings service's responsibility, not the cross-field check's).
func toStringSlice(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, e := range t {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func inStringSlice(s string, list []string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}

// groupIDRe is v11 PublishGate::parseGroups' id regex (/^[a-z0-9_-]{1,32}$/).
var groupIDRe = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// group is one normalized domain group, mirroring v11 PublishGate::parseGroups'
// output shape. hint is not needed by the validity judgement and is omitted.
type group struct {
	ID    string
	Title string
	URLs  []string
}

// parseGroups ports v11 PublishGate::parseGroups' validity filtering (read
// side): it decodes the top-level JSON array, skips non-object rows, casts
// id/title per PHP `(string)` semantics, and keeps only structurally valid
// groups (valid id regex, non-empty title ≤80 UTF-8 chars, at least one
// sanitized URL), capped at 20 groups and 30 URLs per group. Invalid JSON, a
// non-array top level, or a value whose groups are all structurally invalid
// yields an empty slice. This is the same judgement both the publish-consistency
// and the publish_groups structure checks need; it does not rewrite/normalize
// the stored value.
func parseGroups(raw string) []group {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}

	var rows []any
	if err := json.Unmarshal([]byte(trimmed), &rows); err != nil {
		return nil
	}

	out := make([]group, 0)
	for _, r := range rows {
		if len(out) >= 20 {
			break
		}
		row, ok := r.(map[string]any)
		if !ok {
			// v11 skips non-array rows and keeps scanning the rest.
			continue
		}

		id := jsonToString(row["id"])
		if !groupIDRe.MatchString(id) {
			continue
		}

		title := strings.TrimSpace(jsonToString(row["title"]))
		if title == "" || utf8.RuneCountInString(title) > 80 {
			continue
		}

		// hint is optional; v11 truncates it to 500 chars rather than rejecting,
		// so it does not affect validity here.

		urlsRaw, ok := row["urls"].([]any)
		if !ok {
			continue
		}
		urls := make([]string, 0)
		for _, u := range urlsRaw {
			if len(urls) >= 30 {
				break
			}
			us := jsonToString(u)
			if clean := sanitizeURL(us); clean != "" {
				urls = append(urls, clean)
			}
		}
		if len(urls) == 0 {
			continue
		}

		out = append(out, group{ID: id, Title: title, URLs: urls})
	}
	return out
}

// jsonToString casts a JSON-decoded scalar to string with PHP `(string)`
// semantics: string → itself, number → decimal-string, bool → "1"/"", null →
// "". This keeps parseGroups faithful when a numeric id/title (or bool) appears
// where v11 would cast rather than reject.
func jsonToString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case bool:
		if t {
			return "1"
		}
		return ""
	default:
		return ""
	}
}

// sanitizeURL ports v11 PublishGate::sanitizeUrl: http(s) absolute URLs, single
// "/"-prefixed internal paths and "."-prefixed relative paths pass; empty,
// javascript:/data: pseudo-schemes and "//" / "/\" prefixes fail.
func sanitizeURL(u string) string {
	u = strings.TrimSpace(u)
	if u == "" {
		return ""
	}
	lower := strings.ToLower(u)
	if strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "data:") {
		return ""
	}
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return u
	}
	if u[0] == '.' {
		return u
	}
	if u[0] == '/' {
		if len(u) > 1 && (u[1] == '/' || u[1] == '\\') {
			return ""
		}
		return u
	}
	return ""
}
