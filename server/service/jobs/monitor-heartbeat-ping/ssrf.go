package heartbeatping

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strings"
)

// Resolver resolves a hostname to its candidate IPs. The production wiring
// adapts net.DefaultResolver; tests inject a fixed map.
type Resolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// SystemResolver is the production resolver over net.DefaultResolver.
type SystemResolver struct{}

// LookupHost implements Resolver.
func (SystemResolver) LookupHost(ctx context.Context, host string) ([]string, error) {
	return net.DefaultResolver.LookupHost(ctx, host)
}

// Sentinel errors for the SSRF guard. They stay distinguishable internally so
// the client can map "blocked" (SSRF interception, request never sent) from
// "unresolvable" (DNS failure, a network-level failure).
var (
	errBlockedURL = errors.New("heartbeatping: url blocked by SSRF guard")
	errUnresolved = errors.New("heartbeatping: target host could not be resolved")
)

// validateSSRF ports SafeHttpClient::validate: scheme whitelist, then the SSRF
// check. A literal IP (canonical or non-canonical spelling) is judged directly;
// a domain is resolved and every candidate IP must be public (hitting any
// private candidate blocks the request — not "pick a public one"). It never
// performs DNS for a literal IP. allowPrivate skips the IP blacklist entirely
// (but not the scheme/parse checks), mirroring withPrivateNetworkAllowed().
func validateSSRF(ctx context.Context, resolver Resolver, urlStr string, allowPrivate bool) error {
	u, err := url.Parse(urlStr)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return errBlockedURL
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return errBlockedURL
	}
	host := u.Hostname()
	if host == "" {
		return errBlockedURL
	}
	if allowPrivate {
		return nil
	}

	// Literal IP: judge directly, no DNS.
	addr, err := netip.ParseAddr(host)
	if err == nil {
		if isBlockedIP(addr) {
			return errBlockedURL
		}
		return nil
	}
	// Non-canonical IPv4 spellings (pure decimal, hex/octal segments,
	// fewer-than-4 dotted forms) are rejected before any DNS.
	if isNonCanonicalIPLiteral(host) {
		return errBlockedURL
	}

	// A missing resolver is a mis-wired configuration: fail closed rather than
	// panic (a domain target cannot be SSRF-checked without DNS).
	if resolver == nil {
		return errUnresolved
	}

	ips, err := resolver.LookupHost(ctx, host)
	if err != nil || len(ips) == 0 {
		return errUnresolved
	}
	for _, ip := range ips {
		parsed, err := netip.ParseAddr(ip)
		if err != nil {
			return errBlockedURL
		}
		if isBlockedIP(parsed) {
			return errBlockedURL
		}
	}
	return nil
}

// --- SSRF IP blacklist (ports v11 SsrfGuard.php; same tables as the notify
// subscription endpoint gate) ---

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

var blockedIPv6CIDRs = []netip.Prefix{
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("ff00::/8"),
}

var nat64Prefix = netip.MustParsePrefix("64:ff9b::/96")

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

// isNonCanonicalIPLiteral rejects the deterministic attack payloads: pure
// decimal integers, hex/octal segments and fewer-than-4 dotted forms that some
// resolvers still treat as IPv4 literals.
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
