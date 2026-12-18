package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	assistantsvc "github.com/flipped-aurora/gin-vue-admin/server/service/ai/assistant"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/budget"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// ——— fakes ———

// fixedActor resolves a fixed identity + permission set (or a fixed error).
type fixedActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (a fixedActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	if a.err != nil {
		return 0, nil, a.err
	}
	return a.id, a.set, nil
}

// fakeAssistant / fakeEditor / fakeEnhance script the three service surfaces for
// error-mapping tests; they never touch a config, rate limiter, budget or model.
type fakeAssistant struct {
	statusErr error
	chatErr   error
	statusRes assistantsvc.StatusResult
	chatRes   assistantsvc.ChatResult
}

func (f fakeAssistant) Status(context.Context, assistantsvc.Admin) (assistantsvc.StatusResult, error) {
	if f.statusErr != nil {
		return assistantsvc.StatusResult{}, f.statusErr
	}
	return f.statusRes, nil
}

func (f fakeAssistant) Chat(context.Context, assistantsvc.Admin, string, []assistantsvc.HistoryInput, *string, []string) (assistantsvc.ChatResult, error) {
	if f.chatErr != nil {
		return assistantsvc.ChatResult{}, f.chatErr
	}
	return f.chatRes, nil
}

type fakeEditor struct {
	err error
	res assistantsvc.EditorResult
}

func (f fakeEditor) Generate(context.Context, int64, string, string) (assistantsvc.EditorResult, error) {
	if f.err != nil {
		return assistantsvc.EditorResult{}, f.err
	}
	return f.res, nil
}

type fakeEnhance struct {
	status assistantsvc.EnhanceStatus
	err    error
	res    assistantsvc.EnhanceResult
}

func (f fakeEnhance) Status() assistantsvc.EnhanceStatus { return f.status }

func (f fakeEnhance) Enhance(context.Context, int64, string, string, string, string) (assistantsvc.EnhanceResult, error) {
	if f.err != nil {
		return assistantsvc.EnhanceResult{}, f.err
	}
	return f.res, nil
}

// ——— fixtures ———

func wildcardSet() *permissions.Set {
	return permissions.NewSet(permissions.Wildcard)
}

// noStarSet holds some unrelated admin action and must NOT carry the '*'
// super-admin marker (used to prove the access_scope=super gate denies 403).
func noStarSet() *permissions.Set {
	return permissions.NewSet(permissions.Action{Path: "/admin/admins", Method: http.MethodGet})
}

// ——— configs ———

func defaultAssistantConfig() assistantsvc.Config {
	return assistantsvc.Config{
		Enabled:            true,
		AccessScope:        "all",
		Provider:           "openai",
		Model:              "gpt-4o-mini",
		APIBase:            "https://api.example.com/v1",
		APIKey:             "assistant-key",
		Timeout:            30,
		MaxTokens:          1024,
		IncludeEnvSnapshot: true,
		RatePerMinute:      20,
		RetrieveChunks:     3,
	}
}

func defaultEditorConfig() assistantsvc.EditorConfig {
	return assistantsvc.EditorConfig{
		Enabled:  true,
		Provider: "openai",
		Model:    "gpt-4o-mini",
		APIBase:  "https://api.example.com/v1",
		APIKey:   "seo-key",
		Timeout:  30,
	}
}

func defaultEnhanceConfig() assistantsvc.EnhanceConfig {
	return assistantsvc.EnhanceConfig{
		Driver:          driver.DriverOpenAICompatible,
		Endpoint:        "https://api.example.com/v1/chat/completions",
		Secret:          "content-key",
		Model:           "gpt-4o-mini",
		MaxOutputTokens: 2048,
		TimeoutSeconds:  30,
	}
}

// unlimitedBudget is a real budget.Service with effectively-unlimited ceilings
// so positive enhance tests never hit the daily-call ceiling.
func unlimitedBudget() assistantsvc.BudgetGuard {
	return budget.New(budget.NewMemoryStore(), func(string) budget.Config {
		return budget.Config{
			MaxTokens:                  2048,
			DailyCallLimit:             100000,
			DailySpendLimitCents:       100000,
			CostPer1kOutputTokensCents: 0,
		}
	}, nil)
}

// ——— wiring ———

type envConfig struct {
	set          *permissions.Set
	actor        ActorResolver
	assistantCfg assistantsvc.Config
	editorCfg    assistantsvc.EditorConfig
	enhanceCfg   assistantsvc.EnhanceConfig
	plugin       bool
	budget       assistantsvc.BudgetGuard
	driver       *driver.FakeDriver
}

type testEnv struct {
	api    *Api
	engine *gin.Engine
	driver *driver.FakeDriver
}

// newEnv wires the three real assistant services over synthetic boundaries
// (in-memory rate limiter, FakeDriver, fixed configs, optional budget) into the
// adapter under a test gin router. No real model / Valkey / network call occurs.
func newEnv(t *testing.T, mutate func(*envConfig)) *testEnv {
	t.Helper()
	cfg := envConfig{
		set:          wildcardSet(),
		assistantCfg: defaultAssistantConfig(),
		editorCfg:    defaultEditorConfig(),
		enhanceCfg:   defaultEnhanceConfig(),
		plugin:       true,
	}
	if mutate != nil {
		mutate(&cfg)
	}

	drv := cfg.driver
	if drv == nil {
		drv = &driver.FakeDriver{Result: driver.Result{Text: " synthetic reply ", OutputTokens: 42}}
	}
	bg := cfg.budget
	if bg == nil {
		bg = unlimitedBudget()
	}

	rate := assistantsvc.NewMemoryRateLimiter()
	asvc := assistantsvc.New(
		func() assistantsvc.Config { return cfg.assistantCfg },
		func() []assistantsvc.Doc {
			return []assistantsvc.Doc{{File: "01-vod.md", Title: "影片管理", Content: "# 影片管理\n\n影片 (vod) 表管理影片。"}}
		},
		rate, drv, nil, nil,
	)
	esvc := assistantsvc.NewEditor(func() assistantsvc.EditorConfig { return cfg.editorCfg }, rate, drv, nil)
	xsvc := assistantsvc.NewEnhance(
		func() bool { return cfg.plugin },
		func() string { return "zh-cn" },
		func() assistantsvc.EnhanceConfig { return cfg.enhanceCfg },
		rate, bg, drv,
	)

	actor := cfg.actor
	if actor == nil {
		actor = fixedActor{id: 1, set: cfg.set}
	}
	api := NewApi(asvc, esvc, xsvc, actor)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/admin"), api)
	return &testEnv{api: api, engine: r, driver: drv}
}

// ——— HTTP helpers ———

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func decodeEnv(t *testing.T, w *httptest.ResponseRecorder) envelope {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return env
}

func decodeSuccess(t *testing.T, w *httptest.ResponseRecorder) map[string]json.RawMessage {
	t.Helper()
	env := decodeEnv(t, w)
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (body %s)", env.Code, w.Body.String())
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	return m
}

func assertErrorCode(t *testing.T, w *httptest.ResponseRecorder, code string) {
	t.Helper()
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), code) {
		t.Fatalf("data = %s, want %q", env.Data, code)
	}
}

// ——— 验收入口（TestD14） ———

// TestD14 is the D14 domain entry for the admin assistant / editor-assist /
// content-enhance HTTP slice (V44424 status, V44459 chat, V44561 editor-assist,
// V03750 enhance status, V03776 enhance), each with its positive case and
// identity / super-scope / gate / validation / rate-limit counter-examples.
func TestD14(t *testing.T) {
	t.Run("V44424", testV44424AssistantStatus)
	t.Run("V44459", testV44459AssistantChat)
	t.Run("V44561", testV44561EditorAssist)
	t.Run("V03750", testV03750EnhanceStatus)
	t.Run("V03776", testV03776Enhance)
}

// ——— V44424: GET /admin/ai/assistant/status ———

func testV44424AssistantStatus(t *testing.T) {
	t.Run("success_200_enabled", func(t *testing.T) {
		env := newEnv(t, nil)
		w := do(t, env.engine, http.MethodGet, "/admin/ai/assistant/status", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var enabled bool
		if err := json.Unmarshal(decodeSuccess(t, w)["enabled"], &enabled); err != nil || !enabled {
			t.Fatalf("enabled = %v err %v, want true", enabled, err)
		}
	})
	t.Run("super_without_star_403", func(t *testing.T) {
		cfg := defaultAssistantConfig()
		cfg.AccessScope = "super"
		env := newEnv(t, func(c *envConfig) { c.set = noStarSet(); c.assistantCfg = cfg })
		w := do(t, env.engine, http.MethodGet, "/admin/ai/assistant/status", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		assertErrorCode(t, w, "forbidden")
	})
	t.Run("super_with_star_200", func(t *testing.T) {
		cfg := defaultAssistantConfig()
		cfg.AccessScope = "super"
		env := newEnv(t, func(c *envConfig) { c.assistantCfg = cfg })
		w := do(t, env.engine, http.MethodGet, "/admin/ai/assistant/status", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
	})
	t.Run("unauthenticated_401", func(t *testing.T) {
		env := newEnv(t, func(c *envConfig) { c.actor = fixedActor{err: errors.New("expired")} })
		w := do(t, env.engine, http.MethodGet, "/admin/ai/assistant/status", "")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
		assertErrorCode(t, w, "unauthorized")
	})
	t.Run("nil_actor_403", func(t *testing.T) {
		env := newEnv(t, nil)
		env.api.actor = nil
		w := do(t, env.engine, http.MethodGet, "/admin/ai/assistant/status", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
	})
}

// ——— V44459: POST /admin/ai/assistant/chat ———

func testV44459AssistantChat(t *testing.T) {
	t.Run("success_200_reply_and_citations", func(t *testing.T) {
		env := newEnv(t, nil)
		body := `{"message":"如何新建影片?","history":[{"role":"user","content":"<b>你好</b>"}],"locale":"zh-Hans","menu_labels":["内容 → 影片"]}`
		w := do(t, env.engine, http.MethodPost, "/admin/ai/assistant/chat", body)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		m := decodeSuccess(t, w)
		var reply string
		if err := json.Unmarshal(m["reply"], &reply); err != nil || reply != "synthetic reply" {
			t.Fatalf("reply = %q err %v, want trimmed %q", reply, err, "synthetic reply")
		}
		var citations []map[string]string
		if err := json.Unmarshal(m["citations"], &citations); err != nil || len(citations) == 0 {
			t.Fatalf("citations = %v err %v, want at least one", citations, err)
		}
		if len(env.driver.Calls) != 1 {
			t.Fatalf("driver calls = %d, want 1", len(env.driver.Calls))
		}
		// The secret must never reach the reply/prompt surface the adapter emits.
		if strings.Contains(w.Body.String(), "assistant-key") {
			t.Fatal("api key leaked into the response")
		}
	})
	t.Run("super_without_star_403", func(t *testing.T) {
		cfg := defaultAssistantConfig()
		cfg.AccessScope = "super"
		env := newEnv(t, func(c *envConfig) { c.set = noStarSet(); c.assistantCfg = cfg })
		w := do(t, env.engine, http.MethodPost, "/admin/ai/assistant/chat", `{"message":"hi"}`)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		assertErrorCode(t, w, "forbidden")
		if len(env.driver.Calls) != 0 {
			t.Fatal("denied request must not call the driver")
		}
	})
	t.Run("empty_message_422", func(t *testing.T) {
		env := newEnv(t, nil)
		w := do(t, env.engine, http.MethodPost, "/admin/ai/assistant/chat", `{"message":"   "}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})
	t.Run("secret_paste_422", func(t *testing.T) {
		env := newEnv(t, nil)
		w := do(t, env.engine, http.MethodPost, "/admin/ai/assistant/chat", `{"message":"sk-abcdefghijklmnop"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "assistant_secret_paste")
	})
	t.Run("disabled_403", func(t *testing.T) {
		cfg := defaultAssistantConfig()
		cfg.Enabled = false
		env := newEnv(t, func(c *envConfig) { c.assistantCfg = cfg })
		w := do(t, env.engine, http.MethodPost, "/admin/ai/assistant/chat", `{"message":"hi"}`)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		assertErrorCode(t, w, "assistant_disabled")
	})
	t.Run("no_key_422", func(t *testing.T) {
		cfg := defaultAssistantConfig()
		cfg.APIKey = "  "
		env := newEnv(t, func(c *envConfig) { c.assistantCfg = cfg })
		w := do(t, env.engine, http.MethodPost, "/admin/ai/assistant/chat", `{"message":"hi"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "assistant_no_key")
	})
	t.Run("unknown_key_422", func(t *testing.T) {
		env := newEnv(t, nil)
		w := do(t, env.engine, http.MethodPost, "/admin/ai/assistant/chat", `{"message":"hi","evil":1}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
		if len(env.driver.Calls) != 0 {
			t.Fatal("unknown-key request must not call the driver")
		}
	})
	t.Run("bad_locale_422", func(t *testing.T) {
		env := newEnv(t, nil)
		w := do(t, env.engine, http.MethodPost, "/admin/ai/assistant/chat", `{"message":"hi","locale":"xx-XX"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})
	t.Run("menu_label_not_string_422", func(t *testing.T) {
		env := newEnv(t, nil)
		w := do(t, env.engine, http.MethodPost, "/admin/ai/assistant/chat", `{"message":"hi","menu_labels":[1]}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})
	t.Run("unauthenticated_401", func(t *testing.T) {
		env := newEnv(t, func(c *envConfig) { c.actor = fixedActor{err: errors.New("expired")} })
		w := do(t, env.engine, http.MethodPost, "/admin/ai/assistant/chat", `{"message":"hi"}`)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
	})
}

// ——— V44561: POST /admin/ai/editor-assist ———

func testV44561EditorAssist(t *testing.T) {
	t.Run("success_200_text", func(t *testing.T) {
		env := newEnv(t, nil)
		w := do(t, env.engine, http.MethodPost, "/admin/ai/editor-assist", `{"system_prompt":"sys","user_prompt":"user"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var text string
		if err := json.Unmarshal(decodeSuccess(t, w)["text"], &text); err != nil || text != "synthetic reply" {
			t.Fatalf("text = %q err %v, want %q", text, err, "synthetic reply")
		}
	})
	t.Run("both_empty_422", func(t *testing.T) {
		env := newEnv(t, nil)
		w := do(t, env.engine, http.MethodPost, "/admin/ai/editor-assist", `{"system_prompt":"   ","user_prompt":" "}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})
	t.Run("disabled_403", func(t *testing.T) {
		cfg := defaultEditorConfig()
		cfg.Enabled = false
		env := newEnv(t, func(c *envConfig) { c.editorCfg = cfg })
		w := do(t, env.engine, http.MethodPost, "/admin/ai/editor-assist", `{"user_prompt":"u"}`)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		assertErrorCode(t, w, "editor_ai_disabled")
	})
	t.Run("no_key_422", func(t *testing.T) {
		cfg := defaultEditorConfig()
		cfg.APIKey = ""
		env := newEnv(t, func(c *envConfig) { c.editorCfg = cfg })
		w := do(t, env.engine, http.MethodPost, "/admin/ai/editor-assist", `{"user_prompt":"u"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "assistant_no_key")
	})
	t.Run("unknown_key_422", func(t *testing.T) {
		env := newEnv(t, nil)
		w := do(t, env.engine, http.MethodPost, "/admin/ai/editor-assist", `{"user_prompt":"u","x":1}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})
	t.Run("unauthenticated_401", func(t *testing.T) {
		env := newEnv(t, func(c *envConfig) { c.actor = fixedActor{err: errors.New("expired")} })
		w := do(t, env.engine, http.MethodPost, "/admin/ai/editor-assist", `{"user_prompt":"u"}`)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
	})
}

// ——— V03750: GET /admin/ai/content/enhance ———

func testV03750EnhanceStatus(t *testing.T) {
	t.Run("available_true_200", func(t *testing.T) {
		env := newEnv(t, nil)
		w := do(t, env.engine, http.MethodGet, "/admin/ai/content/enhance", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var available bool
		if err := json.Unmarshal(decodeSuccess(t, w)["available"], &available); err != nil || !available {
			t.Fatalf("available = %v err %v, want true", available, err)
		}
	})
	t.Run("plugin_disabled_available_false_200", func(t *testing.T) {
		env := newEnv(t, func(c *envConfig) { c.plugin = false })
		w := do(t, env.engine, http.MethodGet, "/admin/ai/content/enhance", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var available bool
		if err := json.Unmarshal(decodeSuccess(t, w)["available"], &available); err != nil || available {
			t.Fatalf("available = %v err %v, want false", available, err)
		}
	})
	t.Run("unauthenticated_401", func(t *testing.T) {
		env := newEnv(t, func(c *envConfig) { c.actor = fixedActor{err: errors.New("expired")} })
		w := do(t, env.engine, http.MethodGet, "/admin/ai/content/enhance", "")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
	})
}

// ——— V03776: POST /admin/ai/content/enhance ———

func testV03776Enhance(t *testing.T) {
	t.Run("success_200_text", func(t *testing.T) {
		env := newEnv(t, nil)
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/enhance", `{"draft":"draft text","field":"content","title":"My Title","content_type":"article"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var text string
		if err := json.Unmarshal(decodeSuccess(t, w)["text"], &text); err != nil || text != "synthetic reply" {
			t.Fatalf("text = %q err %v, want %q", text, err, "synthetic reply")
		}
		if len(env.driver.Calls) != 1 {
			t.Fatalf("driver calls = %d, want 1", len(env.driver.Calls))
		}
		if strings.Contains(env.driver.Calls[0].Prompt, "content-key") {
			t.Fatal("channel secret leaked into the prompt")
		}
	})
	t.Run("plugin_not_enabled_422", func(t *testing.T) {
		env := newEnv(t, func(c *envConfig) { c.plugin = false })
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/enhance", `{"draft":"draft"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "plugin_not_enabled")
		if len(env.driver.Calls) != 0 {
			t.Fatal("disabled plugin must not call the driver")
		}
	})
	t.Run("empty_draft_422", func(t *testing.T) {
		env := newEnv(t, nil)
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/enhance", `{"draft":"   "}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})
	t.Run("missing_draft_422", func(t *testing.T) {
		env := newEnv(t, nil)
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/enhance", `{}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
	})
	t.Run("bad_field_422", func(t *testing.T) {
		env := newEnv(t, nil)
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/enhance", `{"draft":"d","field":"video"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})
	t.Run("bad_content_type_422", func(t *testing.T) {
		env := newEnv(t, nil)
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/enhance", `{"draft":"d","content_type":"foo"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
	})
	t.Run("no_key_422", func(t *testing.T) {
		cfg := defaultEnhanceConfig()
		cfg.Secret = ""
		env := newEnv(t, func(c *envConfig) { c.enhanceCfg = cfg })
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/enhance", `{"draft":"d"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "assistant_no_key")
	})
	t.Run("unauthenticated_401", func(t *testing.T) {
		env := newEnv(t, func(c *envConfig) { c.actor = fixedActor{err: errors.New("expired")} })
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/enhance", `{"draft":"d"}`)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
	})
}

// ——— 固定 30 次/分限流（editor-assist） ———

// TestEditorAssistRateLimit429 proves the editor-assist endpoint maps the
// service's fixed 30/min per-admin rate limit to 429 too_many_requests with a
// Retry-After header, and the 31st request does not reach the driver.
func TestEditorAssistRateLimit429(t *testing.T) {
	env := newEnv(t, nil)
	for i := 0; i < 30; i++ {
		w := do(t, env.engine, http.MethodPost, "/admin/ai/editor-assist", `{"system_prompt":"s","user_prompt":"u"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("call %d: status = %d, want 200 (body %s)", i, w.Code, w.Body.String())
		}
	}
	w := do(t, env.engine, http.MethodPost, "/admin/ai/editor-assist", `{"system_prompt":"s","user_prompt":"u"}`)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("31st status = %d, want 429 (body %s)", w.Code, w.Body.String())
	}
	assertErrorCode(t, w, "too_many_requests")
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("429 must carry a Retry-After header")
	}
	if len(env.driver.Calls) != 30 {
		t.Fatalf("driver calls = %d, want 30 (31st must not reach the driver)", len(env.driver.Calls))
	}
}

// ——— 每日调用额度 429（真实 budget.Service 接线） ———

// TestEnhanceDailyQuota429 proves the enhance endpoint maps the service's
// ai_daily_quota_exceeded (a real budget.Service with daily_call_limit=1) to
// 429, and the over-limit call does not invoke the driver a second time.
func TestEnhanceDailyQuota429(t *testing.T) {
	bg := budget.New(budget.NewMemoryStore(), func(string) budget.Config {
		return budget.Config{
			MaxTokens:            2048,
			DailyCallLimit:       1,
			DailySpendLimitCents: 100000,
		}
	}, nil)
	env := newEnv(t, func(c *envConfig) { c.budget = bg })

	w := do(t, env.engine, http.MethodPost, "/admin/ai/content/enhance", `{"draft":"draft"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	w = do(t, env.engine, http.MethodPost, "/admin/ai/content/enhance", `{"draft":"draft"}`)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("second status = %d, want 429 (body %s)", w.Code, w.Body.String())
	}
	assertErrorCode(t, w, "ai_daily_quota_exceeded")
	if len(env.driver.Calls) != 1 {
		t.Fatalf("driver calls = %d, want 1 (over-limit call must not reach the driver)", len(env.driver.Calls))
	}
}

// ——— 服务错误映射 ———

// TestServiceErrorMapping pins every assistant sentinel code to its HTTP status
// through the adapter. The 429/503 cases assert a Retry-After header.
func TestServiceErrorMapping(t *testing.T) {
	cases := []struct {
		name     string
		build    func() (*Api, string, string, string)
		want     int
		wantCode string
	}{
		{"assistant_forbidden_403", func() (*Api, string, string, string) {
			return NewApi(fakeAssistant{statusErr: assistantsvc.ErrForbidden}, fakeEditor{}, fakeEnhance{}, fixedActor{id: 1, set: wildcardSet()}), http.MethodGet, "/admin/ai/assistant/status", ""
		}, http.StatusForbidden, "forbidden"},
		{"assistant_disabled_403", func() (*Api, string, string, string) {
			return NewApi(fakeAssistant{chatErr: assistantsvc.ErrAssistantDisabled}, fakeEditor{}, fakeEnhance{}, fixedActor{id: 1, set: wildcardSet()}), http.MethodPost, "/admin/ai/assistant/chat", `{"message":"hi"}`
		}, http.StatusForbidden, "assistant_disabled"},
		{"editor_ai_disabled_403", func() (*Api, string, string, string) {
			return NewApi(fakeAssistant{}, fakeEditor{err: assistantsvc.ErrEditorAiDisabled}, fakeEnhance{}, fixedActor{id: 1, set: wildcardSet()}), http.MethodPost, "/admin/ai/editor-assist", `{"user_prompt":"u"}`
		}, http.StatusForbidden, "editor_ai_disabled"},
		{"validation_failed_422", func() (*Api, string, string, string) {
			return NewApi(fakeAssistant{}, fakeEditor{err: assistantsvc.ErrValidation}, fakeEnhance{}, fixedActor{id: 1, set: wildcardSet()}), http.MethodPost, "/admin/ai/editor-assist", `{"user_prompt":"u"}`
		}, http.StatusUnprocessableEntity, "validation_failed"},
		{"assistant_no_key_422", func() (*Api, string, string, string) {
			return NewApi(fakeAssistant{}, fakeEditor{err: assistantsvc.ErrAssistantNoKey}, fakeEnhance{}, fixedActor{id: 1, set: wildcardSet()}), http.MethodPost, "/admin/ai/editor-assist", `{"user_prompt":"u"}`
		}, http.StatusUnprocessableEntity, "assistant_no_key"},
		{"assistant_secret_paste_422", func() (*Api, string, string, string) {
			return NewApi(fakeAssistant{chatErr: assistantsvc.ErrAssistantSecretPaste}, fakeEditor{}, fakeEnhance{}, fixedActor{id: 1, set: wildcardSet()}), http.MethodPost, "/admin/ai/assistant/chat", `{"message":"hi"}`
		}, http.StatusUnprocessableEntity, "assistant_secret_paste"},
		{"plugin_not_enabled_422", func() (*Api, string, string, string) {
			return NewApi(fakeAssistant{}, fakeEditor{}, fakeEnhance{err: assistantsvc.ErrPluginNotEnabled}, fixedActor{id: 1, set: wildcardSet()}), http.MethodPost, "/admin/ai/content/enhance", `{"draft":"d"}`
		}, http.StatusUnprocessableEntity, "plugin_not_enabled"},
		{"too_many_requests_429", func() (*Api, string, string, string) {
			return NewApi(fakeAssistant{}, fakeEditor{err: assistantsvc.ErrTooManyRequests}, fakeEnhance{}, fixedActor{id: 1, set: wildcardSet()}), http.MethodPost, "/admin/ai/editor-assist", `{"user_prompt":"u"}`
		}, http.StatusTooManyRequests, "too_many_requests"},
		{"ai_daily_quota_exceeded_429", func() (*Api, string, string, string) {
			return NewApi(fakeAssistant{}, fakeEditor{}, fakeEnhance{err: assistantsvc.ErrAiDailyQuotaExceeded}, fixedActor{id: 1, set: wildcardSet()}), http.MethodPost, "/admin/ai/content/enhance", `{"draft":"d"}`
		}, http.StatusTooManyRequests, "ai_daily_quota_exceeded"},
		{"assistant_upstream_failed_502", func() (*Api, string, string, string) {
			return NewApi(fakeAssistant{}, fakeEditor{err: assistantsvc.ErrAssistantUpstreamFailed}, fakeEnhance{}, fixedActor{id: 1, set: wildcardSet()}), http.MethodPost, "/admin/ai/editor-assist", `{"user_prompt":"u"}`
		}, http.StatusBadGateway, "assistant_upstream_failed"},
		{"dependency_unavailable_503", func() (*Api, string, string, string) {
			return NewApi(fakeAssistant{}, fakeEditor{}, fakeEnhance{err: assistantsvc.ErrDependencyUnavailable}, fixedActor{id: 1, set: wildcardSet()}), http.MethodPost, "/admin/ai/content/enhance", `{"draft":"d"}`
		}, http.StatusServiceUnavailable, "dependency_unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api, method, path, body := tc.build()
			gin.SetMode(gin.TestMode)
			r := gin.New()
			InitRouter(r.Group("/admin"), api)

			w := do(t, r, method, path, body)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.want, w.Body.String())
			}
			assertErrorCode(t, w, tc.wantCode)
			// Only the fixed-window 429 and the Valkey-fail-closed 503 carry a
			// Retry-After; ai_daily_quota_exceeded (a daily ceiling) is 429
			// without one.
			if tc.wantCode == "too_many_requests" || tc.wantCode == "dependency_unavailable" {
				if w.Header().Get("Retry-After") == "" {
					t.Fatalf("%s must carry a Retry-After header", tc.name)
				}
			}
		})
	}
}

// TestServiceErrorMapsInternalError proves a non-assistant error (e.g. a wiring
// failure) maps to 500 internal_error without leaking the detail.
func TestServiceErrorMapsInternalError(t *testing.T) {
	boom := errors.New("boom")
	api := NewApi(
		fakeAssistant{statusErr: boom, chatErr: boom},
		fakeEditor{err: boom},
		fakeEnhance{err: boom},
		fixedActor{id: 1, set: wildcardSet()},
	)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/admin"), api)

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/admin/ai/assistant/status", ""},
		{http.MethodPost, "/admin/ai/assistant/chat", `{"message":"hi"}`},
		{http.MethodPost, "/admin/ai/editor-assist", `{"user_prompt":"u"}`},
		{http.MethodPost, "/admin/ai/content/enhance", `{"draft":"d"}`},
	} {
		w := do(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("%s %s status = %d, want 500", tc.method, tc.path, w.Code)
		}
		assertErrorCode(t, w, "internal_error")
		if strings.Contains(w.Body.String(), "boom") {
			t.Fatalf("internal detail leaked: %s", w.Body.String())
		}
	}
}

// TestChatHistoryCoercion proves the adapter coerces chat history entries the
// way v11 sanitizeHistory does: only object entries with string roles survive,
// non-object and non-string-role entries are dropped before the model call.
func TestChatHistoryCoercion(t *testing.T) {
	env := newEnv(t, nil)
	body := `{"message":"hi","history":[{"role":"user","content":"keep"},{"role":"system","content":"drop"},42,{"content":"no role"}]}`
	w := do(t, env.engine, http.MethodPost, "/admin/ai/assistant/chat", body)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if len(env.driver.Calls) != 1 {
		t.Fatalf("driver calls = %d, want 1", len(env.driver.Calls))
	}
	hist := env.driver.Calls[0].History
	if len(hist) != 1 || hist[0].Content != "keep" {
		t.Fatalf("history = %+v, want exactly one kept turn {user, keep}", hist)
	}
}

// TestEnhanceFieldDefaults proves the v11 controller defaults: absent/null/empty
// field → blurb, content_type → video, and an empty title → "".
func TestEnhanceFieldDefaults(t *testing.T) {
	env := newEnv(t, nil)
	w := do(t, env.engine, http.MethodPost, "/admin/ai/content/enhance", `{"draft":"d","field":"","content_type":"","title":""}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if len(env.driver.Calls) != 1 {
		t.Fatalf("driver calls = %d, want 1", len(env.driver.Calls))
	}
	p := env.driver.Calls[0].Prompt
	if !strings.Contains(p, "short summary") {
		t.Fatalf("field default not blurb: %q", p)
	}
	if !strings.Contains(p, "video/film") {
		t.Fatalf("content_type default not video: %q", p)
	}
}

// TestEditorNonStringPrompt422 proves a non-string system_prompt/user_prompt
// (number/bool) is rejected 422 before any service call.
func TestEditorNonStringPrompt422(t *testing.T) {
	env := newEnv(t, nil)
	for _, body := range []string{`{"system_prompt":1,"user_prompt":"u"}`, `{"user_prompt":true}`} {
		w := do(t, env.engine, http.MethodPost, "/admin/ai/editor-assist", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %s: status = %d, want 422", body, w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	}
	if len(env.driver.Calls) != 0 {
		t.Fatal("non-string prompt must not reach the driver")
	}
}

// TestAssistantRateLimitPerAdmin proves the assistant chat rate limit is keyed
// per admin id (service uses adminIdentity), so a second admin is unaffected.
func TestAssistantRateLimitPerAdmin(t *testing.T) {
	cfg := defaultAssistantConfig()
	cfg.RatePerMinute = 1
	env := newEnv(t, func(c *envConfig) { c.assistantCfg = cfg })

	// Admin 1: first call ok, second over the 1/min limit.
	if w := do(t, env.engine, http.MethodPost, "/admin/ai/assistant/chat", `{"message":"hi"}`); w.Code != http.StatusOK {
		t.Fatalf("admin 1 first: status = %d, want 200", w.Code)
	}
	if w := do(t, env.engine, http.MethodPost, "/admin/ai/assistant/chat", `{"message":"hi"}`); w.Code != http.StatusTooManyRequests {
		t.Fatalf("admin 1 second: status = %d, want 429", w.Code)
	}

	// A different admin (id 2) is unaffected.
	env2 := newEnv(t, func(c *envConfig) {
		c.assistantCfg = cfg
		c.actor = fixedActor{id: 2, set: wildcardSet()}
	})
	if w := do(t, env2.engine, http.MethodPost, "/admin/ai/assistant/chat", `{"message":"hi"}`); w.Code != http.StatusOK {
		t.Fatalf("admin 2 first: status = %d, want 200", w.Code)
	}
}

// compile-time sanity: the real services satisfy the adapter interfaces.
var (
	_ AssistantService = (*assistantsvc.Service)(nil)
	_ EditorService    = (*assistantsvc.EditorService)(nil)
	_ EnhanceService   = (*assistantsvc.EnhanceService)(nil)
)
