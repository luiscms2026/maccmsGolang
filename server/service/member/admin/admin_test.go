package admin

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fixedNow is the fixed whole-second instant every boundary is measured against
// (UTC). A VIP end after it is "future", equal or before is "expired".
var fixedNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

func ctx() context.Context { return context.Background() }

// fakeHasher returns a deterministic, non-bcrypt hash for fast tests.
type fakeHasher struct{}

func (fakeHasher) Hash(p string) string { return "$fake$" + p }

// recordingInvalidator records every InvalidateAllTokens call and can be set to
// fail (fail-closed path).
type recordingInvalidator struct {
	calls []uint32
	err   error
}

func (r *recordingInvalidator) InvalidateAllTokens(_ context.Context, id uint32) error {
	r.calls = append(r.calls, id)
	return r.err
}

// recordingAssigner records every AssignCode call (the create side effect).
type recordingAssigner struct {
	calls []uint32
	err   error
}

func (r *recordingAssigner) AssignCode(_ context.Context, id uint32) error {
	r.calls = append(r.calls, id)
	return r.err
}

type testDeps struct {
	svc *Service
	tok *recordingInvalidator
	inv *recordingAssigner
}

func newTestService(store *MemoryStore) testDeps {
	tok := &recordingInvalidator{}
	inv := &recordingAssigner{}
	svc := New(store, Deps{
		Hasher: fakeHasher{},
		Tokens: tok,
		Invite: inv,
		Now:    func() time.Time { return fixedNow },
	})
	return testDeps{svc: svc, tok: tok, inv: inv}
}

// seedDefaultGroups mirrors the v11 seed (id 1 游客 / 2 默认会员 / 3 VIP).
func seedDefaultGroups(store *MemoryStore) {
	store.SeedGroup(Group{ID: 1, Name: "游客", Status: 1})
	store.SeedGroup(Group{ID: 2, Name: "默认会员", Status: 1})
	store.SeedGroup(Group{ID: 3, Name: "VIP", Status: 1})
}

func mustCreate(t *testing.T, svc *Service, in CreateInput) *UserDetail {
	t.Helper()
	d, err := svc.Create(ctx(), in)
	if err != nil {
		t.Fatalf("Create() err = %v, want nil", err)
	}
	return d
}

func TestCreate(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	d := newTestService(store)

	t.Run("creates_and_defaults_status_active", func(t *testing.T) {
		got := mustCreate(t, d.svc, CreateInput{Name: "alice01", Password: "secret123"})
		if got.ID == 0 {
			t.Fatal("created id = 0")
		}
		if got.Status != StatusActive {
			t.Fatalf("status = %d, want %d", got.Status, StatusActive)
		}
		if got.EffectiveGroupIDs[0] != 2 || got.PrimaryGroupID != 2 {
			t.Fatalf("fresh member effective=%v primary=%d, want [2]/2", got.EffectiveGroupIDs, got.PrimaryGroupID)
		}
		if len(d.inv.calls) != 1 || d.inv.calls[0] != got.ID {
			t.Fatalf("AssignCode calls = %v, want [%d]", d.inv.calls, got.ID)
		}
	})

	t.Run("duplicate_name_rejected", func(t *testing.T) {
		mustCreate(t, d.svc, CreateInput{Name: "bob01", Password: "secret123"})
		_, err := d.svc.Create(ctx(), CreateInput{Name: "bob01", Password: "secret123"})
		if !errors.Is(err, ErrUserNameDuplicate) {
			t.Fatalf("err = %v, want ErrUserNameDuplicate", err)
		}
		if Code(err) != CodeUserNameDuplicate {
			t.Fatalf("Code() = %q, want %q", Code(err), CodeUserNameDuplicate)
		}
	})

	t.Run("weak_password_rejected", func(t *testing.T) {
		_, err := d.svc.Create(ctx(), CreateInput{Name: "carol01", Password: "short"})
		if !errors.Is(err, ErrPasswordTooWeak) {
			t.Fatalf("err = %v, want ErrPasswordTooWeak", err)
		}
		if Code(err) != CodePasswordTooWeak {
			t.Fatalf("Code() = %q, want %q", Code(err), CodePasswordTooWeak)
		}
	})

	t.Run("empty_name_rejected", func(t *testing.T) {
		_, err := d.svc.Create(ctx(), CreateInput{Name: "  ", Password: "secret123"})
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})

	t.Run("bad_email_rejected", func(t *testing.T) {
		_, err := d.svc.Create(ctx(), CreateInput{Name: "dave01", Password: "secret123", Email: "not-an-email"})
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})

	t.Run("explicit_status_pending", func(t *testing.T) {
		st := uint8(StatusPending)
		got := mustCreate(t, d.svc, CreateInput{Name: "erin01", Password: "secret123", Status: &st})
		if got.Status != StatusPending {
			t.Fatalf("status = %d, want %d", got.Status, StatusPending)
		}
	})
}

func TestDetail(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	d := newTestService(store)
	store.SeedUser(User{ID: 7, Name: "alice01", Status: StatusActive})

	t.Run("found", func(t *testing.T) {
		got, err := d.svc.Detail(ctx(), 7)
		if err != nil {
			t.Fatalf("Detail() err = %v", err)
		}
		if got.ID != 7 || got.Name != "alice01" {
			t.Fatalf("detail = %+v", got)
		}
		if got.PrimaryGroupID != 2 || got.EffectiveGroupIDs[0] != 2 {
			t.Fatalf("effective/primary = %v/%d, want [2]/2", got.EffectiveGroupIDs, got.PrimaryGroupID)
		}
	})

	t.Run("not_found", func(t *testing.T) {
		_, err := d.svc.Detail(ctx(), 999)
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
		if Code(err) != CodeNotFound {
			t.Fatalf("Code() = %q, want %q", Code(err), CodeNotFound)
		}
	})
}

func TestUpdateStatus(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	d := newTestService(store)
	store.SeedUser(User{ID: 7, Name: "alice01", Status: StatusActive})

	t.Run("ban_invalidates_tokens", func(t *testing.T) {
		got, err := d.svc.UpdateStatus(ctx(), 7, StatusBanned)
		if err != nil {
			t.Fatalf("UpdateStatus() err = %v", err)
		}
		if got.Status != StatusBanned {
			t.Fatalf("status = %d, want %d", got.Status, StatusBanned)
		}
		if len(d.tok.calls) != 1 || d.tok.calls[0] != 7 {
			t.Fatalf("InvalidateAllTokens calls = %v, want [7]", d.tok.calls)
		}
	})

	t.Run("activate_does_not_invalidate", func(t *testing.T) {
		d.tok.calls = nil
		if _, err := d.svc.UpdateStatus(ctx(), 7, StatusActive); err != nil {
			t.Fatalf("UpdateStatus() err = %v", err)
		}
		if len(d.tok.calls) != 0 {
			t.Fatalf("InvalidateAllTokens calls = %v, want none", d.tok.calls)
		}
	})

	t.Run("invalid_status_rejected", func(t *testing.T) {
		_, err := d.svc.UpdateStatus(ctx(), 7, 9)
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})

	t.Run("not_found", func(t *testing.T) {
		_, err := d.svc.UpdateStatus(ctx(), 999, StatusActive)
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("token_invalidation_failure_propagates", func(t *testing.T) {
		sentinel := errors.New("valkey down")
		d.tok.err = sentinel
		_, err := d.svc.UpdateStatus(ctx(), 7, StatusBanned)
		if !errors.Is(err, sentinel) {
			t.Fatalf("err = %v, want sentinel", err)
		}
		d.tok.err = nil
	})
}

func TestBatchStatus(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	d := newTestService(store)
	store.SeedUser(User{ID: 1, Name: "a", Status: StatusActive})
	store.SeedUser(User{ID: 2, Name: "b", Status: StatusActive})

	t.Run("skips_absent_and_counts", func(t *testing.T) {
		n, err := d.svc.BatchStatus(ctx(), []uint32{1, 2, 99, 2}, StatusBanned)
		if err != nil {
			t.Fatalf("BatchStatus() err = %v", err)
		}
		if n != 2 {
			t.Fatalf("affected = %d, want 2", n)
		}
		if len(d.tok.calls) != 2 {
			t.Fatalf("InvalidateAllTokens calls = %d, want 2 (both banned)", len(d.tok.calls))
		}
	})

	t.Run("invalid_status_rejected", func(t *testing.T) {
		_, err := d.svc.BatchStatus(ctx(), []uint32{1}, 9)
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})
}

func TestUpdateGroups(t *testing.T) {
	future := fixedNow.Add(24 * time.Hour)
	past := fixedNow.Add(-24 * time.Hour)

	newGroupsService := func() (*MemoryStore, testDeps) {
		store := NewMemoryStore()
		seedDefaultGroups(store)
		store.SeedUser(User{ID: 7, Name: "alice01", Status: StatusActive})
		return store, newTestService(store)
	}

	t.Run("guest_group_rejected", func(t *testing.T) {
		_, d := newGroupsService()
		_, err := d.svc.UpdateGroups(ctx(), 7, GroupsInput{GroupIDs: []uint16{1}})
		if !errors.Is(err, ErrUserGroupInvalid) {
			t.Fatalf("err = %v, want ErrUserGroupInvalid", err)
		}
		if Code(err) != CodeUserGroupInvalid {
			t.Fatalf("Code() = %q, want %q", Code(err), CodeUserGroupInvalid)
		}
	})

	t.Run("inactive_group_rejected", func(t *testing.T) {
		store, d := newGroupsService()
		store.SeedGroup(Group{ID: 4, Name: "停用组", Status: 0})
		_, err := d.svc.UpdateGroups(ctx(), 7, GroupsInput{GroupIDs: []uint16{4}})
		if !errors.Is(err, ErrUserGroupInvalid) {
			t.Fatalf("err = %v, want ErrUserGroupInvalid", err)
		}
	})

	t.Run("paid_group_no_future_vip_rejected", func(t *testing.T) {
		_, d := newGroupsService()
		_, err := d.svc.UpdateGroups(ctx(), 7, GroupsInput{GroupIDs: []uint16{3}})
		if Code(err) != CodeVIPEndAtMustFuture {
			t.Fatalf("Code() = %q, want %q", Code(err), CodeVIPEndAtMustFuture)
		}

		_, err = d.svc.UpdateGroups(ctx(), 7, GroupsInput{
			GroupIDs: []uint16{3},
			VipEndAt: &NullableTime{Set: true, Time: past},
		})
		if Code(err) != CodeVIPEndAtMustFuture {
			t.Fatalf("Code(past) = %q, want %q", Code(err), CodeVIPEndAtMustFuture)
		}
	})

	t.Run("paid_group_with_future_vip_succeeds", func(t *testing.T) {
		store, d := newGroupsService()
		got, err := d.svc.UpdateGroups(ctx(), 7, GroupsInput{
			GroupIDs: []uint16{3},
			VipEndAt: &NullableTime{Set: true, Time: future},
		})
		if err != nil {
			t.Fatalf("UpdateGroups() err = %v", err)
		}
		if !containsUint16(got.EffectiveGroupIDs, 3) {
			t.Fatalf("effective groups = %v, want to contain 3", got.EffectiveGroupIDs)
		}
		if got.VipEndAt == nil || !got.VipEndAt.Equal(future) {
			t.Fatalf("vip_end_at = %v, want %v", got.VipEndAt, future)
		}
		_ = store
	})

	t.Run("paid_group_uses_existing_future_vip", func(t *testing.T) {
		store, d := newGroupsService()
		store.SeedUser(User{ID: 8, Name: "erin01", Status: StatusActive, VipEndAt: &future})
		got, err := d.svc.UpdateGroups(ctx(), 8, GroupsInput{GroupIDs: []uint16{3}})
		if err != nil {
			t.Fatalf("UpdateGroups() err = %v, want nil (existing future vip reused)", err)
		}
		if !containsUint16(got.EffectiveGroupIDs, 3) {
			t.Fatalf("effective groups = %v, want to contain 3", got.EffectiveGroupIDs)
		}
	})

	t.Run("paid_group_explicit_null_vip_rejected", func(t *testing.T) {
		store, d := newGroupsService()
		store.SeedUser(User{ID: 9, Name: "frank01", Status: StatusActive, VipEndAt: &future})
		_, err := d.svc.UpdateGroups(ctx(), 9, GroupsInput{
			GroupIDs: []uint16{3},
			VipEndAt: &NullableTime{Set: false},
		})
		if Code(err) != CodeVIPEndAtMustFuture {
			t.Fatalf("Code(explicit null) = %q, want %q", Code(err), CodeVIPEndAtMustFuture)
		}
	})

	t.Run("primary_group_orders_sort", func(t *testing.T) {
		store, d := newGroupsService()
		primary := uint16(2)
		if _, err := d.svc.UpdateGroups(ctx(), 7, GroupsInput{
			GroupIDs:       []uint16{3, 2},
			PrimaryGroupID: &primary,
			VipEndAt:       &NullableTime{Set: true, Time: future},
		}); err != nil {
			t.Fatalf("UpdateGroups() err = %v", err)
		}
		mapped, err := store.MappedGroups(ctx(), []uint32{7})
		if err != nil {
			t.Fatalf("MappedGroups() err = %v", err)
		}
		mg := mapped[7]
		if len(mg) != 2 || mg[0].GroupID != 2 || mg[0].Sort != 0 || mg[1].GroupID != 3 || mg[1].Sort != 1 {
			t.Fatalf("mapped = %+v, want [2(sort0), 3(sort1)]", mg)
		}
	})

	t.Run("primary_not_in_group_ids_rejected", func(t *testing.T) {
		_, d := newGroupsService()
		primary := uint16(9)
		_, err := d.svc.UpdateGroups(ctx(), 7, GroupsInput{
			GroupIDs:       []uint16{3},
			PrimaryGroupID: &primary,
		})
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})

	t.Run("not_found", func(t *testing.T) {
		_, d := newGroupsService()
		_, err := d.svc.UpdateGroups(ctx(), 999, GroupsInput{GroupIDs: []uint16{2}})
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})
}

func TestResetPassword(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	d := newTestService(store)
	store.SeedUser(User{ID: 7, Name: "alice01", Status: StatusActive})

	t.Run("success_invalidates_tokens", func(t *testing.T) {
		if err := d.svc.ResetPassword(ctx(), 7, "newpass123"); err != nil {
			t.Fatalf("ResetPassword() err = %v", err)
		}
		if len(d.tok.calls) != 1 || d.tok.calls[0] != 7 {
			t.Fatalf("InvalidateAllTokens calls = %v, want [7]", d.tok.calls)
		}
	})

	t.Run("weak_password_rejected", func(t *testing.T) {
		err := d.svc.ResetPassword(ctx(), 7, "short")
		if !errors.Is(err, ErrPasswordTooWeak) {
			t.Fatalf("err = %v, want ErrPasswordTooWeak", err)
		}
	})

	t.Run("not_found", func(t *testing.T) {
		err := d.svc.ResetPassword(ctx(), 999, "newpass123")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})
}

func TestBatchDelete(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	d := newTestService(store)
	store.SeedUser(User{ID: 1, Name: "a", Status: StatusActive})
	store.SeedUser(User{ID: 2, Name: "b", Status: StatusActive})
	store.SetMapping(1, []MappedGroup{{GroupID: 3, Sort: 0}})

	t.Run("deletes_users_and_mappings", func(t *testing.T) {
		n, err := d.svc.BatchDelete(ctx(), []uint32{1, 2, 99, 1})
		if err != nil {
			t.Fatalf("BatchDelete() err = %v", err)
		}
		if n != 2 {
			t.Fatalf("deleted = %d, want 2", n)
		}
		if _, found, _ := store.Find(ctx(), 1); found {
			t.Fatal("user 1 still present")
		}
		if mapped, _ := store.MappedGroups(ctx(), []uint32{1}); len(mapped[1]) != 0 {
			t.Fatal("user 1 mappings not cleared")
		}
		if len(d.tok.calls) != 2 {
			t.Fatalf("InvalidateAllTokens calls = %d, want 2", len(d.tok.calls))
		}
	})
}

func TestList(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	d := newTestService(store)
	future := fixedNow.Add(time.Hour)
	store.SeedUser(User{ID: 1, Name: "alice01", Status: StatusActive, CreatedAt: "2026-12-01 00:00:00", VipEndAt: &future})
	store.SeedUser(User{ID: 2, Name: "bob01", Status: StatusBanned, CreatedAt: "2026-12-02 00:00:00"})
	store.SeedUser(User{ID: 3, Name: "carol01", Status: StatusActive, CreatedAt: "2026-12-03 00:00:00"})
	store.SetMapping(1, []MappedGroup{{GroupID: 3, Sort: 0}})

	t.Run("orders_id_desc", func(t *testing.T) {
		items, total, err := d.svc.List(ctx(), ListFilter{}, 1, 10)
		if err != nil {
			t.Fatalf("List() err = %v", err)
		}
		if total != 3 || len(items) != 3 {
			t.Fatalf("total/len = %d/%d, want 3/3", total, len(items))
		}
		if items[0].ID != 3 || items[1].ID != 2 || items[2].ID != 1 {
			t.Fatalf("order = [%d %d %d], want [3 2 1]", items[0].ID, items[1].ID, items[2].ID)
		}
	})

	t.Run("filters_status", func(t *testing.T) {
		st := int(StatusBanned)
		items, total, err := d.svc.List(ctx(), ListFilter{Status: &st}, 1, 10)
		if err != nil {
			t.Fatalf("List() err = %v", err)
		}
		if total != 1 || items[0].ID != 2 {
			t.Fatalf("status filter total/id = %d/%d, want 1/2", total, items[0].ID)
		}
	})

	t.Run("filters_group_id", func(t *testing.T) {
		gid := uint16(3)
		items, total, err := d.svc.List(ctx(), ListFilter{GroupID: &gid}, 1, 10)
		if err != nil {
			t.Fatalf("List() err = %v", err)
		}
		if total != 1 || items[0].ID != 1 {
			t.Fatalf("group filter total/id = %d/%d, want 1/1", total, items[0].ID)
		}
		if !containsUint16(items[0].EffectiveGroupIDs, 3) {
			t.Fatalf("effective groups = %v, want to contain 3", items[0].EffectiveGroupIDs)
		}
	})

	t.Run("filters_name_contains", func(t *testing.T) {
		name := "ALICE"
		items, _, err := d.svc.List(ctx(), ListFilter{Name: &name}, 1, 10)
		if err != nil {
			t.Fatalf("List() err = %v", err)
		}
		if len(items) != 1 || items[0].ID != 1 {
			t.Fatalf("name filter = %+v, want [1]", items)
		}
	})

	t.Run("invalid_status_rejected", func(t *testing.T) {
		st := 9
		_, _, err := d.svc.List(ctx(), ListFilter{Status: &st}, 1, 10)
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})

	t.Run("pagination_empty_page", func(t *testing.T) {
		items, total, err := d.svc.List(ctx(), ListFilter{}, 99, 10)
		if err != nil {
			t.Fatalf("List() err = %v", err)
		}
		if total != 3 || len(items) != 0 {
			t.Fatalf("total/len = %d/%d, want 3/0", total, len(items))
		}
	})
}

func containsUint16(s []uint16, v uint16) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
