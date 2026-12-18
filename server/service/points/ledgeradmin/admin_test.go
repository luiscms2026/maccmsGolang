package ledgeradmin

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

// ——— test doubles ———

// stubAuth is a deterministic Authorizer: fn returns nil to grant, or a
// non-nil error to deny; calls counts every Assert for the "store not touched"
// assertions.
type stubAuth struct {
	fn    func(Permission) error
	calls int
}

func (a *stubAuth) Assert(_ context.Context, p Permission) error {
	a.calls++
	if a.fn != nil {
		return a.fn(p)
	}
	return nil
}

func allowAuth() *stubAuth { return &stubAuth{fn: func(Permission) error { return nil }} }
func denyAuth() *stubAuth {
	return &stubAuth{fn: func(Permission) error { return errors.New("denied") }}
}

// seedRow seeds one points_log row with sensible defaults for the common cases.
func seedRow(m *MemoryStore, id, uid int64, bizType, remark, createdAt string) {
	m.Seed(SeedRow{
		ID:           id,
		UserID:       uid,
		Delta:        5,
		BalanceAfter: 5,
		BizType:      bizType,
		Remark:       remark,
		CreatedAt:    createdAt,
	})
}

func lvl(n int) *int { return &n }

// ——— AdminLedger filters ———

// TestAdminLedgerFiltersByUserID locks the user_id filter: only the target
// user's rows come back.
func TestAdminLedgerFiltersByUserID(t *testing.T) {
	m := NewMemoryStore()
	seedRow(m, 1, 1, ledger.BizSignIn, "", "2026-12-17 09:00:00")
	seedRow(m, 2, 2, ledger.BizSignIn, "", "2026-12-17 10:00:00")
	svc := New(m, allowAuth())

	got, err := svc.AdminLedger(context.Background(), Filter{UserID: int64p(1), Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("AdminLedger: %v", err)
	}
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0].UserID != 1 {
		t.Fatalf("user_id=1: total=%d items=%d, want 1/1 for uid 1", got.Total, len(got.Items))
	}
}

// TestAdminLedgerFiltersByBizType locks the biz_type filter: an empty value
// returns every type, a specific type only that type.
func TestAdminLedgerFiltersByBizType(t *testing.T) {
	m := NewMemoryStore()
	seedRow(m, 1, 1, ledger.BizSignIn, "", "2026-12-17 09:00:00")
	seedRow(m, 2, 1, ledger.BizTaskReward, "", "2026-12-17 10:00:00")
	svc := New(m, allowAuth())

	all, err := svc.AdminLedger(context.Background(), Filter{Page: 1, PerPage: 20})
	if err != nil || all.Total != 2 {
		t.Fatalf("all: total=%d err=%v, want 2", all.Total, err)
	}

	got, err := svc.AdminLedger(context.Background(), Filter{BizType: ledger.BizSignIn, Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("AdminLedger: %v", err)
	}
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0].BizType != ledger.BizSignIn {
		t.Fatalf("biz_type=sign_in: total=%d items=%d, want 1/1", got.Total, len(got.Items))
	}
}

// TestAdminLedgerFiltersByCommissionLevel locks the issue #822 commission_level
// filter: it only matches invite_commission rows of the requested level (native
// remarks prefix or migrated v10 type = 3+level), never other rows.
func TestAdminLedgerFiltersByCommissionLevel(t *testing.T) {
	m := NewMemoryStore()
	seedRow(m, 1, 1, ledger.BizInviteCommission, "1级分销佣金：来自会员#5消费100积分", "2026-12-17 09:00:00")
	seedRow(m, 2, 1, ledger.BizInviteCommission, "2级分销佣金：来自会员#5消费100积分", "2026-12-17 10:00:00")
	// migrated v10 row: level read from type = 3 + 3.
	m.Seed(SeedRow{ID: 3, UserID: 1, Delta: 8, BalanceAfter: 8, BizType: ledger.BizInviteCommission, BizID: "v10:plog:42", Remark: "v10 raw text", Type: 6, CreatedAt: "2026-12-17 11:00:00"})
	seedRow(m, 4, 1, ledger.BizSignIn, "", "2026-12-17 12:00:00")
	svc := New(m, allowAuth())

	got, err := svc.AdminLedger(context.Background(), Filter{CommissionLevel: lvl(2), Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("AdminLedger: %v", err)
	}
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0].ID != 2 {
		t.Fatalf("commission_level=2: total=%d items=%v, want only id 2", got.Total, got.Items)
	}

	// level 3 matches only the migrated row.
	got3, err := svc.AdminLedger(context.Background(), Filter{CommissionLevel: lvl(3), Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("AdminLedger lvl3: %v", err)
	}
	if got3.Total != 1 || got3.Items[0].ID != 3 {
		t.Fatalf("commission_level=3: total=%d items=%v, want only id 3", got3.Total, got3.Items)
	}
}

// TestAdminLedgerDateRangeInclusive locks the inclusive [start 00:00:00, end
// 23:59:59] created_at window.
func TestAdminLedgerDateRangeInclusive(t *testing.T) {
	m := NewMemoryStore()
	seedRow(m, 1, 1, ledger.BizSignIn, "", "2026-12-16 23:59:59")
	seedRow(m, 2, 1, ledger.BizSignIn, "", "2026-12-17 00:00:00")
	seedRow(m, 3, 1, ledger.BizSignIn, "", "2026-12-17 23:59:59")
	seedRow(m, 4, 1, ledger.BizSignIn, "", "2026-12-18 00:00:00")
	svc := New(m, allowAuth())

	got, err := svc.AdminLedger(context.Background(), Filter{StartDate: "2026-12-17", EndDate: "2026-12-17", Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("AdminLedger: %v", err)
	}
	if got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("date range: total=%d items=%d, want 2/2", got.Total, len(got.Items))
	}
	for _, e := range got.Items {
		if e.CreatedAt < "2026-12-17 00:00:00" || e.CreatedAt > "2026-12-17 23:59:59" {
			t.Fatalf("date range leaked %q", e.CreatedAt)
		}
	}
}

// TestAdminLedgerPagination locks page/per_page: rows are ordered id desc, the
// total counts every match (not just the page), and the page/per_page echo back.
func TestAdminLedgerPagination(t *testing.T) {
	m := NewMemoryStore()
	for i := int64(1); i <= 5; i++ {
		seedRow(m, i, 1, ledger.BizSignIn, "", "2026-12-17 09:00:00")
	}
	svc := New(m, allowAuth())

	p1, err := svc.AdminLedger(context.Background(), Filter{Page: 1, PerPage: 2})
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if p1.Total != 5 || len(p1.Items) != 2 || p1.Items[0].ID != 5 || p1.Items[1].ID != 4 {
		t.Fatalf("page 1: total=%d items=%v, want total 5, ids [5,4]", p1.Total, p1.Items)
	}
	if p1.Page != 1 || p1.PerPage != 2 {
		t.Fatalf("page 1 echo = %d/%d, want 1/2", p1.Page, p1.PerPage)
	}

	p3, err := svc.AdminLedger(context.Background(), Filter{Page: 3, PerPage: 2})
	if err != nil {
		t.Fatalf("page 3: %v", err)
	}
	if p3.Total != 5 || len(p3.Items) != 1 || p3.Items[0].ID != 1 {
		t.Fatalf("page 3: total=%d items=%v, want total 5, ids [1]", p3.Total, p3.Items)
	}

	p4, err := svc.AdminLedger(context.Background(), Filter{Page: 4, PerPage: 2})
	if err != nil {
		t.Fatalf("page 4: %v", err)
	}
	if p4.Total != 5 || len(p4.Items) != 0 {
		t.Fatalf("page 4: total=%d items=%d, want total 5, empty page", p4.Total, len(p4.Items))
	}
}

// TestAdminLedgerCommissionLevelOutput verifies each invite_commission item
// carries its derived level and non-commission items carry nil.
func TestAdminLedgerCommissionLevelOutput(t *testing.T) {
	m := NewMemoryStore()
	seedRow(m, 1, 1, ledger.BizInviteCommission, "2级分销佣金：来自会员#5消费100积分", "2026-12-17 09:00:00")
	seedRow(m, 2, 1, ledger.BizSignIn, "", "2026-12-17 10:00:00")
	svc := New(m, allowAuth())

	got, err := svc.AdminLedger(context.Background(), Filter{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("AdminLedger: %v", err)
	}
	if got.Items[0].ID != 2 || got.Items[0].CommissionLevel != nil {
		t.Fatalf("sign_in item level = %v, want nil", got.Items[0].CommissionLevel)
	}
	if got.Items[1].CommissionLevel == nil || *got.Items[1].CommissionLevel != 2 {
		t.Fatalf("invite_commission level = %v, want 2", got.Items[1].CommissionLevel)
	}
}

// ——— validation ———

// TestAdminLedgerValidation locks the cross-field rules: page < 1, per_page
// out of range, an unpaired/inverted/unparseable date range and an out-of-range
// commission_level all map to validation_failed (422).
func TestAdminLedgerValidation(t *testing.T) {
	m := NewMemoryStore()
	svc := New(m, allowAuth())
	cases := []struct {
		name string
		f    Filter
	}{
		{"page 0", Filter{Page: 0, PerPage: 20}},
		{"per_page 0", Filter{Page: 1, PerPage: 0}},
		{"per_page 101", Filter{Page: 1, PerPage: 101}},
		{"start without end", Filter{StartDate: "2026-12-17", Page: 1, PerPage: 20}},
		{"end without start", Filter{EndDate: "2026-12-17", Page: 1, PerPage: 20}},
		{"inverted", Filter{StartDate: "2026-12-18", EndDate: "2026-12-17", Page: 1, PerPage: 20}},
		{"unparseable date", Filter{StartDate: "not-a-date", EndDate: "2026-12-17", Page: 1, PerPage: 20}},
		{"commission_level 0", Filter{CommissionLevel: lvl(0), Page: 1, PerPage: 20}},
		{"commission_level 4", Filter{CommissionLevel: lvl(4), Page: 1, PerPage: 20}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.AdminLedger(context.Background(), tc.f)
			if !errors.Is(err, ErrValidationFailed) || Code(err) != CodeValidationFailed {
				t.Fatalf("err = %v (code %q), want validation_failed", err, Code(err))
			}
		})
	}
}

// ——— authorization ———

// TestAdminLedgerPermissionDenied locks the fail-closed boundary: a denied (or
// nil) authorizer returns ErrForbidden before any store access.
func TestAdminLedgerPermissionDenied(t *testing.T) {
	m := NewMemoryStore()
	seedRow(m, 1, 1, ledger.BizSignIn, "", "2026-12-17 09:00:00")

	// A denied authorizer short-circuits before the store is read.
	denied, err := New(m, denyAuth()).AdminLedger(context.Background(), Filter{Page: 1, PerPage: 20})
	if !errors.Is(err, ErrForbidden) || Code(err) != CodeForbidden {
		t.Fatalf("denied err = %v (code %q), want forbidden", err, Code(err))
	}
	_ = denied

	// A nil authorizer fails closed too.
	if _, err := New(m, nil).AdminLedger(context.Background(), Filter{Page: 1, PerPage: 20}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("nil auth err = %v, want ErrForbidden", err)
	}
}

// TestAdminDeleteLedgerPermissionDenied locks the delete-side fail-closed
// boundary and that a denied delete leaves rows untouched.
func TestAdminDeleteLedgerPermissionDenied(t *testing.T) {
	m := NewMemoryStore()
	seedRow(m, 1, 1, ledger.BizSignIn, "", "2026-12-17 09:00:00")
	auth := denyAuth()

	if _, err := New(m, auth).AdminDeleteLedger(context.Background(), DeleteTarget{IDs: []int64{1}}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("denied delete err = %v, want ErrForbidden", err)
	}
	if m.RowCount() != 1 {
		t.Fatalf("denied delete removed rows: count=%d, want 1", m.RowCount())
	}
}

// ——— decode ———

// TestDecodeAdminLedgerQueryUnknownKey locks the v11 array_diff_key rejection:
// any key outside the whitelist is ErrUnknownKey → 422.
func TestDecodeAdminLedgerQueryUnknownKey(t *testing.T) {
	_, err := DecodeAdminLedgerQuery(map[string]string{"foo": "1"})
	if !errors.Is(err, ErrUnknownKey) || Code(err) != CodeValidationFailed {
		t.Fatalf("unknown key err = %v (code %q), want ErrUnknownKey/validation_failed", err, Code(err))
	}
}

// TestDecodeAdminLedgerQueryFieldRules locks the strict field parsing.
func TestDecodeAdminLedgerQueryFieldRules(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]string
		want   error
	}{
		{"user_id zero", map[string]string{"user_id": "0"}, ErrBadUserID},
		{"user_id text", map[string]string{"user_id": "abc"}, ErrBadUserID},
		{"user_id fraction", map[string]string{"user_id": "1.5"}, ErrBadUserID},
		{"biz_type long", map[string]string{"biz_type": "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}, ErrBadBizType},
		{"commission_level 4", map[string]string{"commission_level": "4"}, ErrBadCommissionLevel},
		{"page 0", map[string]string{"page": "0"}, ErrBadPage},
		{"per_page 101", map[string]string{"per_page": "101"}, ErrBadPerPage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeAdminLedgerQuery(tc.params)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}

	// Defaults are applied when the keys are absent.
	f, err := DecodeAdminLedgerQuery(map[string]string{})
	if err != nil || f.Page != 1 || f.PerPage != DefaultPerPage {
		t.Fatalf("defaults: f=%+v err=%v, want page 1 per_page 20", f, err)
	}
}

// TestDecodeDeleteTarget locks the BatchDeleteTarget::parse shape.
func TestDecodeDeleteTarget(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		want error
	}{
		{"not object", []byte(`[1,2]`), ErrDeleteNotObject},
		{"empty keys", []byte(`{}`), ErrDeleteKeys},
		{"both keys", []byte(`{"ids":[1],"all":true}`), ErrDeleteKeys},
		{"unknown key", []byte(`{"foo":1}`), ErrDeleteKeys},
		{"all false", []byte(`{"all":false}`), ErrDeleteAll},
		{"all string", []byte(`{"all":"true"}`), ErrDeleteAll},
		{"ids empty", []byte(`{"ids":[]}`), ErrDeleteIDs},
		{"ids object", []byte(`{"ids":{"a":1}}`), ErrDeleteIDs},
		{"ids float", []byte(`{"ids":[1.5]}`), ErrDeleteIDs},
		{"ids zero", []byte(`{"ids":[0]}`), ErrDeleteIDs},
		{"ids negative", []byte(`{"ids":[-1]}`), ErrDeleteIDs},
		{"ids string", []byte(`{"ids":["1"]}`), ErrDeleteIDs},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeDeleteTarget(tc.raw)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}

	got, err := DecodeDeleteTarget([]byte(`{"ids":[3,1,3,2]}`))
	if err != nil {
		t.Fatalf("valid ids: %v", err)
	}
	if got.All || len(got.IDs) != 3 || got.IDs[0] != 3 || got.IDs[1] != 1 || got.IDs[2] != 2 {
		t.Fatalf("decoded ids = %+v, want de-duped [3,1,2]", got)
	}

	all, err := DecodeDeleteTarget([]byte(`{"all":true}`))
	if err != nil || !all.All || all.IDs != nil {
		t.Fatalf("decoded all = %+v (err=%v), want All=true", all, err)
	}
}

// ——— delete ———

// TestAdminDeleteLedgerIDs locks the ids path: exactly the requested rows are
// deleted, absent ids are skipped, and the deleted count is the rows actually
// removed.
func TestAdminDeleteLedgerIDs(t *testing.T) {
	m := NewMemoryStore()
	for i := int64(1); i <= 4; i++ {
		seedRow(m, i, 1, ledger.BizSignIn, "", "2026-12-17 09:00:00")
	}
	svc := New(m, allowAuth())

	n, err := svc.AdminDeleteLedger(context.Background(), DeleteTarget{IDs: []int64{1, 3, 99}})
	if err != nil {
		t.Fatalf("AdminDeleteLedger: %v", err)
	}
	if n != 2 {
		t.Fatalf("deleted = %d, want 2", n)
	}
	if m.RowCount() != 2 {
		t.Fatalf("remaining rows = %d, want 2", m.RowCount())
	}
	// rows 2 and 4 survive.
	got, err := svc.AdminLedger(context.Background(), Filter{Page: 1, PerPage: 20})
	if err != nil || got.Total != 2 || got.Items[0].ID != 4 || got.Items[1].ID != 2 {
		t.Fatalf("after delete: total=%d items=%v err=%v, want ids [4,2]", got.Total, got.Items, err)
	}
}

// TestAdminDeleteLedgerAll locks the all path: every row is removed.
func TestAdminDeleteLedgerAll(t *testing.T) {
	m := NewMemoryStore()
	for i := int64(1); i <= 5; i++ {
		seedRow(m, i, 1, ledger.BizSignIn, "", "2026-12-17 09:00:00")
	}
	svc := New(m, allowAuth())

	n, err := svc.AdminDeleteLedger(context.Background(), DeleteTarget{All: true})
	if err != nil {
		t.Fatalf("AdminDeleteLedger(all): %v", err)
	}
	if n != 5 {
		t.Fatalf("deleted = %d, want 5", n)
	}
	if m.RowCount() != 0 {
		t.Fatalf("remaining rows = %d, want 0", m.RowCount())
	}
}

// TestAdminDeleteLedgerFaultInjection locks the 「注入流水失败不落删」 negative:
// a store delete failure propagates and deletes nothing (all-or-nothing).
func TestAdminDeleteLedgerFaultInjection(t *testing.T) {
	m := NewMemoryStore()
	for i := int64(1); i <= 3; i++ {
		seedRow(m, i, 1, ledger.BizSignIn, "", "2026-12-17 09:00:00")
	}
	m.deleteErr = errors.New("boom")
	svc := New(m, allowAuth())

	if _, err := svc.AdminDeleteLedger(context.Background(), DeleteTarget{IDs: []int64{1, 2}}); err == nil {
		t.Fatalf("delete with injected failure returned nil error")
	}
	if m.RowCount() != 3 {
		t.Fatalf("injected failure deleted rows: count=%d, want 3", m.RowCount())
	}
}

// ——— commission level helper ———

// TestCommissionLevelOf pins the level derivation for native, migrated and
// non-commission rows.
func TestCommissionLevelOf(t *testing.T) {
	if lvl := commissionLevelOf(ledger.BizSignIn, "", "2级分销佣金：x", 1); lvl != nil {
		t.Fatalf("non-commission level = %v, want nil", lvl)
	}
	if lvl := commissionLevelOf(ledger.BizInviteCommission, "", "2级分销佣金：来自会员#5消费100积分", 1); lvl == nil || *lvl != 2 {
		t.Fatalf("native level = %v, want 2", lvl)
	}
	if lvl := commissionLevelOf(ledger.BizInviteCommission, "v10:plog:42", "raw", 6); lvl == nil || *lvl != 3 {
		t.Fatalf("migrated level = %v, want 3", lvl)
	}
	if lvl := commissionLevelOf(ledger.BizInviteCommission, "", "无前缀备注", 1); lvl != nil {
		t.Fatalf("unrecognized commission level = %v, want nil", lvl)
	}
}

func int64p(v int64) *int64 { return &v }
