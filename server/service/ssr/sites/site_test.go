package sites

import (
	"context"
	"errors"
	"testing"
)

func newSiteService(t *testing.T) (*SiteService, *fakeInvalidator) {
	t.Helper()
	svc := NewSiteService(NewStore(newTestDB(t)), nil)
	inv := &fakeInvalidator{}
	svc.invalidate = inv
	return svc, inv
}

func TestSiteCreateAndGet(t *testing.T) {
	svc, _ := newSiteService(t)
	ctx := context.Background()

	created, err := svc.Create(ctx, SiteInput{
		Name:        Some(" 主站 "),
		Keywords:    Some("kw"),
		Description: Some("desc"),
		TemplateDir: Some("default"),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.Name != " 主站 " {
		t.Fatalf("name = %q, want untrimmed 主站 (v11 stores untrimmed)", created.Name)
	}
	if created.Status != 1 || created.Sort != 0 {
		t.Fatalf("defaults status/sort = %d/%d, want 1/0", created.Status, created.Sort)
	}

	got, err := svc.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ID != created.ID || got.Name != " 主站 " {
		t.Fatalf("get = %+v", got)
	}
}

func TestSiteCreateValidation(t *testing.T) {
	svc, _ := newSiteService(t)
	ctx := context.Background()

	cases := []struct {
		name  string
		input SiteInput
	}{
		{"empty name", SiteInput{Name: Some("")}},
		{"whitespace name", SiteInput{Name: Some("   \t")}},
		{"name too long", SiteInput{Name: Some(longRunes(siteNameMax + 1))}},
		{"control char in name", SiteInput{Name: Some("a\x00b")}},
		{"bad template name", SiteInput{Name: Some("ok"), TemplateDir: Some("has space")}},
		{"bad html dir", SiteInput{Name: Some("ok"), HTMLDir: Some("x/y")}},
		{"bad ads dir", SiteInput{Name: Some("ok"), AdsDir: Some("x/y")}},
		{"map dir too long", SiteInput{Name: Some("ok"), MapDir: Some(longRunes(siteDirFieldMax + 1))}},
		{"bad status", SiteInput{Name: Some("ok"), Status: Some(2)}},
		{"bad sort", SiteInput{Name: Some("ok"), Sort: Some(sortMax + 1)}},
	}
	for _, c := range cases {
		if _, err := svc.Create(ctx, c.input); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("%s err = %v, want ErrValidationFailed", c.name, err)
		}
	}
}

func TestSiteUpdateNotFound(t *testing.T) {
	svc, _ := newSiteService(t)
	_, err := svc.Update(context.Background(), 42, SiteInput{Name: Some("x")})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestSiteDeleteInvalidatesAndRemovesBoundDomains(t *testing.T) {
	svc, inv := newSiteService(t)
	store := svc.store
	ctx := context.Background()

	site, err := svc.Create(ctx, SiteInput{Name: Some("s")})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	id := site.ID

	// Bind a PC and WAP domain to the site, then delete the site: both domain
	// rows must go and the whitelist must be invalidated.
	domSvc := NewDomainService(store, nil)
	for _, c := range []struct {
		domain   string
		bindType string
	}{
		{"pc.example", bindTypeSite},
		{"wap.example", bindTypeMobile},
	} {
		if _, err := domSvc.Create(ctx, DomainInput{
			Domain:   Some(c.domain),
			BindType: Some(c.bindType),
			BindID:   Some(id),
		}); err != nil {
			t.Fatalf("create domain %s: %v", c.domain, err)
		}
	}

	if err := svc.Delete(ctx, id); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if inv.Calls() != 1 {
		t.Fatalf("invalidate calls = %d, want 1", inv.Calls())
	}
	domains, err := store.ListEnabledDomains(ctx)
	if err != nil {
		t.Fatalf("list domains: %v", err)
	}
	if len(domains) != 0 {
		t.Fatalf("bound domains not removed: %v", domainNames(domains))
	}
}

func TestSiteDeleteNotFound(t *testing.T) {
	svc, inv := newSiteService(t)
	if err := svc.Delete(context.Background(), 42); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if inv.Calls() != 0 {
		t.Fatalf("invalidate calls = %d on failed delete, want 0", inv.Calls())
	}
}

func longRunes(n int) string {
	b := make([]rune, n)
	for i := range b {
		b[i] = 'a'
	}
	return string(b)
}
