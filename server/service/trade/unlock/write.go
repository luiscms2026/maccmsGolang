// The D09 content-unlock write half (v11 ContentUnlockService::unlock) lives
// in this file, built on top of the scope rules in unlock.go: the
// already-unlocked idempotent fast path, the content-row existence check
// (not_found 404), the coordinate validation (validation_failed 422), the
// not-chargeable rejection (validation_failed 422), the points deduction
// through the 18-domain ledger (biz_type content_unlock) and the
// content_unlock purchase-record insert guarded by the
// (user, mid, dimension, target_id, sid, nid) unique key.
//
// Still the integrator's job (待联调): the GORM adapters for ContentRowLookup
// and Store, the real 18-domain ledger wiring, the down-quota exchange, the
// invite-commission hook and the `buy` access log. Those boundaries are the
// ContentRowLookup / Store / Ledger interfaces below.
package unlock

import (
	"context"
	"errors"
	"strconv"
)

// BizContentUnlock is the v11 PointsBizTypeRegistry key the unlock deduction is
// recorded under (PointsBizTypeRegistry::CONTENT_UNLOCK). It is mirrored here
// (not imported from the 18-domain ledger) so the package's persistence
// boundary stays dependency-free; the integrator's ledger adapter maps 1:1.
const BizContentUnlock = "content_unlock"

// UnlockRemark is the v11 points-log remark for an unlock deduction
// (ContentUnlockService::unlock passes the literal '内容权限购买').
const UnlockRemark = "内容权限购买"

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1 (not_found -> 404,
// validation_failed -> 422).
const (
	// CodeNotFound is the v11 machine code for an absent content row. HTTP 404.
	CodeNotFound = "not_found"
	// CodeValidationFailed is the v11 machine code for invalid coordinates or
	// a not-chargeable content/dimension. HTTP 422.
	CodeValidationFailed = "validation_failed"
)

// Sentinel errors returned by the write path. They are returned directly
// (unwrapped) so callers can use errors.Is; Code/HTTPStatus map them back to
// their v11 machine codes. Ledger failures (points_insufficient_balance,
// not_found, ...) are propagated verbatim and are the 18-domain's to map.
var (
	// ErrUnknownTarget is returned when mid is unknown or the mid:dimension
	// cross product is not purchasable (e.g. art:play). It mirrors v11's
	// InvalidArgumentException and has no machine code — the HTTP validate
	// layer gates mid/dimension membership before this call, so reaching here
	// is a programming error, not a client rejection.
	ErrUnknownTarget = errors.New("unlock: unknown content unlock target")
	// ErrNotFound is returned when the content row does not exist. It maps to
	// the v11 machine code not_found (404).
	ErrNotFound = errors.New("unlock: content not found")
	// ErrCoordinatesInvalid is returned when the per-episode coordinate does
	// not name a real episode/page/chapter. It maps to validation_failed (422).
	ErrCoordinatesInvalid = errors.New("unlock: coordinates invalid")
	// ErrNotChargeable is returned when the resolved price is <= 0 (the
	// content/dimension is not chargeable). It maps to validation_failed (422).
	ErrNotChargeable = errors.New("unlock: not chargeable")
	// ErrNotWired is a programming-error guard: Unlock was called with a
	// missing scope/contentRow/store/ledger dependency. It has no v11 machine
	// code — it never reaches a client.
	ErrNotWired = errors.New("unlock: write path not wired")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's sentinels. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrCoordinatesInvalid), errors.Is(err, ErrNotChargeable):
		return CodeValidationFailed
	default:
		return ""
	}
}

// HTTPStatus returns the v11 HTTP status for err (404 for a missing content
// row, 422 for invalid coordinates or a not-chargeable target), or 0 when err
// is not one of this package's sentinels.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrNotFound):
		return 404
	case errors.Is(err, ErrCoordinatesInvalid), errors.Is(err, ErrNotChargeable):
		return 422
	default:
		return 0
	}
}

// ContentRowLookup fetches the price columns of one content row by
// (mid, targetID), mirroring v11 ContentUnlockService::unlock's
// `Db::name($mid)->where('id', $targetId)->field(PRICE_ROW_COLUMNS)->find()`.
// The returned PriceRow carries the columns resolvePrice reads (vod:
// points/points_play/points_down; art/manga: points/points_detail). A nil
// result with a nil error means the content row does not exist — the service
// maps that to ErrNotFound (not_found 404).
type ContentRowLookup func(ctx context.Context, mid string, targetID uint32) (*PriceRow, error)

// Ledger is the 18-domain points-ledger entry point consumed by the unlock
// transaction. The integrator wires the real PointsLedgerService; tests use the
// real ledger backed by its MemoryStore (through a thin adapter) so the
// idempotency-replay and insufficient-balance semantics exercised are the real
// ones, not a fake. Its errors (points_insufficient_balance, not_found, ...)
// are propagated verbatim by this package and are the 18-domain's to map.
type Ledger interface {
	// Record writes one signed points change keyed idempotently by
	// idempotencyKey (the caller's scope-unique key; the 18-domain ledger
	// prefixes biz type + uid). It returns the committed row id and whether
	// the key had already committed (Replayed=true — no deduction happened).
	Record(ctx context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (LedgerRecord, error)
}

// LedgerRecord is the outcome of a ledger deduction for the unlock flow.
type LedgerRecord struct {
	// ID is the committed points_log row id (the original row on a replay).
	ID int64
	// Replayed is true when the idempotency key had already committed: no
	// points were deducted this call and no content_unlock row is written.
	Replayed bool
}

// UnlockRequest carries the validated inputs for the atomic unlock transaction.
// It is produced by UnlockService.Unlock and consumed by Store.Unlock.
type UnlockRequest struct {
	UserID         int64
	Mid            string
	Dimension      string
	TargetID       uint32
	Sid            int   // normalized coordinate (0 for whole-content)
	Nid            int   // normalized coordinate (0 for whole-content / art)
	Points         int64 // resolved price (> 0)
	IdempotencyKey string
}

// UnlockOutcome is the result of one committed unlock transaction.
type UnlockOutcome struct {
	// Replayed is true when the ledger deduction hit an already-committed key:
	// no points were deducted and no content_unlock row was written.
	Replayed bool
	// Points is the resolved price echoed back (the service zeroes it in the
	// response when Replayed is true, matching v11's `$idempotentReplay ? 0 :
	// $price`).
	Points int64
	// LedgerID is the committed points_log row id (the original row on a
	// replay). It is the id the integrator hands to the invite-commission hook
	// after a fresh deduction.
	LedgerID int64
}

// UnlockResult is the public outcome of a committed unlock, mirroring the v11
// unlock() response body exactly: {unlocked, points, already}. Points is 0
// whenever already is true (fast path or idempotent replay).
type UnlockResult struct {
	Unlocked bool
	Points   int64
	Already  bool
}

// UnlockService implements the D09 content-unlock write path on top of the
// scope-rules Service (which carries the PointsType / ArtRowLookup /
// EpisodeExists hooks and owns ValidDimension / Coordinates / CoordinateExists
// / ResolvePrice).
type UnlockService struct {
	scope      *Service
	contentRow ContentRowLookup
	store      Store
	ledger     Ledger
}

// NewUnlockService wires the write path on top of scope (the existing
// scope-rules Service). contentRow, store and ledger must be non-nil; a nil
// scope is detected at call time as ErrNotWired. The scope Service is where the
// ArtRowLookup / EpisodeExists / PointsType hooks are already injected, so the
// write path reuses the exact same scope decisions the read path does.
func NewUnlockService(scope *Service, contentRow ContentRowLookup, store Store, ledger Ledger) *UnlockService {
	return &UnlockService{scope: scope, contentRow: contentRow, store: store, ledger: ledger}
}

// Unlock implements v11 ContentUnlockService::unlock (the in-scope subset: the
// down-quota exchange and the invite-commission hook are left to the
// integrator). Flow:
//
//  1. validate the mid:dimension target (unknown -> ErrUnknownTarget);
//  2. normalize coordinates once and run the already-unlocked fast path
//     (already bought -> {unlocked:true, points:0, already:true}, before any
//     content lookup);
//  3. look up the content row (absent -> ErrNotFound / not_found 404);
//  4. validate the coordinate exists (per-episode only; invalid ->
//     ErrCoordinatesInvalid / validation_failed 422);
//  5. resolve the price (<= 0 -> ErrNotChargeable / validation_failed 422);
//  6. run the atomic Store.Unlock transaction: deduct through the ledger
//     (idempotent on the content-unlock key) and insert the content_unlock row
//     on a fresh deduction.
//
// The response's already/points reflect the ledger's idempotent-replay flag,
// so a concurrent loser reports already=true/points=0 rather than a deduction
// that never happened (v11 阶段 19N 并发验收口径).
func (s *UnlockService) Unlock(ctx context.Context, userID int64, mid, dimension string, targetID uint32, sid, nid int) (*UnlockResult, error) {
	if s.scope == nil || s.contentRow == nil || s.store == nil || s.ledger == nil {
		return nil, ErrNotWired
	}
	if !ValidDimension(mid, dimension) {
		return nil, ErrUnknownTarget
	}

	// 1. Normalize once; the already-unlocked read and the write share the
	// same normalization (v11 isUnlocked and unlockRecordId both call
	// coordinates()).
	normSid, normNid := s.scope.Coordinates(mid, dimension, sid, nid)

	// 2. Already-unlocked fast path (v11 checks isUnlocked before the content
	// row lookup, so a previously-bought target whose content was later deleted
	// still reports already=true).
	unlocked, err := s.store.IsUnlocked(ctx, userID, mid, dimension, targetID, normSid, normNid)
	if err != nil {
		return nil, err
	}
	if unlocked {
		return &UnlockResult{Unlocked: true, Points: 0, Already: true}, nil
	}

	// 3. Content row existence.
	row, err := s.contentRow(ctx, mid, targetID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}

	// 4. Coordinate existence (raw sid/nid, matching v11 coordinatesExist's
	// own short-circuits).
	exists, err := s.scope.CoordinateExists(ctx, mid, dimension, targetID, sid, nid)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrCoordinatesInvalid
	}

	// 5. Resolve price.
	price := int64(s.scope.ResolvePrice(mid, dimension, *row))
	if price <= 0 {
		return nil, ErrNotChargeable
	}

	// 6. Atomic transaction.
	req := UnlockRequest{
		UserID:         userID,
		Mid:            mid,
		Dimension:      dimension,
		TargetID:       targetID,
		Sid:            normSid,
		Nid:            normNid,
		Points:         price,
		IdempotencyKey: BuildUnlockKey(mid, dimension, targetID, normSid, normNid),
	}

	out, err := s.store.Unlock(ctx, req, s.ledger)
	if err != nil {
		return nil, err
	}

	points := out.Points
	if out.Replayed {
		points = 0
	}
	return &UnlockResult{Unlocked: true, Points: points, Already: out.Replayed}, nil
}

// BuildUnlockKey builds the v11 content-unlock idempotency key (also passed as
// the points-log biz_id): `mid:dimension:targetId`, with `:sid:nid` appended
// only when the coordinate is per-episode (non-zero). This is the caller key
// handed to ledger.Record; the 18-domain ledger prefixes biz type + uid. It is
// also the single authority for the shape shared by the already-unlocked read
// and the write.
func BuildUnlockKey(mid, dimension string, targetID uint32, sid, nid int) string {
	base := mid + ":" + dimension + ":" + strconv.FormatUint(uint64(targetID), 10)
	if sid > 0 || nid > 0 {
		return base + ":" + strconv.Itoa(sid) + ":" + strconv.Itoa(nid)
	}
	return base
}
