package admin

import (
	"testing"
	"time"
)

// TestD08 is the D08 domain acceptance entry for the admin member / member-group
// slice (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$').
// It aggregates the N087 acceptance assertions from 08-member.md §A.9/B/C:
//
//   - deleting a protected group (id 1 游客 / 2 默认会员) is rejected with
//     user_group_protected;
//   - deleting (or disabling) a group still referenced by user_group_map is
//     rejected with user_group_in_use;
//   - assigning a paid group (id>2) without a future vip_end_at is rejected
//     with user_vip_end_at_must_future;
//   - plus the create/duplicate-name and ban-token-invalidation behaviors that
//     make the member slice coherent.
//
// Every subtest runs a real assertion, so an empty or skipped run cannot
// masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("A9/delete_protected_group_rejected", testD08DeleteProtectedGroup)
	t.Run("A9/in_use_group_delete_rejected", testD08InUseGroupDeleteRejected)
	t.Run("C/paid_group_without_future_vip_rejected", testD08PaidGroupWithoutFutureVIPRejected)
	t.Run("A9/create_member_duplicate_name_rejected", testD08CreateDuplicateNameRejected)
	t.Run("C/ban_invalidates_tokens", testD08BanInvalidatesTokens)
}

func testD08DeleteProtectedGroup(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	svc := newGroupService(store)

	for _, id := range []uint16{1, 2} {
		err := svc.Delete(ctx(), id)
		if Code(err) != CodeUserGroupProtected {
			t.Fatalf("Delete(%d) Code() = %q, want %q", id, Code(err), CodeUserGroupProtected)
		}
	}
}

func testD08InUseGroupDeleteRejected(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	store.SeedUser(User{ID: 1, Name: "a", Status: StatusActive})
	store.SetMapping(1, []MappedGroup{{GroupID: 3, Sort: 0}})
	svc := newGroupService(store)

	err := svc.Delete(ctx(), 3)
	if Code(err) != CodeUserGroupInUse {
		t.Fatalf("Delete(3) Code() = %q, want %q", Code(err), CodeUserGroupInUse)
	}
}

func testD08PaidGroupWithoutFutureVIPRejected(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	store.SeedUser(User{ID: 7, Name: "alice01", Status: StatusActive})
	d := newTestService(store)

	// No vip_end_at at all: the stored value is nil, so the paid group has no
	// effective future expiry.
	_, err := d.svc.UpdateGroups(ctx(), 7, GroupsInput{GroupIDs: []uint16{3}})
	if Code(err) != CodeVIPEndAtMustFuture {
		t.Fatalf("Code(no vip) = %q, want %q", Code(err), CodeVIPEndAtMustFuture)
	}

	// Explicit past expiry.
	past := fixedNow.Add(-time.Hour)
	_, err = d.svc.UpdateGroups(ctx(), 7, GroupsInput{
		GroupIDs: []uint16{3},
		VipEndAt: &NullableTime{Set: true, Time: past},
	})
	if Code(err) != CodeVIPEndAtMustFuture {
		t.Fatalf("Code(past vip) = %q, want %q", Code(err), CodeVIPEndAtMustFuture)
	}

	// A future expiry is accepted.
	future := fixedNow.Add(time.Hour)
	if _, err := d.svc.UpdateGroups(ctx(), 7, GroupsInput{
		GroupIDs: []uint16{3},
		VipEndAt: &NullableTime{Set: true, Time: future},
	}); err != nil {
		t.Fatalf("UpdateGroups(future vip) err = %v, want nil", err)
	}
}

func testD08CreateDuplicateNameRejected(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	d := newTestService(store)

	mustCreate(t, d.svc, CreateInput{Name: "alice01", Password: "secret123"})
	_, err := d.svc.Create(ctx(), CreateInput{Name: "alice01", Password: "secret123"})
	if Code(err) != CodeUserNameDuplicate {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeUserNameDuplicate)
	}
}

func testD08BanInvalidatesTokens(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	store.SeedUser(User{ID: 7, Name: "alice01", Status: StatusActive})
	d := newTestService(store)

	if _, err := d.svc.UpdateStatus(ctx(), 7, StatusBanned); err != nil {
		t.Fatalf("UpdateStatus() err = %v", err)
	}
	if len(d.tok.calls) != 1 || d.tok.calls[0] != 7 {
		t.Fatalf("InvalidateAllTokens calls = %v, want [7]", d.tok.calls)
	}
}
