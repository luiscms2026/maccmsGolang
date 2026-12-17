package admin

import (
	"errors"
	"testing"
)

func newGroupService(store *MemoryStore) *GroupService {
	return NewGroupService(store)
}

func TestGroupCRUD(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	svc := newGroupService(store)

	t.Run("list_orders_id_asc", func(t *testing.T) {
		items, total, err := svc.List(ctx(), 1, 10)
		if err != nil {
			t.Fatalf("List() err = %v", err)
		}
		if total != 3 || len(items) != 3 {
			t.Fatalf("total/len = %d/%d, want 3/3", total, len(items))
		}
		if items[0].ID != 1 || items[1].ID != 2 || items[2].ID != 3 {
			t.Fatalf("order = [%d %d %d], want [1 2 3]", items[0].ID, items[1].ID, items[2].ID)
		}
	})

	t.Run("create_with_defaults", func(t *testing.T) {
		g, err := svc.Create(ctx(), GroupWrite{Name: strPtr("钻石会员")})
		if err != nil {
			t.Fatalf("Create() err = %v", err)
		}
		if g.ID == 0 || g.Status != 1 || g.Name != "钻石会员" {
			t.Fatalf("created = %+v", g)
		}
		if len(g.TypeRules) != 0 || len(g.Popedom) != 0 {
			t.Fatalf("defaults type_rules/popedom = %v/%v, want empty", g.TypeRules, g.Popedom)
		}
	})

	t.Run("create_name_required", func(t *testing.T) {
		_, err := svc.Create(ctx(), GroupWrite{})
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})

	t.Run("detail", func(t *testing.T) {
		g, err := svc.Detail(ctx(), 3)
		if err != nil {
			t.Fatalf("Detail() err = %v", err)
		}
		if g.ID != 3 || g.Name != "VIP" {
			t.Fatalf("detail = %+v", g)
		}
	})

	t.Run("detail_not_found", func(t *testing.T) {
		_, err := svc.Detail(ctx(), 999)
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("update_name", func(t *testing.T) {
		g, err := svc.Update(ctx(), 3, GroupWrite{Name: strPtr("尊贵VIP")})
		if err != nil {
			t.Fatalf("Update() err = %v", err)
		}
		if g.Name != "尊贵VIP" || g.Status != 1 {
			t.Fatalf("updated = %+v", g)
		}
	})

	t.Run("update_validates_type_rules", func(t *testing.T) {
		bad := []TypeRule{{TypeID: 0}}
		_, err := svc.Update(ctx(), 3, GroupWrite{TypeRules: &bad})
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})

	t.Run("update_validates_popedom_column", func(t *testing.T) {
		bad := map[string]map[int]bool{"*": {9: true}}
		_, err := svc.Update(ctx(), 3, GroupWrite{Popedom: &bad})
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})

	t.Run("create_wildcard_type_rules_dedupe", func(t *testing.T) {
		rules := []TypeRule{{Wildcard: true}, {TypeID: 1}, {Wildcard: true}, {TypeID: 1}}
		g, err := svc.Create(ctx(), GroupWrite{Name: strPtr("全开组"), TypeRules: &rules})
		if err != nil {
			t.Fatalf("Create() err = %v", err)
		}
		if len(g.TypeRules) != 2 {
			t.Fatalf("type_rules = %+v, want deduped to 2 entries", g.TypeRules)
		}
	})
}

func TestGroupDeleteProtection(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	svc := newGroupService(store)

	t.Run("protected_guest_group_rejected", func(t *testing.T) {
		err := svc.Delete(ctx(), 1)
		if !errors.Is(err, ErrUserGroupProtected) {
			t.Fatalf("err = %v, want ErrUserGroupProtected", err)
		}
		if Code(err) != CodeUserGroupProtected {
			t.Fatalf("Code() = %q, want %q", Code(err), CodeUserGroupProtected)
		}
	})

	t.Run("protected_default_group_rejected", func(t *testing.T) {
		err := svc.Delete(ctx(), 2)
		if !errors.Is(err, ErrUserGroupProtected) {
			t.Fatalf("err = %v, want ErrUserGroupProtected", err)
		}
	})

	t.Run("in_use_group_rejected", func(t *testing.T) {
		store.SeedUser(User{ID: 1, Name: "a", Status: StatusActive})
		store.SetMapping(1, []MappedGroup{{GroupID: 3, Sort: 0}})
		err := svc.Delete(ctx(), 3)
		if !errors.Is(err, ErrUserGroupInUse) {
			t.Fatalf("err = %v, want ErrUserGroupInUse", err)
		}
		if Code(err) != CodeUserGroupInUse {
			t.Fatalf("Code() = %q, want %q", Code(err), CodeUserGroupInUse)
		}
	})

	t.Run("not_found", func(t *testing.T) {
		err := svc.Delete(ctx(), 999)
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("unreferenced_group_deletes", func(t *testing.T) {
		if _, err := svc.Create(ctx(), GroupWrite{Name: strPtr("临时组")}); err != nil {
			t.Fatalf("Create() err = %v", err)
		}
		// id 4 (after the three seeds) is unreferenced.
		if err := svc.Delete(ctx(), 4); err != nil {
			t.Fatalf("Delete(4) err = %v, want nil", err)
		}
		if _, err := svc.Detail(ctx(), 4); !errors.Is(err, ErrNotFound) {
			t.Fatalf("group 4 still present or wrong err: %v", err)
		}
	})
}

func TestGroupUpdateDisableProtected(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	svc := newGroupService(store)

	t.Run("disable_protected_rejected", func(t *testing.T) {
		_, err := svc.Update(ctx(), 1, GroupWrite{Status: intPtr(0)})
		if !errors.Is(err, ErrUserGroupProtected) {
			t.Fatalf("err = %v, want ErrUserGroupProtected", err)
		}
		if Code(err) != CodeUserGroupProtected {
			t.Fatalf("Code() = %q, want %q", Code(err), CodeUserGroupProtected)
		}
	})

	t.Run("disable_unprotected_ok", func(t *testing.T) {
		g, err := svc.Update(ctx(), 3, GroupWrite{Status: intPtr(0)})
		if err != nil {
			t.Fatalf("Update() err = %v", err)
		}
		if g.Status != 0 {
			t.Fatalf("status = %d, want 0", g.Status)
		}
	})

	t.Run("invalid_status_rejected", func(t *testing.T) {
		_, err := svc.Update(ctx(), 3, GroupWrite{Status: intPtr(9)})
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})
}

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }
