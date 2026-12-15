package gbook

import (
	"encoding/hex"
	"net/netip"
	"unicode"
	"unicode/utf8"
)

// hasDisallowedChar mirrors v11 FormatCharGuard::hasDisallowedChar for
// single-line fields: ASCII control chars (0x00-0x1F) and DEL (0x7F), Unicode
// line/paragraph separators U+2028/U+2029, and every Unicode Cf format
// character except ZWNJ (U+200C), ZWJ (U+200D) and soft hyphen (U+00AD).
// It is used to reject invisible/control characters in a guest's submitted
// nickname, mirroring v11's FormatCharGuard check on the guest name.
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r != 0x200C && r != 0x200D && r != 0x00AD && unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

// runeLen is utf8.RuneCountInString, aliased for readability of mb_strlen
// semantics.
func runeLen(s string) int { return utf8.RuneCountInString(s) }

// memberName is the member signature stored/displayed on submit: nick_name if
// non-empty, else login name (v10 `user_nick_name ?: user_name`).
func memberName(v *Viewer) string {
	if v == nil {
		return ""
	}
	if v.NickName != "" {
		return v.NickName
	}
	return v.Name
}

// userID returns the persisted user_id for a submitter: 0 for guests.
func userID(v *Viewer) int64 {
	if v == nil {
		return 0
	}
	return v.ID
}

// normalizeRID clamps an out-of-range or negative rid to 0 (普通留言分区),
// mirroring v11 insertRow (issue #1643). Only the [0, RidMax] range is stored;
// the caller supplies the value as int64 because a JSON body may carry a
// negative or oversized number.
func normalizeRID(rid int64) uint32 {
	if rid < 0 || rid > RidMax {
		return 0
	}
	return uint32(rid)
}

// statusForAudit maps the audit switch to the stored status: audit=true stores
// 0 (待审), audit=false stores 1 (immediately visible).
func statusForAudit(audit bool) int8 {
	if audit {
		return 0
	}
	return 1
}

// assertFits rejects an escaped text longer than maxLen runes with
// ErrValidationFailed, mirroring GbookService::assertFits: escaping makes text
// longer, so the column-width check runs on the stored form.
func assertFits(stored string, maxLen int) (string, error) {
	if runeLen(stored) > maxLen {
		return "", ErrValidationFailed
	}
	return stored, nil
}

// windowIdentity builds the cooldown-window identity: `u:<id>` for members,
// `ip:<bucket>` for guests, mirroring GbookService::windowIdentity.
func windowIdentity(v *Viewer, ip string) string {
	if v != nil {
		return "u:" + itoa(v.ID)
	}
	return "ip:" + rateLimitBucket(ip)
}

// itoa is a tiny int64 formatter (values here are ids; no formatting flags
// needed).
func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// rateLimitBucket ports v11 ClientIp::rateLimitBucket: IPv4 (and illegal
// strings) are returned as-is (not aggregated); IPv4-mapped IPv6 is unmapped
// to its IPv4 form; other IPv6 is aggregated to its /64 prefix as
// `<16 hex>::/64`. It is only used to compute the guest cooldown bucket, never
// stored.
func rateLimitBucket(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		// Illegal address: returned as-is, mirroring inet_pton returning false.
		return ip
	}
	if addr.Is4() {
		// 4-byte IPv4: not aggregated.
		return ip
	}
	if addr.Is4In6() {
		// ::ffff:a.b.c.d: reduce to the IPv4 form so dual-stack clients share
		// the same bucket as their plain IPv4 representation.
		return addr.Unmap().String()
	}
	b := addr.As16()
	return hex.EncodeToString(b[:8]) + "::/64"
}
