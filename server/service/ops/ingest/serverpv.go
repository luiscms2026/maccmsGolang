// Server-side pageview de-dup and the pending-browse cookie.
//
// This file closes the two slices the first ingest delivery declared out of
// scope (v11 AnalyticsIngestService):
//
//   - recordServerPv / consumeServerMark (issue #839): the SSR records a
//     server-rendered browse and leaves a Valkey mark
//     `analytics:ss:<session>:<md5(route)>` (TTL ServerMarkTTL); the front-end
//     beacon's `POST /api/pv` then atomically DELs that mark and skips the
//     pageview when it hit — so one SSR render + one browser report count once,
//     not twice (issues.md D15「SSR 与浏览器同访问不双计」). One mark offsets
//     exactly one report.
//   - pendingServerPv / confirmPendingServerPv: the first visit without a
//     visitor cookie is not recorded server-side; its dimensions are encoded
//     and HMAC-signed into the `mac_ana_pend` cookie. The beacon (or the next
//     page request) carries it back and confirmPendingServerPv records the
//     browse exactly once, guarded by `analytics:pend:<session>` SET NX.
//
// Every Valkey failure falls back to the over-count direction — a mark write
// failure means the front-end double-counts once, a mark read failure means the
// front-end writes once more, a pending SET NX failure is treated as the first
// confirmation — so a real first visit is never lost (宁可多记，不丢真人首访).
package ingest

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Valkey TTLs and the pending-cookie name (v11 AnalyticsIngestService).
const (
	// ServerMarkTTL is the server-track mark TTL (v11 SERVER_MARK_TTL = 300s):
	// the front-end beacon reports right after page load, so 5 minutes is
	// enough.
	ServerMarkTTL = 300 * time.Second
	// PendingTTL is the pending-browse confirmation mark TTL and the cookie
	// expiry (v11 PENDING_TTL = 1800s, matching the 30-minute sliding session).
	PendingTTL = 1800 * time.Second
	// PendingCookieName is the mac_ana_pend cookie name (v11 PENDING_COOKIE).
	// It is HttpOnly: the server reads/writes it, the beacon never needs it.
	PendingCookieName = "mac_ana_pend"

	serverMarkKeyPrefix  = "analytics:ss:"
	pendingMarkKeyPrefix = "analytics:pend:"

	// maxPendingCookieBytes is the decode input cap (v11 4096 bytes), so a
	// hostile caller cannot force an unbounded decode/verify.
	maxPendingCookieBytes = 4096
	// pendingSourceMaxRunes is the o (source/channel) cap in the cookie (v11
	// channel() truncates to 64 and decode rejects > 64).
	pendingSourceMaxRunes = 64
)

// PageDim carries the page dimensions a server-rendered browse records (v11
// recordServerPv $page): content_ref/type_id come from the theme renderer,
// referer_host from the Referer header, request_host from the domain context.
type PageDim struct {
	ContentRef  string
	TypeID      int
	RefererHost string
	RequestHost string
}

// ServerPVRequest is the input to RecordServerPV (v11 recordServerPv): the SSR
// middleware supplies the request facts after it has decided the server_track
// switch is on and the client is not automated.
type ServerPVRequest struct {
	IP        string
	UserAgent string
	// SessionID is the mac_ana_sid cookie value; an invalid or empty value
	// generates a fresh session id (v11 recordServerPv).
	SessionID string
	// Route is the full request path + query (v11 request()->url()); it is
	// truncated to RouteMaxRunes.
	Route  string
	Page   PageDim
	Source string
}

// RecordServerPV writes one server-rendered pageview (session touch + pageview)
// and leaves a de-dup mark so the front-end beacon's POST /api/pv for the same
// session+route is skipped (v11 recordServerPv, issue #839). The mark write
// failure is swallowed — the front-end will double-count once rather than lose
// the server browse (宁可多记不丢真人首访). It returns the effective session
// id and never fails.
func (s *Service) RecordServerPV(ctx context.Context, req ServerPVRequest) string {
	sessionID := req.SessionID
	if !IsValidSessionID(sessionID) {
		sessionID = GenerateSessionID()
	}
	route := truncateRunes(req.Route, RouteMaxRunes)

	s.writeServerPV(ctx, req.IP, req.UserAgent, sessionID, route, req.Page, req.Source)

	// 去重标记写失败只按「多记一次」处理，绝不失败请求、绝不丢服务端浏览。
	_ = s.serverMark.Set(ctx, serverMarkKey(sessionID, route), ServerMarkTTL)
	return sessionID
}

// PendingServerPV builds the mac_ana_pend cookie value for a first visit
// without a visitor cookie: the browse dimensions are encoded and HMAC-signed
// (v11 pendingServerPv). The server issues the cookie on first visit; the
// beacon or the next page request confirms it later. It returns "" when the
// signing secret is empty (v11: empty DB password → no cookie is issued).
func (s *Service) PendingServerPV(sessionID, route string, page PageDim, source string) string {
	payload := pendingPayload{
		SessionID:   sessionID,
		Route:       truncateRunes(route, RouteMaxRunes),
		ContentRef:  page.ContentRef,
		TypeID:      page.TypeID,
		RefererHost: page.RefererHost,
		RequestHost: page.RequestHost,
		Source:      source,
	}
	body := base64urlJSON(payload)
	sig := pendingSignature(s.secret, body)
	if sig == "" {
		return ""
	}
	return body + "." + sig
}

// ConfirmPendingServerPV confirms a pending server browse carried by the
// mac_ana_pend cookie. When the cookie verifies (HMAC + field validation) and
// matches expectSessionID (when non-empty), it records the browse once — guarded
// by a Valkey SET NX so the same cookie confirms only once — and returns true.
// A cookie that fails verification returns false (the caller proceeds with the
// ordinary recordPv path). A Valkey failure is treated as the first
// confirmation (宁可多记一次，不丢真人首访).
func (s *Service) ConfirmPendingServerPV(ctx context.Context, cookie, ip, userAgent, expectSessionID string) bool {
	pending := decodePendingCookie(cookie, s.secret)
	if pending == nil || (expectSessionID != "" && pending.SessionID != expectSessionID) {
		return false
	}

	key := pendingMarkKey(pending.SessionID)
	first, err := s.serverMark.SetNX(ctx, key, PendingTTL)
	if err != nil {
		// Valkey 故障按首次确认处理（照写，宁可多记一次）。
	} else if !first {
		// 已确认过：不重复写，但返回 true 表示本 Cookie 已处理。
		return true
	}

	s.writeServerPV(ctx, ip, userAgent, pending.SessionID, pending.Route, PageDim{
		ContentRef:  pending.ContentRef,
		TypeID:      pending.TypeID,
		RefererHost: pending.RefererHost,
		RequestHost: pending.RequestHost,
	}, pending.Source)
	return true
}

// writeServerPV touches the session and logs one server-rendered pageview
// (v11 writeServerPv). It never writes for a self-identified crawler.
func (s *Service) writeServerPV(ctx context.Context, ip, userAgent, sessionID, route string, page PageDim, source string) {
	if isBot(userAgent) {
		return
	}
	deviceCategory := Classify(userAgent)
	ipTruncated := Truncate(ip)
	_ = s.buffer.TouchSession(ctx, sessionID, source, deviceCategory, ipTruncated)
	_ = s.buffer.LogPageview(ctx, sessionID, route, page.ContentRef)
}

// consumeServerMark atomically removes the server-track mark for session+route,
// returning true when it removed one (the mark existed) — v11 consumeServerMark.
// A Valkey failure returns false (treat as unmarked → the front-end writes once
// more, 宁可多记).
func (s *Service) consumeServerMark(ctx context.Context, sessionID, route string) bool {
	n, err := s.serverMark.Del(ctx, serverMarkKey(sessionID, truncateRunes(route, RouteMaxRunes)))
	if err != nil {
		return false
	}
	return n == 1
}

// serverMarkKey builds the Valkey de-dup key `analytics:ss:<session>:<md5(route)>`
// (v11 serverMarkKey — the route is hashed so arbitrary query strings stay a
// fixed key length).
func serverMarkKey(sessionID, route string) string {
	sum := md5.Sum([]byte(route))
	return serverMarkKeyPrefix + sessionID + ":" + hex.EncodeToString(sum[:])
}

// pendingMarkKey builds the Valkey pending-confirmation key
// `analytics:pend:<session>` (v11 confirmPendingServerPv).
func pendingMarkKey(sessionID string) string {
	return pendingMarkKeyPrefix + sessionID
}

// pendingPayload is the JSON shape of the mac_ana_pend cookie body (v11
// pendingServerPv payload keys s/r/c/t/h/d/o). All fields are always present
// in a freshly issued cookie; d may be absent in legacy cookies (decode treats
// it as "").
type pendingPayload struct {
	SessionID   string `json:"s"`
	Route       string `json:"r"`
	ContentRef  string `json:"c"`
	TypeID      int    `json:"t"`
	RefererHost string `json:"h"`
	RequestHost string `json:"d"`
	Source      string `json:"o"`
}

// pendingSignature returns the base64url HMAC-SHA256 of body under the key
// sha256("analytics-pending|"+secret) (raw), or "" when secret is empty (v11
// pendingSignature: empty DB password → no cookie issued / none accepted).
func pendingSignature(secret, body string) string {
	if secret == "" {
		return ""
	}
	keyHash := sha256.Sum256([]byte("analytics-pending|" + secret))
	mac := hmac.New(sha256.New, keyHash[:])
	mac.Write([]byte(body))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// decodePendingCookie verifies and decodes a mac_ana_pend cookie value,
// returning nil when it is malformed, tampered or fails field validation (v11
// decodePendingServerPv).
func decodePendingCookie(cookie, secret string) *pendingPayload {
	if cookie == "" || len(cookie) > maxPendingCookieBytes {
		return nil
	}
	dot := strings.IndexByte(cookie, '.')
	if dot == -1 || strings.LastIndexByte(cookie, '.') != dot {
		return nil
	}
	body, sig := cookie[:dot], cookie[dot+1:]
	if body == "" || sig == "" || !isBase64URL(body) || !isBase64URL(sig) {
		return nil
	}
	expected := pendingSignature(secret, body)
	if expected == "" || !hmac.Equal([]byte(expected), []byte(sig)) {
		return nil
	}

	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}

	p := &pendingPayload{}

	// s — required, a valid session id.
	rawS, ok := m["s"]
	if !ok || isJSONNull(rawS) || json.Unmarshal(rawS, &p.SessionID) != nil || !IsValidSessionID(p.SessionID) {
		return nil
	}
	// r — required, non-empty, starts with '/', at most RouteMaxRunes.
	rawR, ok := m["r"]
	if !ok || isJSONNull(rawR) || json.Unmarshal(rawR, &p.Route) != nil || p.Route == "" || p.Route[0] != '/' || utf8.RuneCountInString(p.Route) > RouteMaxRunes {
		return nil
	}
	// c — required string, at most ContentRefMaxRunes.
	rawC, ok := m["c"]
	if !ok || isJSONNull(rawC) || json.Unmarshal(rawC, &p.ContentRef) != nil || utf8.RuneCountInString(p.ContentRef) > ContentRefMaxRunes {
		return nil
	}
	// t — required non-negative int.
	rawT, ok := m["t"]
	if !ok || isJSONNull(rawT) || json.Unmarshal(rawT, &p.TypeID) != nil || p.TypeID < 0 {
		return nil
	}
	// h — required string; a non-empty referer host must round-trip refererHost.
	rawH, ok := m["h"]
	if !ok || isJSONNull(rawH) || json.Unmarshal(rawH, &p.RefererHost) != nil || (p.RefererHost != "" && refererHost("http://"+p.RefererHost) != p.RefererHost) {
		return nil
	}
	// d — optional (legacy cookies predate the field); when present it must be
	// a string and, if non-empty, already in canonical domain form.
	if rawD, ok := m["d"]; ok {
		if json.Unmarshal(rawD, &p.RequestHost) != nil {
			return nil
		}
		if p.RequestHost != "" && !isNormalizedDomain(p.RequestHost) {
			return nil
		}
	}
	// o — required string, at most pendingSourceMaxRunes.
	rawO, ok := m["o"]
	if !ok || isJSONNull(rawO) || json.Unmarshal(rawO, &p.Source) != nil || utf8.RuneCountInString(p.Source) > pendingSourceMaxRunes {
		return nil
	}

	return p
}

// base64urlJSON encodes v the way v11 pendingServerPv does: PHP
// json_encode(..., JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) then
// base64url without padding. Go's json.Encoder with SetEscapeHTML(false) matches
// (no HTML escaping, no slash escaping, UTF-8 passthrough).
func base64urlJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		// pendingPayload is always marshalable (strings + one int).
		panic("ingest: pending payload marshal: " + err.Error())
	}
	b := buf.Bytes()
	if n := len(b); n > 0 && b[n-1] == '\n' {
		b = b[:n-1]
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// isJSONNull reports whether raw is the JSON literal null (v11 is_string /
// is_int guards reject null for every required field).
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// isBase64URL reports whether s is non-empty and every byte is in the URL-safe
// base64 alphabet (v11 preg_match '/^[A-Za-z0-9_-]+$/').
func isBase64URL(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// truncateRunes returns s truncated to at most n runes (v11 mb_substr($s, 0, n)).
func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n])
}

// refererHost mirrors v11 AnalyticsUa::refererHost: only http(s) URLs yield a
// host; the host is lowercased and truncated to 255 runes. It is used to
// validate the pending cookie's h (referer_host) field: refererHost("http://"+h)
// must equal h, i.e. h is already a bare, lowercase host.
func refererHost(referer string) string {
	s := strings.Trim(referer, phpTrimChars)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	host := u.Hostname()
	if host == "" {
		return ""
	}
	return truncateRunes(strings.ToLower(host), 255)
}

// phpTrimChars is PHP trim()'s default character mask (v11 DomainNormalizer and
// AnalyticsUa both trim with it).
const phpTrimChars = " \t\n\r\x00\x0B"

// domainLabelPattern is v11's LABEL_PATTERN: each dot-separated label is 1-63
// of [a-z0-9-], must start and end with [a-z0-9].
var domainLabelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// isNormalizedDomain reports whether d is already in v11 canonical domain form
// (DomainNormalizer::normalize(d) == d): ASCII lowercase, no port, no trailing
// dot, each label a valid RFC 1035 label, total length <= 253. Non-ASCII (IDN)
// input is rejected — the cookie stores the already-punycode'd request_host, so
// this is the same verdict v11 reaches for the values this server produces (the
// IDN→punycode step is a no-op for ASCII and cannot happen here).
func isNormalizedDomain(d string) bool {
	host := strings.Trim(d, phpTrimChars)
	if host == "" {
		return false
	}
	if i := strings.LastIndexByte(host, ':'); i >= 0 && i+1 < len(host) && allDigits(host[i+1:]) {
		return false // port present → not normalized
	}
	if strings.HasSuffix(host, ".") {
		return false // trailing dot → not normalized
	}
	if len(host) > 253 {
		return false
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if c >= 'A' && c <= 'Z' {
			return false // uppercase → not normalized
		}
		if c >= 0x80 {
			return false // non-ASCII → not normalized here
		}
	}
	for _, label := range strings.Split(host, ".") {
		if !domainLabelPattern.MatchString(label) {
			return false
		}
	}
	return true
}

// allDigits reports whether s is non-empty and every byte is an ASCII digit
// (PHP ctype_digit).
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
