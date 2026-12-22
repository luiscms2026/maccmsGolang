package admin

import (
	"testing"
)

func TestUpdateProfilePartial(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	svc := newTestService(store).svc

	d := mustCreate(t, svc, CreateInput{Name: "alice", Password: "pass1234", NickName: "old", QQ: "12345"})

	// Partial update: change nick_name and email, keep name and qq.
	got, err := svc.UpdateProfile(ctx(), d.ID, ProfileInput{
		NickName: strPtr("new-nick"),
		Email:    strPtr("a@example.com"),
	})
	if err != nil {
		t.Fatalf("UpdateProfile() err = %v", err)
	}
	if got.Name != "alice" || got.NickName != "new-nick" || got.Email != "a@example.com" || got.QQ != "12345" {
		t.Fatalf("UpdateProfile = %+v, want name=alice nick=new-nick email=a@example.com qq=12345", got)
	}
}

func TestUpdateProfileNameUniquenessExcludingSelf(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	svc := newTestService(store).svc

	a := mustCreate(t, svc, CreateInput{Name: "alice", Password: "pass1234"})
	mustCreate(t, svc, CreateInput{Name: "bob", Password: "pass1234"})

	// Renaming bob to alice collides (excludes self → duplicate).
	if _, err := svc.UpdateProfile(ctx(), a.ID, ProfileInput{Name: strPtr("bob")}); Code(err) != CodeUserNameDuplicate {
		t.Fatalf("UpdateProfile(name=bob) err = %v, want user_name_duplicate", err)
	}

	// Keeping alice's own name is allowed (self-excluded).
	if _, err := svc.UpdateProfile(ctx(), a.ID, ProfileInput{Name: strPtr("alice")}); err != nil {
		t.Fatalf("UpdateProfile(self name) err = %v, want nil", err)
	}
}

func TestUpdateProfileNotFound(t *testing.T) {
	store := NewMemoryStore()
	seedDefaultGroups(store)
	svc := newTestService(store).svc

	if _, err := svc.UpdateProfile(ctx(), 999, ProfileInput{NickName: strPtr("x")}); Code(err) != CodeNotFound {
		t.Fatalf("UpdateProfile(999) err = %v, want not_found", err)
	}
}
