// Package t47 is the D09 「卡密」 cross-module integration slice. It wires the
// read-only cards redeem service (service/trade/cards) to the real 18-domain
// points ledger (service/points/ledger) and verifies the two v11 facts the task
// names — the face-value (`money`) versus redeemable-points (`points`)
// distinction, and the `use_status`/`sale_status` redemption mutual exclusion —
// across that real boundary, not against a stand-in.
//
// The cards package owns the redeem flow and only *declares* its persistence
// and ledger contracts; it ships no ledger implementation. This package
// supplies the one missing piece of glue flagged as 待联调 by the cards slice
// — the adapter that maps cards.Ledger.Credit onto the real ledger's Record —
// and the integration tests that drive cards.Service.Redeem through it. All
// data is synthetic; no database, cache, network or external service is
// touched.
package t47

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

// LedgerRemark is the v11 remark recorded for a card-redeem credit
// (CardService.php:208 — '卡密充值'). The cards contract deliberately leaves
// the remark to the adapter so the 18-domain ledger's Record signature
// (…, bizID, remark) is the single place the user-facing text is chosen.
const LedgerRemark = "卡密充值"

// LedgerAdapter adapts cards.Ledger.Credit to the real points ledger Record.
// It is the production-shaped glue for the cards slice's ledger contract:
//
//	Credit(ctx, userID, bizType="card_redeem",
//	       idempotencyKey="card:<no>", bizID="<no>", points)
//	   -> Record(ctx, int64(userID), bizType, idempotencyKey, points, bizID, remark)
//
// The adapter does not re-model or validate anything: biz-type whitelisting
// (card_redeem is registered in the ledger's PointsBizTypeRegistry) and the
// idempotency-key replay rules stay in the ledger service. A non-nil error is
// returned verbatim so cards.Service's transaction (Store.Consume) rolls the
// card update back, mirroring v11 Db::transaction.
type LedgerAdapter struct {
	Svc *ledger.Service
}

// Credit implements cards.Ledger. points > 0 is guaranteed by the caller
// (cards.Service skips the credit when the card carries no points); the
// userID uint64 -> int64 narrowing is lossless for v11 user ids.
func (a *LedgerAdapter) Credit(ctx context.Context, userID uint64, bizType, idempotencyKey, bizID string, points int64) error {
	_, err := a.Svc.Record(ctx, int64(userID), bizType, idempotencyKey, points, bizID, LedgerRemark)
	return err
}
