package password

import (
	"context"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"golang.org/x/crypto/bcrypt"
)

// TestD08 is the domain acceptance entry for the password-change slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It
// aggregates the three D08 §A.4 acceptance assertions — wrong old password
// leaves the password unchanged with the correct code, a successful change
// makes the old token fail to resolve, and a weak password is rejected with no
// side effect — so an empty or skipped run cannot masquerade as a pass.
func TestD08(t *testing.T) {
	ctx := context.Background()

	t.Run("wrong_old_password_leaves_password_unchanged_with_correct_code", func(t *testing.T) {
		hash := mustBcrypt(t, "oldpass1")
		store := NewMemoryStore()
		store.Seed(&User{ID: 7, Password: hash})
		inv := &fakeInvalidator{}
		svc := New(store, Deps{
			Verifier:    auth.LegacyPasswordVerifier{},
			Hasher:      bcryptHasher{},
			Invalidator: inv,
			Limiter:     &fakeLimiter{count: 1},
		})

		err := svc.ChangePassword(ctx, User{ID: 7, Password: hash}, "wrongpass1", "newpass1")
		if Code(err) != CodeOldPasswordIncorrect {
			t.Fatalf("Code(err) = %q, want old_password_incorrect (err=%v)", Code(err), err)
		}
		if got, _ := store.PasswordOf(7); got != hash {
			t.Fatalf("password changed on wrong old password")
		}
		if len(inv.ids) != 0 {
			t.Fatalf("invalidator must not be called on wrong old password: %v", inv.ids)
		}
	})

	t.Run("successful_change_makes_old_token_fail_to_resolve", func(t *testing.T) {
		// 改密成功后旧 token resolve 失败：经真实 auth.Service 的
		// InvalidateAllTokens + ResolveUser 端到端验证。
		as := auth.NewMemoryStore()
		ats := auth.NewMemoryTokenStore()
		authSvc := auth.New(as, ats, nil, auth.Deps{})
		hash := mustBcrypt(t, "oldpass1")
		as.Seed(&auth.User{ID: 7, Name: "alice01", Password: hash, Status: auth.StatusActive})

		for _, tok := range []string{"tok-old-1", "tok-old-2"} {
			if err := ats.Set(ctx, tok, 7); err != nil {
				t.Fatalf("Set(%s): %v", tok, err)
			}
			if err := ats.AddToIndex(ctx, 7, tok); err != nil {
				t.Fatalf("AddToIndex(%s): %v", tok, err)
			}
		}
		if u, err := authSvc.ResolveUser(ctx, "tok-old-1"); err != nil || u == nil {
			t.Fatalf("ResolveUser before change = (%v, %v), want active user", u, err)
		}

		store := NewMemoryStore()
		store.Seed(&User{ID: 7, Password: hash})
		svc := New(store, Deps{
			Verifier:    auth.LegacyPasswordVerifier{},
			Hasher:      bcryptHasher{},
			Invalidator: authSvc,
			Limiter:     &fakeLimiter{count: 1},
		})

		if err := svc.ChangePassword(ctx, User{ID: 7, Password: hash}, "oldpass1", "newpass1"); err != nil {
			t.Fatalf("ChangePassword: %v", err)
		}

		// Every pre-change token now fails to resolve.
		for _, tok := range []string{"tok-old-1", "tok-old-2"} {
			if u, err := authSvc.ResolveUser(ctx, tok); err != nil || u != nil {
				t.Fatalf("ResolveUser(%s) after change = (%v, %v), want (nil, nil)", tok, u, err)
			}
		}

		// The new hash is a genuine bcrypt hash that verifies the new password.
		newHash, _ := store.PasswordOf(7)
		if newHash == hash {
			t.Fatal("password hash was not rewritten")
		}
		lv := auth.LegacyPasswordVerifier{}
		if !lv.Verify("newpass1", newHash) {
			t.Fatal("new password does not verify against the stored hash")
		}
		if lv.Verify("oldpass1", newHash) {
			t.Fatal("old password must no longer verify against the stored hash")
		}
	})

	t.Run("weak_new_password_rejected_with_no_side_effect", func(t *testing.T) {
		hash := mustBcrypt(t, "oldpass1")
		store := NewMemoryStore()
		store.Seed(&User{ID: 7, Password: hash})
		inv := &fakeInvalidator{}
		svc := New(store, Deps{
			Verifier:    auth.LegacyPasswordVerifier{},
			Hasher:      bcryptHasher{},
			Invalidator: inv,
			Limiter:     &fakeLimiter{count: 1},
		})

		err := svc.ChangePassword(ctx, User{ID: 7, Password: hash}, "oldpass1", "abcdefgh")
		if Code(err) != CodePasswordTooWeak {
			t.Fatalf("Code(err) = %q, want password_too_weak (err=%v)", Code(err), err)
		}
		if got, _ := store.PasswordOf(7); got != hash {
			t.Fatalf("password changed on weak new password")
		}
		if len(inv.ids) != 0 {
			t.Fatalf("invalidator must not be called on weak password: %v", inv.ids)
		}
	})
}

func mustBcrypt(t *testing.T, password string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt seed: %v", err)
	}
	return string(h)
}
