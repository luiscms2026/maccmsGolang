package ingest

import (
	"crypto/rand"
	"encoding/hex"
	"net/netip"
	"strings"
)

// Device-category constants (v11 DeviceCategoryClassifier).
const (
	CategoryDesktop = "desktop"
	CategoryMobile  = "mobile"
	CategoryTablet  = "tablet"
	CategoryBot     = "bot"
	CategoryUnknown = "unknown"
)

// Bot hints mirror v11 DeviceCategoryClassifier::BOT_HINTS. Order matters:
// bot is checked before tablet/mobile because crawler UAs often also contain
// "mobile".
var botHints = []string{"bot", "spider", "crawler", "crawling", "slurp", "bingpreview"}

var tabletHints = []string{"ipad", "tablet"}

var mobileHints = []string{"mobile", "iphone", "android", "ipod", "windows phone"}

// Classify mirrors v11 DeviceCategoryClassifier::classify: a coarse
// bot/tablet/mobile/desktop classification by lowercased sub-string matching,
// with "" mapping to unknown. The raw User-Agent is never stored.
func Classify(userAgent string) string {
	ua := strings.TrimSpace(userAgent)
	if ua == "" {
		return CategoryUnknown
	}
	lower := strings.ToLower(ua)

	for _, h := range botHints {
		if strings.Contains(lower, h) {
			return CategoryBot
		}
	}
	for _, h := range tabletHints {
		if strings.Contains(lower, h) {
			return CategoryTablet
		}
	}
	// Android tablets often omit "mobile" (v11 classifier).
	if strings.Contains(lower, "android") && !strings.Contains(lower, "mobile") {
		return CategoryTablet
	}
	for _, h := range mobileHints {
		if strings.Contains(lower, h) {
			return CategoryMobile
		}
	}
	return CategoryDesktop
}

// isBot reports whether the User-Agent self-identifies as a crawler (v11
// AnalyticsIngestService::isBot).
func isBot(userAgent string) bool {
	return Classify(userAgent) == CategoryBot
}

// Truncate mirrors v11 IpTruncator::truncate: the analytics persistence
// granularity — IPv4 masks the last octet (/24), IPv6 keeps the first 48 bits
// and zeroes the remaining 80 (/48). Invalid input returns "" so a malformed
// IP is never stored raw.
func Truncate(ip string) string {
	addr, ok := parseIP(ip)
	if !ok {
		return ""
	}
	if addr.Is4() {
		b := addr.As4()
		b[3] = 0
		return netip.AddrFrom4(b).String()
	}
	if addr.Is6() {
		b := addr.As16()
		for i := 6; i < len(b); i++ {
			b[i] = 0
		}
		return netip.AddrFrom16(b).String()
	}
	return ""
}

// RateLimitBucket mirrors v11 ClientIp::rateLimitBucket: the identity used for
// the source-IP rate-limit bucket. IPv4 is returned unchanged; IPv6 is
// aggregated to /64 (the first 64 bits as 16 lowercase hex digits + "::/64");
// an IPv4-mapped IPv6 address is unmapped to IPv4 first; invalid input is
// returned unchanged.
func RateLimitBucket(ip string) string {
	addr, ok := parseIP(ip)
	if !ok {
		return ip
	}
	addr = addr.Unmap()
	if addr.Is4() {
		return addr.String()
	}
	b := addr.As16()
	return hex.EncodeToString(b[:8]) + "::/64"
}

// parseIP parses ip as a bare IP address, rejecting zoned IPv6 (v11 inet_pton
// does not accept scoped addresses).
func parseIP(ip string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(ip)
	if err != nil || addr.Zone() != "" {
		return netip.Addr{}, false
	}
	return addr, true
}

// sessionIDLen is the fixed length of a session id (32 lowercase hex chars).
const sessionIDLen = 32

// IsValidSessionID reports whether s matches v11 SessionIdGenerator::isValid
// (`^[0-9a-f]{32}$`, lowercase hex, exactly 32 chars).
func IsValidSessionID(s string) bool {
	if len(s) != sessionIDLen {
		return false
	}
	for i := 0; i < sessionIDLen; i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// GenerateSessionID returns a random 32-char lowercase-hex session id (v11
// SessionIdGenerator::generate — random_bytes, never derived from a user id).
func GenerateSessionID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failure is unrecoverable for this slice; v11 random_bytes
		// throws in the same situation.
		panic("ingest: crypto/rand unavailable: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}
