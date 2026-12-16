package driver

import (
	"context"
	"errors"
	"net/netip"
	"testing"
)

// staticResolver returns a fixed list of addresses for every hostname.
type staticResolver struct {
	addrs []netip.Addr
	err   error
}

func (r staticResolver) LookupIP(context.Context, string) ([]netip.Addr, error) {
	return r.addrs, r.err
}

func publicResolver(addrs ...string) staticResolver {
	out := make([]netip.Addr, 0, len(addrs))
	for _, s := range addrs {
		out = append(out, netip.MustParseAddr(s))
	}
	return staticResolver{addrs: out}
}

func TestValidateForSendSchemeWhitelist(t *testing.T) {
	ctx := context.Background()

	// http/https are allowed (public TEST-NET-3 literal, no DNS needed).
	for _, urlStr := range []string{
		"https://203.0.113.5/v1/chat/completions",
		"http://203.0.113.5/v1/chat/completions",
	} {
		got, err := ValidateForSend(ctx, urlStr, nil)
		if err != nil {
			t.Fatalf("ValidateForSend(%q) error = %v, want nil", urlStr, err)
		}
		if got.IP != "203.0.113.5" {
			t.Fatalf("ValidateForSend(%q).IP = %q, want 203.0.113.5", urlStr, got.IP)
		}
	}

	// Non-http(s) schemes are rejected before anything else.
	for _, urlStr := range []string{
		"ftp://203.0.113.5/x",
		"file:///etc/passwd",
		"gopher://203.0.113.5/x",
		"javascript:alert(1)",
	} {
		_, err := ValidateForSend(ctx, urlStr, nil)
		var be *BlockedURLError
		if !errors.As(err, &be) {
			t.Fatalf("ValidateForSend(%q) error = %v, want *BlockedURLError", urlStr, err)
		}
	}
}

func TestValidateForSendLiteralPrivateIPRejected(t *testing.T) {
	ctx := context.Background()
	for _, urlStr := range []string{
		"https://127.0.0.1/v1/chat/completions",
		"https://10.0.0.1/v1/chat/completions",
		"https://192.168.1.1/v1/chat/completions",
		"https://169.254.169.254/latest/meta-data/",
		"https://172.16.0.1/x",
		"https://100.64.0.1/x",
		"https://0.0.0.0/x",
		"https://224.0.0.1/x",
		"https://198.18.0.1/x",
		"http://[::1]/x",
		"http://[fe80::1]/x",
		"http://[fc00::1]/x",
		"http://[ff02::1]/x",
	} {
		_, err := ValidateForSend(ctx, urlStr, nil)
		var be *BlockedURLError
		if !errors.As(err, &be) {
			t.Fatalf("ValidateForSend(%q) error = %v, want *BlockedURLError", urlStr, err)
		}
	}
}

func TestValidateForSendIPv6ZoneRejected(t *testing.T) {
	ctx := context.Background()
	// RFC 6874 percent-encodes the zone identifier as %25; url.Parse decodes it
	// back to '%' and netip.ParseAddr then yields a zoned address.
	// netip.Prefix.Contains returns false for any zoned address, so without an
	// explicit zone rejection these scoped loopback/link-local/ULA literals
	// would bypass the entire IP blacklist (wave12 review P1).
	for _, urlStr := range []string{
		"http://[::1%25lo]/x",
		"http://[fe80::1%25eth0]/x",
		"http://[fc00::1%25eth0]/x",
	} {
		_, err := ValidateForSend(ctx, urlStr, nil)
		var be *BlockedURLError
		if !errors.As(err, &be) {
			t.Fatalf("ValidateForSend(%q) error = %v, want *BlockedURLError", urlStr, err)
		}
		if be.Reason != "ipv6 zone identifier not allowed" {
			t.Fatalf("ValidateForSend(%q) reason = %q, want ipv6 zone identifier not allowed", urlStr, be.Reason)
		}
	}
}

func TestAssertNotObviouslyBlockedIPv6ZoneRejected(t *testing.T) {
	for _, urlStr := range []string{
		"http://[::1%25lo]/x",
		"http://[fe80::1%25eth0]/x",
	} {
		err := AssertNotObviouslyBlocked(urlStr)
		var be *BlockedURLError
		if !errors.As(err, &be) {
			t.Fatalf("AssertNotObviouslyBlocked(%q) error = %v, want *BlockedURLError", urlStr, err)
		}
		if be.Reason != "ipv6 zone identifier not allowed" {
			t.Fatalf("AssertNotObviouslyBlocked(%q) reason = %q, want ipv6 zone identifier not allowed", urlStr, be.Reason)
		}
	}
}

func TestValidateForSendNilResolverReturnsError(t *testing.T) {
	ctx := context.Background()
	// A hostname with no resolver must be reported as a connection failure, not
	// a nil pointer panic (wave12 review P2).
	_, err := ValidateForSend(ctx, "https://api.example.com/v1", nil)
	var ne *NetworkError
	if !errors.As(err, &ne) {
		t.Fatalf("nil-resolver error = %v, want *NetworkError", err)
	}
	if ne.Kind != KindConnectionFailed {
		t.Fatalf("nil-resolver kind = %q, want %q", ne.Kind, KindConnectionFailed)
	}
}

func TestValidateForSendNonCanonicalLiteralRejected(t *testing.T) {
	ctx := context.Background()
	for _, host := range []string{
		"2130706433", // 127.0.0.1 as a single decimal integer
		"0x7f.1",     // hex segment
		"127.1",      // fewer than four dotted segments
		"0177.0.0.1", // leading-zero octal segment
	} {
		_, err := ValidateForSend(ctx, "https://"+host+"/x", nil)
		var be *BlockedURLError
		if !errors.As(err, &be) {
			t.Fatalf("ValidateForSend(https://%s/x) error = %v, want *BlockedURLError", host, err)
		}
	}
}

func TestValidateForSendIPv4MappedRejected(t *testing.T) {
	ctx := context.Background()
	// ::ffff:127.0.0.1 is an IPv6 shell around a loopback IPv4.
	_, err := ValidateForSend(ctx, "https://[::ffff:127.0.0.1]/x", nil)
	var be *BlockedURLError
	if !errors.As(err, &be) {
		t.Fatalf("ValidateForSend(::ffff:127.0.0.1) error = %v, want *BlockedURLError", err)
	}
}

func TestValidateForSendDomainResolvesPrivateRejected(t *testing.T) {
	ctx := context.Background()

	// A hostname resolving to a single private address is rejected.
	_, err := ValidateForSend(ctx, "https://internal.example.com/v1", publicResolver("10.0.0.5"))
	var be *BlockedURLError
	if !errors.As(err, &be) {
		t.Fatalf("private-resolving domain error = %v, want *BlockedURLError", err)
	}

	// ANY candidate in the blacklist rejects, even when a public one is present.
	_, err = ValidateForSend(ctx, "https://round.example.com/v1", publicResolver("8.8.8.8", "192.168.0.7"))
	if !errors.As(err, &be) {
		t.Fatalf("mixed public/private domain error = %v, want *BlockedURLError", err)
	}
}

func TestValidateForSendDomainResolvesPublicAllowed(t *testing.T) {
	ctx := context.Background()
	got, err := ValidateForSend(ctx, "https://api.example.com/v1", publicResolver("8.8.8.8", "8.8.4.4"))
	if err != nil {
		t.Fatalf("ValidateForSend public domain error = %v, want nil", err)
	}
	if got.Scheme != "https" || got.Host != "api.example.com" || got.IP != "8.8.8.8" {
		t.Fatalf("got %+v, want scheme=https host=api.example.com ip=8.8.8.8", got)
	}
}

func TestValidateForSendDNSFailure(t *testing.T) {
	ctx := context.Background()

	// Resolver error → classified network failure (connection_failed), never a
	// silent pass.
	_, err := ValidateForSend(ctx, "https://no-such.example.com/x", staticResolver{err: errors.New("nxdomain")})
	var ne *NetworkError
	if !errors.As(err, &ne) {
		t.Fatalf("DNS-failure error = %v, want *NetworkError", err)
	}
	if ne.Kind != KindConnectionFailed {
		t.Fatalf("DNS-failure kind = %q, want %q", ne.Kind, KindConnectionFailed)
	}

	// Empty candidate list is also a failure.
	_, err = ValidateForSend(ctx, "https://empty.example.com/x", staticResolver{})
	if !errors.As(err, &ne) {
		t.Fatalf("empty-resolution error = %v, want *NetworkError", err)
	}
}

func TestAssertNotObviouslyBlocked(t *testing.T) {
	// Domain names are always allowed statically (no DNS).
	for _, urlStr := range []string{
		"https://api.example.com/v1",
		"https://internal.example.com/v1", // not checked here — deferred to ValidateForSend
	} {
		if err := AssertNotObviouslyBlocked(urlStr); err != nil {
			t.Errorf("AssertNotObviouslyBlocked(%q) = %v, want nil", urlStr, err)
		}
	}

	// Literal private IPs and non-canonical spellings are rejected statically.
	for _, urlStr := range []string{
		"https://127.0.0.1/x",
		"https://10.1.2.3/x",
		"https://2130706433/x",
		"https://127.1/x",
		"ftp://8.8.8.8/x",
		"https://[::1]/x",
	} {
		err := AssertNotObviouslyBlocked(urlStr)
		var be *BlockedURLError
		if !errors.As(err, &be) {
			t.Errorf("AssertNotObviouslyBlocked(%q) error = %v, want *BlockedURLError", urlStr, err)
		}
	}
}
