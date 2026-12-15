package message

import (
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/social/gbook"
)

// This file ports v11 NotifyLink (app/common/service/notify/NotifyLink.php):
// the jump-link whitelist and its sanitization.
//
//   - empty (after trim) is allowed;
//   - an internal path starting with a single "/" is allowed ("/" alone, or
//     "/foo"); "//" (protocol-relative) and "/\" are rejected (browsers treat
//     "\" as "/", so "/\evil" reads as "//evil");
//   - http:// or https:// (case-insensitive) is allowed;
//   - anything else (javascript:, data:, ftp:, bare host...) is rejected;
//   - an ASCII control char (0x00-0x1F, 0x7F) is always rejected — browsers
//     strip tabs/newlines before resolving a URL.
//
// Allowed non-empty values are then XSS-escaped with mac_filter_xss
// (gbook.FilterXss, a faithful port shared across the codebase).

// phpTrimChars is PHP trim()'s default character list, used by NotifyLink.
const phpTrimChars = " \t\n\r\x00\x0B"

// isLinkAllowed reports whether link passes the whitelist (NotifyLink::isAllowed).
func isLinkAllowed(link string) bool {
	link = strings.Trim(link, phpTrimChars)
	if link == "" {
		return true
	}
	if containsControlChar(link) {
		return false
	}
	if link[0] == '/' {
		if len(link) == 1 {
			return true
		}
		return link[1] != '/' && link[1] != '\\'
	}
	lower := strings.ToLower(link)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// containsControlChar reports whether s contains an ASCII control char
// (0x00-0x1F) or DEL (0x7F), mirroring the /[\x00-\x1F\x7F]/ test in
// NotifyLink::isAllowed.
func containsControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x1F || s[i] == 0x7F {
			return true
		}
	}
	return false
}

// sanitizeLink returns the sanitized link and true when it passes the
// whitelist, or "" and false when rejected (NotifyLink::sanitize returns null).
func sanitizeLink(link string) (string, bool) {
	if !isLinkAllowed(link) {
		return "", false
	}
	link = strings.Trim(link, phpTrimChars)
	if link == "" {
		return "", true
	}
	return gbook.FilterXss(link), true
}
