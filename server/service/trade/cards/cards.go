// Package cards implements the D09 卡密 slice for the redeem path. It owns
// exactly the two rules named in the task — the face-value (`money`) versus
// redeemable-points (`points`) distinction, and the `use_status`/`sale_status`
// mutual exclusion — together with the anti-probe password check that is part
// of the same v11 `CardService::redeem` flow
// (app/common/service/trade/CardService.php:160-217).
//
// The package is self-contained: persistence is expressed through the Store
// interface, points crediting through the Ledger interface (the 18-domain
// ledger's credit entry — this package only declares the contract), and the
// per-user rate limit through the Limiter interface (the shared
// SocialRateLimiter `assert` entry). Tests run against in-memory fakes with
// synthetic values only; no database, cache, network or real data is involved.
//
// Face value vs points (v11 fact): `card.money` (decimal 12,2) is a display
// reference — the printed "面值" — and is never converted to or credited as
// points. `card.points` (unsigned int) is the value actually credited to the
// ledger on redeem, only when > 0. The two are independent; a card may carry
// money=100.00 while crediting points=5000.
//
// Status mutual exclusion (v11 fact): redeem consumes a card with a
// conditional update `WHERE no=? AND use_status=0` that simultaneously sets
// use_status=1 and sale_status=1 (issue #1266: no "未售出但已使用" state).
// Zero affected rows means another request already consumed the card, so
// concurrent redemptions of the same card yield exactly one success.
//
// Transaction note: v11 runs the conditional card update and the points
// credit in one Db::transaction, so a credit failure rolls the card update
// back. This slice preserves that boundary through Store.Consume: the store
// consumes the card and invokes the supplied credit callback inside the same
// transaction, passing a transaction-bearing context; on callback error it
// rolls back the card update (and reports the credit error unchanged).
package cards

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1 to status responses
// (card_invalid/card_already_used -> 422, too_many_requests -> 429).
const (
	CodeCardInvalid     = "card_invalid"
	CodeCardAlreadyUsed = "card_already_used"
	CodeTooManyRequests = "too_many_requests"
)

// DomainCardRedeem is the rate-limit domain and BizTypeCardRedeem the points
// business type, both mirroring v11 ('card_redeem',
// PointsBizTypeRegistry::CARD_REDEEM).
const (
	DomainCardRedeem  = "card_redeem"
	BizTypeCardRedeem = "card_redeem"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrCardInvalid     = errors.New("cards: card_invalid")
	ErrCardAlreadyUsed = errors.New("cards: card_already_used")
	ErrTooManyRequests = errors.New("cards: too_many_requests")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrCardInvalid):
		return CodeCardInvalid
	case errors.Is(err, ErrCardAlreadyUsed):
		return CodeCardAlreadyUsed
	case errors.Is(err, ErrTooManyRequests):
		return CodeTooManyRequests
	default:
		return ""
	}
}

// phpTrimChars is PHP trim()'s default character list, matching the v11
// `trim($no)` / `trim($password)` inputs.
const phpTrimChars = " \t\n\r\x00\x0B"

// Card is the minimal view of a `card` row needed by the redeem slice
// (database/migrations/20260910000009_create_points_trade_tables.php).
type Card struct {
	No           string // 卡号；`no` 列为 `_ci` 排序规则，查找不分大小写
	PasswordHash string // sha256 十六进制哈希（口令明文只在生成时出现一次）
	Money        string // 面值 decimal(12,2)，仅展示参考，核销不按它入账
	Points       int64  // 可兑换积分，核销时 >0 才入账
	UseStatus    int8   // 0=未使用 1=已使用
	SaleStatus   int8   // 0=未售出 1=已售出
	UserID       uint64 // 使用者 -> user.id，0=未使用
	UsedAt       string // 使用时间（datetime，空=未使用）
}

// RedeemResult is the redeem response, mirroring v11 CardService::redeem's
// `['no' => ..., 'points' => ...]`. No is the canonical stored card number
// (not the caller's input casing) and Points is the value actually credited.
type RedeemResult struct {
	No     string
	Points int64
}

// RateConfig is the card-redeem rate-limit slice of config.pay. Max or Window
// <= 0 means "no limit" (v11 SocialRateLimiter::assert returns early), a
// semantic owned by the limiter implementation, not by this package.
type RateConfig struct {
	Max    int // card_redeem_rate_max
	Window int // card_redeem_rate_window
}

// RateProvider returns the resolved rate config for one request, mirroring
// ConfigService::get('pay') read fresh per call.
type RateProvider func() RateConfig

// Service implements the D09 卡密 redeem slice.
type Service struct {
	store   Store
	ledger  Ledger
	limiter Limiter
	rate    RateProvider
	now     func() time.Time
}

// New returns a Service backed by the given store. store and ledger are
// required (no nil fallback — a missing ledger must not silently drop points);
// a nil limiter never blocks (rate limiting disabled) and a nil rate provider
// yields an unlimited RateConfig, both safe fallbacks. now defaults to
// time.Now.
func New(store Store, ledger Ledger, limiter Limiter, rate RateProvider) *Service {
	if limiter == nil {
		limiter = noopLimiter{}
	}
	if rate == nil {
		rate = func() RateConfig { return RateConfig{} }
	}
	return &Service{
		store:   store,
		ledger:  ledger,
		limiter: limiter,
		rate:    rate,
		now:     time.Now,
	}
}

// Redeem redeems a card for userID, mirroring v11 CardService::redeem:
//
//  1. per-user rate limit (identity = userID, before any card lookup);
//  2. trim no/password;
//  3. case-insensitive card lookup;
//  4. anti-probe check — not-found and wrong-password both yield
//     ErrCardInvalid (no card-number probing);
//  5. already-used fast path yields ErrCardAlreadyUsed;
//  6. conditional update (Store.Consume, WHERE no AND use_status=0) and,
//     when points > 0, the ledger credit in one transaction; zero affected
//     rows yields ErrCardAlreadyUsed (concurrency mutual exclusion).
//
// Transaction: Store.Consume owns the single DB transaction. It runs the
// conditional card update and then invokes the credit callback with a
// transaction-bearing context; if Credit fails it rolls the card update back
// and Redeem returns the credit error verbatim (matching v11 Db::transaction).
func (s *Service) Redeem(ctx context.Context, userID uint64, no, password string) (*RedeemResult, error) {
	rate := s.rate()
	identity := strconv.FormatUint(userID, 10)
	if err := s.limiter.Assert(DomainCardRedeem, identity, rate.Max, rate.Window); err != nil {
		return nil, ErrTooManyRequests
	}

	no = strings.Trim(no, phpTrimChars)
	password = strings.Trim(password, phpTrimChars)

	card, err := s.store.FindByNo(ctx, no)
	if err != nil {
		return nil, err
	}
	if card == nil || !passwordMatches(card.PasswordHash, password) {
		return nil, ErrCardInvalid
	}
	canonicalNo := card.No

	if card.UseStatus == 1 {
		return nil, ErrCardAlreadyUsed
	}

	credit := func(txCtx context.Context) error {
		if card.Points <= 0 {
			return nil
		}
		return s.ledger.Credit(txCtx, userID, BizTypeCardRedeem, "card:"+canonicalNo, canonicalNo, card.Points)
	}

	ok, err := s.store.Consume(ctx, canonicalNo, userID, s.now().Format("2006-01-02 15:04:05"), credit)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrCardAlreadyUsed
	}

	return &RedeemResult{No: canonicalNo, Points: card.Points}, nil
}

// HashPassword returns the sha256 hex digest of a plaintext password, matching
// v11 hash('sha256', $password) storage.
func HashPassword(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// passwordMatches mirrors v11's two-way comparison: the stored hash matches
// either sha256(password) (migrated v10 lowercase cards) or
// sha256(strtoupper(password)) (v11 cards emit uppercase letters/digits only),
// both via constant-time comparison (PHP hash_equals).
func passwordMatches(stored, plain string) bool {
	return hashEqual(stored, HashPassword(plain)) || hashEqual(stored, HashPassword(phpUpperASCII(plain)))
}

// phpUpperASCII mirrors PHP strtoupper(), which only folds ASCII a-z and
// leaves non-ASCII runes untouched (Go strings.ToUpper would fold Unicode
// letters too, accepting an input PHP rejects).
func phpUpperASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - ('a' - 'A')
		}
	}
	return string(b)
}

// hashEqual is a constant-time comparison that also rejects different lengths
// (subtle.ConstantTimeCompare returns 0 for unequal-length inputs, matching
// PHP hash_equals).
func hashEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
