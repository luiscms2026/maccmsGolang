package mail

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
)

// This file ports v11 SsrfGuard (app/common/service/http/SsrfGuard.php) and
// MailHostGuard (app/common/service/mail/MailHostGuard.php). It shares the
// exact same CIDR tables and judgement algorithm as the notify subscription
// endpoint gate and the collect source SafeHTTPClient — v11 取舍 6 extracted
// this into one class precisely so the blacklist never drifts. The Go side has
// not yet centralized a shared guard package, so this package owns its own copy
// (same tables) until the integrator extracts one; the tables below are
// byte-for-byte the v11 lists.
//
// MailHostGuard has two entry points, mirroring v11:
//
//   - AssertAllowed (config-save path): literal IP or DNS-resolved candidates,
//     any candidate in the blacklist -> ErrMailHostBlocked (422). Empty host is
//     allowed (not configured). A domain that fails to resolve is NOT blocked
//     here (left to the real connection failure).
//   - AssertAllowedForSend (deliver/test path): returns the validated connect
//     IP (pinning it so the caller never re-resolves, closing the DNS-rebinding
//     TOCTOU). A blacklist hit -> ErrHostBlocked; a DNS failure ->
//     ErrConnectionFailed. Empty host returns "" (the caller's connection then
//     fails naturally, not as an SSRF verdict).

// Resolver resolves a hostname to candidate IPs. A production implementation
// delegates to net.Resolver; tests inject a fixed map.
type Resolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// NetResolver is the production Resolver backed by the system resolver.
type NetResolver struct{}

// LookupHost implements Resolver via net.DefaultResolver.
func (NetResolver) LookupHost(ctx context.Context, host string) ([]string, error) {
	addrs, err := net.DefaultResolver.LookupHost(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, errors.New("mail: no addresses for host")
	}
	return addrs, nil
}

// Send-path sentinels (consumed by the queue Job / test-connection classifier,
// not mapped to an HTTP status). They are distinct from ErrMailHostBlocked so
// the config-save path and the send path stay distinguishable.
var (
	// ErrHostBlocked is the send-path SSRF verdict: the host resolved to a
	// blacklisted address and must not be connected.
	ErrHostBlocked = errors.New("notify/mail: host blocked by SSRF guard")
	// ErrConnectionFailed is the send-path DNS-failure verdict (v11
	// NetworkException::connectionFailed): no candidates could be resolved, so
	// the validated connect IP is unknown.
	ErrConnectionFailed = errors.New("notify/mail: connection failed (dns)")
)

// blockedIPv4CIDRs ports SsrfGuard::BLOCKED_IPV4_CIDRS: "this" network,
// RFC 1918 private, RFC 6598 CGNAT, loopback, link-local (incl. 169.254.0.0/16),
// RFC 2544 benchmark, multicast and reserved space.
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
// by that embedded IPv4, not the outer prefix.
var nat64Prefix = netip.MustParsePrefix("64:ff9b::/96")

// IsBlockedIP ports SsrfGuard::isBlockedIp: an IPv4 is checked against the IPv4
// table; an IPv4-mapped or NAT64 IPv6 is unwrapped and its embedded IPv4
// checked; any other IPv6 is checked against the IPv6 table. A non-parseable
// value is treated as blocked (callers pass only parsed addresses).
func IsBlockedIP(addr netip.Addr) bool {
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

// IsNonCanonicalIPLiteral ports SsrfGuard::isNonCanonicalIpLiteral: hosts that
// netip.ParseAddr rejects as IP literals but which some resolvers/client
// libraries would still treat as an IPv4 literal (pure decimal integers,
// 0x/0X hex segments, leading-zero octal segments, dotted forms with fewer than
// four segments or a non-decimal segment).
func IsNonCanonicalIPLiteral(host string) bool {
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

// MailHostGuard judges whether an SMTP host may be connected, reusing the
// SsrfGuard tables. It is safe for concurrent use.
type MailHostGuard struct {
	resolver Resolver
}

// NewMailHostGuard returns a MailHostGuard over the given resolver. A nil
// resolver defaults to NetResolver.
func NewMailHostGuard(resolver Resolver) *MailHostGuard {
	if resolver == nil {
		resolver = NetResolver{}
	}
	return &MailHostGuard{resolver: resolver}
}

// AssertAllowed is the config-save path: it returns ErrMailHostBlocked when the
// host is a literal IP (canonical or non-canonical) or a domain whose resolved
// candidates include any blacklisted address; nil otherwise. An empty host is
// allowed (not configured). A domain that fails to resolve is not blocked here
// (the real connection failure is the send path's job).
func (g *MailHostGuard) AssertAllowed(ctx context.Context, host string) error {
	if host == "" {
		return nil
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if IsBlockedIP(addr) {
			return ErrMailHostBlocked
		}
		return nil
	}
	if IsNonCanonicalIPLiteral(host) {
		return ErrMailHostBlocked
	}
	ips, err := g.resolver.LookupHost(ctx, host)
	if err != nil || len(ips) == 0 {
		return nil
	}
	for _, ip := range ips {
		addr, err := netip.ParseAddr(ip)
		if err != nil {
			return ErrMailHostBlocked
		}
		if IsBlockedIP(addr) {
			return ErrMailHostBlocked
		}
	}
	return nil
}

// AssertAllowedForSend is the send/test path: it returns the validated connect
// IP to pin for the outgoing connection, or ErrHostBlocked on a blacklist hit
// or ErrConnectionFailed on a DNS failure. An empty host returns "" (no SSRF
// verdict — the caller's connection then fails naturally). The returned IP is
// the first resolved candidate, matching v11 assertAllowedForSend's contract
// that the caller must connect to this IP, not re-resolve the hostname (closing
// the DNS-rebinding TOCTOU).
func (g *MailHostGuard) AssertAllowedForSend(ctx context.Context, host string) (string, error) {
	if host == "" {
		return "", nil
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if IsBlockedIP(addr) {
			return "", ErrHostBlocked
		}
		return host, nil
	}
	if IsNonCanonicalIPLiteral(host) {
		return "", ErrHostBlocked
	}
	ips, err := g.resolver.LookupHost(ctx, host)
	if err != nil || len(ips) == 0 {
		return "", ErrConnectionFailed
	}
	for _, ip := range ips {
		addr, err := netip.ParseAddr(ip)
		if err != nil {
			return "", ErrHostBlocked
		}
		if IsBlockedIP(addr) {
			return "", ErrHostBlocked
		}
	}
	return ips[0], nil
}
