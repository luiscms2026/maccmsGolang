package responses

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	svcchat "github.com/flipped-aurora/gin-vue-admin/server/service/aichat/chat"
	svcresponses "github.com/flipped-aurora/gin-vue-admin/server/service/aichat/responses"
	"github.com/gin-gonic/gin"
)

// --- test fakes ---

type fixedClock struct{ t time.Time }

func (c *fixedClock) Now() time.Time { return c.t }

type fakeUsers struct {
	userID uint32
	ok     bool
}

func (f fakeUsers) ResolveUser(*gin.Context) (uint32, bool) { return f.userID, f.ok }

type fakeSiteLang struct{ v string }

func (f fakeSiteLang) LangSet(*gin.Context) string { return f.v }

type fakeCaptcha struct{ ok bool }

func (f fakeCaptcha) Check(_ context.Context, _, _ string) bool { return f.ok }

type fakeRecall struct {
	result svcresponses.RecallResult
	err    error
	calls  int
}

func (f *fakeRecall) Recall(_ context.Context, _ string, _ []string, _ int, _ int, _ svcresponses.CatalogFilter, _ bool) (svcresponses.RecallResult, error) {
	f.calls++
	if f.err != nil {
		return svcresponses.RecallResult{}, f.err
	}
	return f.result, nil
}

type fakeDriver struct {
	err  error
	text string
}

func (f *fakeDriver) Stream(_ context.Context, _ svcresponses.DriverRequest, _ func(svcresponses.DriverEvent) error) (svcresponses.DriverResult, error) {
	if f.err != nil {
		return svcresponses.DriverResult{}, f.err
	}
	return svcresponses.DriverResult{Text: f.text}, nil
}

// --- helpers ---

func wiredGateConfig() svcchat.Config {
	return svcchat.Config{
		Enabled:              true,
		MaxQuestionChars:     0, // 0 => 8000 cap
		RequireLogin:         false,
		AnonCaptchaAfter:     1000,
		RateLimitEnabled:     false,
		DailyBudget:          0, // unlimited
		CircuitFailThreshold: 2,
		CircuitHoldSeconds:   30,
	}
}

func wiredResponsesConfig(extra func(*svcresponses.Config)) svcresponses.Config {
	c := svcresponses.Config{Enabled: true, ResponsesEnabled: true, Provider: "openai", APIKey: "k", Timeout: 10, LLMCallCap: 3}
	if extra != nil {
		extra(&c)
	}
	return c
}

func cardsFixture() []svcresponses.Card {
	return []svcresponses.Card{
		{"id": int64(1), "name": "星际穿越", "actor": "马修·麦康纳"},
		{"id": int64(2), "name": "流浪地球", "actor": "吴京"},
	}
}

type testDeps struct {
	mem    *svcresponses.Memory
	clock  *fixedClock
	recall *fakeRecall
	driver *fakeDriver
}

func buildApi(gateCfg svcchat.Config, respCfg svcresponses.Config, users UserResolver, siteLang SiteLangProvider) (*Api, *testDeps) {
	clock := &fixedClock{t: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)}

	gateStore := svcchat.NewMemoryStore()
	gateStore.SetNow(clock.Now)
	limiter := svcchat.NewLimiter(gateStore, clock)
	gate := svcchat.NewGate(func() svcchat.Config { return gateCfg }, limiter, fakeCaptcha{ok: true})

	mem := svcresponses.NewMemory()
	mem.SetNow(clock.Now)
	recall := &fakeRecall{result: svcresponses.RecallResult{Cards: cardsFixture(), CandidateCount: 2, Sources: map[string]any{"meili": "hit"}}}
	driver := &fakeDriver{}
	svc := svcresponses.New(svcresponses.Deps{
		Config:   func() svcresponses.Config { return respCfg },
		Threads:  mem,
		Quota:    mem,
		Recall:   recall,
		Driver:   driver,
		Actions:  mem,
		Feedback: mem,
	})

	return NewApi(gate, svc, users, siteLang), &testDeps{mem: mem, clock: clock, recall: recall, driver: driver}
}

func buildApiDefaults(users UserResolver) (*Api, *testDeps) {
	return buildApi(wiredGateConfig(), wiredResponsesConfig(nil), users, nil)
}

// doPost runs one POST through a fresh router and returns the recorder.
func doPost(api *Api, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitResponsesRouter(r.Group("/api"), api)
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.RemoteAddr = "1.2.3.4:5678"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// envelope is the v11 front-end failure envelope.
type envelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	TraceID string          `json:"trace_id"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
}

func decodeEnvelope(t *testing.T, w *httptest.ResponseRecorder) envelope {
	t.Helper()
	var e envelope
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatalf("decode envelope: %v (body %q)", err, w.Body.String())
	}
	return e
}

func assertError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d (body %q)", w.Code, status, w.Body.String())
	}
	e := decodeEnvelope(t, w)
	if e.Status != "error" {
		t.Fatalf("status field = %q, want error", e.Status)
	}
	if e.Error != code {
		t.Fatalf("error = %q, want %q", e.Error, code)
	}
	if e.Message == "" {
		t.Fatalf("message empty, want localized text")
	}
	if e.TraceID == "" {
		t.Fatalf("trace_id empty")
	}
}

// sseFrame is one parsed `event:` + `data:` block.
type sseFrame struct {
	event string
	data  map[string]any
}

// parseSSE splits the stream body into frames and decodes each data payload.
func parseSSE(t *testing.T, body string) []sseFrame {
	t.Helper()
	var frames []sseFrame
	for _, block := range strings.Split(body, "\n\n") {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		var event, dataLine string
		for _, line := range strings.Split(block, "\n") {
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				dataLine = strings.TrimPrefix(line, "data: ")
			}
		}
		if event == "" && dataLine == "" {
			t.Fatalf("unparseable SSE block: %q", block)
		}
		var data map[string]any
		if err := json.Unmarshal([]byte(dataLine), &data); err != nil {
			t.Fatalf("decode SSE data %q: %v", dataLine, err)
		}
		frames = append(frames, sseFrame{event: event, data: data})
	}
	return frames
}

func assertSSEHeaders(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if got := w.Header().Get("Content-Type"); got != "text/event-stream; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want text/event-stream; charset=utf-8", got)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", got)
	}
	if got := w.Header().Get("X-Accel-Buffering"); got != "no" {
		t.Fatalf("X-Accel-Buffering = %q, want no", got)
	}
	if got := w.Header().Get("X-Trace-Id"); got == "" {
		t.Fatalf("X-Trace-Id empty")
	}
	if got := w.Header().Get("Content-Language"); got != "zh-Hans" {
		t.Fatalf("Content-Language = %q, want zh-Hans (site language set)", got)
	}
}

// findFrame returns the first frame with the given event type.
func findFrame(t *testing.T, frames []sseFrame, typ string) map[string]any {
	t.Helper()
	for _, f := range frames {
		if f.event == typ {
			return f.data
		}
	}
	t.Fatalf("event %q not found in frames", typ)
	return nil
}

// asMap returns m[k] as map[string]any.
func asMap(t *testing.T, m map[string]any, k string) map[string]any {
	t.Helper()
	v, ok := m[k].(map[string]any)
	if !ok {
		t.Fatalf("field %q is not a map: %#v", k, m[k])
	}
	return v
}

// --- TestD14Responses: G05 positive + negative ---

func TestD14Responses(t *testing.T) {
	t.Run("fast_streams_to_completed_with_client_id_and_sequence", func(t *testing.T) {
		api, deps := buildApiDefaults(fakeUsers{userID: 0, ok: false})

		w := doPost(api, ResponsesPath, `{"input":"找部科幻片","metadata":{"search_mode":"fast"}}`, map[string]string{"X-Client-Id": "client_AAAA1111"})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		assertSSEHeaders(t, w)

		frames := parseSSE(t, w.Body.String())
		if len(frames) == 0 {
			t.Fatalf("no SSE frames emitted")
		}

		// sequence_number must start at 0 and increment by exactly one.
		for i, f := range frames {
			if f.data["type"] != f.event {
				t.Fatalf("frame %d: data.type=%v != event=%q", i, f.data["type"], f.event)
			}
			seq, ok := f.data["sequence_number"].(float64)
			if !ok {
				t.Fatalf("frame %d: sequence_number not a number: %#v", i, f.data["sequence_number"])
			}
			if int(seq) != i {
				t.Fatalf("frame %d: sequence_number=%v, want %d", i, seq, i)
			}
		}

		// First frame is response.created with the guest's client_id + thread_id.
		created := findFrame(t, frames, "response.created")
		resp := asMap(t, created, "response")
		if resp["client_id"] != "client_AAAA1111" {
			t.Fatalf("response.created client_id = %v, want client_AAAA1111", resp["client_id"])
		}
		if tid, _ := resp["thread_id"].(string); !strings.HasPrefix(tid, "thr_") {
			t.Fatalf("response.created thread_id = %v, want thr_…", resp["thread_id"])
		}
		if resp["status"] != "in_progress" {
			t.Fatalf("response.created status = %v, want in_progress", resp["status"])
		}

		// The stream ends with response.completed carrying movies/output_text.
		completed := findFrame(t, frames, "response.completed")
		cresp := asMap(t, completed, "response")
		if cresp["status"] != "completed" {
			t.Fatalf("response.completed status = %v, want completed", cresp["status"])
		}
		if cresp["output_text"] == "" || cresp["output_text"] == nil {
			t.Fatalf("response.completed output_text empty")
		}
		if _, ok := cresp["movies"]; !ok {
			t.Fatalf("response.completed missing movies")
		}

		if deps.recall.calls != 1 {
			t.Fatalf("recall calls = %d, want 1 (fast mode single step)", deps.recall.calls)
		}
	})

	t.Run("anonymous_first_request_generates_client_id", func(t *testing.T) {
		api, _ := buildApiDefaults(fakeUsers{userID: 0, ok: false})

		w := doPost(api, ResponsesPath, `{"input":"找部科幻片"}`, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		created := findFrame(t, parseSSE(t, w.Body.String()), "response.created")
		resp := asMap(t, created, "response")
		cid, _ := resp["client_id"].(string)
		if !strings.HasPrefix(cid, "cl_") || len(cid) != len("cl_")+24 {
			t.Fatalf("generated client_id = %q, want cl_ + 24 hex", cid)
		}
	})

	t.Run("switch_client_id_404", func(t *testing.T) {
		api, deps := buildApiDefaults(fakeUsers{userID: 0, ok: false})

		// Guest A creates a thread.
		w := doPost(api, ResponsesPath, `{"input":"找部科幻片"}`, map[string]string{"X-Client-Id": "client_AAAA1111"})
		if w.Code != http.StatusOK {
			t.Fatalf("first status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		resp := asMap(t, findFrame(t, parseSSE(t, w.Body.String()), "response.created"), "response")
		threadID, _ := resp["thread_id"].(string)

		// Guest B continues A's thread → not_found (indistinguishable).
		w2 := doPost(api, ResponsesPath, fmt.Sprintf(`{"input":"继续","metadata":{"thread_id":"%s"}}`, threadID), map[string]string{"X-Client-Id": "client_BBBB2222"})
		assertError(t, w2, http.StatusNotFound, "not_found")

		// The original thread still belongs to A and has 2 messages.
		th := deps.mem.Thread(threadID)
		if th == nil || th.ClientID != "client_AAAA1111" {
			t.Fatalf("thread ownership wrong: %+v", th)
		}
	})

	t.Run("thread_message_limit_409", func(t *testing.T) {
		api, deps := buildApiDefaults(fakeUsers{userID: 0, ok: false})
		ctx := context.Background()

		// Seed a thread at the 40-message cap (20 turns), so the next turn
		// (40+2=42 > 40) is rejected with ai_thread_message_limit.
		owner := svcresponses.ThreadOwner{ClientID: "client_AAAA1111"}
		thread, _, err := deps.mem.ResolveForTurn(ctx, owner, "", "", "seed", "fast")
		if err != nil {
			t.Fatalf("seed ResolveForTurn: %v", err)
		}
		for i := 0; i < 20; i++ {
			if err := deps.mem.AppendTurn(ctx, thread.ID, fmt.Sprintf("resp_seed_%d", i), "u", "a", nil, "fast"); err != nil {
				t.Fatalf("seed AppendTurn: %v", err)
			}
		}

		w := doPost(api, ResponsesPath, fmt.Sprintf(`{"input":"继续","metadata":{"thread_id":"%s"}}`, thread.UID), map[string]string{"X-Client-Id": "client_AAAA1111"})
		assertError(t, w, http.StatusConflict, "ai_thread_message_limit")
	})

	t.Run("disabled_404", func(t *testing.T) {
		cfg := wiredResponsesConfig(nil)
		cfg.ResponsesEnabled = false
		api, _ := buildApi(wiredGateConfig(), cfg, fakeUsers{userID: 0, ok: false}, nil)

		w := doPost(api, ResponsesPath, `{"input":"找部科幻片"}`, nil)
		assertError(t, w, http.StatusNotFound, "not_found")
	})

	t.Run("invalid_client_id_422", func(t *testing.T) {
		api, _ := buildApiDefaults(fakeUsers{userID: 0, ok: false})
		w := doPost(api, ResponsesPath, `{"input":"找部科幻片"}`, map[string]string{"X-Client-Id": "bad"})
		assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("missing_input_422", func(t *testing.T) {
		api, _ := buildApiDefaults(fakeUsers{userID: 0, ok: false})
		w := doPost(api, ResponsesPath, `{}`, map[string]string{"X-Client-Id": "client_AAAA1111"})
		assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("require_login_guest_401", func(t *testing.T) {
		cfg := wiredGateConfig()
		cfg.RequireLogin = true
		api, _ := buildApi(cfg, wiredResponsesConfig(nil), fakeUsers{userID: 0, ok: false}, nil)
		w := doPost(api, ResponsesPath, `{"input":"找部科幻片"}`, map[string]string{"X-Client-Id": "client_AAAA1111"})
		assertError(t, w, http.StatusUnauthorized, "unauthenticated")
	})

	t.Run("require_login_member_200", func(t *testing.T) {
		cfg := wiredGateConfig()
		cfg.RequireLogin = true
		api, _ := buildApi(cfg, wiredResponsesConfig(nil), fakeUsers{userID: 1, ok: true}, nil)
		w := doPost(api, ResponsesPath, `{"input":"找部科幻片"}`, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
	})

	t.Run("thinking_unavailable_streams_failed_nonretryable", func(t *testing.T) {
		cfg := wiredResponsesConfig(nil)
		cfg.Provider = "closedai" // not openai → ai_chat_unavailable
		api, _ := buildApi(wiredGateConfig(), cfg, fakeUsers{userID: 0, ok: false}, nil)

		w := doPost(api, ResponsesPath, `{"input":"找部科幻片","metadata":{"search_mode":"thinking"}}`, map[string]string{"X-Client-Id": "client_AAAA1111"})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (SSE, body %q)", w.Code, w.Body.String())
		}
		failed := findFrame(t, parseSSE(t, w.Body.String()), "response.failed")
		resp := asMap(t, failed, "response")
		if resp["status"] != "failed" {
			t.Fatalf("response.failed status = %v, want failed", resp["status"])
		}
		errObj := asMap(t, resp, "error")
		if errObj["code"] != "ai_chat_unavailable" {
			t.Fatalf("error.code = %v, want ai_chat_unavailable", errObj["code"])
		}
		if errObj["retryable"] != false {
			t.Fatalf("error.retryable = %v, want false", errObj["retryable"])
		}
	})

	t.Run("thinking_upstream_failure_streams_failed_retryable", func(t *testing.T) {
		api, deps := buildApiDefaults(fakeUsers{userID: 0, ok: false})
		deps.driver.err = fmt.Errorf("connection reset")

		w := doPost(api, ResponsesPath, `{"input":"找部科幻片","metadata":{"search_mode":"thinking"}}`, map[string]string{"X-Client-Id": "client_AAAA1111"})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (SSE, body %q)", w.Code, w.Body.String())
		}
		failed := findFrame(t, parseSSE(t, w.Body.String()), "response.failed")
		resp := asMap(t, failed, "response")
		errObj := asMap(t, resp, "error")
		if errObj["code"] != "ai_upstream_failed" {
			t.Fatalf("error.code = %v, want ai_upstream_failed", errObj["code"])
		}
		if errObj["retryable"] != true {
			t.Fatalf("error.retryable = %v, want true", errObj["retryable"])
		}
	})
}

// TestD14ClientToolResults covers the client-action resume endpoint (V23860).
func TestD14ClientToolResults(t *testing.T) {
	t.Run("resume_streams_to_completed", func(t *testing.T) {
		cfg := wiredResponsesConfig(func(c *svcresponses.Config) { c.LLMCallCap = 1 })
		api, deps := buildApi(wiredGateConfig(), cfg, fakeUsers{userID: 0, ok: false}, nil)
		ctx := context.Background()

		owner := svcresponses.ThreadOwner{ClientID: "client_AAAA1111"}
		thread, _, err := deps.mem.ResolveForTurn(ctx, owner, "", "", "找部科幻片", "fast")
		if err != nil {
			t.Fatalf("ResolveForTurn: %v", err)
		}
		responseID := "resp_000000000000000000000000"
		actionID := seedAction(deps.mem, thread.ID, responseID, "open_player")

		body := fmt.Sprintf(`{"response_id":"%s","action_id":"%s","action":"open_player","ok":true}`, responseID, actionID)
		w := doPost(api, ClientToolResultsPath, body, map[string]string{"X-Client-Id": "client_AAAA1111"})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		assertSSEHeaders(t, w)

		frames := parseSSE(t, w.Body.String())
		created := findFrame(t, frames, "response.created")
		resp := asMap(t, created, "response")
		if resp["previous_response_id"] != responseID {
			t.Fatalf("previous_response_id = %v, want %s", resp["previous_response_id"], responseID)
		}
		if resp["client_id"] != "client_AAAA1111" {
			t.Fatalf("client_id = %v, want client_AAAA1111", resp["client_id"])
		}
		// The resume completes (step-limited, no model call) and ends completed.
		findFrame(t, frames, "response.completed")
		// The action must be consumed.
		if a := deps.mem.Action(actionID); a == nil || a.Status != 2 {
			t.Fatalf("action not consumed: %+v", a)
		}
	})

	t.Run("missing_action_422", func(t *testing.T) {
		api, _ := buildApiDefaults(fakeUsers{userID: 0, ok: false})
		w := doPost(api, ClientToolResultsPath, `{"response_id":"resp_000000000000000000000000","ok":true}`, map[string]string{"X-Client-Id": "client_AAAA1111"})
		assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("empty_action_422", func(t *testing.T) {
		api, _ := buildApiDefaults(fakeUsers{userID: 0, ok: false})
		w := doPost(api, ClientToolResultsPath, `{"action":"","response_id":"resp_000000000000000000000000","action_id":"act_000000000000000000000000","ok":true}`, map[string]string{"X-Client-Id": "client_AAAA1111"})
		assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("unknown_action_404", func(t *testing.T) {
		api, _ := buildApiDefaults(fakeUsers{userID: 0, ok: false})
		w := doPost(api, ClientToolResultsPath, `{"action":"open_player","response_id":"resp_000000000000000000000000","action_id":"act_000000000000000000000000","ok":true}`, map[string]string{"X-Client-Id": "client_AAAA1111"})
		assertError(t, w, http.StatusNotFound, "not_found")
	})

	t.Run("other_owner_404", func(t *testing.T) {
		api, deps := buildApiDefaults(fakeUsers{userID: 0, ok: false})
		ctx := context.Background()

		owner := svcresponses.ThreadOwner{ClientID: "client_AAAA1111"}
		thread, _, err := deps.mem.ResolveForTurn(ctx, owner, "", "", "找部科幻片", "fast")
		if err != nil {
			t.Fatalf("ResolveForTurn: %v", err)
		}
		responseID := "resp_000000000000000000000000"
		actionID := seedAction(deps.mem, thread.ID, responseID, "open_player")

		body := fmt.Sprintf(`{"response_id":"%s","action_id":"%s","action":"open_player","ok":true}`, responseID, actionID)
		w := doPost(api, ClientToolResultsPath, body, map[string]string{"X-Client-Id": "client_BBBB2222"})
		assertError(t, w, http.StatusNotFound, "not_found")
	})

	t.Run("disabled_404", func(t *testing.T) {
		cfg := wiredResponsesConfig(nil)
		cfg.ResponsesEnabled = false
		api, _ := buildApi(wiredGateConfig(), cfg, fakeUsers{userID: 0, ok: false}, nil)
		w := doPost(api, ClientToolResultsPath, `{"action":"open_player","response_id":"resp_000000000000000000000000","action_id":"act_000000000000000000000000","ok":true}`, map[string]string{"X-Client-Id": "client_AAAA1111"})
		assertError(t, w, http.StatusNotFound, "not_found")
	})
}

// TestD14Feedback covers the per-response feedback endpoint (V23936).
func TestD14Feedback(t *testing.T) {
	t.Run("feedback_happy_path_and_shape", func(t *testing.T) {
		api, _ := buildApiDefaults(fakeUsers{userID: 0, ok: false})

		// Create a response first, then submit feedback against it.
		w := doPost(api, ResponsesPath, `{"input":"找部科幻片"}`, map[string]string{"X-Client-Id": "client_AAAA1111"})
		if w.Code != http.StatusOK {
			t.Fatalf("create status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		resp := asMap(t, findFrame(t, parseSSE(t, w.Body.String()), "response.completed"), "response")
		responseID, _ := resp["id"].(string)

		fb := doPost(api, fmt.Sprintf("/api/ai/responses/%s/feedback", responseID), `{"kind":"feedback","rating":"up","reason":"不错","detail":{"helpful":true}}`, map[string]string{"X-Client-Id": "client_AAAA1111"})
		if fb.Code != http.StatusOK {
			t.Fatalf("feedback status = %d, want 200 (body %q)", fb.Code, fb.Body.String())
		}
		e := decodeEnvelope(t, fb)
		if e.Status != "ok" {
			t.Fatalf("status field = %q, want ok", e.Status)
		}
		var data struct {
			ID         int64          `json:"id"`
			ResponseID string         `json:"response_id"`
			Kind       string         `json:"kind"`
			Rating     *string        `json:"rating"`
			Reason     string         `json:"reason"`
			Detail     map[string]any `json:"detail"`
		}
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("decode data: %v", err)
		}
		if data.ResponseID != responseID || data.Kind != "feedback" {
			t.Fatalf("feedback row = %+v", data)
		}
		if data.Rating == nil || *data.Rating != "up" {
			t.Fatalf("rating = %v, want up", data.Rating)
		}
		if data.Reason != "不错" {
			t.Fatalf("reason = %q, want 不错", data.Reason)
		}
	})

	t.Run("feedback_other_owner_404", func(t *testing.T) {
		api, _ := buildApiDefaults(fakeUsers{userID: 0, ok: false})

		w := doPost(api, ResponsesPath, `{"input":"找部科幻片"}`, map[string]string{"X-Client-Id": "client_AAAA1111"})
		resp := asMap(t, findFrame(t, parseSSE(t, w.Body.String()), "response.completed"), "response")
		responseID, _ := resp["id"].(string)

		fb := doPost(api, fmt.Sprintf("/api/ai/responses/%s/feedback", responseID), `{"kind":"feedback","rating":"up"}`, map[string]string{"X-Client-Id": "client_BBBB2222"})
		assertError(t, fb, http.StatusNotFound, "not_found")
	})

	t.Run("feedback_invalid_body_422", func(t *testing.T) {
		api, _ := buildApiDefaults(fakeUsers{userID: 0, ok: false})

		w := doPost(api, ResponsesPath, `{"input":"找部科幻片"}`, map[string]string{"X-Client-Id": "client_AAAA1111"})
		resp := asMap(t, findFrame(t, parseSSE(t, w.Body.String()), "response.completed"), "response")
		responseID, _ := resp["id"].(string)

		fb := doPost(api, fmt.Sprintf("/api/ai/responses/%s/feedback", responseID), `{"kind":"feedback"}`, map[string]string{"X-Client-Id": "client_AAAA1111"})
		assertError(t, fb, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("feedback_disabled_404", func(t *testing.T) {
		cfg := wiredResponsesConfig(nil)
		cfg.ResponsesEnabled = false
		api, _ := buildApi(wiredGateConfig(), cfg, fakeUsers{userID: 0, ok: false}, nil)
		w := doPost(api, "/api/ai/responses/resp_000000000000000000000000/feedback", `{"kind":"feedback","rating":"up"}`, map[string]string{"X-Client-Id": "client_AAAA1111"})
		assertError(t, w, http.StatusNotFound, "not_found")
	})
}

// TestD14DisconnectRollback proves the adapter's disconnect detection surfaces
// ErrClientDisconnected (so the service rolls back) when the request context is
// cancelled mid-stream.
func TestD14DisconnectRollback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	sink := &streamSink{w: httptest.NewRecorder(), ctx: ctx}
	cancel()

	if _, err := sink.Write([]byte("event: x\ndata: {}\n\n")); err != svcresponses.ErrClientDisconnected {
		t.Fatalf("Write on cancelled ctx = %v, want ErrClientDisconnected", err)
	}
}

// seedAction records a pending client action in the Memory store (mirrors the
// service package's own test helper).
func seedAction(mem *svcresponses.Memory, threadID int64, responseID, name string) string {
	actionID, err := mem.Create(context.Background(), svcresponses.ClientActionInput{
		ThreadID:   threadID,
		ResponseID: responseID,
		Name:       name,
		Arguments:  map[string]any{"variant_id": int64(1)},
		StateJSON:  `{"history":[],"agent":{"candidates":[],"presented":[],"followups":[],"terms":[],"sources":{},"images":[],"expanded":false,"output_index":0,"version_confirmed":false},"calls":1,"tool_call_id":"c1","request":{"movie":{},"context":{},"client_tools":["open_player"],"client_context":{}}}`,
		CreatedAt:  "2026-01-01 00:00:00",
	})
	if err != nil {
		panic(err)
	}
	return actionID
}
