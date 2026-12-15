package sites

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/domains"
)

// TestD05 is the domain acceptance entry for the D05 site/domain CRUD +
// whitelist slice (docs/AGENTS.md requires a TestDxx entry; run with
// -run '^TestD05$'). It aggregates the card's four acceptance assertions:
// unique conflict, bind-target existence, write invalidation, and the real
// GORM whitelist consumed by DomainResolver.
func TestD05(t *testing.T) {
	ctx := context.Background()

	t.Run("A1/unique_conflict_is_domain_duplicate", func(t *testing.T) {
		db := newTestDB(t)
		inv := &fakeInvalidator{}
		svc := NewDomainService(NewStore(db), inv)

		first, err := svc.Create(ctx, DomainInput{
			Domain:   Some("EXAMPLE.com."),
			BindType: Some(bindTypeSite),
		})
		if err != nil {
			t.Fatalf("first create: %v", err)
		}
		if first.Domain != "example.com" {
			t.Fatalf("normalized domain = %q, want example.com", first.Domain)
		}
		if inv.Calls() != 1 {
			t.Fatalf("invalidate calls after first create = %d, want 1", inv.Calls())
		}

		_, err = svc.Create(ctx, DomainInput{
			Domain:   Some("example.com"),
			BindType: Some(bindTypeMobile),
		})
		if !errors.Is(err, ErrDomainDuplicate) {
			t.Fatalf("duplicate create err = %v, want ErrDomainDuplicate", err)
		}
		if Code(err) != CodeDomainDuplicate {
			t.Fatalf("duplicate code = %q, want %q", Code(err), CodeDomainDuplicate)
		}
		if inv.Calls() != 1 {
			t.Fatalf("failed duplicate create invalidated cache: calls=%d, want 1", inv.Calls())
		}
	})

	t.Run("A1/non_site_bind_target_missing_is_domain_bind_target_not_found", func(t *testing.T) {
		svc, inv := newDomainService(t)

		for _, c := range []struct {
			name     string
			bindType string
			bindID   int64
		}{
			{"type", bindTypeType, 999},
			{"topic", bindTypeTopic, 999},
		} {
			_, err := svc.Create(ctx, DomainInput{
				Domain:   Some(c.name + ".example"),
				BindType: Some(c.bindType),
				BindID:   Some(c.bindID),
			})
			if !errors.Is(err, ErrDomainBindTargetNotFound) {
				t.Fatalf("%s missing target err = %v, want ErrDomainBindTargetNotFound", c.name, err)
			}
			if got := Code(err); got != CodeDomainBindTargetNotFound {
				t.Fatalf("%s missing target code = %q, want %q", c.name, got, CodeDomainBindTargetNotFound)
			}
		}

		// Sibling branch: site/mobile target missing uses its own machine code.
		_, err := svc.Create(ctx, DomainInput{
			Domain:   Some("site.example"),
			BindType: Some(bindTypeSite),
			BindID:   Some(int64(999)),
		})
		if !errors.Is(err, ErrSiteBindTargetNotFound) || Code(err) != CodeSiteBindTargetNotFound {
			t.Fatalf("site missing target err = %v code=%q, want ErrSiteBindTargetNotFound", err, Code(err))
		}
		if inv.Calls() != 0 {
			t.Fatalf("failed creates invalidated cache %d times, want 0", inv.Calls())
		}
	})

	t.Run("A1/write_invalidates_whitelist_and_resolver_sees_real_rows", func(t *testing.T) {
		db := newTestDB(t)
		store := NewStore(db)
		cache := newFakeCache()
		whitelist := NewWhitelistCache(cache, store, "p:")
		mainDomain := NewMainDomainProvider(&fakeSiteURLSource{url: "https://main.example"})
		resolver := domains.NewDomainResolver(whitelist, mainDomain)
		svc := NewDomainService(store, whitelist)

		created, err := svc.Create(ctx, DomainInput{
			Domain:   Some("hit.example"),
			BindType: Some(bindTypeSite),
		})
		if err != nil {
			t.Fatalf("create domain: %v", err)
		}
		dc, err := resolver.Resolve(ctx, "hit.example")
		if err != nil || !dc.Matched || dc.Domain != "hit.example" {
			t.Fatalf("resolve after create = (%+v, %v), want matched hit.example", dc, err)
		}

		// UpdateStatus is a whitelist write: cache version must bump so the
		// resolver does not keep serving the pre-disable map.
		if _, err := svc.UpdateStatus(ctx, created.ID, 0); err != nil {
			t.Fatalf("disable domain: %v", err)
		}
		dc, err = resolver.Resolve(ctx, "hit.example")
		if err != nil {
			t.Fatalf("resolve after disable: %v", err)
		}
		if dc.Matched || dc.Domain != "main.example" || dc.BindType != bindTypeSite {
			t.Fatalf("resolve after disable = %+v, want fallback to main.example", dc)
		}
	})

	t.Run("A2/site_crud_delete_removes_bound_domains_and_invalidates", func(t *testing.T) {
		svc, inv := newSiteService(t)
		store := svc.store

		site, err := svc.Create(ctx, SiteInput{Name: Some("主站")})
		if err != nil {
			t.Fatalf("create site: %v", err)
		}
		updated, err := svc.Update(ctx, site.ID, SiteInput{Keywords: Some("kw")})
		if err != nil || updated.Keywords != "kw" {
			t.Fatalf("update site = (%+v, %v), want keywords kw", updated, err)
		}
		if _, err := svc.UpdateStatus(ctx, site.ID, 0); err != nil {
			t.Fatalf("update site status: %v", err)
		}

		domSvc := NewDomainService(store, nil)
		for _, d := range []struct {
			domain   string
			bindType string
		}{
			{"pc.example", bindTypeSite},
			{"wap.example", bindTypeMobile},
		} {
			if _, err := domSvc.Create(ctx, DomainInput{
				Domain:   Some(d.domain),
				BindType: Some(d.bindType),
				BindID:   Some(site.ID),
			}); err != nil {
				t.Fatalf("bind %s: %v", d.domain, err)
			}
		}

		if err := svc.Delete(ctx, site.ID); err != nil {
			t.Fatalf("delete site: %v", err)
		}
		if inv.Calls() != 1 {
			t.Fatalf("site delete invalidate calls = %d, want 1", inv.Calls())
		}
		rows, err := store.ListEnabledDomains(ctx)
		if err != nil {
			t.Fatalf("list enabled domains: %v", err)
		}
		if len(rows) != 0 {
			t.Fatalf("bound domains survived site delete: %v", domainNames(rows))
		}
	})
}
