package sites

import (
	"context"
	"errors"
	"testing"
)

func newDomainService(t *testing.T) (*DomainService, *fakeInvalidator) {
	t.Helper()
	svc := NewDomainService(NewStore(newTestDB(t)), nil)
	inv := &fakeInvalidator{}
	svc.invalidate = inv
	return svc, inv
}

// TestDomainCreateTypeTargetNotFound anchors "site/mobile 之外 bind 目标不存在
// → DomainBindTargetNotFound": a type/topic binding whose id does not exist is
// rejected with domain_bind_target_not_found, and no write happens.
func TestDomainCreateTypeTargetNotFound(t *testing.T) {
	svc, inv := newDomainService(t)
	ctx := context.Background()

	_, err := svc.Create(ctx, DomainInput{
		Domain:   Some("type.example"),
		BindType: Some(bindTypeType),
		BindID:   Some(int64(999)),
	})
	if !errors.Is(err, ErrDomainBindTargetNotFound) {
		t.Fatalf("type err = %v, want ErrDomainBindTargetNotFound", err)
	}
	if Code(err) != CodeDomainBindTargetNotFound {
		t.Fatalf("Code = %q, want %q", Code(err), CodeDomainBindTargetNotFound)
	}
	if inv.Calls() != 0 {
		t.Fatalf("invalidate called %d times on failed create, want 0", inv.Calls())
	}
}

func TestDomainCreateTopicTargetNotFound(t *testing.T) {
	svc, _ := newDomainService(t)
	ctx := context.Background()

	_, err := svc.Create(ctx, DomainInput{
		Domain:   Some("topic.example"),
		BindType: Some(bindTypeTopic),
		BindID:   Some(int64(999)),
	})
	if !errors.Is(err, ErrDomainBindTargetNotFound) {
		t.Fatalf("topic err = %v, want ErrDomainBindTargetNotFound", err)
	}
}

// TestDomainCreateSiteTargetNotFound anchors the sibling branch: site/mobile
// bindings with a non-existent bind_id map to site_bind_target_not_found.
func TestDomainCreateSiteTargetNotFound(t *testing.T) {
	svc, _ := newDomainService(t)
	ctx := context.Background()

	_, err := svc.Create(ctx, DomainInput{
		Domain:   Some("site.example"),
		BindType: Some(bindTypeSite),
		BindID:   Some(int64(999)),
	})
	if !errors.Is(err, ErrSiteBindTargetNotFound) {
		t.Fatalf("site err = %v, want ErrSiteBindTargetNotFound", err)
	}
}

// TestDomainCreateDefaultSiteAndWapAlias anchors "bind_type=site/mobile 时
// bind_id 可为 null（默认站点别名/WAP）": both create successfully with a nil
// bind_id, and the resolved domain is the normalized value.
func TestDomainCreateDefaultSiteAndWapAlias(t *testing.T) {
	svc, inv := newDomainService(t)
	ctx := context.Background()

	for _, bt := range []string{bindTypeSite, bindTypeMobile} {
		raw := "EXAMPLE.com."
		if bt == bindTypeMobile {
			raw = "m.EXAMPLE.com." // a distinct host so site and WAP aliases don't collide
		}
		got, err := svc.Create(ctx, DomainInput{
			Domain:   Some(raw),
			BindType: Some(bt),
		})
		if err != nil {
			t.Fatalf("create %s: %v", bt, err)
		}
		want := "example.com"
		if bt == bindTypeMobile {
			want = "m.example.com"
		}
		if got.Domain != want {
			t.Fatalf("domain = %q, want normalized %q", got.Domain, want)
		}
		if got.BindID != nil {
			t.Fatalf("%s bind_id = %v, want nil", bt, got.BindID)
		}
	}
	if inv.Calls() != 2 {
		t.Fatalf("invalidate calls = %d, want 2", inv.Calls())
	}
}

// TestDomainCreateSuccessWithTarget seeds a real type/topic/site and verifies
// a positive binding works, including the concrete-site branch.
func TestDomainCreateSuccessWithTarget(t *testing.T) {
	db := newTestDB(t)
	store := NewStore(db)
	seedType(t, db, 9)
	seedTopic(t, db, 11)

	siteSvc := NewSiteService(store, nil)
	site, err := siteSvc.Create(context.Background(), SiteInput{Name: Some("default")})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	svc := NewDomainService(store, &fakeInvalidator{})
	ctx := context.Background()

	cases := []struct {
		name     string
		domain   string
		bindType string
		bindID   int64
	}{
		{"type", "type.example", bindTypeType, 9},
		{"topic", "topic.example", bindTypeTopic, 11},
		{"site", "site.example", bindTypeSite, site.ID},
		{"mobile", "m.example", bindTypeMobile, site.ID},
	}
	for _, c := range cases {
		got, err := svc.Create(ctx, DomainInput{
			Domain:   Some(c.domain),
			BindType: Some(c.bindType),
			BindID:   Some(c.bindID),
		})
		if err != nil {
			t.Fatalf("create %s: %v", c.name, err)
		}
		if got.BindID == nil || *got.BindID != c.bindID {
			t.Fatalf("%s bind_id = %v, want %d", c.name, got.BindID, c.bindID)
		}
	}
}

// TestDomainCreateInvalidDomain anchors validation_failed for a domain that
// cannot be normalized.
func TestDomainCreateInvalidDomain(t *testing.T) {
	svc, inv := newDomainService(t)
	ctx := context.Background()

	for _, bad := range []string{"", "exa_mple.com", "-example.com", "exa mple.com"} {
		_, err := svc.Create(ctx, DomainInput{
			Domain:   Some(bad),
			BindType: Some(bindTypeSite),
		})
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Create(%q) err = %v, want ErrValidationFailed", bad, err)
		}
	}
	if inv.Calls() != 0 {
		t.Fatalf("invalidate calls = %d on invalid creates, want 0", inv.Calls())
	}
}

// TestDomainServiceInvalidateAfterWrite anchors "写后 invalidate 白名单缓存":
// every successful write path (Create/Update/UpdateStatus/Delete) calls the
// invalidator exactly once, and a failed write does not.
func TestDomainServiceInvalidateAfterWrite(t *testing.T) {
	svc, inv := newDomainService(t)
	ctx := context.Background()

	created, err := svc.Create(ctx, DomainInput{
		Domain:   Some("a.example"),
		BindType: Some(bindTypeSite),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if inv.Calls() != 1 {
		t.Fatalf("after create: calls = %d, want 1", inv.Calls())
	}

	if _, err := svc.Update(ctx, created.ID, DomainInput{Sort: Some(5)}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if inv.Calls() != 2 {
		t.Fatalf("after update: calls = %d, want 2", inv.Calls())
	}

	if _, err := svc.UpdateStatus(ctx, created.ID, 0); err != nil {
		t.Fatalf("update status: %v", err)
	}
	if inv.Calls() != 3 {
		t.Fatalf("after update status: calls = %d, want 3", inv.Calls())
	}

	if err := svc.Delete(ctx, created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if inv.Calls() != 4 {
		t.Fatalf("after delete: calls = %d, want 4", inv.Calls())
	}

	// Delete of a missing row must not invalidate.
	if err := svc.Delete(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing err = %v, want ErrNotFound", err)
	}
	if inv.Calls() != 4 {
		t.Fatalf("after failed delete: calls = %d, want 4 (unchanged)", inv.Calls())
	}
}

// TestDomainUpdateStatusRange anchors the 0/1 enum validation.
func TestDomainUpdateStatusRange(t *testing.T) {
	svc, _ := newDomainService(t)
	ctx := context.Background()

	created, err := svc.Create(ctx, DomainInput{Domain: Some("a.example"), BindType: Some(bindTypeSite)})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	for _, bad := range []int{-1, 2} {
		if _, err := svc.UpdateStatus(ctx, created.ID, bad); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("UpdateStatus(%d) err = %v, want ErrValidationFailed", bad, err)
		}
	}
}

// TestDomainGetNotFound anchors ErrNotFound for a missing row.
func TestDomainGetNotFound(t *testing.T) {
	svc, _ := newDomainService(t)
	if _, err := svc.Get(context.Background(), 42); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get missing err = %v, want ErrNotFound", err)
	}
}
