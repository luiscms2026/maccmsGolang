package sites

import (
	"context"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/domains"
)

// TestResolverConsumesRealWhitelist anchors "resolver 消费真实白名单命中": the
// production WhitelistCache adapter (Valkey cache + GORM MySQL source) is wired
// into domains.DomainResolver, which then resolves a real `domain`-table row
// (a mobile WAP binding) to a matched context — and a miss to the configured
// main domain. The whitelist comes from the GORM store, not a synthetic map.
func TestResolverConsumesRealWhitelist(t *testing.T) {
	store := NewStore(newTestDB(t))

	// Seed a real domain row through the service.
	svc := NewDomainService(store, nil)
	if _, err := svc.Create(context.Background(), DomainInput{
		Domain:   Some("M.EXAMPLE.com"), // normalizes to m.example.com
		BindType: Some(bindTypeMobile),
	}); err != nil {
		t.Fatalf("seed domain: %v", err)
	}

	whitelist := NewWhitelistCache(newFakeCache(), store, "")
	mainDomain := NewMainDomainProvider(&fakeSiteURLSource{url: "https://main.example"})
	resolver := domains.NewDomainResolver(whitelist, mainDomain)

	t.Run("whitelist hit", func(t *testing.T) {
		dc, err := resolver.Resolve(context.Background(), "m.example.com:8080")
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if !dc.Matched {
			t.Fatalf("matched = false, want true: %+v", dc)
		}
		if dc.Domain != "m.example.com" {
			t.Fatalf("domain = %q, want m.example.com", dc.Domain)
		}
		if dc.BindType != bindTypeMobile || !dc.IsMobile {
			t.Fatalf("bind_type/is_mobile = %q/%v, want mobile/true", dc.BindType, dc.IsMobile)
		}
	})

	t.Run("miss falls back to main domain", func(t *testing.T) {
		dc, err := resolver.Resolve(context.Background(), "unknown.example")
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if dc.Matched || dc.Domain != "main.example" || dc.BindType != bindTypeSite {
			t.Fatalf("miss = %+v, want main.example fallback", dc)
		}
	})
}

// TestResolverWhitelistInvalidateRefresh anchors the end-to-end invalidate
// contract: after a write bumps the whitelist cache version, the resolver sees
// the updated whitelist instead of a stale cached entry.
func TestResolverWhitelistInvalidateRefresh(t *testing.T) {
	store := NewStore(newTestDB(t))
	whitelist := NewWhitelistCache(newFakeCache(), store, "p:")
	mainDomain := NewMainDomainProvider(&fakeSiteURLSource{url: "https://main.example"})

	svc := NewDomainService(store, whitelist) // the service invalidates this cache on write
	resolver := domains.NewDomainResolver(whitelist, mainDomain)

	// First write + resolve: domain.example is bound and matched.
	created, err := svc.Create(context.Background(), DomainInput{
		Domain:   Some("domain.example"),
		BindType: Some(bindTypeSite),
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	dc, err := resolver.Resolve(context.Background(), "domain.example")
	if err != nil || !dc.Matched {
		t.Fatalf("first resolve = %+v, err=%v, want matched", dc, err)
	}

	// Disable the domain (status=0) — a write that must invalidate the
	// whitelist so the row drops out and the host now falls back to main.
	if _, err := svc.UpdateStatus(context.Background(), created.ID, 0); err != nil {
		t.Fatalf("disable: %v", err)
	}
	dc, err = resolver.Resolve(context.Background(), "domain.example")
	if err != nil {
		t.Fatalf("resolve after disable: %v", err)
	}
	if dc.Matched {
		t.Fatalf("after disable resolve = %+v, want fallback (not matched)", dc)
	}
	if dc.Domain != "main.example" {
		t.Fatalf("fallback domain = %q, want main.example", dc.Domain)
	}
}
