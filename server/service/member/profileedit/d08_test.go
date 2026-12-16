package profileedit

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

// TestD08 is the domain acceptance entry for the profile-edit slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It
// aggregates the V07373 (PUT /api/user/profile) contract so an empty or
// skipped run cannot masquerade as a pass. The 401 branch of V07373 belongs to
// the bearerAuth middleware (member/auth), not this slice, and is asserted
// here only as an explicit out-of-scope note.
func TestD08(t *testing.T) {
	ctx := context.Background()

	t.Run("V07373/update_profile_partial_and_clear", func(t *testing.T) {
		store := NewMemoryStore(SeedUser{
			ID: 7, NickName: "旧昵称", QQ: "11111", Email: "old@b.com",
			Phone: "12345", Question: "q", Answer: "a",
		})
		s := New(store, nil, nil)

		if err := s.UpdateProfile(ctx, User{ID: 7}, map[string]any{
			"nick_name": "新昵称",
			"phone":     "",
		}); err != nil {
			t.Fatalf("UpdateProfile: %v", err)
		}
		got := store.Snapshot()[7]
		if got.NickName != "新昵称" || got.Phone != "" {
			t.Fatalf("row = %+v, want 新昵称 + cleared phone", got)
		}
		// unsubmitted fields untouched.
		if got.QQ != "11111" || got.Email != "old@b.com" || got.Question != "q" || got.Answer != "a" {
			t.Fatalf("unsubmitted fields changed: %+v", got)
		}
	})

	t.Run("V07373/unknown_key_422", func(t *testing.T) {
		s := New(NewMemoryStore(SeedUser{ID: 7}), nil, nil)
		err := s.UpdateProfile(ctx, User{ID: 7}, map[string]any{"admin": true})
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("unknown key = %v, want ErrValidationFailed", err)
		}
		wantCode(t, err, CodeValidationFailed)
	})

	t.Run("V07373/email_phone_format_422", func(t *testing.T) {
		s := New(NewMemoryStore(SeedUser{ID: 7}), nil, nil)
		for key, bad := range map[string]any{"email": "not-an-email", "phone": "12a45"} {
			err := s.UpdateProfile(ctx, User{ID: 7}, map[string]any{key: bad})
			if !errors.Is(err, ErrValidationFailed) {
				t.Fatalf("%s=%v = %v, want ErrValidationFailed", key, bad, err)
			}
			wantCode(t, err, CodeValidationFailed)
		}
	})

	t.Run("V07373/security_qa_pair", func(t *testing.T) {
		s := New(NewMemoryStore(SeedUser{ID: 7}), nil, nil)
		if err := s.UpdateProfile(ctx, User{ID: 7}, map[string]any{
			"question": "我是谁", "answer": "答案",
		}); err != nil {
			t.Fatalf("QA pair: %v", err)
		}
		// bare question → 422.
		if err := s.UpdateProfile(ctx, User{ID: 7}, map[string]any{"question": "who"}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("bare question = %v, want ErrValidationFailed", err)
		}
	})

	t.Run("V07373/summary_for_auth_me", func(t *testing.T) {
		vipEnd := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
		s := New(nil,
			fakeAccess{effective: []uint16{3, 2}, primary: 3},
			fakeNames{names: map[uint16]string{2: "默认会员", 3: "VIP"}},
		)
		got, err := s.Summary(ctx, User{
			ID: 7, VipEndAt: &vipEnd, Points: 88, InviteCode: "inv-1",
			Portrait: "/p.png", PortraitThumb: "/t.png",
		})
		if err != nil {
			t.Fatalf("Summary: %v", err)
		}
		want := SummaryOut{
			PrimaryGroup:  Group{ID: 3, Name: "VIP"},
			Groups:        []Group{{ID: 3, Name: "VIP"}, {ID: 2, Name: "默认会员"}},
			VipEndAt:      strPtr("2030-01-02 03:04:05"),
			Points:        88,
			InviteCode:    "inv-1",
			Portrait:      "/p.png",
			PortraitThumb: "/t.png",
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Summary = %+v, want %+v", got, want)
		}
	})
}

func strPtr(s string) *string { return &s }
