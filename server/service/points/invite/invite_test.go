package invite

import (
	"context"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

// newLedgerSvc builds a real in-memory points ledger (the same ledger.Service
// the integrator wires) so the invite slices exercise the actual idempotency /
// not_found / insufficient-balance semantics of the 18-domain entry point.
func newLedgerSvc() (*ledger.Service, *ledger.MemoryStore) {
	store := ledger.NewMemoryStore()
	return ledger.New(store, nil, nil), store
}

// TestUnknownBizRejected locks the negative acceptance "unknown biz 拒绝": the
// ledger's whitelist rejects any unregistered biz_type with
// points_biz_type_invalid and writes nothing. The invite slices only ever pass
// the four registered BizInvite* constants, so this gate cannot be bypassed by
// this package.
func TestUnknownBizRejected(t *testing.T) {
	ctx := context.Background()
	svc, store := newLedgerSvc()
	store.SeedUser(1, 0, 0)

	_, err := svc.Record(ctx, 1, "unknown_type", "k", 10, "", "")
	if ledger.Code(err) != "points_biz_type_invalid" {
		t.Fatalf("Record(unknown_type) = %v, want points_biz_type_invalid", err)
	}
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0 after a rejected biz type", store.RowCount())
	}
}
