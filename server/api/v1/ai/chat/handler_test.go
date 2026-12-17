package chat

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
	"github.com/gin-gonic/gin"
)

// --- test fakes ---

type fixedClock struct{ t time.Time }

func (c *fixedClock) Now() time.Time { return c.t }

// fakeCaptcha records the kind/token it was asked to check so a test can lock
// the adapter into passing kind="ai_chat" and the raw X-Verify-Token value.
type fakeCaptcha struct {
	ok    bool
	kind  string
	token string
}

func (f *fakeCaptcha) Check(_ context.Context, kind, token string) bool {
	f.kind = kind
	f.token = token
	return f.ok
}

// fakeSiteLang returns a fixed site language set for Content-Language.
type fakeSiteLang struct{ v string }

func (f fakeSiteLang) LangSet(*gin.Context) string { return f.v }

type fakeSearcher struct {
	rows map[int][]svcchat.CatalogRow
}

func (f *fakeSearcher) Search(_ context.Context, mid int, _ []string, _ int, _ svcchat.CatalogFilter, _ bool) ([]svcchat.CatalogRow, error) {
	return f.rows[mid], nil
}

type fakeUsers struct {
	userID uint32
	ok     bool
}

func (f fakeUsers) ResolveUser(*gin.Context) (uint32, bool) { return f.userID, f.ok }

type captureLogger struct{ lines []string }

func (c *captureLogger) Errorf(format string, args ...any) {
	c.lines = append(c.lines, fmt.Sprintf(format, args...))
}

func (c *captureLogger) String() string { return strings.Join(c.lines, "\n") }

// --- helpers ---

// wiredConfig returns an enabled ai_search config with a secret API key, no
// rate limit, unlimited budget and a closed circuit (the positive baseline).
func wiredConfig() svcchat.Config {
	return svcchat.Config{
		Enabled:              true,
		MaxQuestionChars:     0, // 0 => 8000 cap
		RequireLogin:         false,
		AnonCaptchaAfter:     3,
		RateLimitEnabled:     false,
		RateLimitWindow:      60,
		RateLimitMax:         10,
		DailyBudget:          0, // unlimited
		CircuitFailThreshold: 2,
		CircuitHoldSeconds:   30,
		ResponseLanguage:     "auto",
		Provider:             "openai",
		APIKey:               "sk-test-secret-key-12345",
		APIBase:              "https://api.openai.com/v1",
		Model:                "gpt-4o-mini",
		MaxOutputTokens:      256,
	}
}

func sciFiRows() map[int][]svcchat.CatalogRow {
	return map[int][]svcchat.CatalogRow{
		svcchat.MidVod: {
			{ID: 101, Name: "星际穿越", Pic: "/img/101.jpg", Hits: 9000, Actor: "马修·麦康纳", TypeID: 7, Year: 2014, Score: 3.1},
			{ID: 102, Name: "流浪地球", Pic: "/img/102.jpg", Hits: 8500, Actor: "吴京", TypeID: 7, Year: 2019, Score: 2.9},
		},
		svcchat.MidArt:   {{ID: 201, Name: "科幻文学导论", Hits: 120, TypeID: 2, Score: 1.2}},
		svcchat.MidManga: {{ID: 301, Name: "三体漫画", Hits: 500, TypeID: 3, Score: 1.0}},
	}
}

type testDeps struct {
	store   *svcchat.MemoryStore
	clock   *fixedClock
	limiter *svcchat.AiChatLimiter
	driver  *svcchat.FakeDriver
	logger  *captureLogger
	captcha *fakeCaptcha
}

func buildApi(cfg svcchat.Config, users UserResolver, captcha *fakeCaptcha) (*Api, *testDeps) {
	return buildApiWithLang(cfg, users, captcha, nil)
}

func buildApiWithLang(cfg svcchat.Config, users UserResolver, captcha *fakeCaptcha, siteLang SiteLangProvider) (*Api, *testDeps) {
	store := svcchat.NewMemoryStore()
	clock := &fixedClock{t: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)}
	store.SetNow(clock.Now)
	limiter := svcchat.NewLimiter(store, clock)
	gate := svcchat.NewGate(func() svcchat.Config { return cfg }, limiter, captcha)
	driver := svcchat.NewFakeDriver(svcchat.CompletionResult{Text: "这是对关键词的简要说明。", OutputTokens: 8})
	logger := &captureLogger{}
	svc := svcchat.NewService(func() svcchat.Config { return cfg }, &fakeSearcher{rows: sciFiRows()}, driver, limiter, logger)
	return NewApi(gate, svc, users, siteLang), &testDeps{store: store, clock: clock, limiter: limiter, driver: driver, logger: logger, captcha: captcha}
}

// doPost runs one POST /api/ai/chat through a fresh router and returns the
// recorder. remoteAddr defaults to a fixed client address when empty.
func doPost(api *Api, body string, headers map[string]string, remoteAddr string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitChatRouter(r.Group("/api"), api)
	req := httptest.NewRequest(http.MethodPost, ChatPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if remoteAddr == "" {
		remoteAddr = "1.2.3.4:5678"
	}
	req.RemoteAddr = remoteAddr
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// envelope is the v11 front-end success/failure envelope.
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

// payload is the success data shape this adapter emits.
type payload struct {
	Tag         string         `json:"tag"`
	CMSHit      bool           `json:"cms_hit"`
	CMSCount    int            `json:"cms_count"`
	Cards       []svcchat.Card `json:"cards"`
	Content     string         `json:"content"`
	Suggestions []string       `json:"suggestions"`
	TraceID     string         `json:"trace_id"`
}

func decodePayload(t *testing.T, e envelope) payload {
	t.Helper()
	var p payload
	if err := json.Unmarshal(e.Data, &p); err != nil {
		t.Fatalf("decode payload: %v (data %q)", err, string(e.Data))
	}
	return p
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

// --- TestD14Chat: G01 positive + negative gates ---

func TestD14Chat(t *testing.T) {
	t.Run("positive_payload_content_language_and_envelope", func(t *testing.T) {
		cfg := wiredConfig()
		api, deps := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})

		w := doPost(api, `{"question":"找部科幻片","mid":0,"limit":2}`, nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		if got := w.Header().Get("Content-Language"); got != "zh-Hans" {
			t.Fatalf("Content-Language = %q, want zh-Hans (site language set)", got)
		}
		if got := w.Header().Get("X-Trace-Id"); got == "" {
			t.Fatalf("X-Trace-Id empty")
		}

		e := decodeEnvelope(t, w)
		if e.Status != "ok" {
			t.Fatalf("status field = %q, want ok", e.Status)
		}
		p := decodePayload(t, e)
		if !p.CMSHit || p.CMSCount != 2 || len(p.Cards) == 0 {
			t.Fatalf("cms_hit=%v cms_count=%d cards=%d, want hit/2/non-empty", p.CMSHit, p.CMSCount, len(p.Cards))
		}
		if strings.TrimSpace(p.Content) == "" {
			t.Fatalf("content empty, want non-empty text")
		}
		if len(p.Suggestions) == 0 {
			t.Fatalf("suggestions empty")
		}

		// The secret reaches the driver but never the response or the log.
		if deps.driver.Calls() != 1 {
			t.Fatalf("driver calls = %d, want 1", deps.driver.Calls())
		}
		if got := deps.driver.Received()[0].Secret; got != cfg.APIKey {
			t.Fatalf("driver secret = %q, want cfg key", got)
		}
		if strings.Contains(w.Body.String(), cfg.APIKey) {
			t.Fatalf("response leaked the API key: %q", w.Body.String())
		}
		if strings.Contains(deps.logger.String(), cfg.APIKey) {
			t.Fatalf("log leaked the API key: %q", deps.logger.String())
		}
	})

	t.Run("content_language_uses_site_lang_set_not_answer_lang", func(t *testing.T) {
		cfg := wiredConfig()
		// A Chinese question resolves an answer language of "zh", but the
		// Content-Language header must stay the injected site language set.
		api, _ := buildApiWithLang(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{}, fakeSiteLang{v: "zh-Hant"})
		w := doPost(api, `{"question":"找部科幻片"}`, nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		if got := w.Header().Get("Content-Language"); got != "zh-Hant" {
			t.Fatalf("Content-Language = %q, want zh-Hant (site language set, not answer language zh)", got)
		}
	})

	t.Run("content_language_empty_provider_falls_back_zh_Hans", func(t *testing.T) {
		cfg := wiredConfig()
		api, _ := buildApiWithLang(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{}, fakeSiteLang{v: "  "})
		w := doPost(api, `{"question":"find a sci-fi film"}`, nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		if got := w.Header().Get("Content-Language"); got != "zh-Hans" {
			t.Fatalf("Content-Language = %q, want zh-Hans (default fallback)", got)
		}
	})

	t.Run("trim_question_before_service", func(t *testing.T) {
		cfg := wiredConfig()
		api, deps := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})
		w := doPost(api, `{"question":"  找部科幻片  "}`, nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}

		// The billable prompt must receive the trimmed question (v11 passes
		// trim($body['question']) to buildPayload), and the follow-up must not
		// carry the surrounding whitespace.
		if deps.driver.Calls() != 1 {
			t.Fatalf("driver calls = %d, want 1", deps.driver.Calls())
		}
		userMsg := deps.driver.Received()[0].Messages[1].Content
		if !strings.Contains(userMsg, "「找部科幻片」") {
			t.Fatalf("driver user prompt = %q, want trimmed question", userMsg)
		}
		if strings.Contains(userMsg, "「  找部科幻片  」") {
			t.Fatalf("driver user prompt carries untrimmed question: %q", userMsg)
		}

		p := decodePayload(t, decodeEnvelope(t, w))
		if len(p.Suggestions) == 0 {
			t.Fatalf("suggestions empty")
		}
		last := p.Suggestions[len(p.Suggestions)-1]
		if last != "继续搜索：找部科幻片 tag_mixed" {
			t.Fatalf("last suggestion = %q, want trimmed follow-up", last)
		}
	})

	t.Run("negative_disabled_404", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.Enabled = false
		api, _ := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})
		w := doPost(api, `{"question":"找部科幻片"}`, nil, "")
		assertError(t, w, http.StatusNotFound, "not_found")
	})

	t.Run("negative_empty_question_422", func(t *testing.T) {
		cfg := wiredConfig()
		api, _ := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})
		w := doPost(api, `{"question":""}`, nil, "")
		assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("negative_missing_question_422", func(t *testing.T) {
		cfg := wiredConfig()
		api, _ := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})
		w := doPost(api, `{}`, nil, "")
		assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("negative_whitespace_question_422", func(t *testing.T) {
		cfg := wiredConfig()
		api, _ := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})
		// Whitespace-only passes shape validation (v11 require) and is trimmed
		// to empty by the gate → 422.
		w := doPost(api, `{"question":"   "}`, nil, "")
		assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("negative_question_not_string_422", func(t *testing.T) {
		cfg := wiredConfig()
		api, _ := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})
		w := doPost(api, `{"question":123}`, nil, "")
		assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("negative_invalid_mid_422", func(t *testing.T) {
		cfg := wiredConfig()
		api, _ := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})
		w := doPost(api, `{"question":"找部科幻片","mid":99}`, nil, "")
		assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("negative_invalid_limit_422", func(t *testing.T) {
		cfg := wiredConfig()
		api, _ := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})
		w := doPost(api, `{"question":"找部科幻片","limit":13}`, nil, "")
		assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("negative_null_mid_422", func(t *testing.T) {
		cfg := wiredConfig()
		api, _ := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})
		w := doPost(api, `{"question":"找部科幻片","mid":null}`, nil, "")
		assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("negative_malformed_json_422", func(t *testing.T) {
		cfg := wiredConfig()
		api, _ := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})
		w := doPost(api, `{not json`, nil, "")
		assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("negative_too_long_422", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.MaxQuestionChars = 5
		api, _ := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})
		w := doPost(api, `{"question":"一二三四五六"}`, nil, "")
		assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("negative_require_login_guest_401", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.RequireLogin = true
		api, _ := buildApi(cfg, fakeUsers{userID: 0, ok: false}, &fakeCaptcha{})
		w := doPost(api, `{"question":"找部科幻片"}`, nil, "")
		assertError(t, w, http.StatusUnauthorized, "unauthenticated")
	})

	t.Run("require_login_member_200", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.RequireLogin = true
		api, _ := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})
		w := doPost(api, `{"question":"找部科幻片"}`, nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
	})

	t.Run("negative_anon_window_captcha_403", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.AnonCaptchaAfter = 1
		api, deps := buildApi(cfg, fakeUsers{userID: 0, ok: false}, &fakeCaptcha{ok: false})

		if w := doPost(api, `{"question":"第一次匿名"}`, nil, ""); w.Code != http.StatusOK {
			t.Fatalf("first anonymous call status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		deps.clock.t = deps.clock.t.Add(time.Second)
		w := doPost(api, `{"question":"第二次匿名"}`, nil, "")
		assertError(t, w, http.StatusForbidden, "ai_chat_captcha_required")
	})

	t.Run("captcha_valid_token_passes_window", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.AnonCaptchaAfter = 1
		api, deps := buildApi(cfg, fakeUsers{userID: 0, ok: false}, &fakeCaptcha{ok: true})

		if w := doPost(api, `{"question":"第一次匿名"}`, nil, ""); w.Code != http.StatusOK {
			t.Fatalf("first anonymous call status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		deps.clock.t = deps.clock.t.Add(time.Second)
		w := doPost(api, `{"question":"第二次匿名"}`, map[string]string{"X-Verify-Token": "valid-token"}, "")
		if w.Code != http.StatusOK {
			t.Fatalf("call with valid token status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		// The handler must hand the gate's captcha check kind="ai_chat" and the
		// raw X-Verify-Token header value (not a trimmed/synthesized token).
		if deps.captcha.kind != "ai_chat" {
			t.Fatalf("captcha kind = %q, want ai_chat", deps.captcha.kind)
		}
		if deps.captcha.token != "valid-token" {
			t.Fatalf("captcha token = %q, want valid-token", deps.captcha.token)
		}
	})

	t.Run("negative_rate_limit_429_retry_after", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.RateLimitEnabled = true
		cfg.RateLimitWindow = 10
		cfg.RateLimitMax = 1
		api, deps := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})

		if w := doPost(api, `{"question":"第一次"}`, nil, "9.9.9.9:1234"); w.Code != http.StatusOK {
			t.Fatalf("first call status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		deps.clock.t = deps.clock.t.Add(time.Second)
		w := doPost(api, `{"question":"第二次"}`, nil, "9.9.9.9:1234")
		assertError(t, w, http.StatusTooManyRequests, "too_many_requests")
		if got := w.Header().Get("Retry-After"); got != "9" {
			t.Fatalf("Retry-After = %q, want 9", got)
		}
	})

	t.Run("negative_daily_budget_503", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.DailyBudget = 1
		api, _ := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})

		if w := doPost(api, `{"question":"第一次"}`, nil, ""); w.Code != http.StatusOK {
			t.Fatalf("first call status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		w := doPost(api, `{"question":"第二次"}`, nil, "")
		assertError(t, w, http.StatusServiceUnavailable, "ai_chat_daily_exceeded")
	})

	t.Run("negative_circuit_open_503", func(t *testing.T) {
		cfg := wiredConfig()
		cfg.CircuitFailThreshold = 1
		api, deps := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})
		deps.driver.SetError(&svcchat.UpstreamError{Status: 500, Endpoint: "https://api.openai.com/v1"})

		// First request passes the gate (circuit closed) but the upstream
		// fails, recording one failure → circuit opens (threshold=1).
		if w := doPost(api, `{"question":"第一次"}`, nil, ""); w.Code != http.StatusOK {
			t.Fatalf("first call status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		w := doPost(api, `{"question":"第二次"}`, nil, "")
		assertError(t, w, http.StatusServiceUnavailable, "ai_chat_circuit_open")
	})

	t.Run("mid13_normalized_to_12", func(t *testing.T) {
		cfg := wiredConfig()
		api, _ := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})
		w := doPost(api, `{"question":"三体","mid":13,"limit":3}`, nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		p := decodePayload(t, decodeEnvelope(t, w))
		if len(p.Cards) == 0 || p.Cards[0].Mid != svcchat.MidManga {
			t.Fatalf("mid=13 should normalize to manga(12): cards=%+v", p.Cards)
		}
	})
}

// TestD14ChatSecretNeverLeakedOnFailure verifies v11 取舍 4 at the adapter
// level: even when the upstream fails, the response body and the adapter never
// carry the API key (the adapter has no logger and never serializes the key).
func TestD14ChatSecretNeverLeakedOnFailure(t *testing.T) {
	cfg := wiredConfig()
	api, deps := buildApi(cfg, fakeUsers{userID: 1, ok: true}, &fakeCaptcha{})
	deps.driver.SetError(&svcchat.UpstreamError{Status: 500, Endpoint: "https://api.openai.com/v1"})

	w := doPost(api, `{"question":"找部科幻片"}`, nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), cfg.APIKey) {
		t.Fatalf("response leaked the API key: %q", w.Body.String())
	}
	if strings.Contains(deps.logger.String(), cfg.APIKey) {
		t.Fatalf("log leaked the API key: %q", deps.logger.String())
	}
}
