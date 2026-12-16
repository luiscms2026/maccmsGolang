package wechat

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"
)

func testCtx() context.Context { return context.Background() }

// sign computes the WeChat signature the same way the production algorithm
// does (lexicographic sort + SHA1). It is a test convenience for building valid
// inputs; the algorithm itself is pinned by the hard-coded vectors in
// signature_test.go.
func sign(t *testing.T, token, timestamp, nonce string) string {
	t.Helper()
	parts := []string{token, timestamp, nonce}
	sort.Strings(parts)
	sum := sha1.Sum([]byte(strings.Join(parts, "")))
	return hex.EncodeToString(sum[:])
}

var testNow = time.Unix(1500000000, 0)

var freshSettings = Settings{
	Enabled:                   true,
	Token:                     "t",
	TimestampToleranceSeconds: 300,
	RateLimitMax:              120,
	RateLimitWindowSeconds:    60,
}

type staticSource struct{ s Settings }

func (c staticSource) Settings(context.Context) (Settings, error) { return c.s, nil }

type errSource struct{ err error }

func (c errSource) Settings(context.Context) (Settings, error) { return Settings{}, c.err }

type stubLimiter struct {
	count  int
	err    error
	domain string
	id     string
	window int
	calls  int
}

func (l *stubLimiter) Increment(_ context.Context, domain, identity string, window int) (int, error) {
	l.calls++
	l.domain, l.id, l.window = domain, identity, window
	return l.count, l.err
}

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

func newSvc(cfg ConfigSource, limiter RateLimiter, d Dispatcher) *WechatService {
	s := New(cfg, limiter, d)
	s.now = func() time.Time { return testNow }
	return s
}

// --- Verify ---

func TestVerifyDisabled(t *testing.T) {
	lim := &stubLimiter{count: 1}
	svc := newSvc(staticSource{Settings{Enabled: false, Token: "t"}}, lim, nil)

	body, err := svc.Verify(testCtx(), Query{
		Signature: sign(t, "t", "1500000000", "n"),
		Timestamp: "1500000000",
		Nonce:     "n",
		Echostr:   "hello",
		ClientIP:  "203.0.113.1",
	})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if body != BodyClosed {
		t.Fatalf("Verify body = %q, want %q", body, BodyClosed)
	}
	if lim.calls != 0 {
		t.Fatalf("rate limiter called %d times, want 0 (disabled short-circuits)", lim.calls)
	}
}

func TestVerifyEchoesEchostrVerbatim(t *testing.T) {
	lim := &stubLimiter{count: 1}
	svc := newSvc(staticSource{freshSettings}, lim, nil)

	echostr := `<b>a&b"c'd</b>` // chars htmlspecialchars/strip_tags would rewrite
	body, err := svc.Verify(testCtx(), Query{
		Signature: sign(t, "t", "1500000000", "n1"),
		Timestamp: "1500000000",
		Nonce:     "n1",
		Echostr:   echostr,
		ClientIP:  "203.0.113.1",
	})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if body != echostr {
		t.Fatalf("Verify body = %q, want %q (verbatim, no escaping)", body, echostr)
	}
	if lim.calls != 1 || lim.domain != RateLimitDomain || lim.id != "203.0.113.1" || lim.window != 60 {
		t.Fatalf("limiter = (calls=%d domain=%q id=%q window=%d), want (1, wechat_webhook, 203.0.113.1, 60)",
			lim.calls, lim.domain, lim.id, lim.window)
	}
}

func TestVerifyInvalidSignatureEmptyBody(t *testing.T) {
	svc := newSvc(staticSource{freshSettings}, &stubLimiter{count: 1}, nil)

	body, err := svc.Verify(testCtx(), Query{
		Signature: "0000000000000000000000000000000000000000",
		Timestamp: "1500000000",
		Nonce:     "n1",
		Echostr:   "should-not-be-echoed",
		ClientIP:  "203.0.113.1",
	})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if body != "" {
		t.Fatalf("Verify body = %q, want empty", body)
	}
}

func TestVerifyEmptyTokenEmptyBody(t *testing.T) {
	cfg := freshSettings
	cfg.Token = ""
	svc := newSvc(staticSource{cfg}, &stubLimiter{count: 1}, nil)

	body, err := svc.Verify(testCtx(), Query{
		Signature: sign(t, "", "1500000000", "n"),
		Timestamp: "1500000000",
		Nonce:     "n",
		Echostr:   "should-not-be-echoed",
		ClientIP:  "203.0.113.1",
	})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if body != "" {
		t.Fatalf("Verify body = %q, want empty (empty token always fails)", body)
	}
}

func TestVerifyMissingNonceEmptyBody(t *testing.T) {
	svc := newSvc(staticSource{freshSettings}, &stubLimiter{count: 1}, nil)

	body, err := svc.Verify(testCtx(), Query{
		Signature: sign(t, "t", "1500000000", ""),
		Timestamp: "1500000000",
		Nonce:     "",
		Echostr:   "should-not-be-echoed",
		ClientIP:  "203.0.113.1",
	})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if body != "" {
		t.Fatalf("Verify body = %q, want empty (missing nonce)", body)
	}
}

func TestVerifyRateLimitedEmptyBody(t *testing.T) {
	// count 121 with max 120 -> over the limit, even with a valid signature.
	lim := &stubLimiter{count: 121}
	svc := newSvc(staticSource{freshSettings}, lim, nil)

	body, err := svc.Verify(testCtx(), Query{
		Signature: sign(t, "t", "1500000000", "n1"),
		Timestamp: "1500000000",
		Nonce:     "n1",
		Echostr:   "should-not-be-echoed",
		ClientIP:  "203.0.113.1",
	})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if body != "" {
		t.Fatalf("Verify body = %q, want empty (rate limited)", body)
	}
}

func TestVerifyRateLimiterFailOpen(t *testing.T) {
	// A backing-store error fails open: the request proceeds to the signature
	// check, so a valid signature still echoes echostr.
	lim := &stubLimiter{err: errors.New("valkey down")}
	svc := newSvc(staticSource{freshSettings}, lim, nil)

	body, err := svc.Verify(testCtx(), Query{
		Signature: sign(t, "t", "1500000000", "n1"),
		Timestamp: "1500000000",
		Nonce:     "n1",
		Echostr:   "echo",
		ClientIP:  "203.0.113.1",
	})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if body != "echo" {
		t.Fatalf("Verify body = %q, want %q (fail open)", body, "echo")
	}
}

func TestVerifyConfigErrorPropagates(t *testing.T) {
	want := errors.New("config store down")
	svc := newSvc(errSource{err: want}, &stubLimiter{count: 1}, nil)

	_, err := svc.Verify(testCtx(), Query{Signature: "x", Timestamp: "1", Nonce: "1"})
	if !errors.Is(err, want) {
		t.Fatalf("Verify err = %v, want %v", err, want)
	}
}

// --- Receive ---

func TestReceiveDisabled(t *testing.T) {
	d := &recordingDispatcher{content: "<xml></xml>"}
	svc := newSvc(staticSource{Settings{Enabled: false, Token: "t"}}, &stubLimiter{count: 1}, d)

	content, ct, err := svc.Receive(testCtx(), Query{
		Signature: sign(t, "t", "1500000000", "n"),
		Timestamp: "1500000000",
		Nonce:     "n",
		ClientIP:  "203.0.113.1",
	}, []byte("<xml><MsgType>text</MsgType></xml>"))
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if content != BodyClosed || ct != ContentTypeText {
		t.Fatalf("Receive = (%q, %q), want (%q, %q)", content, ct, BodyClosed, ContentTypeText)
	}
	if d.calls != 0 {
		t.Fatalf("dispatcher called %d times, want 0 (disabled never parses body)", d.calls)
	}
}

func TestReceiveValidXMLContentType(t *testing.T) {
	reply := "<xml><ToUserName>x</ToUserName></xml>"
	d := &recordingDispatcher{content: reply}
	svc := newSvc(staticSource{freshSettings}, &stubLimiter{count: 1}, d)

	raw := []byte("<xml><MsgType>text</MsgType><Content>hi</Content></xml>")
	content, ct, err := svc.Receive(testCtx(), Query{
		Signature: sign(t, "t", "1500000000", "n1"),
		Timestamp: "1500000000",
		Nonce:     "n1",
		ClientIP:  "203.0.113.1",
	}, raw)
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if content != reply || ct != ContentTypeXML {
		t.Fatalf("Receive = (%q, %q), want (%q, %q)", content, ct, reply, ContentTypeXML)
	}
	if d.calls != 1 || string(d.body) != string(raw) {
		t.Fatalf("dispatcher got body %q (calls=%d), want %q", d.body, d.calls, raw)
	}
}

func TestReceivePlainContentType(t *testing.T) {
	d := &recordingDispatcher{content: "success"}
	svc := newSvc(staticSource{freshSettings}, &stubLimiter{count: 1}, d)

	content, ct, err := svc.Receive(testCtx(), Query{
		Signature: sign(t, "t", "1500000000", "n1"),
		Timestamp: "1500000000",
		Nonce:     "n1",
		ClientIP:  "203.0.113.1",
	}, []byte("<xml></xml>"))
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if content != "success" || ct != ContentTypeText {
		t.Fatalf("Receive = (%q, %q), want (success, %q)", content, ct, ContentTypeText)
	}
}

func TestReceiveInvalidSignatureSkipsParse(t *testing.T) {
	// The body is a legal, processable message, but the signature is wrong —
	// the dispatcher must not be called (先验签后解析).
	d := &recordingDispatcher{content: "<xml></xml>"}
	svc := newSvc(staticSource{freshSettings}, &stubLimiter{count: 1}, d)

	content, ct, err := svc.Receive(testCtx(), Query{
		Signature: "0000000000000000000000000000000000000000",
		Timestamp: "1500000000",
		Nonce:     "n1",
		ClientIP:  "203.0.113.1",
	}, []byte("<xml><MsgType>text</MsgType><Content>hi</Content></xml>"))
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if content != BodySuccess || ct != ContentTypeText {
		t.Fatalf("Receive = (%q, %q), want (%q, %q)", content, ct, BodySuccess, ContentTypeText)
	}
	if d.calls != 0 {
		t.Fatalf("dispatcher called %d times, want 0 (signature fails before parse)", d.calls)
	}
}

func TestReceiveMalformedBodyWithWrongSignatureStillSuccess(t *testing.T) {
	// Malformed XML + wrong signature: the body is never parsed, so the result
	// is the same opaque "success" (not a 500 / parse panic).
	d := &recordingDispatcher{content: "<xml></xml>"}
	svc := newSvc(staticSource{freshSettings}, &stubLimiter{count: 1}, d)

	content, _, err := svc.Receive(testCtx(), Query{
		Signature: "0000000000000000000000000000000000000000",
		Timestamp: "1500000000",
		Nonce:     "n1",
		ClientIP:  "203.0.113.1",
	}, []byte("<xml><this is not><valid xml"))
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if content != BodySuccess {
		t.Fatalf("Receive body = %q, want %q", content, BodySuccess)
	}
	if d.calls != 0 {
		t.Fatalf("dispatcher called %d times, want 0", d.calls)
	}
}

func TestReceiveStaleTimestamp(t *testing.T) {
	d := &recordingDispatcher{content: "<xml></xml>"}
	svc := newSvc(staticSource{freshSettings}, &stubLimiter{count: 1}, d)

	// now-301 with tolerance 300 -> stale.
	content, _, err := svc.Receive(testCtx(), Query{
		Signature: sign(t, "t", "1499999699", "n3"),
		Timestamp: "1499999699",
		Nonce:     "n3",
		ClientIP:  "203.0.113.1",
	}, []byte("<xml><MsgType>text</MsgType></xml>"))
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if content != BodySuccess {
		t.Fatalf("Receive body = %q, want %q", content, BodySuccess)
	}
	if d.calls != 0 {
		t.Fatalf("dispatcher called %d times, want 0 (stale timestamp)", d.calls)
	}
}

func TestReceiveTimestampBoundary(t *testing.T) {
	d := &recordingDispatcher{content: "<xml></xml>"}
	svc := newSvc(staticSource{freshSettings}, &stubLimiter{count: 1}, d)

	// now+300 with tolerance 300 -> exactly at the boundary, allowed.
	content, _, err := svc.Receive(testCtx(), Query{
		Signature: sign(t, "t", "1500000300", "n3b"),
		Timestamp: "1500000300",
		Nonce:     "n3b",
		ClientIP:  "203.0.113.1",
	}, []byte("<xml></xml>"))
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if content != "<xml></xml>" {
		t.Fatalf("Receive body = %q, want dispatcher reply (boundary allowed)", content)
	}
	if d.calls != 1 {
		t.Fatalf("dispatcher calls = %d, want 1", d.calls)
	}

	// now+301 -> stale.
	d2 := &recordingDispatcher{content: "<xml></xml>"}
	svc2 := newSvc(staticSource{freshSettings}, &stubLimiter{count: 1}, d2)
	content, _, err = svc2.Receive(testCtx(), Query{
		Signature: sign(t, "t", "1500000301", "n3c"),
		Timestamp: "1500000301",
		Nonce:     "n3c",
		ClientIP:  "203.0.113.1",
	}, []byte("<xml></xml>"))
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if content != BodySuccess {
		t.Fatalf("Receive body = %q, want %q (one over boundary)", content, BodySuccess)
	}
	if d2.calls != 0 {
		t.Fatalf("dispatcher calls = %d, want 0", d2.calls)
	}
}

func TestReceiveNonDigitTimestamp(t *testing.T) {
	d := &recordingDispatcher{content: "<xml></xml>"}
	svc := newSvc(staticSource{freshSettings}, &stubLimiter{count: 1}, d)

	content, _, err := svc.Receive(testCtx(), Query{
		Signature: sign(t, "t", "1500a000", "n4"),
		Timestamp: "1500a000",
		Nonce:     "n4",
		ClientIP:  "203.0.113.1",
	}, []byte("<xml></xml>"))
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if content != BodySuccess {
		t.Fatalf("Receive body = %q, want %q (non-digit timestamp)", content, BodySuccess)
	}
	if d.calls != 0 {
		t.Fatalf("dispatcher calls = %d, want 0", d.calls)
	}
}

func TestReceiveRateLimited(t *testing.T) {
	d := &recordingDispatcher{content: "<xml></xml>"}
	lim := &stubLimiter{count: 121} // over 120
	svc := newSvc(staticSource{freshSettings}, lim, d)

	content, _, err := svc.Receive(testCtx(), Query{
		Signature: sign(t, "t", "1500000000", "n1"),
		Timestamp: "1500000000",
		Nonce:     "n1",
		ClientIP:  "203.0.113.1",
	}, []byte("<xml></xml>"))
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if content != BodySuccess {
		t.Fatalf("Receive body = %q, want %q (rate limited)", content, BodySuccess)
	}
	if d.calls != 0 {
		t.Fatalf("dispatcher calls = %d, want 0", d.calls)
	}
}

func TestReceiveDispatcherErrorIsSuccess(t *testing.T) {
	// A valid signature + fresh timestamp, but the body is not parseable XML:
	// the dispatcher reports an error and Receive maps it to "success" without
	// leaking the reason or returning a 500-equivalent error.
	d := &recordingDispatcher{err: errors.New("xml parse failed")}
	svc := newSvc(staticSource{freshSettings}, &stubLimiter{count: 1}, d)

	content, ct, err := svc.Receive(testCtx(), Query{
		Signature: sign(t, "t", "1500000000", "n6"),
		Timestamp: "1500000000",
		Nonce:     "n6",
		ClientIP:  "203.0.113.1",
	}, []byte("this is not xml at all {}[]"))
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if content != BodySuccess || ct != ContentTypeText {
		t.Fatalf("Receive = (%q, %q), want (%q, %q)", content, ct, BodySuccess, ContentTypeText)
	}
	if d.calls != 1 {
		t.Fatalf("dispatcher calls = %d, want 1 (parse attempted only after verify)", d.calls)
	}
}

func TestReceiveConfigErrorPropagates(t *testing.T) {
	want := errors.New("config store down")
	svc := newSvc(errSource{err: want}, &stubLimiter{count: 1}, nil)

	_, _, err := svc.Receive(testCtx(), Query{Signature: "x", Timestamp: "1", Nonce: "1"}, nil)
	if !errors.Is(err, want) {
		t.Fatalf("Receive err = %v, want %v", err, want)
	}
}

func TestReceiveNilDispatcherIsSuccess(t *testing.T) {
	svc := newSvc(staticSource{freshSettings}, &stubLimiter{count: 1}, nil)

	content, _, err := svc.Receive(testCtx(), Query{
		Signature: sign(t, "t", "1500000000", "n1"),
		Timestamp: "1500000000",
		Nonce:     "n1",
		ClientIP:  "203.0.113.1",
	}, []byte("<xml></xml>"))
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if content != BodySuccess {
		t.Fatalf("Receive body = %q, want %q (nil dispatcher)", content, BodySuccess)
	}
}

// --- rate-limit parameter resolution ---

func TestResolveRateLimit(t *testing.T) {
	cases := []struct {
		name       string
		max, win   int
		wantMax    int
		wantWindow int
	}{
		{"valid", 100, 30, 100, 30},
		{"max too low", 0, 30, DefaultRateLimitMax, 30},
		{"max too high", 100001, 30, DefaultRateLimitMax, 30},
		{"window too low", 100, 0, 100, DefaultRateLimitWindowSeconds},
		{"window too high", 100, 3601, 100, DefaultRateLimitWindowSeconds},
		{"both invalid", 0, 0, DefaultRateLimitMax, DefaultRateLimitWindowSeconds},
		{"bounds inclusive", 100000, 3600, 100000, 3600},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gotMax, gotWin := resolveRateLimit(c.max, c.win)
			if gotMax != c.wantMax || gotWin != c.wantWindow {
				t.Errorf("resolveRateLimit(%d,%d) = (%d,%d), want (%d,%d)",
					c.max, c.win, gotMax, gotWin, c.wantMax, c.wantWindow)
			}
		})
	}
}

// --- FixedWindowLimiter ---

func TestFixedWindowLimiter(t *testing.T) {
	now := testNow
	l := NewFixedWindowLimiter(func() time.Time { return now })

	for i := 1; i <= 3; i++ {
		c, err := l.Increment(testCtx(), "wechat_webhook", "1.2.3.4", 60)
		if err != nil {
			t.Fatalf("Increment: %v", err)
		}
		if c != i {
			t.Fatalf("Increment #%d = %d, want %d", i, c, i)
		}
	}

	// Window reset: advance past the 60s window from the first increment.
	now = now.Add(61 * time.Second)
	c, err := l.Increment(testCtx(), "wechat_webhook", "1.2.3.4", 60)
	if err != nil {
		t.Fatalf("Increment after reset: %v", err)
	}
	if c != 1 {
		t.Fatalf("Increment after reset = %d, want 1", c)
	}
}
