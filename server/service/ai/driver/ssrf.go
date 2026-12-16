package driver

import (
	"context"
	"net/netip"
	"net/url"
	"strings"
)

// This file ports the SSRF boundary the production AI client must run before
// every send (v11 SafeHttpClient::validateForSend + SsrfGuard): a protocol
// whitelist (http/https) plus a private/loopback/link-local/reserved IP
// blacklist, applied to every DNS-resolved candidate, with non-canonical IP
// literal spellings rejected explicitly before any DNS lookup. The blacklist
// table and the non-canonical-literal detection mirror SsrfGuard so a host
// like `2130706433`, `0x7f.1`, `127.1`, `::ffff:127.0.0.1` or a domain
// resolving to 10.0.0.1 cannot slip through. IPv6 literals carrying a zone
// identifier (`http://[::1%25lo]/`) are rejected outright — a zone only ever
// scopes a link-local address and, since netip.Prefix.Contains strips zones,
// it would otherwise bypass the whole blacklist (wave12 review P1).
//
// The production transport pins the connection to the validated IP (Target.IP)
// to defeat DNS rebinding; this package only produces that target, it does not
// dial anything.

// Resolver resolves a hostname to its IP addresses (v11 DnsResolverInterface).
// The production resolver performs a real DNS lookup; tests inject a fake.
type Resolver interface {
	LookupIP(ctx context.Context, host string) ([]netip.Addr, error)
}

// Target is the validated outbound target returned by ValidateForSend (v11
// SafeHttpClient::validateForSend's [scheme, host, ip]). The transport pins the
// connection to IP; Host is the original (possibly hostname) host.
type Target struct {
	Scheme string
	Host   string
	IP     string
}

// allowedSchemes is the protocol whitelist (v11 SafeHttpClient::ALLOWED_SCHEMES).
var allowedSchemes = map[string]bool{"http": true, "https": true}

// ValidateForSend performs the pre-send SSRF boundary (v11
// SafeHttpClient::validateForSend): protocol whitelist, then the target IP
// blacklist. A literal-IP host is judged directly; a hostname is resolved
// through resolver and rejected when ANY candidate lands in the blocked address
// space (not "pick a public one and pass"). A DNS failure — including a nil
// resolver, which cannot answer for a hostname — is reported as a
// KindConnectionFailed NetworkError rather than a panic. It returns the
// [scheme, host, ip] the transport must pin, and never performs a request.
func ValidateForSend(ctx context.Context, urlStr string, resolver Resolver) (Target, error) {
	u, err := url.Parse(urlStr)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return Target{}, &BlockedURLError{URL: urlStr, Reason: "unparsable"}
	}

	scheme := strings.ToLower(u.Scheme)
	if !allowedSchemes[scheme] {
		return Target{}, &BlockedURLError{URL: urlStr, Reason: "scheme not allowed"}
	}

	host := u.Hostname()
	if host == "" {
		return Target{}, &BlockedURLError{URL: urlStr, Reason: "unparsable"}
	}

	addr, err := netip.ParseAddr(host)
	if err == nil {
		// Canonical literal IP: no DNS, judge directly.
		if err := rejectZonedLiteral(urlStr, addr); err != nil {
			return Target{}, err
		}
		if isBlockedIP(addr) {
			return Target{}, &BlockedURLError{URL: urlStr, Reason: "private ip"}
		}
		return Target{Scheme: scheme, Host: host, IP: addr.String()}, nil
	}

	// Not a canonical IP. Reject non-canonical spellings some resolvers/client
	// libraries would still treat as an IPv4 literal before consulting DNS.
	if isNonCanonicalIPLiteral(host) {
		return Target{}, &BlockedURLError{URL: urlStr, Reason: "non-canonical ip literal"}
	}

	// A hostname cannot be checked without a resolver. A nil resolver is a
	// misconfiguration: report it as a connection failure instead of a nil
	// pointer panic (wave12 review P2).
	if resolver == nil {
		return Target{}, &NetworkError{Kind: KindConnectionFailed, URL: urlStr, Reason: "dns resolver is nil"}
	}

	addrs, err := resolver.LookupIP(ctx, host)
	if err != nil || len(addrs) == 0 {
		return Target{}, &NetworkError{Kind: KindConnectionFailed, URL: urlStr, Reason: "dns resolution failed"}
	}
	for _, a := range addrs {
		if err := rejectZonedLiteral(urlStr, a); err != nil {
			return Target{}, err
		}
		if isBlockedIP(a) {
			return Target{}, &BlockedURLError{URL: urlStr, Reason: "private ip"}
		}
	}
	return Target{Scheme: scheme, Host: host, IP: addrs[0].String()}, nil
}

// AssertNotObviouslyBlocked performs the static (no-network) SSRF gate (v11
// SafeHttpClient::assertNotObviouslyBlocked): protocol whitelist plus a
// literal-IP blacklist (including non-canonical spellings). A hostname is
// always allowed here — no DNS resolution happens, so a synchronous lookup
// cannot block a worker and the answer would be stale by delivery time anyway.
// It must NOT be used as a substitute for ValidateForSend: any code that is
// about to actually send must call ValidateForSend, which re-resolves and
// re-checks at the moment the request fires.
func AssertNotObviouslyBlocked(urlStr string) error {
	u, err := url.Parse(urlStr)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return &BlockedURLError{URL: urlStr, Reason: "unparsable"}
	}

	scheme := strings.ToLower(u.Scheme)
	if !allowedSchemes[scheme] {
		return &BlockedURLError{URL: urlStr, Reason: "scheme not allowed"}
	}

	host := u.Hostname()
	if host == "" {
		return &BlockedURLError{URL: urlStr, Reason: "unparsable"}
	}

	addr, err := netip.ParseAddr(host)
	if err == nil {
		if err := rejectZonedLiteral(urlStr, addr); err != nil {
			return err
		}
		if isBlockedIP(addr) {
			return &BlockedURLError{URL: urlStr, Reason: "private ip"}
		}
		return nil
	}
	if isNonCanonicalIPLiteral(host) {
		return &BlockedURLError{URL: urlStr, Reason: "non-canonical ip literal"}
	}
	return nil
}

// rejectZonedLiteral rejects an IPv6 literal that carries a zone identifier
// (e.g. `::1%lo`, `fe80::1%eth0`). A zone only ever scopes a link-local
// address, so no zoned literal is a valid public outbound target. It must be
// rejected explicitly: netip.Prefix.Contains returns false for any address with
// a zone, so without this check a scoped loopback/link-local/ULA address would
// sail past the entire IP blacklist.
func rejectZonedLiteral(urlStr string, addr netip.Addr) error {
	if addr.Zone() != "" {
		return &BlockedURLError{URL: urlStr, Reason: "ipv6 zone identifier not allowed"}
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
// libraries would still treat as an IPv4 literal — pure decimal integers, 0x/0X
// hex segments, leading-zero octal segments, and dotted forms with fewer than
// four segments or a non-decimal segment.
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
