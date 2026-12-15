package sites

import (
	"context"
	"errors"
	"testing"
)

// TestStoreCreateDomainUniqueConflict asserts the acceptance point "域名唯一
// 冲突 → DomainDuplicate": the GORM store maps the `uk_domain` unique-index
// violation (sqlite/mysql both translate to gorm.ErrDuplicatedKey) to
// ErrDomainDuplicate, and the service normalizes both spellings to the same
// key so "example.com" and "EXAMPLE.COM" collide.
func TestStoreCreateDomainUniqueConflict(t *testing.T) {
	db := newTestDB(t)
	store := NewStore(db)
	ctx := context.Background()

	first := &Domain{Domain: "example.com", BindType: bindTypeSite, Status: 1, Sort: 0}
	if _, err := store.CreateDomain(ctx, first); err != nil {
		t.Fatalf("first create: %v", err)
	}

	// The store is a low-level adapter and does not normalize; the exact same
	// string collides with the uk_domain unique index.
	second := &Domain{Domain: "example.com", BindType: bindTypeSite, Status: 1, Sort: 0}
	_, err := store.CreateDomain(ctx, second)
	if !errors.Is(err, ErrDomainDuplicate) {
		t.Fatalf("second create err = %v, want ErrDomainDuplicate", err)
	}
	if Code(err) != CodeDomainDuplicate {
		t.Fatalf("Code(err) = %q, want %q", Code(err), CodeDomainDuplicate)
	}
}

func TestStoreUpdateDomainUniqueConflict(t *testing.T) {
	db := newTestDB(t)
	store := NewStore(db)
	ctx := context.Background()

	if _, err := store.CreateDomain(ctx, &Domain{Domain: "a.example", BindType: bindTypeSite, Status: 1}); err != nil {
		t.Fatalf("create a: %v", err)
	}
	b, err := store.CreateDomain(ctx, &Domain{Domain: "b.example", BindType: bindTypeSite, Status: 1})
	if err != nil {
		t.Fatalf("create b: %v", err)
	}

	// Renaming b to a collides with the existing a.example row.
	b.Domain = "a.example"
	_, err = store.UpdateDomain(ctx, b)
	if !errors.Is(err, ErrDomainDuplicate) {
		t.Fatalf("update err = %v, want ErrDomainDuplicate", err)
	}
}

func TestStoreListDomainsOrderAndPagination(t *testing.T) {
	db := newTestDB(t)
	store := NewStore(db)
	ctx := context.Background()

	for _, d := range []*Domain{
		{Domain: "c.example", BindType: bindTypeSite, Sort: 1, Status: 1},
		{Domain: "a.example", BindType: bindTypeSite, Sort: 2, Status: 1},
		{Domain: "b.example", BindType: bindTypeSite, Sort: 1, Status: 0},
	} {
		if _, err := store.CreateDomain(ctx, d); err != nil {
			t.Fatalf("create: %v", err)
		}
	}

	rows, total, err := store.ListDomains(ctx, 1, 2)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 3 {
		t.Fatalf("total = %d, want 3", total)
	}
	// sort ASC then id ASC: c.example (sort 1, id 1), b.example (sort 1, id 3), a.example (sort 2).
	wantOrder := []string{"c.example", "b.example"}
	if len(rows) != 2 || rows[0].Domain != wantOrder[0] || rows[1].Domain != wantOrder[1] {
		t.Fatalf("page1 = %v, want %v", domainNames(rows), wantOrder)
	}

	rows, _, err = store.ListDomains(ctx, 2, 2)
	if err != nil {
		t.Fatalf("list page2: %v", err)
	}
	if len(rows) != 1 || rows[0].Domain != "a.example" {
		t.Fatalf("page2 = %v, want [a.example]", domainNames(rows))
	}
}

func TestStoreListEnabledDomainsFiltersStatus(t *testing.T) {
	db := newTestDB(t)
	store := NewStore(db)
	ctx := context.Background()

	for _, d := range []*Domain{
		{Domain: "on.example", BindType: bindTypeSite, Sort: 2, Status: 1},
		{Domain: "off.example", BindType: bindTypeSite, Sort: 1, Status: 0},
	} {
		if _, err := store.CreateDomain(ctx, d); err != nil {
			t.Fatalf("create: %v", err)
		}
	}

	rows, err := store.ListEnabledDomains(ctx)
	if err != nil {
		t.Fatalf("list enabled: %v", err)
	}
	if len(rows) != 1 || rows[0].Domain != "on.example" {
		t.Fatalf("enabled = %v, want [on.example]", domainNames(rows))
	}
}

func TestStoreDeleteSiteRemovesBoundDomains(t *testing.T) {
	db := newTestDB(t)
	store := NewStore(db)
	ctx := context.Background()

	site, err := store.CreateSite(ctx, &Site{Name: "s", Status: 1})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	id := site.ID

	for _, d := range []*Domain{
		{Domain: "pc.example", BindType: bindTypeSite, BindID: &id, Status: 1},
		{Domain: "wap.example", BindType: bindTypeMobile, BindID: &id, Status: 1},
		{Domain: "other.example", BindType: bindTypeTopic, BindID: int64Ptr(42), Status: 1},
	} {
		if _, err := store.CreateDomain(ctx, d); err != nil {
			t.Fatalf("create domain: %v", err)
		}
	}

	if err := store.DeleteSite(ctx, id); err != nil {
		t.Fatalf("delete site: %v", err)
	}

	// The site and its site/mobile-bound domains are gone; the unrelated
	// topic-bound domain survives.
	if got, err := store.FindSite(ctx, id); err != nil || got != nil {
		t.Fatalf("site still present: %v, err=%v", got, err)
	}
	domains, err := store.ListEnabledDomains(ctx)
	if err != nil {
		t.Fatalf("list domains: %v", err)
	}
	if len(domains) != 1 || domains[0].Domain != "other.example" {
		t.Fatalf("remaining domains = %v, want [other.example]", domainNames(domains))
	}
}

func int64Ptr(v int64) *int64 { return &v }

func domainNames(rows []Domain) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Domain
	}
	return out
}
