package source

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
)

// Getter is the outbound boundary CollectSourceClient depends on. It issues a
// GET for an already-validated URL and enforces maxBytes as a hard body cap.
// SafeHTTPClient is the production implementation (SSRF interception + size
// cap); tests inject a fake that returns synthetic responses.
type Getter interface {
	Get(ctx context.Context, url string, maxBytes int) (*Response, error)
}

// Response is the transport's reply to one GET (redirects already followed).
// Header keys are lowercased.
type Response struct {
	Status    int
	Header    map[string]string
	Body      string
	Truncated bool
}

// Transport performs one HTTP GET for an already SSRF-validated URL. It must
// not follow redirects (SafeHTTPClient re-validates every hop), and it must
// enforce maxBytes by returning Truncated=true and aborting the read once the
// body exceeds the cap. A production transport pins the connection to the
// validated IP; the injected fake simply returns synthetic bytes.
type Transport interface {
	Get(ctx context.Context, url string, maxBytes int) (*Response, error)
}

// Resolver resolves a hostname to its candidate IPs. A production
// implementation delegates to net.Resolver; tests inject a fixed map.
type Resolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// SafeHTTPClient is the source-package slice of v11 SafeHttpClient
// (app/common/service/http/SafeHttpClient.php): SSRF interception (http/https
// only, every resolved candidate IP must be public, redirects re-checked per
// hop) plus the per-call response cap. It never makes a request for a
// private/loopback/link-local/reserved target — the URL is validated before the
// transport is called. It is safe for concurrent use.
type SafeHTTPClient struct {
	transport Transport
	resolver  Resolver
}

// NewSafeHTTPClient returns a SafeHTTPClient over the given transport and
// resolver.
func NewSafeHTTPClient(transport Transport, resolver Resolver) *SafeHTTPClient {
	return &SafeHTTPClient{transport: transport, resolver: resolver}
}

// HTTP-layer failure sentinels. The CollectSourceClient maps all of them onto
// ErrUnreachable; they stay distinguishable here so the SSRF/limit tests can
// assert the exact failure kind.
var (
	errBlocked  = errors.New("source: url blocked by SSRF guard")
	errNetwork  = errors.New("source: network failure")
	errTooLarge = errors.New("source: response too large")
)

const (
	maxRedirects   = 5
	snippetChars   = 15
	contentTypeMax = 100
)

// redirectStatuses mirrors SafeHttpClient::REDIRECT_STATUSES.
var redirectStatuses = map[int]bool{301: true, 302: true, 303: true, 307: true, 308: true}

// Get validates the URL (scheme + SSRF IP blacklist, resolving the host when it
// is a domain), performs the GET, enforces maxBytes, follows up to
// maxRedirects redirects with per-hop re-validation, and maps 4xx/5xx to a
// network failure. Blocked URLs and DNS failures never reach the transport.
func (c *SafeHTTPClient) Get(ctx context.Context, urlStr string, maxBytes int) (*Response, error) {
	return c.get(ctx, urlStr, maxBytes, maxRedirects)
}

func (c *SafeHTTPClient) get(ctx context.Context, urlStr string, maxBytes int, redirectsLeft int) (*Response, error) {
	if err := c.validate(ctx, urlStr); err != nil {
		return nil, err
	}

	resp, err := c.transport.Get(ctx, urlStr, maxBytes)
	if err != nil || resp == nil {
		return nil, errNetwork
	}
	// Enforce the cap on the materialized body as well as the transport's
	// streaming Truncated flag, so a transport that ignores maxBytes cannot
	// smuggle an over-size page past the 16 MB MAX_PAGE_BYTES boundary.
	if resp.Truncated || (maxBytes > 0 && len(resp.Body) > maxBytes) {
		return nil, errTooLarge
	}
	if redirectStatuses[resp.Status] && resp.Header["location"] != "" {
		if redirectsLeft <= 0 {
			return nil, errNetwork
		}
		next := resolveRedirect(urlStr, resp.Header["location"])
		return c.get(ctx, next, maxBytes, redirectsLeft-1)
	}
	if resp.Status >= 400 && resp.Status < 500 {
		return nil, errNetwork
	}
	if resp.Status >= 500 {
		return nil, errNetwork
	}
	return resp, nil
}

// validate ports SafeHttpClient::validate: scheme whitelist, then the SSRF
// check. A literal IP (canonical or non-canonical spelling) is judged directly;
// a domain is resolved and every candidate IP must be public. It never performs
// DNS for a literal IP.
func (c *SafeHTTPClient) validate(ctx context.Context, urlStr string) error {
	u, err := url.Parse(urlStr)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return errBlocked
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return errBlocked
	}
	host := u.Hostname()
	if host == "" {
		return errBlocked
	}

	addr, err := netip.ParseAddr(host)
	if err == nil {
		if isBlockedIP(addr) {
			return errBlocked
		}
		return nil
	}
	if isNonCanonicalIPLiteral(host) {
		return errBlocked
	}

	ips, err := c.resolver.LookupHost(ctx, host)
	if err != nil || len(ips) == 0 {
		return errNetwork
	}
	for _, ip := range ips {
		parsed, err := netip.ParseAddr(ip)
		if err != nil {
			return errBlocked
		}
		if isBlockedIP(parsed) {
			return errBlocked
		}
	}
	return nil
}

// resolveRedirect ports SafeHttpClient::resolveRedirect (absolute, protocol
// relative, root relative, then same-directory relative).
func resolveRedirect(currentURL, location string) string {
	lower := strings.ToLower(location)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return location
	}
	base, err := url.Parse(currentURL)
	if err != nil {
		return location
	}
	scheme := base.Scheme
	if scheme == "" {
		scheme = "http"
	}
	host := base.Hostname()
	port := ""
	if p := base.Port(); p != "" {
		port = ":" + p
	}
	// Protocol-relative `//host/x` must be judged before the single-slash
	// branch, otherwise it would be mis-joined onto the original host.
	if strings.HasPrefix(location, "//") {
		return scheme + ":" + location
	}
	if strings.HasPrefix(location, "/") {
		return scheme + "://" + host + port + location
	}
	basePath := base.Path
	dir := basePath[:strings.LastIndex(basePath, "/")+1]
	return scheme + "://" + host + port + dir + location
}

// --- SSRF IP blacklist (ports SsrfGuard.php; same tables as the notify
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

// --- credential masking (ports CredentialMask::mask, issue #1368/#226) ---

// userinfoRe matches the scheme://user:pass@ credential segment. Go's RE2 has
// no lookbehind, so the `://` is captured and re-emitted.
var userinfoRe = regexp.MustCompile(`://[^/@?#\s]*@`)

// secretParamRe matches a query parameter whose name contains a secret keyword
// (key/secret/token/pass/pwd/sign/auth) and replaces its value with ***.
var secretParamRe = regexp.MustCompile(`(?i)([?&])([^=&#\s]*(?:key|secret|token|pass|pwd|sign|auth)[^=&#\s]*)=[^&#\s]*`)

// maskCredentials masks `scheme://user:pass@` userinfo and secret-query values
// in a diagnostic string (a URL or a whole message).
func maskCredentials(text string) string {
	text = userinfoRe.ReplaceAllString(text, "://***@")
	return secretParamRe.ReplaceAllString(text, "${1}${2}=***")
}

// sanitizeSnippet ports CollectParseException's prefix logic: take the first n
// runes, then strip ASCII control characters (0x00-0x1F and 0x7F).
func sanitizeSnippet(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	var b strings.Builder
	for _, c := range r {
		if c < 0x20 || c == 0x7F {
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}
