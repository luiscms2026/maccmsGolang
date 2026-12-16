package sse

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/sse"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// scriptedSource returns the given event batches in order, then reports
// exhaustion (nil) so the hub's live loop ends promptly in tests.
type scriptedSource struct {
	batches [][]sse.Event
	idx     int
	closed  bool
}

func (s *scriptedSource) Poll(_ context.Context) ([]sse.Event, error) {
	if s.idx >= len(s.batches) {
		return nil, nil
	}
	b := s.batches[s.idx]
	s.idx++
	return b, nil
}

func (s *scriptedSource) Close() error {
	s.closed = true
	return nil
}

// scriptedFactory is a SubscriptionSourceFactory handing out scripted sources.
type scriptedFactory struct {
	batches [][]sse.Event
	opened  *scriptedSource
}

func (f *scriptedFactory) Open(_ []string) (sse.SubscriptionSource, error) {
	f.opened = &scriptedSource{batches: f.batches}
	return f.opened, nil
}

// liveSource blocks for the poll context's lifetime then reports an empty batch
// (never nil), keeping the hub's live loop alive so the disconnect path can be
// exercised end-to-end.
type liveSource struct{}

func (liveSource) Poll(ctx context.Context) ([]sse.Event, error) {
	<-ctx.Done()
	return []sse.Event{}, nil
}

func (liveSource) Close() error { return nil }

// liveFactory hands out a liveSource per connection.
type liveFactory struct{}

func (liveFactory) Open(_ []string) (sse.SubscriptionSource, error) { return liveSource{}, nil }

// ctxSensitiveReleaseStore wraps MemStore but makes LeaseRelease respect the
// context exactly like ValkeyStore does (go-redis ZRem fails on a canceled
// context). It lets the disconnect-release regression be locked in
// deterministically without a Valkey instance.
type ctxSensitiveReleaseStore struct {
	*sse.MemStore
}

func (s *ctxSensitiveReleaseStore) LeaseRelease(ctx context.Context, node, connID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.MemStore.LeaseRelease(ctx, node, connID)
}

// --- synthetic dependencies -----------------------------------------------

type fixedConfig struct{ cfg sse.Config }

func (f fixedConfig) Config(context.Context) (sse.Config, error) { return f.cfg, nil }

type errConfig struct{ err error }

func (e errConfig) Config(context.Context) (sse.Config, error) { return sse.Config{}, e.err }

type fixedUser struct{ id *int64 }

func (f fixedUser) Resolve(context.Context, string) (*int64, error) { return f.id, nil }

type errUser struct{ err error }

func (e errUser) Resolve(context.Context, string) (*int64, error) { return nil, e.err }

// capturingUser records the token it was handed, to prove the handler extracts
// and forwards the Bearer token (not just the resolved id).
type capturingUser struct {
	id    *int64
	token string
}

func (c *capturingUser) Resolve(_ context.Context, token string) (*int64, error) {
	c.token = token
	return c.id, nil
}

type fixedSocialws struct{ enabled bool }

func (f fixedSocialws) Enabled(context.Context) (bool, error) { return f.enabled, nil }

type errSocialws struct{ err error }

func (e errSocialws) Enabled(context.Context) (bool, error) { return false, e.err }

func int64ptr(v int64) *int64 { return &v }

// envelope is the v11 front-end body for decoding.
type envelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

// newRouter mounts the adapter on an /api group (the public prefix) like the
// integrator will.
func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), api)
	return r
}

// newMemHub builds a hub over a fresh MemStore with a scripted source factory.
func newMemHub(node string, factory sse.SubscriptionSourceFactory) *sse.SseHub {
	return sse.NewHub(sse.NewMemStore(), node, factory)
}

// do drives the real handler through a gin engine.
func do(t *testing.T, r *gin.Engine, method, path string, header map[string]string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w, w.Body.String()
}

// doEnvelope drives the handler and decodes the front-end error/success envelope.
func doEnvelope(t *testing.T, r *gin.Engine, method, path string, header map[string]string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// waitFor polls cond until it returns true or timeout elapses.
func waitFor(t *testing.T, cond func() bool, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met within timeout")
}

// TestD11 is the D11 domain entry for the SSE public HTTP slice. It runs the
// V27644 (stream) and V27761 (realtime-config) acceptance from
// reference/raw/trace.tsv lines 421–422.
func TestD11(t *testing.T) {
	t.Run("V27644", func(t *testing.T) {
		t.Run("guest_public_room_streams_200", testV27644GuestPublicRoom)
		t.Run("replay_last_event_id_no_dup_no_loss", testV27644Replay)
		t.Run("resync_required_when_rolled_out", testV27644Resync)
		t.Run("own_personal_channel_200", testV27644OwnPersonalChannel)
		t.Run("bearer_token_forwarded_to_resolver", testV27644TokenForwarded)
		t.Run("guest_personal_channel_403", testV27644GuestPersonalChannel)
		t.Run("other_user_personal_channel_403", testV27644OtherUserPersonalChannel)
		t.Run("sse_disabled_403", testV27644Disabled)
		t.Run("invalid_channel_format_422", testV27644InvalidChannelFormat)
		t.Run("too_many_channels_422", testV27644TooManyChannels)
		t.Run("missing_channels_422", testV27644MissingChannels)
		t.Run("non_digit_last_event_id_ignored", testV27644NonDigitLastEventID)
		t.Run("connection_limit_503", testV27644ConnectionLimit)
		t.Run("slot_released_after_stream", testV27644SlotReleased)
		t.Run("slot_released_after_disconnect", testV27644DisconnectReleasesSlot)
		t.Run("valkey_store_fail_closed_503", testV27644ValkeyFailClosed)
	})
	t.Run("V27761", func(t *testing.T) {
		t.Run("enabled_returns_sse_url_heartbeat", testV27761Enabled)
		t.Run("sse_disabled_returns_enabled_false", testV27761SseDisabled)
		t.Run("sse_disabled_short_circuits_socialws", testV27761SseDisabledShortCircuit)
		t.Run("socialws_disabled_returns_enabled_false", testV27761SocialwsDisabled)
		t.Run("config_error_503", testV27761ConfigError)
		t.Run("socialws_error_503", testV27761SocialwsError)
	})
}

func testV27644GuestPublicRoom(t *testing.T) {
	factory := &scriptedFactory{batches: [][]sse.Event{{
		{ID: 1, Channel: "room:vod:1001", Type: sse.EventTypeChatMessageCreated, Data: map[string]any{"content": "hi"}},
	}}}
	api := NewApi(newMemHub("node-a", factory), fixedConfig{sse.DefaultConfig()}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	w, body := do(t, r, http.MethodGet, "/api/sse/stream?channels=room:vod:1001", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, body)
	}
	if got := w.Header().Get("Content-Type"); got != "text/event-stream; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want text/event-stream", got)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", got)
	}
	if got := w.Header().Get("X-Accel-Buffering"); got != "no" {
		t.Fatalf("X-Accel-Buffering = %q, want no", got)
	}
	if !strings.Contains(body, "id: 1\n") || !strings.Contains(body, "event: chat.message_created\n") {
		t.Fatalf("body = %q, want id: 1 chat.message_created frame", body)
	}
	if factory.opened == nil || !factory.opened.closed {
		t.Fatal("subscription source was not closed after the stream ended")
	}
}

func testV27644Replay(t *testing.T) {
	store := sse.NewMemStore()
	pub := sse.NewPublisher(store, 200, 3600)
	ctx := context.Background()
	for i := 1; i <= 3; i++ {
		if _, err := pub.Publish(ctx, "room:vod:1001", sse.EventTypeChatMessageCreated, map[string]any{"n": int64(i)}); err != nil {
			t.Fatalf("Publish(%d) error = %v", i, err)
		}
	}

	api := NewApi(sse.NewHub(store, "node-a", &scriptedFactory{}), fixedConfig{sse.DefaultConfig()}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	w, body := do(t, r, http.MethodGet, "/api/sse/stream?channels=room:vod:1001", map[string]string{"Last-Event-ID": "1"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, body)
	}
	if !strings.Contains(body, "id: 2\n") || !strings.Contains(body, "id: 3\n") {
		t.Fatalf("replay body = %q, want id: 2 and id: 3", body)
	}
	if strings.Contains(body, "id: 1\n") {
		t.Fatalf("replay duplicated event 1 (Last-Event-ID is inclusive): %q", body)
	}
}

func testV27644Resync(t *testing.T) {
	store := sse.NewMemStore()
	pub := sse.NewPublisher(store, 3, 3600) // window_size=3
	ctx := context.Background()
	for i := int64(1); i <= 5; i++ {
		if _, err := pub.Publish(ctx, "room:vod:1001", sse.EventTypeDiagnosticTick, map[string]any{"n": i}); err != nil {
			t.Fatalf("Publish(%d) error = %v", i, err)
		}
	}

	api := NewApi(sse.NewHub(store, "node-a", &scriptedFactory{}), fixedConfig{sse.DefaultConfig()}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	w, body := do(t, r, http.MethodGet, "/api/sse/stream?channels=room:vod:1001", map[string]string{"Last-Event-ID": "1"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, body)
	}
	if !strings.Contains(body, "event: system.resync_required\n") {
		t.Fatalf("body = %q, want system.resync_required marker", body)
	}
	// The window kept 3,4,5 (window_size=3), so replay must start at id 3.
	if !strings.HasPrefix(body, "id: 3\n") {
		t.Fatalf("replay must start at id 3 (window kept 3,4,5): %q", body)
	}
}

func testV27644OwnPersonalChannel(t *testing.T) {
	factory := &scriptedFactory{batches: [][]sse.Event{{
		{ID: 1, Channel: "user:42", Type: sse.EventTypePMReceived, Data: map[string]any{"from": "x"}},
	}}}
	api := NewApi(newMemHub("node-a", factory), fixedConfig{sse.DefaultConfig()}, fixedUser{int64ptr(42)}, fixedSocialws{true})
	r := newRouter(api)

	w, body := do(t, r, http.MethodGet, "/api/sse/stream?channels=user:42", map[string]string{"Authorization": "Bearer tok-42"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, body)
	}
	if !strings.Contains(body, "id: 1\n") {
		t.Fatalf("body = %q, want id: 1 frame", body)
	}
}

func testV27644TokenForwarded(t *testing.T) {
	resolver := &capturingUser{id: int64ptr(42)}
	api := NewApi(newMemHub("node-a", &scriptedFactory{}), fixedConfig{sse.DefaultConfig()}, resolver, fixedSocialws{true})
	r := newRouter(api)

	w, _ := do(t, r, http.MethodGet, "/api/sse/stream?channels=user:42", map[string]string{"Authorization": "Bearer tok-42"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if resolver.token != "tok-42" {
		t.Fatalf("resolver token = %q, want tok-42", resolver.token)
	}
}

func testV27644GuestPersonalChannel(t *testing.T) {
	api := NewApi(newMemHub("node-a", &scriptedFactory{}), fixedConfig{sse.DefaultConfig()}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, "/api/sse/stream?channels=user:42", nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "forbidden" {
		t.Fatalf("error = %q, want forbidden", env.Error)
	}
}

func testV27644OtherUserPersonalChannel(t *testing.T) {
	api := NewApi(newMemHub("node-a", &scriptedFactory{}), fixedConfig{sse.DefaultConfig()}, fixedUser{int64ptr(7)}, fixedSocialws{true})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, "/api/sse/stream?channels=user:42", map[string]string{"Authorization": "Bearer tok-7"})
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "forbidden" {
		t.Fatalf("error = %q, want forbidden", env.Error)
	}
}

func testV27644Disabled(t *testing.T) {
	cfg := sse.DefaultConfig()
	cfg.Enabled = false
	api := NewApi(newMemHub("node-a", &scriptedFactory{}), fixedConfig{cfg}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, "/api/sse/stream?channels=room:vod:1001", nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "sse_disabled" {
		t.Fatalf("error = %q, want sse_disabled", env.Error)
	}
}

func testV27644InvalidChannelFormat(t *testing.T) {
	api := NewApi(newMemHub("node-a", &scriptedFactory{}), fixedConfig{sse.DefaultConfig()}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, "/api/sse/stream?channels=room:unknownkind:1", nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", env.Error)
	}
}

func testV27644TooManyChannels(t *testing.T) {
	// 17 distinct channels so the dedup in parseChannels (v11 array_unique) does
	// not collapse them and the hub's >16-channel cap is what fires.
	parts := make([]string, 17)
	for i := range parts {
		parts[i] = "room:vod:" + strconv.Itoa(i+1)
	}
	api := NewApi(newMemHub("node-a", &scriptedFactory{}), fixedConfig{sse.DefaultConfig()}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, "/api/sse/stream?channels="+strings.Join(parts, ","), nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", env.Error)
	}
}

func testV27644MissingChannels(t *testing.T) {
	api := NewApi(newMemHub("node-a", &scriptedFactory{}), fixedConfig{sse.DefaultConfig()}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	// Absent parameter.
	w, env := doEnvelope(t, r, http.MethodGet, "/api/sse/stream", nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("absent: status = %d, want 422 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "validation_failed" {
		t.Fatalf("absent: error = %q, want validation_failed", env.Error)
	}

	// Empty parameter.
	w2, env2 := doEnvelope(t, r, http.MethodGet, "/api/sse/stream?channels=", nil)
	if w2.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty: status = %d, want 422 (body %q)", w2.Code, w2.Body.String())
	}
	if env2.Error != "validation_failed" {
		t.Fatalf("empty: error = %q, want validation_failed", env2.Error)
	}
}

func testV27644NonDigitLastEventID(t *testing.T) {
	store := sse.NewMemStore()
	pub := sse.NewPublisher(store, 200, 3600)
	if _, err := pub.Publish(context.Background(), "room:vod:1001", sse.EventTypeChatMessageCreated, map[string]any{"n": int64(1)}); err != nil {
		t.Fatalf("Publish error = %v", err)
	}

	api := NewApi(sse.NewHub(store, "node-a", &scriptedFactory{}), fixedConfig{sse.DefaultConfig()}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	// A non-digit header must be treated as "no Last-Event-ID" (fresh connect),
	// so no replayed frames are written despite the populated window.
	w, body := do(t, r, http.MethodGet, "/api/sse/stream?channels=room:vod:1001", map[string]string{"Last-Event-ID": "abc"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, body)
	}
	if strings.Contains(body, "id: 1\n") {
		t.Fatalf("non-digit Last-Event-ID triggered replay: %q", body)
	}
}

func testV27644ConnectionLimit(t *testing.T) {
	store := sse.NewMemStore()
	// Pre-fill the single slot with a live lease (expiry far in the future).
	if ok, err := sse.NewLimiter(store, "node-a").Acquire(context.Background(), "existing", 3600, time.Now().Unix(), 1); err != nil || !ok {
		t.Fatalf("pre-fill Acquire = %t, %v; want true, nil", ok, err)
	}

	cfg := sse.DefaultConfig()
	cfg.MaxConnections = 1
	api := NewApi(sse.NewHub(store, "node-a", &scriptedFactory{}), fixedConfig{cfg}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, "/api/sse/stream?channels=room:vod:1001", nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "sse_connection_limit_exceeded" {
		t.Fatalf("error = %q, want sse_connection_limit_exceeded", env.Error)
	}
}

func testV27644SlotReleased(t *testing.T) {
	store := sse.NewMemStore()
	factory := &scriptedFactory{batches: [][]sse.Event{{
		{ID: 1, Channel: "room:vod:1001", Type: sse.EventTypeChatMessageCreated, Data: map[string]any{"content": "hi"}},
	}}}
	api := NewApi(sse.NewHub(store, "node-a", factory), fixedConfig{sse.DefaultConfig()}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	w, _ := do(t, r, http.MethodGet, "/api/sse/stream?channels=room:vod:1001", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	// Clean end must release the connection slot (断连/退出释放槽位租约).
	if n, err := sse.NewLimiter(store, "node-a").Count(context.Background(), time.Now().Unix()); err != nil || n != 0 {
		t.Fatalf("slot count after clean stream = %d, %v; want 0, nil", n, err)
	}
}

// testV27644DisconnectReleasesSlot locks in the Valkey-disconnect regression:
// with a context-sensitive Release (like ValkeyStore), a client disconnect must
// still reclaim the slot immediately rather than leaving it until TTL. The
// handler hands the hub a context detached from the request, so the deferred
// Release runs against a live context even after the request context is
// canceled.
func testV27644DisconnectReleasesSlot(t *testing.T) {
	store := &ctxSensitiveReleaseStore{MemStore: sse.NewMemStore()}
	cfg := sse.DefaultConfig()
	cfg.HeartbeatSec = 1
	cfg.MaxLifetimeSec = 60

	api := NewApi(sse.NewHub(store, "node-a", liveFactory{}), fixedConfig{cfg}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	reqCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/sse/stream?channels=room:vod:1001", nil).WithContext(reqCtx)
	w := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		defer close(done)
		r.ServeHTTP(w, req)
	}()

	// Wait until the slot is acquired (the live loop is running).
	waitFor(t, func() bool {
		n, err := sse.NewLimiter(store, "node-a").Count(context.Background(), time.Now().Unix())
		return err == nil && n == 1
	}, 5*time.Second)

	cancel() // simulate client disconnect

	// The slot must be reclaimed promptly (not after the 30s+ lease TTL).
	waitFor(t, func() bool {
		n, err := sse.NewLimiter(store, "node-a").Count(context.Background(), time.Now().Unix())
		return err == nil && n == 0
	}, 5*time.Second)

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stream handler did not return after disconnect")
	}
}

func testV27644ValkeyFailClosed(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{
		Addr:         "127.0.0.1:1",
		DialTimeout:  200 * time.Millisecond,
		ReadTimeout:  200 * time.Millisecond,
		WriteTimeout: 200 * time.Millisecond,
		MaxRetries:   -1,
	})
	t.Cleanup(func() { _ = rdb.Close() })

	api := NewApi(sse.NewHub(sse.NewValkeyStore(rdb), "node-a", &scriptedFactory{}), fixedConfig{sse.DefaultConfig()}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, "/api/sse/stream?channels=room:vod:1001", nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "dependency_unavailable" {
		t.Fatalf("error = %q, want dependency_unavailable", env.Error)
	}
}

func testV27761Enabled(t *testing.T) {
	cfg := sse.DefaultConfig()
	cfg.HeartbeatSec = 15
	api := NewApi(newMemHub("node-a", &scriptedFactory{}), fixedConfig{cfg}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, RealtimeConfigPath, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	var data struct {
		Enabled   bool   `json:"enabled"`
		SSEURL    string `json:"sse_url"`
		Heartbeat int    `json:"heartbeat"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if !data.Enabled || data.SSEURL != SSEURL || data.Heartbeat != 15 {
		t.Fatalf("data = %+v, want enabled sse_url=/api/sse/stream heartbeat=15", data)
	}
	if !hexTraceID.MatchString(env.TraceID) || w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("trace_id = %q / header %q, want 32 lowercase hex and match", env.TraceID, w.Header().Get("X-Trace-Id"))
	}
}

func testV27761SseDisabled(t *testing.T) {
	cfg := sse.DefaultConfig()
	cfg.Enabled = false
	api := NewApi(newMemHub("node-a", &scriptedFactory{}), fixedConfig{cfg}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, RealtimeConfigPath, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	var data map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if len(data) != 1 || data["enabled"] != false {
		t.Fatalf("data = %#v, want exactly {enabled:false}", data)
	}
}

// testV27761SseDisabledShortCircuit locks in the P2 fix: a disabled SSE scope
// must not query socialws (v11 `||` short-circuit), so a failing socialws
// dependency must not turn a 200 {enabled:false} into a 503.
func testV27761SseDisabledShortCircuit(t *testing.T) {
	cfg := sse.DefaultConfig()
	cfg.Enabled = false
	api := NewApi(newMemHub("node-a", &scriptedFactory{}), fixedConfig{cfg}, fixedUser{nil}, errSocialws{errors.New("db down")})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, RealtimeConfigPath, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	var data map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if len(data) != 1 || data["enabled"] != false {
		t.Fatalf("data = %#v, want exactly {enabled:false}", data)
	}
}

func testV27761SocialwsDisabled(t *testing.T) {
	api := NewApi(newMemHub("node-a", &scriptedFactory{}), fixedConfig{sse.DefaultConfig()}, fixedUser{nil}, fixedSocialws{false})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, RealtimeConfigPath, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	var data map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if len(data) != 1 || data["enabled"] != false {
		t.Fatalf("data = %#v, want exactly {enabled:false}", data)
	}
}

func testV27761ConfigError(t *testing.T) {
	api := NewApi(newMemHub("node-a", &scriptedFactory{}), errConfig{errors.New("valkey down")}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, RealtimeConfigPath, nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "dependency_unavailable" {
		t.Fatalf("error = %q, want dependency_unavailable", env.Error)
	}
}

func testV27761SocialwsError(t *testing.T) {
	api := NewApi(newMemHub("node-a", &scriptedFactory{}), fixedConfig{sse.DefaultConfig()}, fixedUser{nil}, errSocialws{errors.New("db down")})
	r := newRouter(api)

	w, env := doEnvelope(t, r, http.MethodGet, RealtimeConfigPath, nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %q)", w.Code, w.Body.String())
	}
	if env.Error != "dependency_unavailable" {
		t.Fatalf("error = %q, want dependency_unavailable", env.Error)
	}
}

// TestD11ValkeyStoreReplay exercises the positive ValkeyStore path over a real
// isolated synthetic Valkey: publish events into the window via EventPublisher
// (ValkeyStore + INCR/Lua) and reconnect with Last-Event-ID to prove the
// replay read (ZRangeByScore/HMGet/Get) returns the right frames over the wire.
// It needs a standalone synthetic Valkey: set VALKEY_ADDR=host:port (the test
// uses DB 12 and FlushDB at the start to isolate itself). Unset → skip; set but
// unreachable → fail (a mis-configured run cannot masquerade as a pass).
func TestD11ValkeyStoreReplay(t *testing.T) {
	addr := os.Getenv("VALKEY_ADDR")
	if addr == "" {
		t.Skip("VALKEY_ADDR not set; needs a standalone synthetic Valkey instance")
	}
	ctx := context.Background()
	rdb := redis.NewClient(&redis.Options{Addr: addr, DB: 12})
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("Valkey ping %s: %v", addr, err)
	}
	if err := rdb.FlushDB(ctx).Err(); err != nil {
		t.Fatalf("Valkey flushdb: %v", err)
	}

	store := sse.NewValkeyStore(rdb)
	pub := sse.NewPublisher(store, 200, 3600)
	for i := int64(1); i <= 3; i++ {
		if _, err := pub.Publish(ctx, "room:vod:1001", sse.EventTypeChatMessageCreated, map[string]any{"n": i}); err != nil {
			t.Fatalf("Publish(%d) error = %v", i, err)
		}
	}

	// A scripted (exhausted) source ends the live loop right after replay, so no
	// real pub/sub subscription is needed for this replay-only assertion.
	api := NewApi(sse.NewHub(store, "node-a", &scriptedFactory{}), fixedConfig{sse.DefaultConfig()}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	w, body := do(t, r, http.MethodGet, "/api/sse/stream?channels=room:vod:1001", map[string]string{"Last-Event-ID": "1"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, body)
	}
	if !strings.Contains(body, "id: 2\n") || !strings.Contains(body, "id: 3\n") {
		t.Fatalf("replay body = %q, want id: 2 and id: 3", body)
	}
	if strings.Contains(body, "id: 1\n") {
		t.Fatalf("replay duplicated event 1: %q", body)
	}
}

// TestD11ValkeyStoreDisconnectRelease exercises the production ValkeyStore
// disconnect path: acquire a slot, cancel the request context (client
// disconnect) and assert the lease is reclaimed immediately rather than left to
// expire after the TTL. It needs VALKEY_ADDR (uses DB 13 + FlushDB to isolate
// itself); unset → skip, set but unreachable → fail.
func TestD11ValkeyStoreDisconnectRelease(t *testing.T) {
	addr := os.Getenv("VALKEY_ADDR")
	if addr == "" {
		t.Skip("VALKEY_ADDR not set; needs a standalone synthetic Valkey instance")
	}
	ctx := context.Background()
	rdb := redis.NewClient(&redis.Options{Addr: addr, DB: 13})
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("Valkey ping %s: %v", addr, err)
	}
	if err := rdb.FlushDB(ctx).Err(); err != nil {
		t.Fatalf("Valkey flushdb: %v", err)
	}

	store := sse.NewValkeyStore(rdb)
	cfg := sse.DefaultConfig()
	cfg.HeartbeatSec = 1
	cfg.MaxLifetimeSec = 60

	api := NewApi(sse.NewHub(store, "node-a", liveFactory{}), fixedConfig{cfg}, fixedUser{nil}, fixedSocialws{true})
	r := newRouter(api)

	reqCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/sse/stream?channels=room:vod:1001", nil).WithContext(reqCtx)
	w := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		defer close(done)
		r.ServeHTTP(w, req)
	}()

	waitFor(t, func() bool {
		n, err := sse.NewLimiter(store, "node-a").Count(ctx, time.Now().Unix())
		return err == nil && n == 1
	}, 10*time.Second)

	cancel() // simulate client disconnect

	waitFor(t, func() bool {
		n, err := sse.NewLimiter(store, "node-a").Count(ctx, time.Now().Unix())
		return err == nil && n == 0
	}, 10*time.Second)

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stream handler did not return after disconnect")
	}
}
