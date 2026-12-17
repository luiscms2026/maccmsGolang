package unlock

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

// realLedger adapts the real 18-domain ledger.Service to this package's Ledger
// contract, so the write-path tests exercise the actual idempotency and
// insufficient-balance semantics rather than a fake.
type realLedger struct{ svc *ledger.Service }

func (r realLedger) Record(ctx context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (LedgerRecord, error) {
	e, err := r.svc.Record(ctx, uid, bizType, idempotencyKey, delta, bizID, remark)
	if err != nil {
		return LedgerRecord{}, err
	}
	return LedgerRecord{ID: e.ID, Replayed: e.IdempotentReplay}, nil
}

// fixture wires a scope-rules Service, a content-unlock MemoryStore, a content
// row lookup and the real ledger for the write-path tests.
type fixture struct {
	scope    *Service
	store    *MemoryStore
	ledgerSt *ledger.MemoryStore
	svc      *UnlockService
}

// newFixture builds a fixture. pointsType is the injected PointsType hook;
// artRow/episodeExists are the injected coordinate hooks; contentRow is the
// injected content-row price lookup.
func newFixture(pointsType PointsType, artRow ArtRowLookup, episodeExists EpisodeExists, contentRow ContentRowLookup) *fixture {
	lst := ledger.NewMemoryStore()
	store := NewMemoryStore()
	scope := New(pointsType, artRow, episodeExists)
	svc := NewUnlockService(scope, contentRow, store, realLedger{svc: ledger.New(lst, nil, nil)})
	return &fixture{scope: scope, store: store, ledgerSt: lst, svc: svc}
}

// vodRow is a synthetic whole-content vod content row priced at 100.
func vodRow() ContentRowLookup {
	return func(_ context.Context, mid string, id uint32) (*PriceRow, error) {
		if mid != MidVod || id == 0 {
			return nil, nil
		}
		return &PriceRow{Points: 100, PointsPlay: 50, PointsDown: 70}, nil
	}
}

func TestBuildUnlockKey(t *testing.T) {
	cases := []struct {
		mid, dim string
		targetID uint32
		sid, nid int
		want     string
	}{
		{MidVod, DimensionView, 123, 0, 0, "vod:view:123"},
		{MidVod, DimensionPlay, 123, 1, 7, "vod:play:123:1:7"},
		{MidArt, DimensionView, 9, 0, 0, "art:view:9"},
		{MidManga, DimensionView, 200, 2, 5, "manga:view:200:2:5"},
	}
	for _, c := range cases {
		if got := BuildUnlockKey(c.mid, c.dim, c.targetID, c.sid, c.nid); got != c.want {
			t.Fatalf("BuildUnlockKey(%q,%q,%d,%d,%d) = %q, want %q", c.mid, c.dim, c.targetID, c.sid, c.nid, got, c.want)
		}
	}
}

func TestUnlockUnknownTarget(t *testing.T) {
	f := newFixture(wholeType(), nil, nil, vodRow())
	for _, c := range []struct{ mid, dim string }{
		{"topic", DimensionView}, // unknown mid
		{MidArt, DimensionPlay},  // art has no play dimension
		{MidVod, "weird"},        // unknown dimension
	} {
		_, err := f.svc.Unlock(context.Background(), 42, c.mid, c.dim, 1, 0, 0)
		if !errors.Is(err, ErrUnknownTarget) {
			t.Fatalf("Unlock(%q,%q) err = %v, want ErrUnknownTarget", c.mid, c.dim, err)
		}
		if got := Code(err); got != "" {
			t.Fatalf("Code(ErrUnknownTarget) = %q, want \"\"", got)
		}
		if got := HTTPStatus(err); got != 0 {
			t.Fatalf("HTTPStatus(ErrUnknownTarget) = %d, want 0", got)
		}
	}
	if f.ledgerSt.RowCount() != 0 || f.store.RowCount() != 0 {
		t.Fatalf("unknown target wrote state: ledger=%d unlock=%d, want 0/0", f.ledgerSt.RowCount(), f.store.RowCount())
	}
}

func TestUnlockNotWired(t *testing.T) {
	svc := &UnlockService{}
	if _, err := svc.Unlock(context.Background(), 42, MidVod, DimensionView, 1, 0, 0); !errors.Is(err, ErrNotWired) {
		t.Fatalf("Unlock(not wired) err = %v, want ErrNotWired", err)
	}
}

func TestUnlockContentNotFound(t *testing.T) {
	f := newFixture(wholeType(), nil, nil, vodRow()) // vodRow returns nil for id 0/unknown mid
	f.ledgerSt.SeedUser(42, 1000, 0)

	_, err := f.svc.Unlock(context.Background(), 42, MidVod, DimensionView, 0, 0, 0)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Unlock(missing content) err = %v, want ErrNotFound", err)
	}
	if got := Code(err); got != CodeNotFound {
		t.Fatalf("Code(err) = %q, want %q", got, CodeNotFound)
	}
	if got := HTTPStatus(err); got != 404 {
		t.Fatalf("HTTPStatus(err) = %d, want 404", got)
	}
	if f.ledgerSt.RowCount() != 0 || f.store.RowCount() != 0 {
		t.Fatalf("missing content wrote state: ledger=%d unlock=%d, want 0/0", f.ledgerSt.RowCount(), f.store.RowCount())
	}
}

func TestUnlockNotChargeable(t *testing.T) {
	zero := func(_ context.Context, mid string, id uint32) (*PriceRow, error) {
		return &PriceRow{Points: 0}, nil
	}
	f := newFixture(wholeType(), nil, nil, zero)
	f.ledgerSt.SeedUser(42, 1000, 0)

	_, err := f.svc.Unlock(context.Background(), 42, MidVod, DimensionView, 1, 0, 0)
	if !errors.Is(err, ErrNotChargeable) {
		t.Fatalf("Unlock(price 0) err = %v, want ErrNotChargeable", err)
	}
	if got := Code(err); got != CodeValidationFailed {
		t.Fatalf("Code(err) = %q, want %q", got, CodeValidationFailed)
	}
	if got := HTTPStatus(err); got != 422 {
		t.Fatalf("HTTPStatus(err) = %d, want 422", got)
	}
	if f.ledgerSt.RowCount() != 0 || f.store.RowCount() != 0 {
		t.Fatalf("not-chargeable wrote state: ledger=%d unlock=%d, want 0/0", f.ledgerSt.RowCount(), f.store.RowCount())
	}
}

func TestUnlockCoordinatesInvalid(t *testing.T) {
	// per-episode vod:play; the coordinate (1,7) does not exist.
	episodeExists := func(_ context.Context, id uint32, sid, nid int) (bool, error) {
		return id == 1 && sid == 1 && nid == 5, nil // only (1,5) exists
	}
	row := func(_ context.Context, mid string, id uint32) (*PriceRow, error) {
		if mid != MidVod || id != 1 {
			return nil, nil
		}
		return &PriceRow{Points: 100, PointsPlay: 50}, nil
	}
	f := newFixture(perEpisodeType(), nil, episodeExists, row)
	f.ledgerSt.SeedUser(42, 1000, 0)

	_, err := f.svc.Unlock(context.Background(), 42, MidVod, DimensionPlay, 1, 1, 7)
	if !errors.Is(err, ErrCoordinatesInvalid) {
		t.Fatalf("Unlock(bad coordinates) err = %v, want ErrCoordinatesInvalid", err)
	}
	if got := Code(err); got != CodeValidationFailed {
		t.Fatalf("Code(err) = %q, want %q", got, CodeValidationFailed)
	}
	if got := HTTPStatus(err); got != 422 {
		t.Fatalf("HTTPStatus(err) = %d, want 422", got)
	}
	if f.ledgerSt.RowCount() != 0 || f.store.RowCount() != 0 {
		t.Fatalf("bad coordinates wrote state: ledger=%d unlock=%d, want 0/0", f.ledgerSt.RowCount(), f.store.RowCount())
	}
}

func TestUnlockSuccess(t *testing.T) {
	f := newFixture(wholeType(), nil, nil, vodRow())
	f.ledgerSt.SeedUser(42, 1000, 0)

	res, err := f.svc.Unlock(context.Background(), 42, MidVod, DimensionView, 1, 0, 0)
	if err != nil {
		t.Fatalf("Unlock = %v, want nil", err)
	}
	if !res.Unlocked || res.Already || res.Points != 100 {
		t.Fatalf("Unlock result = %+v, want {unlocked:true points:100 already:false}", res)
	}

	// content_unlock landed with the paid-points snapshot.
	if f.store.RowCount() != 1 {
		t.Fatalf("content_unlock rows = %d, want 1", f.store.RowCount())
	}
	row, ok := f.store.Find(42, MidVod, DimensionView, 1, 0, 0)
	if !ok || row.Points != 100 {
		t.Fatalf("content_unlock row = %+v (ok=%v), want points=100", row, ok)
	}

	// Ledger recorded one content_unlock deduction.
	rows := f.ledgerSt.Rows()
	if len(rows) != 1 {
		t.Fatalf("ledger rows = %d, want 1", len(rows))
	}
	r := rows[0]
	if r.BizType != BizContentUnlock || r.Delta != -100 || r.BizID != "vod:view:1" {
		t.Fatalf("ledger row = %+v, want biz_type=content_unlock delta=-100 biz_id=vod:view:1", r)
	}
	if r.Remark != UnlockRemark {
		t.Fatalf("ledger remark = %q, want %q", r.Remark, UnlockRemark)
	}
	if p, _, _ := f.ledgerSt.Account(42); p != 900 {
		t.Fatalf("balance = %d, want 900", p)
	}
}

func TestUnlockReplayNoRededuct(t *testing.T) {
	f := newFixture(wholeType(), nil, nil, vodRow())
	f.ledgerSt.SeedUser(42, 1000, 0)

	first, err := f.svc.Unlock(context.Background(), 42, MidVod, DimensionView, 1, 0, 0)
	if err != nil {
		t.Fatalf("first Unlock = %v, want nil", err)
	}
	if first.Already {
		t.Fatalf("first Unlock.Already = true, want false")
	}

	// Replay hits the already-unlocked fast path: no second deduction, no
	// second row.
	second, err := f.svc.Unlock(context.Background(), 42, MidVod, DimensionView, 1, 0, 0)
	if err != nil {
		t.Fatalf("replay Unlock = %v, want nil", err)
	}
	if !second.Unlocked || !second.Already || second.Points != 0 {
		t.Fatalf("replay result = %+v, want {unlocked:true points:0 already:true}", second)
	}
	if f.ledgerSt.RowCount() != 1 {
		t.Fatalf("ledger rows = %d after replay, want 1", f.ledgerSt.RowCount())
	}
	if f.store.RowCount() != 1 {
		t.Fatalf("content_unlock rows = %d after replay, want 1", f.store.RowCount())
	}
	if p, _, _ := f.ledgerSt.Account(42); p != 900 {
		t.Fatalf("balance = %d after replay, want 900", p)
	}
}

func TestUnlockInsufficientBalance(t *testing.T) {
	f := newFixture(wholeType(), nil, nil, vodRow())
	f.ledgerSt.SeedUser(42, 50, 0) // price is 100

	_, err := f.svc.Unlock(context.Background(), 42, MidVod, DimensionView, 1, 0, 0)
	if err == nil {
		t.Fatal("Unlock = nil, want insufficient-balance error")
	}
	if got := ledger.Code(err); got != "points_insufficient_balance" {
		t.Fatalf("ledger.Code(err) = %q, want points_insufficient_balance", got)
	}
	// The unlock package does not map the ledger error; it propagates verbatim.
	if got := Code(err); got != "" {
		t.Fatalf("unlock.Code(ledger error) = %q, want \"\"", got)
	}
	if f.ledgerSt.RowCount() != 0 || f.store.RowCount() != 0 {
		t.Fatalf("insufficient balance wrote state: ledger=%d unlock=%d, want 0/0", f.ledgerSt.RowCount(), f.store.RowCount())
	}
	if p, _, _ := f.ledgerSt.Account(42); p != 50 {
		t.Fatalf("balance = %d, want 50", p)
	}
}

func TestUnlockPerEpisodeSuccess(t *testing.T) {
	// per-episode vod:play; coordinate (1,5) exists, price from points_play.
	episodeExists := func(_ context.Context, id uint32, sid, nid int) (bool, error) {
		return id == 1 && sid == 1 && nid == 5, nil
	}
	row := func(_ context.Context, mid string, id uint32) (*PriceRow, error) {
		if mid != MidVod || id != 1 {
			return nil, nil
		}
		return &PriceRow{Points: 100, PointsPlay: 50}, nil
	}
	f := newFixture(perEpisodeType(), nil, episodeExists, row)
	f.ledgerSt.SeedUser(42, 1000, 0)

	res, err := f.svc.Unlock(context.Background(), 42, MidVod, DimensionPlay, 1, 1, 5)
	if err != nil {
		t.Fatalf("Unlock = %v, want nil", err)
	}
	if !res.Unlocked || res.Already || res.Points != 50 {
		t.Fatalf("Unlock result = %+v, want {unlocked:true points:50 already:false}", res)
	}

	// The coordinate is part of the unique key and the idempotency key.
	row2, ok := f.store.Find(42, MidVod, DimensionPlay, 1, 1, 5)
	if !ok || row2.Points != 50 {
		t.Fatalf("content_unlock row = %+v (ok=%v), want sid=1 nid=5 points=50", row2, ok)
	}
	rows := f.ledgerSt.Rows()
	if len(rows) != 1 || rows[0].BizID != "vod:play:1:1:5" || rows[0].Delta != -50 {
		t.Fatalf("ledger rows = %+v, want one -50 row biz_id=vod:play:1:1:5", rows)
	}

	// A different episode of the same content is a different purchase.
	res2, err := f.svc.Unlock(context.Background(), 42, MidVod, DimensionPlay, 1, 1, 6)
	if err == nil {
		// (1,6) does not exist, so this must be rejected, not purchased.
		t.Fatalf("Unlock(1,6) = %+v, want coordinate error", res2)
	}
	if !errors.Is(err, ErrCoordinatesInvalid) {
		t.Fatalf("Unlock(1,6) err = %v, want ErrCoordinatesInvalid", err)
	}
}

func TestUnlockConcurrentSameKey(t *testing.T) {
	f := newFixture(wholeType(), nil, nil, vodRow())
	f.ledgerSt.SeedUser(42, 1000, 0) // enough for one 100 deduction

	var wg sync.WaitGroup
	results := make([]*UnlockResult, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = f.svc.Unlock(context.Background(), 42, MidVod, DimensionView, 1, 0, 0)
		}(i)
	}
	wg.Wait()

	for i := 0; i < 2; i++ {
		if errs[i] != nil {
			t.Fatalf("goroutine %d Unlock = %v, want nil", i, errs[i])
		}
	}

	// Exactly one fresh deduction and one content_unlock row.
	if f.ledgerSt.RowCount() != 1 {
		t.Fatalf("ledger rows = %d after concurrent same-key, want 1", f.ledgerSt.RowCount())
	}
	if f.store.RowCount() != 1 {
		t.Fatalf("content_unlock rows = %d after concurrent same-key, want 1", f.store.RowCount())
	}
	if p, _, _ := f.ledgerSt.Account(42); p != 900 {
		t.Fatalf("balance = %d after concurrent same-key, want 900 (1000-100)", p)
	}

	fresh, already := 0, 0
	for i := 0; i < 2; i++ {
		if results[i].Already {
			already++
			if results[i].Points != 0 {
				t.Fatalf("replay goroutine %d points = %d, want 0", i, results[i].Points)
			}
		} else {
			fresh++
			if results[i].Points != 100 {
				t.Fatalf("fresh goroutine %d points = %d, want 100", i, results[i].Points)
			}
		}
	}
	if fresh != 1 || already != 1 {
		t.Fatalf("concurrent outcomes: fresh=%d already=%d, want 1/1", fresh, already)
	}
}
