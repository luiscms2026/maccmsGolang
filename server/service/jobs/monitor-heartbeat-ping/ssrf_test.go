package heartbeatping

import (
	"context"
	"errors"
	"testing"
)

func publicResolver() *fakeResolver {
	return &fakeResolver{ips: map[string][]string{
		"public.example.test":   {"93.184.216.34"},
		"multi.example.test":    {"93.184.216.34", "203.0.113.10"},
		"internal.example.test": {"10.1.2.3"},
		"mixed.example.test":    {"93.184.216.34", "10.1.2.3"}, // any private candidate blocks
	}}
}

// TestValidateSSRFBlockedLiterals pins the literal-IP blacklist: loopback,
// private, link-local/metadata and non-canonical spellings are blocked without
// any DNS.
func TestValidateSSRFBlockedLiterals(t *testing.T) {
	ctx := context.Background()
	r := publicResolver()
	cases := []string{
		"http://127.0.0.1:8080/x",
		"http://127.0.0.1/x",
		"http://10.0.0.1/x",
		"http://169.254.169.254/",
		"http://192.168.1.1/",
		"http://172.16.0.5/",
		"http://[::1]/",
		"http://2130706433/x", // non-canonical decimal 127.0.0.1
		"http://0x7f.1/x",     // non-canonical hex segment
		"http://127.1/x",      // fewer-than-4 dotted form
	}
	for _, u := range cases {
		if err := validateSSRF(ctx, r, u, false); !errors.Is(err, errBlockedURL) {
			t.Errorf("validateSSRF(%q) = %v, want errBlockedURL", u, err)
		}
	}
}

// TestValidateSSRFRejectsNonHTTP pins the scheme whitelist.
func TestValidateSSRFRejectsNonHTTP(t *testing.T) {
	ctx := context.Background()
	for _, u := range []string{"ftp://hc-ping.com/abc", "file:///etc/passwd", "not-a-url"} {
		if err := validateSSRF(ctx, publicResolver(), u, false); !errors.Is(err, errBlockedURL) {
			t.Errorf("validateSSRF(%q) = %v, want errBlockedURL", u, err)
		}
	}
}

// TestValidateSSRFDomainResolution pins the DNS branch: a domain resolving to a
// private IP (or to a mix that includes a private candidate) is blocked; a
// public domain passes; a DNS failure is errUnresolved (not blocked).
func TestValidateSSRFDomainResolution(t *testing.T) {
	ctx := context.Background()
	r := publicResolver()

	if err := validateSSRF(ctx, r, "http://public.example.test/ping", false); err != nil {
		t.Errorf("public domain = %v, want nil", err)
	}
	if err := validateSSRF(ctx, r, "http://internal.example.test/ping", false); !errors.Is(err, errBlockedURL) {
		t.Errorf("internal domain = %v, want errBlockedURL", err)
	}
	if err := validateSSRF(ctx, r, "http://mixed.example.test/ping", false); !errors.Is(err, errBlockedURL) {
		t.Errorf("mixed domain = %v, want errBlockedURL (any private candidate blocks)", err)
	}
	if err := validateSSRF(ctx, r, "http://unknown.example.test/ping", false); !errors.Is(err, errUnresolved) {
		t.Errorf("unknown domain = %v, want errUnresolved", err)
	}
}

// TestValidateSSRFAllowPrivate pins webhook_allow_private: the IP blacklist is
// skipped (private/loopback literals pass), but the scheme/parse checks remain.
func TestValidateSSRFAllowPrivate(t *testing.T) {
	ctx := context.Background()
	if err := validateSSRF(ctx, publicResolver(), "http://127.0.0.1:8080/ping", true); err != nil {
		t.Errorf("allowPrivate loopback = %v, want nil", err)
	}
	if err := validateSSRF(ctx, publicResolver(), "ftp://x/", true); !errors.Is(err, errBlockedURL) {
		t.Errorf("allowPrivate ftp = %v, want errBlockedURL (scheme still checked)", err)
	}
}
