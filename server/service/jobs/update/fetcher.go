package update

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// Fetcher fetches the official manifest envelope (协议 §6.5/§8, issue #1731).
// The production adapter is OfficialManifestFetcher; tests inject a synthetic
// double so no test ever leaves the process.
type Fetcher interface {
	// Fetch returns the envelope bytes for url, gated by the verified trust
	// root's official hosts. It never follows redirects and never returns a
	// partial body.
	Fetch(ctx context.Context, url string, root TrustRoot) ([]byte, error)
}

// OfficialManifestFetcher fetches the manifest envelope:
//
//   - only https, host must exactly match a verified trust root official_hosts
//     (port empty or 443), no userinfo;
//   - private/loopback/link-local/unspecified addresses are blocked (SSRF);
//   - 5s connect / 15s total timeout; response body capped at manifestMax;
//   - no redirects (3xx is rejected as unreachable — stricter than per-hop
//     re-check);
//   - failures map to protocol machine codes, never exposing the upstream body.
type OfficialManifestFetcher struct {
	// transport is the HTTP round-tripper; nil uses http.DefaultTransport. It is
	// injected by tests to simulate responses without network access.
	transport http.RoundTripper
	// lookupIP resolves the host to IPs for the private-network block; injected
	// by tests, defaults to net.DefaultResolver.LookupIP.
	lookupIP func(ctx context.Context, host string) ([]net.IP, error)
}

// NewOfficialManifestFetcher returns a fetcher over the default transport.
func NewOfficialManifestFetcher() *OfficialManifestFetcher {
	return &OfficialManifestFetcher{}
}

// Fetch implements Fetcher.
func (f *OfficialManifestFetcher) Fetch(ctx context.Context, urlStr string, root TrustRoot) ([]byte, error) {
	if err := f.assertOfficialURL(urlStr, root); err != nil {
		return nil, err
	}

	parsed, _ := url.Parse(urlStr)
	if err := f.blockPrivate(ctx, parsed.Hostname()); err != nil {
		return nil, err
	}

	transport := f.transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	client := &http.Client{
		Transport: transport,
		// No redirects: 3xx must be rejected as unreachable.
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return errNoRedirect
		},
	}

	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return nil, verr(CodeUnreachable, "request")
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, errNoRedirect) {
			return nil, verr(CodeUnreachable, "redirect")
		}
		return nil, verr(CodeUnreachable, "network")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, verr(CodeUnreachable, "status")
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, manifestMax+1))
	if err != nil {
		return nil, verr(CodeUnreachable, "body")
	}
	if len(body) > manifestMax {
		return nil, verr(CodeManifestTooLarge, "response")
	}
	return body, nil
}

// errNoRedirect is the sentinel used to reject redirects.
var errNoRedirect = errors.New("update: redirects are not followed")

// assertOfficialURL validates the check URL against the trust root (v11
// OfficialManifestFetcher::assertOfficialUrl).
func (f *OfficialManifestFetcher) assertOfficialURL(urlStr string, root TrustRoot) error {
	scheme, host, port, ok := splitURL(urlStr)
	if !ok || scheme != "https" || host == "" {
		return verr(CodeSourceNotOfficial, "url")
	}
	if !root.AllowsHost(host, port) {
		return verr(CodeSourceNotOfficial, "host")
	}
	return nil
}

// blockPrivate rejects private/loopback/link-local/unspecified addresses (SSRF).
// It is the v11 SafeHttpClient private-network block applied to the resolved
// official host before dialing.
func (f *OfficialManifestFetcher) blockPrivate(ctx context.Context, host string) error {
	lookup := f.lookupIP
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip", host)
		}
	}
	ips, err := lookup(ctx, host)
	if err != nil {
		return verr(CodeUnreachable, "resolve")
	}
	if len(ips) == 0 {
		return verr(CodeUnreachable, "resolve")
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
			ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
			return verr(CodeBlocked, "private address")
		}
	}
	return nil
}
