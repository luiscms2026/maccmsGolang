// Package chat is the HTTP adapter for the D14 front-end AI find-movie slice
// (v11 `app/api/controller/AiChat.php`, `POST /api/ai/chat`,
// reference/raw/trace.tsv V23695). It wires the already-delivered service
// slices server/service/aichat/chat (AiChatGate + ChatService, S1400) to gin:
//
//	POST /api/ai/chat   {question, mid?, limit?}   — public, optional login
//
// The adapter only performs the v11 controller-level duties: bind and shape
// validate the request (question required string; mid in the v11 whitelist
// 0,1,2,3,8,9,11,12,13; limit in 1..12, default 6), resolve the optional member
// identity (Bearer = member, otherwise guest), read the X-Verify-Token header,
// resolve the connection-level client IP, run the gate, map its sentinel errors
// 1:1 to the v11 machine codes, and map the service result onto the v11
// front-end envelope with the Content-Language header.
//
// Error mapping (the gate already carries status + code + Retry-After, so this
// adapter maps them without re-deciding): not_found→404 (ai_search.enabled=
// false), validation_failed→422 (empty / over-long question, or a bad request
// shape), too_many_requests→429 + Retry-After, unauthenticated→401
// (require_login for a guest), ai_chat_captcha_required→403 (anonymous session
// past anon_captcha_after without a valid X-Verify-Token of type ai_chat),
// ai_chat_daily_exceeded→503, ai_chat_circuit_open→503.
//
// Content-Language is the **site language set** (v11 `Lang::getLangSet()`,
// `config/lang.php` `default_lang` = `zh-Hans`), NOT the answer language
// (`ChatResult.Language`, values `zh`/`en`/…, which only picks the language of
// the generated answer text). The two are deliberately different concepts: a
// Chinese question resolves an answer language of `zh`, but the site UI
// language set stays `zh-Hans`. The site language set is injected through
// SiteLangProvider so the integrator can wire the per-request lang resolution;
// a nil provider falls back to `zh-Hans` (the factory default).
//
// Secret handling (v11 取舍 4): the AI API key lives in the ai_search config
// scope and is read only by the service's completion Driver, which places it
// solely in the `Authorization: Bearer` header of the upstream call. This
// adapter never reads it, never logs it and never serializes it — the request
// body is {question, mid, limit} and the response body carries no credential.
//
// Out of scope (recorded, not wired — component ≠ whole site): the production
// adapters for the ai_search config scope, the member-token resolver, the
// verify-challenge (captcha) checker, the site language set and the Valkey
// Store are injected by the integrator; this file does not register routes into
// the global router (shared wiring stays with the integrator). InitChatRouter
// exposes the route group for mounting and tests. The caller owns the /api
// group prefix and must add no authentication middleware upstream (公开组).
package chat

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	svcchat "github.com/flipped-aurora/gin-vue-admin/server/service/aichat/chat"
	"github.com/gin-gonic/gin"
)

// ChatPath is the public endpoint path (v11 app/api/route/route.php).
const ChatPath = "/api/ai/chat"

// defaultLimit mirrors v11 AiChatService::buildPayload's default limit (6).
const defaultLimit = 6

// defaultSiteLangSet is the factory default site language set used for the
// Content-Language response header (v11 config/lang.php `default_lang` /
// Lang::getLangSet() with no URL language prefix on the public API). It is the
// UI/localization language set, NOT the answer language (ChatResult.Language).
const defaultSiteLangSet = "zh-Hans"

// maxBodyBytes bounds the JSON request body. The real payload is a short
// question plus two small integers, so anything near this bound is garbage.
const maxBodyBytes = 1 << 20 // 1 MiB

// validMids is the v11 AiChatValidate `mid` whitelist (`in:0,1,2,3,8,9,11,12,
// 13`). 13 is the v10 manga alias normalized to 12 by the service.
var validMids = map[int]bool{0: true, 1: true, 2: true, 3: true, 8: true, 9: true, 11: true, 12: true, 13: true}

// UserResolver resolves the optional member identity from the request,
// mirroring v11 UserAuthService::resolveRequestUser (Bearer = member, absent/
// invalid/expired token or a pending/banned member = guest). ok reports a valid
// member session; userID is the member id (0 when ok is false). A nil resolver
// treats every caller as a guest, matching the public optional-login contract.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID uint32, ok bool)
}

// SiteLangProvider resolves the site language set for the Content-Language
// response header (v11 Lang::getLangSet(), default zh-Hans). This is the UI
// localization language set — NOT ChatResult.Language (the answer language
// zh/en/…). A nil provider, or one that returns an empty/whitespace set, falls
// back to defaultSiteLangSet.
type SiteLangProvider interface {
	LangSet(c *gin.Context) string
}

// Api is the HTTP adapter for POST /api/ai/chat. It holds the prebuilt gate and
// service plus the per-request member resolver and site language provider; a
// missing gate or service fails closed (500) instead of guessing.
type Api struct {
	gate     *svcchat.Gate
	service  *svcchat.Service
	users    UserResolver
	siteLang SiteLangProvider
}

// NewApi builds the adapter. gate and service are required (a nil one makes the
// handler fail closed with 500 internal_error); users may be nil to treat every
// caller as a guest; siteLang may be nil to fall back to the zh-Hans default.
func NewApi(gate *svcchat.Gate, service *svcchat.Service, users UserResolver, siteLang SiteLangProvider) *Api {
	return &Api{gate: gate, service: service, users: users, siteLang: siteLang}
}

// InitChatRouter mounts POST /api/ai/chat onto the given router group. The
// caller owns the group prefix (normally /api) and must add no authentication
// middleware upstream — the endpoint is public with optional login (v11
// AiChat.php carries no UserAuth middleware; membership only changes the gate's
// require_login / anonymous-window branches). Route registration into the
// global router is the integrator's job.
func InitChatRouter(group *gin.RouterGroup, api *Api) {
	group.POST("ai/chat", api.Chat)
}

// chatRequest is the POST body. Question is a plain string so an absent, null
// or empty question all decode to "" and are rejected 422 by the shape check
// (v11 AiChatValidate `question => require|string`); mid/limit are pointers so
// an absent key is distinguishable from an explicit value.
type chatRequest struct {
	Question string `json:"question"`
	Mid      *int   `json:"mid"`
	Limit    *int   `json:"limit"`
}

// payloadView is the wire shape of the v11 buildPayload result reduced to the
// fields this slice owns (see ChatResult in service/aichat/chat): tag, cms_hit,
// cms_count, cards, content, suggestions and the chat trace_id. The remaining
// v11 payload keys (internal_results, enriched_answer, related_links,
// ai_results, external_results, external_cards) depend on slices not yet in the
// Go service (external federation, catalog links, AI search results) and are
// deliberately not emitted.
type payloadView struct {
	Tag         string         `json:"tag"`
	CMSHit      bool           `json:"cms_hit"`
	CMSCount    int            `json:"cms_count"`
	Cards       []svcchat.Card `json:"cards"`
	Content     string         `json:"content"`
	Suggestions []string       `json:"suggestions"`
	TraceID     string         `json:"trace_id"`
}

// payloadFromResult projects the service result onto the wire view, coercing
// nil slices to [] so the JSON never emits null for cards/suggestions.
func payloadFromResult(res svcchat.ChatResult) payloadView {
	cards := res.Cards
	if cards == nil {
		cards = []svcchat.Card{}
	}
	suggestions := res.Suggestions
	if suggestions == nil {
		suggestions = []string{}
	}
	return payloadView{
		Tag:         res.Tag,
		CMSHit:      res.CMSHit,
		CMSCount:    res.CMSCount,
		Cards:       cards,
		Content:     res.Content,
		Suggestions: suggestions,
		TraceID:     res.TraceID,
	}
}

// Chat handles POST /api/ai/chat: bind+validate shape (422), resolve the
// optional member (Bearer = member, otherwise guest), run the gate, map its
// sentinel error to the v11 machine code, then build the payload and return it
// with the Content-Language header (the site language set, not the answer
// language).
func (a *Api) Chat(c *gin.Context) {
	question, mid, limit, ok := a.bind(c)
	if !ok {
		return
	}

	loggedIn := false
	if a.users != nil {
		if uid, ok := a.users.ResolveUser(c); ok && uid != 0 {
			loggedIn = true
		}
	}

	verifyToken := c.GetHeader("X-Verify-Token")
	ip := c.RemoteIP()

	if a.gate == nil || a.service == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}

	// The gate receives the raw question and trims it internally for its own
	// checks (v11 AiChatGate::deny does `trim($question)`); the service, like
	// v11 AiChat::chat, receives the trimmed question so leading/trailing
	// whitespace does not leak into retrieval terms, prompts, follow-ups or the
	// trace id.
	if err := a.gate.AssertAllowed(c.Request.Context(), question, ip, loggedIn, verifyToken); err != nil {
		a.writeGateError(c, err)
		return
	}

	res := a.service.BuildPayload(c.Request.Context(), strings.TrimSpace(question), mid, limit)
	a.writeChat(c, res)
}

// bind reads and validates the JSON body. It rejects a malformed body, an
// explicit JSON null for any known key, a missing/non-string/empty question,
// and an out-of-whitelist mid or out-of-range limit (all 422 validation_failed,
// mirroring v11 AiChatValidate). It returns the parsed question/mid/limit.
func (a *Api) bind(c *gin.Context) (question string, mid, limit int, ok bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return "", 0, 0, false
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return "", 0, 0, false
	}
	for _, k := range []string{"question", "mid", "limit"} {
		if v, present := raw[k]; present && isJSONNull(v) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return "", 0, 0, false
		}
	}

	var req chatRequest
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&req); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return "", 0, 0, false
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return "", 0, 0, false
	}

	// question.require: an absent, null or empty question is 422 before the
	// gate (v11 validate() runs before assertAllowed()). A whitespace-only
	// question passes here and is trimmed to empty by the gate → 422.
	if req.Question == "" {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return "", 0, 0, false
	}

	mid = 0
	if req.Mid != nil {
		if !validMids[*req.Mid] {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return "", 0, 0, false
		}
		mid = *req.Mid
	}

	limit = defaultLimit
	if req.Limit != nil {
		if *req.Limit < 1 || *req.Limit > 12 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return "", 0, 0, false
		}
		limit = *req.Limit
	}

	return req.Question, mid, limit, true
}

// writeGateError maps a chat gate failure to the v11 machine code, HTTP status
// and (for the rate limit) the Retry-After header. The status/code/RetryAfter
// are already carried by the *svcchat.Error; a non-chat error is a programming
// error and fails closed with 500.
func (a *Api) writeGateError(c *gin.Context, err error) {
	status := svcchat.Status(err)
	code := svcchat.Code(err)
	if status == 0 || code == "" {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	if retry := svcchat.RetryAfter(err); retry > 0 {
		c.Header("Retry-After", strconv.Itoa(retry))
	}
	a.writeError(c, status, code)
}

// siteLangSet resolves the Content-Language value: the injected site language
// set (v11 Lang::getLangSet()), or the factory default zh-Hans when the
// provider is nil or returns empty.
func (a *Api) siteLangSet(c *gin.Context) string {
	if a.siteLang != nil {
		if v := strings.TrimSpace(a.siteLang.LangSet(c)); v != "" {
			return v
		}
	}
	return defaultSiteLangSet
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// traceIDRe matches a valid trace id: exactly 32 lowercase hex chars (v11
// TraceId::PATTERN).
var traceIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// traceID returns the request trace id: a valid X-Trace-Id request header is
// reused, otherwise a fresh 32-hex id is generated (v11 TraceId::resolve).
func traceID(c *gin.Context) string {
	if v := c.GetHeader("X-Trace-Id"); traceIDRe.MatchString(v) {
		return v
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// messageFor returns the zh-Hans message for a machine code, matching v11
// app/lang/zh-Hans.php error.* entries.
func messageFor(code string) string {
	switch code {
	case "validation_failed":
		return "参数校验失败"
	case "unauthenticated":
		return "请先登录"
	case "forbidden":
		return "没有权限执行此操作"
	case "not_found":
		return "请求的资源不存在"
	case "too_many_requests":
		return "请求过于频繁，请稍后再试"
	case "ai_chat_captcha_required":
		return "请先完成验证码验证后再继续提问"
	case "ai_chat_daily_exceeded":
		return "今日 AI 调用预算已用完，请明日再试"
	case "ai_chat_circuit_open":
		return "AI 服务暂时不可用，请稍后再试"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}

// writeChat emits the v11 front-end success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the X-Trace-Id and
// Content-Language headers. Content-Language is the site language set (v11
// Lang::getLangSet()), set on the success path only (v11 AiChat.php:47).
func (a *Api) writeChat(c *gin.Context, res svcchat.ChatResult) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.Header("Content-Language", a.siteLangSet(c))
	c.JSON(http.StatusOK, gin.H{
		"status":   "ok",
		"data":     payloadFromResult(res),
		"trace_id": tid,
	})
}

// writeError emits the v11 front-end failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with a
// correct HTTP status and the X-Trace-Id response header. The message is fixed
// and generic — the underlying error text is never echoed.
func (a *Api) writeError(c *gin.Context, httpStatus int, code string) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}
