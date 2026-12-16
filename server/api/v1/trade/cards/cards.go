// Package cards is the HTTP adapter for the D09 frontend card-redeem endpoint
// `POST /api/trade/cards/redeem` (v11 app/api/controller/Trade::redeemCard,
// app/api/route/route.php:445, reference/raw/trace.tsv V36955). It parses and
// validates the request body, resolves the authenticated member identity,
// delegates to the already-implemented service/trade/cards.Service.Redeem and
// emits the frontend v11-native envelope
// {"status":"ok","data":…,"trace_id":"…"} (gva.md 信封口径: the frontend keeps
// the v11 status/error/message/trace_id semantics; the admin-side GVA envelope
// belongs to the cmsadmin adapter, not here).
//
// Request contract (v11 TradeRedeemCardValidate + Trade::redeemCard):
//
//   - the body white-list is exactly no / password — any extra key is 422
//     validation_failed (array_diff_key);
//   - no is required, a string, and at most 32 characters; password is
//     required, a string, and at most 64 characters (v11 `require|string|max`);
//   - a wrong JSON type, a body over maxRedeemBodyBytes or a trailing second
//     JSON document are 422 validation_failed.
//
// Authentication is required (bearerAuth). The UserResolver resolves the member
// identity; an absent/invalid/expired token or a pending/banned member maps to
// 401 unauthenticated. A nil resolver denies everything (default deny), so the
// adapter can never succeed without a wired resolver.
//
// Error mapping (v11 CardService::redeem + ErrorCode):
//
//   - card_invalid 422 — card not found and wrong password share one code
//     (anti-probe, no card-number enumeration);
//   - card_already_used 422 — the conditional update affected 0 rows;
//   - too_many_requests 429 — the per-user_id rate limit
//     (card_redeem_rate_max/window) was exceeded.
//
// The per-user rate limit is enforced inside service/trade/cards.Service.Redeem
// (identity = user_id, v11 SocialRateLimiter::assert on domain card_redeem),
// not here; this adapter only maps its ErrTooManyRequests to 429.
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration (InitRedeemRouter exposes the route for mounting and
// tests), the member-auth UserResolver concrete wiring (member token store,
// auth.Service.ResolveUser), and the production GORM/Valkey adapters (the
// service already owns GormStore/GormLedger; the integrator wires them with a
// real member resolver and limiter). This file does not register routes into
// the global router.
package cards

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"unicode/utf8"

	cardsvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/cards"
	"github.com/gin-gonic/gin"
)

// RedeemPath is the frontend card-redeem endpoint path (v11 route.php:445).
const RedeemPath = "/api/trade/cards/redeem"

// maxNoLen is the v11 TradeRedeemCardValidate `no => max:32` bound
// (mb_strlen, hence rune count). The v11 card `no` column is varchar(32), so
// an over-long number is rejected up-front (422) rather than truncate.
const maxNoLen = 32

// maxPasswordLen is the v11 TradeRedeemCardValidate `password => max:64` bound
// (mb_strlen, hence rune count). The stored password is a 64-hex sha256 hash,
// but the plaintext input bound is 64 characters.
const maxPasswordLen = 64

// maxRedeemBodyBytes bounds the JSON request body read by this handler. The
// real payload is two small string fields, so anything near this bound is
// already garbage; the limit exists so a client cannot force an unbounded read.
const maxRedeemBodyBytes = 1 << 20 // 1 MiB

// Service is the minimal slice of cards.Service this adapter needs: the
// transactional redeem. A concrete *cards.Service satisfies it; exposing only
// Redeem keeps the adapter structurally unable to reach the batch-create or
// admin surfaces (those belong to the cmsadmin adapter).
type Service interface {
	Redeem(ctx context.Context, userID uint64, no, password string) (*cardsvc.RedeemResult, error)
}

// UserResolver resolves the authenticated member identity for the request,
// mirroring v11 UserAuthService::resolveRequestUser for a bearer-auth endpoint.
// A valid member session yields (userID, true); an absent, malformed or expired
// token, or a pending/banned member, yields (0, false) — which this adapter
// maps to 401 unauthenticated. The concrete resolver (member token store +
// three-state re-check, auth.Service.ResolveUser) is wired by the integrator;
// member auth is a separate model from the admin JWT.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID uint64, ok bool)
}

// RedeemApi is the HTTP adapter for POST /api/trade/cards/redeem.
type RedeemApi struct {
	svc   Service
	users UserResolver
}

// NewRedeemApi builds the adapter. users may be nil to deny every request
// (401); a nil svc is a programming error and panics immediately — the
// endpoint is never usable without the service.
func NewRedeemApi(svc Service, users UserResolver) *RedeemApi {
	if svc == nil {
		panic("cards: nil service")
	}
	return &RedeemApi{svc: svc, users: users}
}

// InitRedeemRouter mounts POST /api/trade/cards/redeem onto the given router
// group. The caller owns the group prefix (normally /api) and any upstream
// middleware (the bearer token extraction + member resolution is the
// integrator's wiring); this adapter performs no token parsing of its own.
func InitRedeemRouter(group *gin.RouterGroup, api *RedeemApi) {
	group.POST("trade/cards/redeem", api.Redeem)
}

// redeemRequest is the strict request DTO. Both fields are pointer-typed so an
// absent key is distinguishable from a present-but-empty one (both are 422,
// but for different v11 rules: missing → require, empty → require).
type redeemRequest struct {
	No       *string `json:"no"`
	Password *string `json:"password"`
}

// redeemResponse is the frontend response data, mirroring v11 CardService::
// redeem's return `['no' => $no, 'points' => $points]`: No is the canonical
// stored card number (not the caller's input casing) and Points the value
// actually credited to the ledger.
type redeemResponse struct {
	No     string `json:"no"`
	Points int64  `json:"points"`
}

// Redeem handles POST /api/trade/cards/redeem. It resolves the member identity
// (401 when unauthenticated), binds and validates the body (validation_failed
// 422 for unknown keys, wrong types, a missing/empty/over-long no or password),
// delegates the atomic consume+credit to the service and maps the service
// sentinel errors to the v11 machine codes.
func (a *RedeemApi) Redeem(c *gin.Context) {
	var userID uint64
	var ok bool
	if a.users != nil {
		userID, ok = a.users.ResolveUser(c)
	}
	if !ok {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return
	}

	req, err := bindRedeemRequest(c)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}
	if err := validateRedeemRequest(req); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}

	res, err := a.svc.Redeem(c.Request.Context(), userID, *req.No, *req.Password)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeOK(c, redeemResponse{No: res.No, Points: res.Points})
}

// bindRedeemRequest decodes the request body strictly: unknown keys, wrong
// JSON types, a body over maxRedeemBodyBytes and a trailing second JSON
// document are all rejected, matching v11's TradeRedeemCardValidate +
// array_diff_key collapse into validation_failed.
func bindRedeemRequest(c *gin.Context) (*redeemRequest, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxRedeemBodyBytes)
	var req redeemRequest
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, err
	}
	// Reject a second JSON value / trailing garbage (v11 reads exactly one
	// body object; io.EOF means the body is fully consumed).
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("cards: trailing data")
	}
	return &req, nil
}

// validateRedeemRequest applies the v11 TradeRedeemCardValidate shape rules
// this adapter owns: no and password are required strings capped at 32/64
// characters (rune count, matching v11 mb_strlen). Both inputs are handed to
// the service verbatim — the service trims them and performs the anti-probe
// password comparison.
func validateRedeemRequest(req *redeemRequest) error {
	if req.No == nil || *req.No == "" {
		return errors.New("cards: no is required")
	}
	if utf8.RuneCountInString(*req.No) > maxNoLen {
		return errors.New("cards: no too long")
	}
	if req.Password == nil || *req.Password == "" {
		return errors.New("cards: password is required")
	}
	if utf8.RuneCountInString(*req.Password) > maxPasswordLen {
		return errors.New("cards: password too long")
	}
	return nil
}

// writeServiceError maps the cards-service sentinel errors to v11 machine
// codes and HTTP statuses (card_invalid/card_already_used → 422,
// too_many_requests → 429). Any other error falls back to a generic
// internal_error — the underlying error text is never echoed, so no internal
// detail can leak.
func (a *RedeemApi) writeServiceError(c *gin.Context, err error) {
	if code := cardsvc.Code(err); code != "" {
		a.writeError(c, httpStatusForCode(code), code)
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error")
}

// httpStatusForCode maps a cards-service machine code to its v11 HTTP status
// (ErrorCode.php state-mapping rows: card_invalid/card_already_used 422,
// too_many_requests 429).
func httpStatusForCode(code string) int {
	switch code {
	case cardsvc.CodeCardInvalid, cardsvc.CodeCardAlreadyUsed:
		return http.StatusUnprocessableEntity
	case cardsvc.CodeTooManyRequests:
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}

// traceIDPattern matches a valid trace id: exactly 32 lowercase hex chars,
// mirroring v11 TraceId::PATTERN /\A[0-9a-f]{32}\z/.
var traceIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// traceID returns the request trace id: a valid X-Trace-Id request header is
// reused, otherwise a fresh 32-hex id (16 random bytes) is generated, mirroring
// v11 TraceId::resolve/generate.
func traceID(c *gin.Context) string {
	if v := c.GetHeader("X-Trace-Id"); traceIDPattern.MatchString(v) {
		return v
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeOK emits the frontend success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the X-Trace-Id response header.
func (a *RedeemApi) writeOK(c *gin.Context, data any) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
		"status":   "ok",
		"data":     data,
		"trace_id": tid,
	})
}

// writeError emits the frontend failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with a
// correct HTTP status and the X-Trace-Id response header. The message is fixed
// and generic — the underlying error text is never echoed, so no internal
// detail can leak.
func (a *RedeemApi) writeError(c *gin.Context, httpStatus int, code string) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}

// messageFor returns the zh-Hans (first language) message for a machine code,
// matching v11 app/lang/zh-Hans.php error.* entries. The full i18n layer is out
// of scope for this slice.
func messageFor(code string) string {
	switch code {
	case "validation_failed":
		return "参数校验失败"
	case "unauthenticated":
		return "请先登录"
	case "too_many_requests":
		return "请求过于频繁，请稍后再试"
	case "card_invalid":
		return "卡号或密码不正确"
	case "card_already_used":
		return "卡密已被使用"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
