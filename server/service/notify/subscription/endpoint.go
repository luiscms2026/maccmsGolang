package subscription

import (
	"net/netip"
	"net/url"
	"strings"
)

// This file ports the no-network endpoint gate of v11
// PushSubscriptionService::assertEndpointAllowed (line 139), which reuses
// SafeHttpClient::assertNotObviouslyBlocked and SsrfGuard. Exactly two
// deterministic checks run before any write:
//
//  1. the URL scheme must be https;
//  2. the host must not be a literal IP — canonical (netip) or one of the
//     non-canonical spellings listed in SsrfGuard::isNonCanonicalIpLiteral
//     (decimal integer, hex/octal segments, fewer-than-4 dotted segments) —
//     that falls in the private/loopback/link-local/reserved CIDR blacklist.
//
// A host that is a domain name is always allowed: no DNS resolution happens
// here. A synchronous lookup would be an anonymous-worker DoS surface, and the
// answer would be stale by delivery time anyway — the real SSRF re-check
// happens in the delivery job (dispatch slice), exactly as in v11.
func assertEndpointAllowed(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ErrPushEndpointBlocked
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return ErrPushEndpointBlocked
	}
	host := u.Hostname()
	if host == "" {
		return ErrPushEndpointBlocked
	}

	addr, err := netip.ParseAddr(host)
	if err == nil {
		// Canonical literal IP: block when it lands in the blacklist.
		if isBlockedIP(addr) {
			return ErrPushEndpointBlocked
		}
		return nil
	}
	// Not a canonical IP. Reject non-canonical spellings that some resolvers
	// would still treat as an IP literal; otherwise allow (domain name).
	if isNonCanonicalIPLiteral(host) {
		return ErrPushEndpointBlocked
	}
	return nil
}

// blockedIPv4CIDRs ports SsrfGuard::BLOCKED_IPV4_CIDRS: "this" network,
// RFC 1918 private, RFC 6598 CGNAT, loopback, link-local, RFC 2544 benchmark,
// multicast and reserved space.
var blockedIPv4CIDRs = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

// blockedIPv6CIDRs ports SsrfGuard::BLOCKED_IPV6_CIDRS: loopback, unspecified,
// link-local, ULA and multicast.
var blockedIPv6CIDRs = []netip.Prefix{
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("ff00::/8"),
}

// nat64Prefix is the NAT64 Well-Known Prefix (64:ff9b::/96). Like IPv4-mapped
// addresses, NAT64 is an IPv6 shell around an embedded IPv4 and must be judged
// by that embedded IPv4, not by the outer prefix.
var nat64Prefix = netip.MustParsePrefix("64:ff9b::/96")

// isBlockedIP ports SsrfGuard::isBlockedIp: an IPv4 is checked against the
// IPv4 table; an IPv4-mapped or NAT64 IPv6 is unwrapped and its embedded IPv4
// checked; any other IPv6 is checked against the IPv6 table.
func isBlockedIP(addr netip.Addr) bool {
	if addr.Is4() {
		return isBlockedIPv4(addr)
	}
	if addr.Is4In6() {
		return isBlockedIPv4(addr.Unmap())
	}
	if nat64Prefix.Contains(addr) {
		var b4 [4]byte
		b := addr.As16()
		copy(b4[:], b[12:])
		return isBlockedIPv4(netip.AddrFrom4(b4))
	}
	for _, p := range blockedIPv6CIDRs {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func isBlockedIPv4(addr netip.Addr) bool {
	for _, p := range blockedIPv4CIDRs {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// isNonCanonicalIPLiteral ports SsrfGuard::isNonCanonicalIpLiteral: hosts that
// netip.ParseAddr rejects as IP literals but which some resolvers/client
// libraries would still treat as an IPv4 literal. These are the "确定的攻击
// 载荷" (deterministic attack payloads) — pure decimal integers, 0x/0X hex
// segments, leading-zero octal segments, and dotted forms with fewer than four
// segments or a non-decimal segment.
func isNonCanonicalIPLiteral(host string) bool {
	if isAllDigits(host) {
		return true
	}
	if !strings.Contains(host, ".") {
		return isHexLit(host) || isOctalLit(host)
	}

	segs := strings.Split(host, ".")
	if len(segs) > 4 {
		return false
	}
	for _, s := range segs {
		if s == "" {
			return false
		}
	}

	hasNonDecimal := false
	for _, s := range segs {
		switch {
		case isHexLit(s), isOctalLit(s):
			hasNonDecimal = true
		case isAllDigits(s):
		default:
			return false
		}
	}
	return hasNonDecimal || len(segs) < 4
}

// isAllDigits reports whether s is non-empty and every byte is ASCII 0-9.
func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// isHexLit matches v11 SsrfGuard's `/^0[xX][0-9a-fA-F]+$/` hex-segment form.
func isHexLit(s string) bool {
	if len(s) < 3 || s[0] != '0' || (s[1] != 'x' && s[1] != 'X') {
		return false
	}
	for i := 2; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// isOctalLit matches v11 SsrfGuard's `/^0[0-9]+$/` leading-zero octal form.
func isOctalLit(s string) bool {
	if len(s) < 2 || s[0] != '0' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
