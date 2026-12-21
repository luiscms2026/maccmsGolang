package roles

import (
	"context"
	"testing"
	"time"
)

func roleFixedNow() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC) }

// recordingInvalidator records invalidation calls.
type recordingInvalidator struct {
	bumps    []string
	contents int
	syncs    int
}

func (r *recordingInvalidator) BumpDomain(_ context.Context, domain string) error {
	r.bumps = append(r.bumps, domain)
	return nil
}

func (r *recordingInvalidator) InvalidateContent(_ context.Context, domain string, id int32, categoryID *int32) error {
	r.contents++
	return nil
}

func (r *recordingInvalidator) SyncMeili(_ context.Context, mid int, ids []int32) {
	r.syncs++
}

func TestCreateWithI18nAndInvalidation(t *testing.T) {
	store := NewMemoryStore()
	rec := &recordingInvalidator{}
	m := NewManager(New(nil, nil), store, WithNow(roleFixedNow), WithInvalidator(rec))

	a, err := m.Create(context.Background(), RoleInput{
		VodID: ID{State: StateSet, Value: 7},
		Name:  Some("角色名"),
		I18n: map[string]*I18nInput{
			"en": {Name: "Role Name", Remarks: "note", Content: "body"},
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if a.ID == 0 {
		t.Fatalf("Create id = 0")
	}

	// Detail returns the i18n.
	d, err := m.Detail(context.Background(), a.ID)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if d.I18n["en"].Name != "Role Name" || d.I18n["en"].Content != "body" {
		t.Fatalf("i18n = %+v", d.I18n)
	}

	// Invalidation fired: bumpDomain('role') + mid=9 Meili sync + invalidateContent.
	if len(rec.bumps) != 1 || rec.bumps[0] != CacheDomain {
		t.Fatalf("bumps = %v, want [role]", rec.bumps)
	}
	if rec.syncs != 1 {
		t.Fatalf("syncs = %d, want 1", rec.syncs)
	}
	if rec.contents != 1 {
		t.Fatalf("contents = %d, want 1", rec.contents)
	}
}

func TestI18nNullDeletesLangAndAbsentKeeps(t *testing.T) {
	store := NewMemoryStore()
	m := NewManager(New(nil, nil), store, WithNow(roleFixedNow))

	a, err := m.Create(context.Background(), RoleInput{
		VodID: ID{State: StateSet, Value: 7},
		Name:  Some("x"),
		I18n: map[string]*I18nInput{
			"en": {Name: "EN"},
			"ja": {Name: "JA"},
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Update: ja deleted (null), en kept (absent), fr added.
	if _, err := m.Update(context.Background(), a.ID, RoleInput{
		Name: Some("x"),
		I18n: map[string]*I18nInput{
			"ja": nil,
			"fr": {Name: "FR"},
		},
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	d, _ := m.Detail(context.Background(), a.ID)
	if _, ok := d.I18n["en"]; !ok {
		t.Fatalf("i18n en missing, want kept: %v", d.I18n)
	}
	if _, ok := d.I18n["ja"]; ok {
		t.Fatalf("i18n ja still present, want deleted: %v", d.I18n)
	}
	if d.I18n["fr"].Name != "FR" {
		t.Fatalf("i18n fr = %+v, want FR", d.I18n["fr"])
	}
}

func TestUpdateAbsentI18nKeeps(t *testing.T) {
	store := NewMemoryStore()
	m := NewManager(New(nil, nil), store, WithNow(roleFixedNow))

	a, _ := m.Create(context.Background(), RoleInput{
		VodID: ID{State: StateSet, Value: 7},
		Name:  Some("x"),
		I18n:  map[string]*I18nInput{"en": {Name: "EN"}},
	})
	// Update with no i18n key → en kept.
	if _, err := m.Update(context.Background(), a.ID, RoleInput{Name: Some("y")}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	d, _ := m.Detail(context.Background(), a.ID)
	if _, ok := d.I18n["en"]; !ok {
		t.Fatalf("i18n en missing after absent update: %v", d.I18n)
	}
}
