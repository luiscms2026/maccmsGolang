package profileedit

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

// fakeAccess is a deterministic Access for tests.
type fakeAccess struct {
	effective []uint16
	primary   uint16
	err       error
}

func (f fakeAccess) EffectiveGroupIDs(context.Context, uint32) ([]uint16, error) {
	return f.effective, f.err
}
func (f fakeAccess) PrimaryGroupID(context.Context, uint32) (uint16, error) {
	return f.primary, f.err
}

// fakeNames is a deterministic GroupNames for tests.
type fakeNames struct {
	names map[uint16]string
	err   error
}

func (f fakeNames) Names(_ context.Context, _ []uint16) (map[uint16]string, error) {
	return f.names, f.err
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	if Code(err) != code {
		t.Fatalf("Code(%v) = %q, want %q", err, Code(err), code)
	}
}

func TestUpdateProfileUnknownKeyRejected(t *testing.T) {
	s := New(NewMemoryStore(SeedUser{ID: 7, NickName: "old"}), nil, nil)
	err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{
		"nick_name": "new",
		"hacker":    "x",
	})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("UpdateProfile = %v, want ErrValidationFailed", err)
	}
	wantCode(t, err, CodeValidationFailed)
}

func TestUpdateProfilePartialUpdateOnlySubmittedFields(t *testing.T) {
	store := NewMemoryStore(SeedUser{
		ID: 7, NickName: "a", QQ: "11111", Email: "a@b.com", Phone: "12345", Question: "q", Answer: "a",
	})
	s := New(store, nil, nil)
	if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{
		"nick_name": " 新昵称 ",
	}); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	got := store.Snapshot()[7]
	if got.NickName != "新昵称" {
		t.Fatalf("NickName = %q, want %q", got.NickName, "新昵称")
	}
	if got.QQ != "11111" || got.Email != "a@b.com" || got.Phone != "12345" || got.Question != "q" || got.Answer != "a" {
		t.Fatalf("unsubmitted fields changed: %+v", got)
	}
}

func TestUpdateProfileEmptyStringClearsField(t *testing.T) {
	store := NewMemoryStore(SeedUser{ID: 7, Phone: "12345", QQ: "11111"})
	s := New(store, nil, nil)
	if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{"phone": ""}); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	got := store.Snapshot()[7]
	if got.Phone != "" {
		t.Fatalf("Phone = %q, want empty", got.Phone)
	}
	if got.QQ != "11111" {
		t.Fatalf("QQ = %q, want unchanged", got.QQ)
	}
}

func TestUpdateProfileAllFieldsTrimmed(t *testing.T) {
	store := NewMemoryStore(SeedUser{ID: 7})
	s := New(store, nil, nil)
	err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{
		"nick_name": " 昵称 ",
		"qq":        "123456789",
		"email":     "user@example.com",
		"phone":     "13800138000",
		"question":  " 我是谁 ",
		"answer":    " 答案 ",
	})
	if err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	got := store.Snapshot()[7]
	want := SeedUser{
		ID: 7, NickName: "昵称", QQ: "123456789", Email: "user@example.com",
		Phone: "13800138000", Question: "我是谁", Answer: "答案",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("row = %+v, want %+v", got, want)
	}
}

func TestUpdateProfileEmailFormatRejected(t *testing.T) {
	store := NewMemoryStore(SeedUser{ID: 7, Email: "old@b.com"})
	s := New(store, nil, nil)
	for _, bad := range []any{"not-an-email", "a@", "@b.com", "a@b", "a@1.2", 123, true, nil} {
		if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{"email": bad}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("UpdateProfile(email=%v) = %v, want ErrValidationFailed", bad, err)
		}
	}
	if got := store.Snapshot()[7].Email; got != "old@b.com" {
		t.Fatalf("Email changed on rejection = %q, want old@b.com", got)
	}
}

func TestUpdateProfileEmailClearsWhenEmpty(t *testing.T) {
	store := NewMemoryStore(SeedUser{ID: 7, Email: "old@b.com"})
	s := New(store, nil, nil)
	if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{"email": ""}); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	if got := store.Snapshot()[7].Email; got != "" {
		t.Fatalf("Email = %q, want empty", got)
	}
}

func TestUpdateProfileQQPhoneFormatRejected(t *testing.T) {
	s := New(NewMemoryStore(SeedUser{ID: 7, QQ: "11111", Phone: "12345"}), nil, nil)
	qqBad := []any{"1234", "1234567890123456", "12a45", 12345, nil}
	for _, bad := range qqBad {
		if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{"qq": bad}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("qq=%v = %v, want ErrValidationFailed", bad, err)
		}
	}
	phoneBad := []any{"1234", "123456789012345678901", "12a45", 12345, nil}
	for _, bad := range phoneBad {
		if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{"phone": bad}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("phone=%v = %v, want ErrValidationFailed", bad, err)
		}
	}
}

func TestUpdateProfileNickNameBoundsAndControlChars(t *testing.T) {
	s := New(NewMemoryStore(SeedUser{ID: 7, NickName: "keep"}), nil, nil)
	// 31 runes > 30.
	if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{
		"nick_name": "abcdefghijklmnopqrstuvwxyz12345",
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("31-rune nick_name = %v, want ErrValidationFailed", err)
	}
	// control char.
	if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{
		"nick_name": "bad\tname",
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("tab nick_name = %v, want ErrValidationFailed", err)
	}
	// non-string.
	if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{
		"nick_name": 42,
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("int nick_name = %v, want ErrValidationFailed", err)
	}
}

func TestUpdateProfileSecurityQA(t *testing.T) {
	// question + blank answer: no change (the PB user_info_panel case).
	store := NewMemoryStore(SeedUser{ID: 7, Question: "orig", Answer: "orig"})
	s := New(store, nil, nil)
	if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{
		"question": "who", "answer": "",
	}); err != nil {
		t.Fatalf("blank answer = %v, want nil", err)
	}
	if got := store.Snapshot()[7]; got.Question != "orig" || got.Answer != "orig" {
		t.Fatalf("security QA changed on blank answer: %+v", got)
	}

	// bare non-empty question without answer field: half submission → 422.
	if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{
		"question": "who",
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("bare question = %v, want ErrValidationFailed", err)
	}

	// bare empty question without answer field: no-op.
	if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{
		"question": "",
	}); err != nil {
		t.Fatalf("bare empty question = %v, want nil", err)
	}

	// non-empty answer without question → 422 (question absent → not a string).
	if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{
		"answer": "x",
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("answer without question = %v, want ErrValidationFailed", err)
	}

	// non-string answer → 422.
	if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{
		"question": "q", "answer": 123,
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("numeric answer = %v, want ErrValidationFailed", err)
	}

	// both non-empty → written (trimmed).
	if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{
		"question": " 新问题 ", "answer": " 新答案 ",
	}); err != nil {
		t.Fatalf("valid QA = %v, want nil", err)
	}
	if got := store.Snapshot()[7]; got.Question != "新问题" || got.Answer != "新答案" {
		t.Fatalf("QA = %+v, want 新问题/新答案", got)
	}
}

func TestUpdateProfileNoEmailPhoneUniqueness(t *testing.T) {
	// v11 updateProfile does NOT reject a duplicate email/phone: the values are
	// allowed to repeat across accounts (idx_email/idx_phone are non-unique).
	// This pins the v11 behaviour against the register-only duplicate codes.
	store := NewMemoryStore(
		SeedUser{ID: 1, Email: "shared@example.com", Phone: "13800138000"},
		SeedUser{ID: 2},
	)
	s := New(store, nil, nil)
	if err := s.UpdateProfile(context.Background(), User{ID: 2}, map[string]any{
		"email": "shared@example.com",
		"phone": "13800138000",
	}); err != nil {
		t.Fatalf("duplicate email/phone rejected: %v (v11 allows duplicates here)", err)
	}
	got := store.Snapshot()[2]
	if got.Email != "shared@example.com" || got.Phone != "13800138000" {
		t.Fatalf("row 2 = %+v, want shared email/phone", got)
	}
}

func TestUpdateProfileNoOpDoesNotTouchStore(t *testing.T) {
	store := NewMemoryStore(SeedUser{ID: 7, NickName: "keep"})
	s := New(store, nil, nil)
	store.FailUpdate(errors.New("store must not be called"))
	// empty data and a blank-answer-only submission must both short-circuit.
	if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{}); err != nil {
		t.Fatalf("empty data = %v, want nil", err)
	}
	if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{
		"question": "who", "answer": "",
	}); err != nil {
		t.Fatalf("blank answer = %v, want nil", err)
	}
}

func TestUpdateProfileStoreFailurePropagates(t *testing.T) {
	store := NewMemoryStore(SeedUser{ID: 7, NickName: "keep"})
	s := New(store, nil, nil)
	boom := errors.New("db down")
	store.FailUpdate(boom)
	err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{"nick_name": "new"})
	if !errors.Is(err, boom) {
		t.Fatalf("UpdateProfile = %v, want injected error", err)
	}
	// The row is unchanged because the failure fires before mutation.
	if got := store.Snapshot()[7].NickName; got != "keep" {
		t.Fatalf("NickName = %q, want keep", got)
	}
}

func TestSummary(t *testing.T) {
	vipEnd := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	s := New(nil,
		fakeAccess{effective: []uint16{3, 2}, primary: 3},
		fakeNames{names: map[uint16]string{2: "默认会员", 3: "VIP"}},
	)
	got, err := s.Summary(context.Background(), User{
		ID: 7, VipEndAt: &vipEnd, Points: 100, InviteCode: "abc",
		Portrait: "/p.png", PortraitThumb: "/t.png",
	})
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if got.PrimaryGroup != (Group{ID: 3, Name: "VIP"}) {
		t.Fatalf("PrimaryGroup = %+v, want {3 VIP}", got.PrimaryGroup)
	}
	if !reflect.DeepEqual(got.Groups, []Group{{ID: 3, Name: "VIP"}, {ID: 2, Name: "默认会员"}}) {
		t.Fatalf("Groups = %+v", got.Groups)
	}
	if got.VipEndAt == nil || *got.VipEndAt != "2030-01-02 03:04:05" {
		t.Fatalf("VipEndAt = %v, want 2030-01-02 03:04:05", got.VipEndAt)
	}
	if got.Points != 100 || got.InviteCode != "abc" || got.Portrait != "/p.png" || got.PortraitThumb != "/t.png" {
		t.Fatalf("summary fields = %+v", got)
	}
}

func TestSummaryVipEndAtNil(t *testing.T) {
	s := New(nil, fakeAccess{effective: []uint16{2}, primary: 2}, fakeNames{names: map[uint16]string{2: "默认会员"}})
	got, err := s.Summary(context.Background(), User{ID: 7})
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if got.VipEndAt != nil {
		t.Fatalf("VipEndAt = %v, want nil", got.VipEndAt)
	}
}

func TestSummaryPrimaryGroupNotInEffectiveGroups(t *testing.T) {
	// primary id not among the effective ids → primary name is empty (v11's
	// primaryName loop finds no match).
	s := New(nil, fakeAccess{effective: []uint16{2}, primary: 3}, fakeNames{names: map[uint16]string{2: "默认会员"}})
	got, err := s.Summary(context.Background(), User{ID: 7})
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if got.PrimaryGroup != (Group{ID: 3, Name: ""}) {
		t.Fatalf("PrimaryGroup = %+v, want {3 \"\"}", got.PrimaryGroup)
	}
}

func TestSummaryAccessErrorPropagates(t *testing.T) {
	s := New(nil, fakeAccess{err: errors.New("access down")}, fakeNames{})
	if _, err := s.Summary(context.Background(), User{ID: 7}); err == nil {
		t.Fatalf("Summary = nil, want error")
	}
}

func TestSummaryNamesErrorPropagates(t *testing.T) {
	s := New(nil, fakeAccess{effective: []uint16{2}, primary: 2}, fakeNames{err: errors.New("names down")})
	if _, err := s.Summary(context.Background(), User{ID: 7}); err == nil {
		t.Fatalf("Summary = nil, want error")
	}
}

func TestNilAccessFailsSummary(t *testing.T) {
	s := New(nil, nil, nil)
	if _, err := s.Summary(context.Background(), User{ID: 7}); err == nil {
		t.Fatalf("Summary with nil access = nil, want error")
	}
}

func TestNilStoreFailsUpdate(t *testing.T) {
	s := New(nil, nil, nil)
	if err := s.UpdateProfile(context.Background(), User{ID: 7}, map[string]any{"nick_name": "x"}); err == nil {
		t.Fatalf("UpdateProfile with nil store = nil, want error")
	}
}

func TestCode(t *testing.T) {
	wantCode(t, ErrValidationFailed, CodeValidationFailed)
	if Code(errors.New("other")) != "" {
		t.Fatalf("Code(unknown) != empty")
	}
}
