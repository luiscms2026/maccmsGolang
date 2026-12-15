package domains

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
)

func int64ptr(v int64) *int64 { return &v }

func whitelistFixture() map[string]seo.DomainRow {
	return map[string]seo.DomainRow{
		"main.example":   {Domain: "main.example", BindType: seo.BindTypeSite},
		"m.example.com":  {Domain: "m.example.com", BindType: seo.BindTypeMobile, BindID: int64ptr(1)},
		"type.example":   {Domain: "type.example", BindType: seo.BindTypeType, BindID: int64ptr(9)},
		"topic.example":  {Domain: "topic.example", BindType: seo.BindTypeTopic, BindID: int64ptr(7)},
		"site2.example":  {Domain: "site2.example", BindType: seo.BindTypeSite, BindID: int64ptr(2)},
		"m2.example.com": {Domain: "m2.example.com", BindType: seo.BindTypeMobile, BindID: int64ptr(2)},
	}
}

func TestSelectWhitelistHit(t *testing.T) {
	wl := whitelistFixture()

	t.Run("main site hit", func(t *testing.T) {
		dc := Select(wl, "fallback.example", "main.example")
		if !dc.Matched || dc.Domain != "main.example" || dc.BindType != seo.BindTypeSite || dc.IsMobile {
			t.Fatalf("main site hit = %+v", dc)
		}
		if dc.BindID != nil || dc.SiteID != nil {
			t.Fatalf("default site alias must have nil bind_id/site_id, got %v/%v", dc.BindID, dc.SiteID)
		}
	})

	t.Run("mobile hit", func(t *testing.T) {
		dc := Select(wl, "fallback.example", "m.example.com")
		if !dc.Matched || dc.BindType != seo.BindTypeMobile || !dc.IsMobile {
			t.Fatalf("mobile hit = %+v", dc)
		}
		if dc.SiteID == nil || *dc.SiteID != 1 {
			t.Fatalf("mobile site_id = %v, want 1", dc.SiteID)
		}
	})

	t.Run("site binding with bind_id", func(t *testing.T) {
		dc := Select(wl, "fallback.example", "site2.example")
		if dc.BindType != seo.BindTypeSite || dc.SiteID == nil || *dc.SiteID != 2 {
			t.Fatalf("site2 = %+v", dc)
		}
	})

	t.Run("type binding has nil site_id", func(t *testing.T) {
		dc := Select(wl, "fallback.example", "type.example")
		if dc.BindType != seo.BindTypeType || dc.IsMobile {
			t.Fatalf("type binding = %+v", dc)
		}
		if dc.SiteID != nil {
			t.Fatalf("type binding must not leak bind_id into site_id, got %v", dc.SiteID)
		}
		if dc.BindID == nil || *dc.BindID != 9 {
			t.Fatalf("type bind_id = %v, want 9", dc.BindID)
		}
	})

	t.Run("topic binding has nil site_id", func(t *testing.T) {
		dc := Select(wl, "fallback.example", "topic.example")
		if dc.SiteID != nil || dc.IsMobile || dc.BindType != seo.BindTypeTopic {
			t.Fatalf("topic binding = %+v", dc)
		}
	})
}

// TestSelectDefaultWapAlias covers 05-ssr.md A1's "bind_type=site/mobile 时
// bind_id 可为 null（默认站点别名/WAP）" for the mobile binding: a mobile row
// with bind_id=null is the default site's WAP alias. It resolves as mobile
// (is_mobile=true, matched=true) but carries no site_id — downstream therefore
// reads the global default-site config, not a concrete site row. This is the
// only bind-id shape not exercised by TestSelectWhitelistHit (which covers
// default site alias, concrete site, concrete-site WAP, type and topic).
func TestSelectDefaultWapAlias(t *testing.T) {
	wl := map[string]seo.DomainRow{
		"main.example":  {Domain: "main.example", BindType: seo.BindTypeSite},
		"m.example.com": {Domain: "m.example.com", BindType: seo.BindTypeMobile, BindID: nil},
	}

	dc := Select(wl, "main.example", "m.example.com")
	if !dc.Matched || dc.BindType != seo.BindTypeMobile || !dc.IsMobile {
		t.Fatalf("default WAP alias = %+v, want matched mobile", dc)
	}
	if dc.BindID != nil || dc.SiteID != nil {
		t.Fatalf("default WAP alias must carry nil bind_id/site_id, got %v/%v", dc.BindID, dc.SiteID)
	}
	if dc.Domain != "m.example.com" {
		t.Fatalf("default WAP domain = %q, want m.example.com", dc.Domain)
	}

	// The default WAP is still a mobile selection, never conflated with the
	// main (site) domain: the same whitelist's site row stays non-mobile.
	main := Select(wl, "main.example", "main.example")
	if main.IsMobile || main.BindType != seo.BindTypeSite || !main.Matched {
		t.Fatalf("main domain = %+v, want non-mobile site", main)
	}
}

func TestSelectFallback(t *testing.T) {
	wl := whitelistFixture()

	// A miss falls back to the main domain with bind_type=site, nil ids.
	dc := Select(wl, "main.example", "unknown.example")
	if dc.Matched || dc.Domain != "main.example" || dc.BindType != seo.BindTypeSite || dc.IsMobile {
		t.Fatalf("miss fallback = %+v", dc)
	}
	if dc.BindID != nil || dc.SiteID != nil {
		t.Fatalf("fallback ids = %v/%v, want nil", dc.BindID, dc.SiteID)
	}

	// An illegal (empty) normalized host skips the whitelist entirely.
	dc = Select(wl, "main.example", "")
	if dc.Matched || dc.Domain != "main.example" || dc.BindType != seo.BindTypeSite {
		t.Fatalf("illegal-host fallback = %+v", dc)
	}

	// Empty whitelist falls back too.
	dc = Select(nil, "main.example", "main.example")
	if dc.Matched || dc.Domain != "main.example" {
		t.Fatalf("empty-whitelist fallback = %+v", dc)
	}

	// Unset main domain -> empty Domain, still bind_type=site, matched=false.
	dc = Select(nil, "", "main.example")
	if dc.Matched || dc.Domain != "" || dc.BindType != seo.BindTypeSite {
		t.Fatalf("unset-main fallback = %+v", dc)
	}
}

// TestSelectDomainIsWhitelistKeyNotRawHost asserts the anti-poisoning rule:
// the returned Domain is the normalized whitelist key, never a value that
// could be influenced by the request. The raw Host is not even a parameter to
// Select; the key comes from the whitelist map.
func TestSelectDomainIsWhitelistKeyNotRawHost(t *testing.T) {
	// A (misbehaving) cached row whose Domain column disagrees with its key:
	// the key must win, mirroring v11's cache-hit branch forcing domain = key.
	wl := map[string]seo.DomainRow{
		"good.example": {Domain: "EVIL.example", BindType: seo.BindTypeSite},
	}
	dc := Select(wl, "fallback.example", "good.example")
	if dc.Domain != "good.example" {
		t.Fatalf("domain = %q, want the whitelist key good.example (not the row value)", dc.Domain)
	}
}

// TestSelectSafeDefault mirrors WHITELIST_ROW_SAFE_DEFAULTS: a cached row
// missing bind_type resolves as site (the conservative value), never mobile.
func TestSelectSafeDefault(t *testing.T) {
	wl := map[string]seo.DomainRow{
		"main.example": {Domain: "main.example", BindType: ""},
	}
	dc := Select(wl, "fallback.example", "main.example")
	if dc.BindType != seo.BindTypeSite || dc.IsMobile || !dc.Matched {
		t.Fatalf("missing bind_type should default to site, got %+v", dc)
	}
}

func TestMainDomain(t *testing.T) {
	tests := []struct {
		name    string
		siteURL string
		want    string
		ok      bool
	}{
		{name: "https host", siteURL: "https://example.com", want: "example.com", ok: true},
		{name: "http host uppercase", siteURL: "http://EXAMPLE.COM", want: "example.com", ok: true},
		{name: "host with port", siteURL: "https://example.com:8080", want: "example.com", ok: true},
		{name: "trailing slash", siteURL: "https://example.com/", want: "example.com", ok: true},
		{name: "idn host", siteURL: "https://münchen.de", want: "xn--mnchen-3ya.de", ok: true},
		{name: "empty url", siteURL: "", ok: false},
		{name: "no scheme", siteURL: "example.com", ok: false},
		{name: "malformed url", siteURL: "https://", ok: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := MainDomain(tt.siteURL)
			if ok != tt.ok {
				t.Fatalf("MainDomain(%q) ok = %v, want %v (got %q)", tt.siteURL, ok, tt.ok, got)
			}
			if ok && got != tt.want {
				t.Fatalf("MainDomain(%q) = %q, want %q", tt.siteURL, got, tt.want)
			}
		})
	}
}

// --- DomainResolver wiring ---

type fakeWhitelist struct {
	rows  map[string]seo.DomainRow
	err   error
	calls int
}

func (f *fakeWhitelist) Whitelist(context.Context) (map[string]seo.DomainRow, error) {
	f.calls++
	return f.rows, f.err
}

type fakeMainDomain struct {
	domain string
	err    error
}

func (f *fakeMainDomain) MainDomain(context.Context) (string, error) {
	return f.domain, f.err
}

func TestDomainResolverResolve(t *testing.T) {
	wl := &fakeWhitelist{rows: whitelistFixture()}
	md := &fakeMainDomain{domain: "main.example"}
	r := NewDomainResolver(wl, md)
	ctx := context.Background()

	t.Run("whitelist hit", func(t *testing.T) {
		dc, err := r.Resolve(ctx, "M.EXAMPLE.com:8080")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !dc.Matched || dc.BindType != seo.BindTypeMobile || !dc.IsMobile {
			t.Fatalf("resolved = %+v", dc)
		}
		if dc.Domain != "m.example.com" {
			t.Fatalf("domain = %q, want m.example.com", dc.Domain)
		}
	})

	t.Run("miss falls back to main domain", func(t *testing.T) {
		dc, err := r.Resolve(ctx, "unknown.example")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if dc.Matched || dc.Domain != "main.example" || dc.BindType != seo.BindTypeSite {
			t.Fatalf("resolved = %+v", dc)
		}
	})

	t.Run("illegal host does not load whitelist", func(t *testing.T) {
		wl.calls = 0
		dc, err := r.Resolve(ctx, "bad_host!")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if dc.Matched {
			t.Fatalf("illegal host must not match: %+v", dc)
		}
		if wl.calls != 0 {
			t.Fatalf("whitelist loaded %d times for illegal host, want 0", wl.calls)
		}
	})

	t.Run("whitelist error degrades to fallback", func(t *testing.T) {
		flaky := &fakeWhitelist{err: errors.New("valkey down")}
		r2 := NewDomainResolver(flaky, md)
		dc, err := r2.Resolve(ctx, "m.example.com")
		if err != nil {
			t.Fatalf("whitelist failure must not hard-error, got %v", err)
		}
		if dc.Matched || dc.Domain != "main.example" {
			t.Fatalf("degraded resolve = %+v, want main-domain fallback", dc)
		}
	})

	t.Run("main domain error is returned", func(t *testing.T) {
		failing := &fakeMainDomain{err: errors.New("config unavailable")}
		r3 := NewDomainResolver(&fakeWhitelist{}, failing)
		_, err := r3.Resolve(ctx, "unknown.example")
		if err == nil {
			t.Fatalf("expected main-domain error to be surfaced")
		}
	})

	t.Run("nil providers degrade safely", func(t *testing.T) {
		// Documented contract: a nil provider is an always-empty whitelist or
		// always-unset main domain. Must not panic.
		rn := NewDomainResolver(nil, nil)
		dc, err := rn.Resolve(ctx, "m.example.com")
		if err != nil {
			t.Fatalf("nil providers error: %v", err)
		}
		if dc.Matched || dc.Domain != "" || dc.BindType != seo.BindTypeSite {
			t.Fatalf("nil providers resolved = %+v, want empty main-domain fallback", dc)
		}

		// A nil whitelist still resolves a miss against the configured main domain.
		rn = NewDomainResolver(nil, md)
		dc, err = rn.Resolve(ctx, "m.example.com")
		if err != nil || dc.Matched || dc.Domain != "main.example" {
			t.Fatalf("nil whitelist resolved = %+v, err=%v", dc, err)
		}

		// A whitelist hit does not need the main-domain provider.
		rn = NewDomainResolver(wl, nil)
		dc, err = rn.Resolve(ctx, "m.example.com")
		if err != nil || !dc.Matched || dc.Domain != "m.example.com" {
			t.Fatalf("nil main domain hit resolved = %+v, err=%v", dc, err)
		}
	})
}
