package wechat

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	wechatsvc "github.com/flipped-aurora/gin-vue-admin/server/service/notify/wechat"

	"github.com/gin-gonic/gin"
)

// sign computes the WeChat signature exactly as the service does (lexicographic
// sort of [token, timestamp, nonce] + SHA1). It is a test convenience; the
// algorithm itself is pinned by the hard-coded vectors in the service package's
// signature_test.go.
func sign(token, timestamp, nonce string) string {
	parts := []string{token, timestamp, nonce}
	sort.Strings(parts)
	sum := sha1.Sum([]byte(strings.Join(parts, "")))
	return hex.EncodeToString(sum[:])
}

// staticSource is an in-memory ConfigSource double.
type staticSource struct{ s wechatsvc.Settings }

func (c staticSource) Settings(context.Context) (wechatsvc.Settings, error) { return c.s, nil }

// errSource forces a config-source failure.
type errSource struct{ err error }

func (c errSource) Settings(context.Context) (wechatsvc.Settings, error) {
	return wechatsvc.Settings{}, c.err
}

// recordingLimiter records every Increment call so the test can assert the
// client IP is forwarded as the rate-limit identity (防空跑: the handler must
// actually reach the service with the resolved address).
type recordingLimiter struct {
	count  int
	err    error
	domain string
	id     string
	window int
	calls  int
}

func (l *recordingLimiter) Increment(_ context.Context, domain, identity string, window int) (int, error) {
	l.calls++
	l.domain, l.id, l.window = domain, identity, window
	return l.count, l.err
}

// recordingDispatcher records every Dispatch call and the raw body forwarded.
type recordingDispatcher struct {
	calls   int
	body    []byte
	content string
	err     error
}

func (d *recordingDispatcher) Dispatch(_ context.Context, rawBody []byte) (string, error) {
	d.calls++
	d.body = append([]byte(nil), rawBody...)
	return d.content, d.err
}

var enabledSettings = wechatsvc.Settings{
	Enabled:                   true,
	Token:                     "verify-token-1",
	TimestampToleranceSeconds: 300,
	RateLimitMax:              120,
	RateLimitWindowSeconds:    60,
}

func newAPI(cfg wechatsvc.ConfigSource, lim wechatsvc.RateLimiter, d wechatsvc.Dispatcher) *Api {
	return NewApi(wechatsvc.New(cfg, lim, d))
}

// newRouter mounts GET/POST /api/wechat on the public (/api) group with no
// auth middleware, exactly as the integrator will wire it (公开组, 不挂
// UserAuth).
func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitWechatRouter(r.Group("/api"), api)
	return r
}

func doGet(t *testing.T, r *gin.Engine, values url.Values) *httptest.ResponseRecorder {
	t.Helper()
	path := WechatPath
	if len(values) > 0 {
		path += "?" + values.Encode()
	}
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.RemoteAddr = "203.0.113.9:1234"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func doPost(t *testing.T, r *gin.Engine, values url.Values, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	path := WechatPath
	if len(values) > 0 {
		path += "?" + values.Encode()
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.RemoteAddr = "203.0.113.9:1234"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// freshTS returns a Unix-seconds timestamp within the 300s tolerance for the
// current wall clock (the service's default now is time.Now).
func freshTS() string { return strconv.FormatInt(time.Now().Unix(), 10) }

func validValues(token, timestamp, nonce string) url.Values {
	return url.Values{
		"signature": {sign(token, timestamp, nonce)},
		"timestamp": {timestamp},
		"nonce":     {nonce},
	}
}

// TestD12 is the D12 domain acceptance entry for the HTTP layer of the WeChat
// passive-reply endpoints (trace.tsv V42741 GET / V42787 POST). The
// service-level rules (signature, timestamp, rate limit, dispatch ordering)
// are covered in service/notify/wechat; these subtests assert the HTTP mapping
// only: the verbatim body/content-type replay, the client-IP forwarding, the
// anonymous (no UserAuth) mounting, and that a config-source failure never
// leaks a reason.
func TestD12(t *testing.T) {
	t.Run("V42741", func(t *testing.T) {
		t.Run("disabled_returns_closed", testGetDisabledClosed)
		t.Run("valid_signature_echoes_echostr_verbatim", testGetValidSignatureEchoes)
		t.Run("invalid_signature_empty_body", testGetInvalidSignatureEmpty)
		t.Run("client_ip_forwarded_as_rate_limit_identity", testGetClientIPForwarded)
	})
	t.Run("V42787", func(t *testing.T) {
		t.Run("disabled_returns_closed", testPostDisabledClosed)
		t.Run("valid_signature_dispatches_raw_body", testPostValidSignatureDispatches)
		t.Run("invalid_signature_success_skips_parse", testPostInvalidSignatureSuccess)
		t.Run("stale_timestamp_success_skips_parse", testPostStaleTimestampSuccess)
		t.Run("dispatcher_error_success_no_leak", testPostDispatcherErrorSuccess)
		t.Run("config_source_failure_empty_500", testPostConfigFailure500)
	})
}

// --- GET /api/wechat (V42741) ---

func testGetDisabledClosed(t *testing.T) {
	lim := &recordingLimiter{count: 1}
	api := newAPI(staticSource{wechatsvc.Settings{Enabled: false, Token: "t"}}, lim, nil)
	r := newRouter(api)

	w := doGet(t, r, validValues("t", "1500000000", "n"))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Body.String(); got != wechatsvc.BodyClosed {
		t.Fatalf("body = %q, want %q", got, wechatsvc.BodyClosed)
	}
	if ct := w.Header().Get("Content-Type"); ct != wechatsvc.ContentTypeText {
		t.Fatalf("content-type = %q, want %q", ct, wechatsvc.ContentTypeText)
	}
	if lim.calls != 0 {
		t.Fatalf("limiter called %d times, want 0 (disabled short-circuits)", lim.calls)
	}
}

func testGetValidSignatureEchoes(t *testing.T) {
	api := newAPI(staticSource{enabledSettings}, nil, nil)
	r := newRouter(api)

	echostr := `<b>a&b"c'd</b>` // chars htmlspecialchars/strip_tags would rewrite
	values := validValues(enabledSettings.Token, "1500000000", "n1")
	values.Set("echostr", echostr)
	w := doGet(t, r, values)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Body.String(); got != echostr {
		t.Fatalf("body = %q, want %q (verbatim, no escaping)", got, echostr)
	}
	if ct := w.Header().Get("Content-Type"); ct != wechatsvc.ContentTypeText {
		t.Fatalf("content-type = %q, want %q", ct, wechatsvc.ContentTypeText)
	}
}

func testGetInvalidSignatureEmpty(t *testing.T) {
	api := newAPI(staticSource{enabledSettings}, nil, nil)
	r := newRouter(api)

	values := validValues(enabledSettings.Token, "1500000000", "n1")
	values.Set("signature", "0000000000000000000000000000000000000000")
	values.Set("echostr", "should-not-be-echoed")
	w := doGet(t, r, values)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Body.String(); got != "" {
		t.Fatalf("body = %q, want empty (failed signature)", got)
	}
}

func testGetClientIPForwarded(t *testing.T) {
	lim := &recordingLimiter{count: 1}
	api := newAPI(staticSource{enabledSettings}, lim, nil)
	r := newRouter(api)

	values := validValues(enabledSettings.Token, "1500000000", "n2")
	values.Set("echostr", "echo")
	w := doGet(t, r, values)

	if w.Code != http.StatusOK || w.Body.String() != "echo" {
		t.Fatalf("(%d, %q), want (200, echo)", w.Code, w.Body.String())
	}
	if lim.calls != 1 || lim.domain != wechatsvc.RateLimitDomain || lim.id != "203.0.113.9" || lim.window != 60 {
		t.Fatalf("limiter = (calls=%d domain=%q id=%q window=%d), want (1, wechat_webhook, 203.0.113.9, 60)",
			lim.calls, lim.domain, lim.id, lim.window)
	}
}

// --- POST /api/wechat (V42787) ---

func testPostDisabledClosed(t *testing.T) {
	d := &recordingDispatcher{content: "<xml></xml>"}
	api := newAPI(staticSource{wechatsvc.Settings{Enabled: false, Token: "t"}}, nil, d)
	r := newRouter(api)

	w := doPost(t, r, validValues("t", "1500000000", "n"), []byte("<xml></xml>"))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Body.String(); got != wechatsvc.BodyClosed {
		t.Fatalf("body = %q, want %q", got, wechatsvc.BodyClosed)
	}
	if d.calls != 0 {
		t.Fatalf("dispatcher called %d times, want 0 (disabled never parses body)", d.calls)
	}
}

func testPostValidSignatureDispatches(t *testing.T) {
	reply := "<xml><ToUserName>x</ToUserName></xml>"
	d := &recordingDispatcher{content: reply}
	api := newAPI(staticSource{enabledSettings}, nil, d)
	r := newRouter(api)

	raw := []byte("<xml><MsgType>text</MsgType><Content>hi</Content></xml>")
	w := doPost(t, r, validValues(enabledSettings.Token, freshTS(), "n1"), raw)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Body.String(); got != reply {
		t.Fatalf("body = %q, want %q", got, reply)
	}
	if ct := w.Header().Get("Content-Type"); ct != wechatsvc.ContentTypeXML {
		t.Fatalf("content-type = %q, want %q", ct, wechatsvc.ContentTypeXML)
	}
	if d.calls != 1 || string(d.body) != string(raw) {
		t.Fatalf("dispatcher got body %q (calls=%d), want %q (1)", d.body, d.calls, raw)
	}
}

func testPostInvalidSignatureSuccess(t *testing.T) {
	// The body is a legal, processable message, but the signature is wrong —
	// the dispatcher must not be called (先验签后解析), and the reply is the
	// opaque "success" without leaking the reason.
	d := &recordingDispatcher{content: "<xml></xml>"}
	api := newAPI(staticSource{enabledSettings}, nil, d)
	r := newRouter(api)

	values := validValues(enabledSettings.Token, freshTS(), "n2")
	values.Set("signature", "0000000000000000000000000000000000000000")
	w := doPost(t, r, values, []byte("<xml><MsgType>text</MsgType><Content>tampered</Content></xml>"))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Body.String(); got != wechatsvc.BodySuccess {
		t.Fatalf("body = %q, want %q", got, wechatsvc.BodySuccess)
	}
	if ct := w.Header().Get("Content-Type"); ct != wechatsvc.ContentTypeText {
		t.Fatalf("content-type = %q, want %q", ct, wechatsvc.ContentTypeText)
	}
	if d.calls != 0 {
		t.Fatalf("dispatcher called %d times, want 0 (signature fails before parse)", d.calls)
	}
}

func testPostStaleTimestampSuccess(t *testing.T) {
	d := &recordingDispatcher{content: "<xml></xml>"}
	api := newAPI(staticSource{enabledSettings}, nil, d)
	r := newRouter(api)

	// A VALID signature over a timestamp far in the past: the signature gate
	// passes, the freshness gate fails, and the body is never parsed.
	stale := strconv.FormatInt(time.Now().Unix()-100000, 10)
	w := doPost(t, r, validValues(enabledSettings.Token, stale, "n3"), []byte("<xml></xml>"))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Body.String(); got != wechatsvc.BodySuccess {
		t.Fatalf("body = %q, want %q (stale timestamp)", got, wechatsvc.BodySuccess)
	}
	if d.calls != 0 {
		t.Fatalf("dispatcher called %d times, want 0 (stale timestamp)", d.calls)
	}
}

func testPostDispatcherErrorSuccess(t *testing.T) {
	// A valid signature + fresh timestamp, but the body is not parseable XML:
	// the dispatcher reports an error and the adapter maps it to "success"
	// without leaking the reason or returning a 500 (篡改 body 不泄露).
	d := &recordingDispatcher{err: errors.New("xml parse failed")}
	api := newAPI(staticSource{enabledSettings}, nil, d)
	r := newRouter(api)

	w := doPost(t, r, validValues(enabledSettings.Token, freshTS(), "n4"), []byte("this is not xml at all {}[]"))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Body.String(); got != wechatsvc.BodySuccess {
		t.Fatalf("body = %q, want %q", got, wechatsvc.BodySuccess)
	}
	if d.calls != 1 {
		t.Fatalf("dispatcher calls = %d, want 1 (parse attempted only after verify)", d.calls)
	}
}

func testPostConfigFailure500(t *testing.T) {
	// The only error the service surfaces is a config-source failure; the
	// adapter must map it to an empty 500 with no body (no reason leaked).
	api := newAPI(errSource{errors.New("config store down")}, nil, nil)
	r := newRouter(api)

	w := doPost(t, r, validValues("t", freshTS(), "n5"), []byte("<xml></xml>"))

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	if got := w.Body.String(); got != "" {
		t.Fatalf("body = %q, want empty (no reason leaked)", got)
	}
}
