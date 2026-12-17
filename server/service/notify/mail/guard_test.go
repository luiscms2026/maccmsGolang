package mail

import (
	"context"
	"errors"
	"net/netip"
	"testing"
)

// testGuard builds a MailHostGuard with a fixed resolver map.
func testGuard(m map[string][]string) *MailHostGuard {
	return NewMailHostGuard(fakeResolver{m: m})
}

func TestAssertAllowedBlocks(t *testing.T) {
	g := testGuard(map[string][]string{"evil.example.com": {"10.0.0.5"}})
	for _, host := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "192.168.1.1", "::1", "evil.example.com"} {
		if err := g.AssertAllowed(context.Background(), host); !errors.Is(err, ErrMailHostBlocked) {
			t.Errorf("AssertAllowed(%q) err = %v, want mail_host_blocked", host, err)
		}
	}
}

func TestAssertAllowedAllows(t *testing.T) {
	g := testGuard(map[string][]string{"smtp.example.com": {"1.2.3.4"}})
	for _, host := range []string{"1.2.3.4", "203.0.113.5", "smtp.example.com", ""} {
		if err := g.AssertAllowed(context.Background(), host); err != nil {
			t.Errorf("AssertAllowed(%q) err = %v, want nil", host, err)
		}
	}
}

func TestAssertAllowedDNSFailureNotBlocked(t *testing.T) {
	// A domain that does not resolve is not an SSRF verdict on the config-save
	// path (left to the real connection failure).
	g := testGuard(nil)
	if err := g.AssertAllowed(context.Background(), "does-not-resolve.example.com"); err != nil {
		t.Fatalf("AssertAllowed(dns-fail) err = %v, want nil", err)
	}
}

func TestAssertAllowedForSendReturnsPinnedIP(t *testing.T) {
	g := testGuard(map[string][]string{"smtp.example.com": {"5.6.7.8"}})
	if ip, err := g.AssertAllowedForSend(context.Background(), "1.2.3.4"); err != nil || ip != "1.2.3.4" {
		t.Fatalf("literal ip = %q err=%v, want 1.2.3.4/nil", ip, err)
	}
	if ip, err := g.AssertAllowedForSend(context.Background(), "smtp.example.com"); err != nil || ip != "5.6.7.8" {
		t.Fatalf("domain ip = %q err=%v, want 5.6.7.8/nil", ip, err)
	}
}

func TestAssertAllowedForSendBlocked(t *testing.T) {
	g := testGuard(nil)
	if _, err := g.AssertAllowedForSend(context.Background(), "127.0.0.1"); !errors.Is(err, ErrHostBlocked) {
		t.Fatalf("blocked err = %v, want ErrHostBlocked", err)
	}
}

func TestAssertAllowedForSendDNSFailure(t *testing.T) {
	g := testGuard(nil)
	if _, err := g.AssertAllowedForSend(context.Background(), "does-not-resolve.example.com"); !errors.Is(err, ErrConnectionFailed) {
		t.Fatalf("dns-fail err = %v, want ErrConnectionFailed", err)
	}
}

func TestAssertAllowedForSendEmpty(t *testing.T) {
	g := testGuard(nil)
	if ip, err := g.AssertAllowedForSend(context.Background(), ""); err != nil || ip != "" {
		t.Fatalf("empty ip = %q err=%v, want \"\"/nil", ip, err)
	}
}

// --- SsrfGuard tables ---

func TestIsNonCanonicalIPLiteral(t *testing.T) {
	for _, host := range []string{"2130706433", "0x7f000001", "0177.0.0.1", "127.1", "10.0"} {
		if !IsNonCanonicalIPLiteral(host) {
			t.Errorf("IsNonCanonicalIPLiteral(%q) = false, want true", host)
		}
	}
	for _, host := range []string{"example.com", "1.2.3.4", "127.0.0.1"} {
		if IsNonCanonicalIPLiteral(host) {
			t.Errorf("IsNonCanonicalIPLiteral(%q) = true, want false", host)
		}
	}
}

func TestIsBlockedIPV4MappedAndNAT64(t *testing.T) {
	// IPv4-mapped IPv6 of 10.0.0.1 and NAT64 of 10.0.0.1 must be unwrapped and
	// judged by the embedded IPv4.
	cases := []struct {
		addr string
		want bool
	}{
		{"::ffff:10.0.0.1", true},
		{"64:ff9b::10.0.0.1", true},
		{"::ffff:1.2.3.4", false},
		{"2001:db8::1", false},
	}
	for _, c := range cases {
		addr, err := netip.ParseAddr(c.addr)
		if err != nil {
			t.Fatalf("parse %q: %v", c.addr, err)
		}
		if got := IsBlockedIP(addr); got != c.want {
			t.Errorf("IsBlockedIP(%s) = %v, want %v", c.addr, got, c.want)
		}
	}
}
