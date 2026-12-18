package aicontent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/budget"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/contentgen"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/task"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// fixedActor is a synthetic ActorResolver returning a fixed identity + permission
// set (or a fixed error).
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

// jsonModelText is a synthetic model reply parsed into three suggestions.
func jsonModelText() string {
	return `{"description":"A lone astronaut drifts through a wormhole.","tags":["sci-fi","space"],"seo_title":"Interstellar (2014)"}`
}

// contentConfig returns a resolved ai_content channel with synthetic credentials.
func contentConfig() contentgen.ConfigProvider {
	return func() contentgen.Config {
		return contentgen.Config{
			Driver:          driver.DriverOpenAICompatible,
			Endpoint:        "https://example.invalid/v1/chat/completions",
			Secret:          "sk-test-synthetic-secret",
			Model:           "gpt-4o-mini",
			TimeoutSeconds:  30,
			MaxOutputTokens: 800,
			BatchSize:       20,
		}
	}
}

// emptyConfig returns an unconfigured channel (no secret/endpoint).
func emptyConfig() contentgen.ConfigProvider {
	return func() contentgen.Config { return contentgen.Config{} }
}

// budgetConfig returns an ai_content budget with the given daily call limit and
// generous spend/output ceilings so only the call count matters.
func budgetConfig(dailyCallLimit int) budget.ConfigProvider {
	return func(scope string) budget.Config {
		return budget.Config{
			MaxOutputTokens:            256,
			MaxTokens:                  800,
			DailyCallLimit:             dailyCallLimit,
			DailySpendLimitCents:       100000,
			CostPer1kOutputTokensCents: 10,
		}
	}
}

// ——— permission fixtures ———

func wildcard() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }

// suggestionCreateSet is ai_suggestion.create alone for the aicontent endpoints.
func suggestionCreateSet() *permissions.Set {
	return permissions.NewSet(actionGenerate, actionBatch)
}

// suggestionReadSet is ai_suggestion.read alone (the task-polling action).
func suggestionReadSet() *permissions.Set {
	return permissions.NewSet(actionTask)
}

// configReadSet is config.read (coarse read): {GET /admin/config/:scope}.
func configReadSet() *permissions.Set {
	return permissions.NewSet(configReadAction)
}

// configUpdateSet is config.update (coarse write): {PUT /admin/config/:scope}.
func configUpdateSet() *permissions.Set {
	return permissions.NewSet(configUpdateAction)
}

// configScopeAiContentSet is config_scope.ai_content for the ai/content models/
// test endpoints (the integrator adds these concrete actions alongside the
// /admin/config/ai_content GET/PUT pair from ConfigScopePoint).
func configScopeAiContentSet() *permissions.Set {
	return permissions.NewSet(actionModels, actionTest)
}

// ——— wiring ———

type testEnv struct {
	api    *Api
	svc    *contentgen.Service
	repo   *task.MemoryRepository
	store  *contentgen.MemoryStore
	driver *driver.FakeDriver
	engine *gin.Engine
}

// newEnv builds a real contentgen.Service over in-memory fakes, wired into the
// adapter under a test gin router.
func newEnv(t *testing.T, set *permissions.Set, dailyCallLimit int, cfg contentgen.ConfigProvider) *testEnv {
	t.Helper()
	repo := task.NewMemoryRepository()
	jobs := task.New(repo, nil)
	bdg := budget.New(budget.NewMemoryStore(), budgetConfig(dailyCallLimit), nil)
	store := contentgen.NewMemoryStore()
	fake := &driver.FakeDriver{Result: driver.Result{Text: jsonModelText(), OutputTokens: 42}}
	svc := contentgen.New(nil, cfg, jobs, repo, bdg, fake, store)
	api := NewApi(svc, fixedActor{id: 1, set: set})

	// Seed a queued ai_content task id=1 so the task-polling endpoint has a row
	// to return (the permission-separation test exercises read_allows_task).
	if _, err := repo.Insert(context.Background(), task.EnqueueInput{
		Prompt: "seed", PromptVersion: contentgen.PromptVersion, Scope: contentgen.ScopeAIContent,
		Driver: driver.DriverOpenAICompatible, Model: "gpt-4o-mini",
	}); err != nil {
		t.Fatalf("seed task: %v", err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAiContentRouter(r.Group("/admin"), api)
	return &testEnv{api: api, svc: svc, repo: repo, store: store, driver: fake, engine: r}
}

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

func assertErrorCode(t *testing.T, w *httptest.ResponseRecorder, code string) {
	t.Helper()
	env := decodeEnv(t, w)
	var d struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(env.Data, &d); err != nil {
		t.Fatalf("decode error envelope %q: %v", env.Data, err)
	}
	if env.Code != 7 || d.Error != code {
		t.Fatalf("envelope = %+v, want code 7 / error %q", env, code)
	}
}

// ——— 验收入口（TestD14） ———

// TestD14 is the D14 domain entry for the aicontent HTTP slice
// (V03524/V03566/V03599/V03633/V03691), each with its positive case and its
// identity / permission / validation / not-found counter-examples.
func TestD14(t *testing.T) {
	t.Run("V03633", testV03633Generate)
	t.Run("V03691", testV03691Batch)
	t.Run("V03566", testV03566Models)
	t.Run("V03599", testV03599Test)
	t.Run("V03524", testV03524Task)
}

// ——— V03633: POST /admin/ai/content/generate ———

func testV03633Generate(t *testing.T) {
	t.Run("success_200_with_task", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate",
			`{"content_type":"video","content_id":123,"content_name":"","data":{"title":"Interstellar","type":"Sci-Fi","year":"2014","area":"USA","actor":"A","director":"D"}}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env2 := decodeEnv(t, w)
		if env2.Code != 0 {
			t.Fatalf("code = %d, want 0", env2.Code)
		}
		var res contentgen.GenerateResult
		if err := json.Unmarshal(env2.Data, &res); err != nil {
			t.Fatalf("decode generate result: %v", err)
		}
		if res.Description != "A lone astronaut drifts through a wormhole." {
			t.Fatalf("description = %q", res.Description)
		}
		if len(res.Tags) != 2 || res.Tags[0] != "sci-fi" {
			t.Fatalf("tags = %v", res.Tags)
		}
		if res.SeoTitle != "Interstellar (2014)" {
			t.Fatalf("seo_title = %q", res.SeoTitle)
		}
		if res.TaskID == nil || *res.TaskID == 0 {
			t.Fatalf("task_id = %v, want recorded task", res.TaskID)
		}
		// The task row reached done, scope=ai_content.
		row, found, err := env.repo.Find(context.Background(), *res.TaskID)
		if err != nil || !found {
			t.Fatalf("task %d not found (found=%v err=%v)", *res.TaskID, found, err)
		}
		if row.Status != task.StatusDone || row.Scope != contentgen.ScopeAIContent {
			t.Fatalf("task status/scope = %s/%q, want done/ai_content", row.Status.String(), row.Scope)
		}
		if len(env.driver.Calls) != 1 {
			t.Fatalf("model calls = %d, want 1", len(env.driver.Calls))
		}
	})

	t.Run("default_content_type_video", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":"X"}}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
	})

	t.Run("title_fallback_from_content_name", func(t *testing.T) {
		// data.title empty + content_name set → title falls back, 200.
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate",
			`{"content_name":"Interstellar","data":{"title":"","type":"Sci-Fi"}}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
	})

	t.Run("empty_title_422", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":""}}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
		if len(env.driver.Calls) != 0 {
			t.Fatal("empty title must not call the model")
		}
	})

	t.Run("bad_content_type_422", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", `{"content_type":"actor","data":{"title":"X"}}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})

	t.Run("unknown_key_422", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":"X"},"evil":1}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})

	t.Run("data_missing_422", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", `{"content_type":"video"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})

	t.Run("data_not_object_422", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", `{"data":"x"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
	})

	t.Run("data_unknown_key_422", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":"X","nope":"v"}}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
	})

	t.Run("data_value_too_long_422", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		long := strings.Repeat("图", 256)
		body, _ := json.Marshal(map[string]any{"data": map[string]any{"title": long}})
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", string(body))
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
	})

	t.Run("data_bool_value_422", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":true}}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
	})

	t.Run("no_permission_403", func(t *testing.T) {
		env := newEnv(t, suggestionReadSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":"X"}}`)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		if len(env.driver.Calls) != 0 {
			t.Fatal("denied request must not call the model")
		}
	})

	t.Run("unauthenticated_401", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		env.api.actor = fixedActor{err: errors.New("expired")}
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":"X"}}`)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
		assertErrorCode(t, w, "unauthorized")
	})

	t.Run("no_key_422", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, emptyConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":"X"}}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "assistant_no_key")
	})
}

// ——— V03691: POST /admin/ai/content/batch ———

func testV03691Batch(t *testing.T) {
	t.Run("success_200_per_item", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		env.store.SeedRow(contentgen.ContentTypeVideo, 1, contentgen.RowData{"title": "Film A", "type": "Sci-Fi"})
		env.store.SeedRow(contentgen.ContentTypeVideo, 2, contentgen.RowData{"title": "Film B", "type": "Drama"})

		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/batch", `{"content_type":"video","ids":[1,2,999]}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env2 := decodeEnv(t, w)
		if env2.Code != 0 {
			t.Fatalf("code = %d, want 0", env2.Code)
		}
		var res contentgen.BatchResult
		if err := json.Unmarshal(env2.Data, &res); err != nil {
			t.Fatalf("decode batch result: %v", err)
		}
		if res.Processed != 2 || res.Succeeded != 2 {
			t.Fatalf("processed/succeeded = %d/%d, want 2/2 (missing 999 skipped)", res.Processed, res.Succeeded)
		}
		if len(res.Items) != 2 {
			t.Fatalf("items = %d, want 2", len(res.Items))
		}
		for _, it := range res.Items {
			if !it.Success || it.Result == nil || it.TaskID == nil {
				t.Fatalf("item %+v: want success with result and task_id", it)
			}
		}
	})

	t.Run("bad_content_type_422", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/batch", `{"content_type":"actor","ids":[1]}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})

	t.Run("ids_missing_422", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/batch", `{"content_type":"video"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
	})

	t.Run("ids_empty_422", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/batch", `{"ids":[]}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
	})

	t.Run("ids_non_positive_422", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/batch", `{"ids":[0]}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
	})

	t.Run("ids_object_422", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/batch", `{"ids":{"1":1}}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
	})

	t.Run("ids_too_many_422", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		ids := make([]int, 1001)
		for i := range ids {
			ids[i] = i + 1
		}
		body, _ := json.Marshal(map[string]any{"ids": ids})
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/batch", string(body))
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
	})

	t.Run("no_permission_403", func(t *testing.T) {
		env := newEnv(t, suggestionReadSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/batch", `{"ids":[1]}`)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
	})

	t.Run("unauthenticated_401", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		env.api.actor = fixedActor{err: errors.New("expired")}
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/batch", `{"ids":[1]}`)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
	})

	t.Run("no_key_422", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, emptyConfig())
		env.store.SeedRow(contentgen.ContentTypeVideo, 1, contentgen.RowData{"title": "A", "type": "X"})
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/batch", `{"ids":[1]}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "assistant_no_key")
	})
}

// ——— V03566: GET /admin/ai/content/models ———

func testV03566Models(t *testing.T) {
	t.Run("success_200_items", func(t *testing.T) {
		env := newEnv(t, configReadSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodGet, "/admin/ai/content/models?provider=openai", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env2 := decodeEnv(t, w)
		var data struct {
			Items []contentgen.Model `json:"items"`
		}
		if err := json.Unmarshal(env2.Data, &data); err != nil {
			t.Fatalf("decode models: %v", err)
		}
		if len(data.Items) != 4 || data.Items[0].ID != "gpt-4o" {
			t.Fatalf("items = %+v, want 4 items starting gpt-4o", data.Items)
		}
	})

	t.Run("scope_point_allows", func(t *testing.T) {
		// config_scope.ai_content alone (not config.read) authorizes models.
		env := newEnv(t, configScopeAiContentSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodGet, "/admin/ai/content/models?provider=claude", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
	})

	t.Run("unknown_provider_422", func(t *testing.T) {
		env := newEnv(t, configReadSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodGet, "/admin/ai/content/models?provider=unknown", "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})

	t.Run("no_permission_403", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodGet, "/admin/ai/content/models?provider=openai", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
	})

	t.Run("unauthenticated_401", func(t *testing.T) {
		env := newEnv(t, configReadSet(), 1000, contentConfig())
		env.api.actor = fixedActor{err: errors.New("expired")}
		w := do(t, env.engine, http.MethodGet, "/admin/ai/content/models?provider=openai", "")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
	})
}

// ——— V03599: POST /admin/ai/content/test ———

func testV03599Test(t *testing.T) {
	t.Run("success_200_ok", func(t *testing.T) {
		env := newEnv(t, configUpdateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/test", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env2 := decodeEnv(t, w)
		var res contentgen.TestResult
		if err := json.Unmarshal(env2.Data, &res); err != nil {
			t.Fatalf("decode test result: %v", err)
		}
		if !res.OK || res.Reason != "" {
			t.Fatalf("test = %+v, want ok=true", res)
		}
		if len(env.driver.Calls) != 1 || env.driver.Calls[0].Prompt != contentgen.TestPrompt {
			t.Fatalf("driver call = %+v, want one probe call", env.driver.Calls)
		}
	})

	t.Run("scope_point_allows", func(t *testing.T) {
		env := newEnv(t, configScopeAiContentSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/test", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
	})

	t.Run("not_configured_200", func(t *testing.T) {
		env := newEnv(t, configUpdateSet(), 1000, emptyConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/test", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var res contentgen.TestResult
		if err := json.Unmarshal(decodeEnv(t, w).Data, &res); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if res.OK || res.Reason != "not_configured" {
			t.Fatalf("test = %+v, want ok=false reason=not_configured", res)
		}
	})

	t.Run("no_permission_403", func(t *testing.T) {
		env := newEnv(t, configReadSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/test", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		if len(env.driver.Calls) != 0 {
			t.Fatal("denied request must not call the driver")
		}
	})

	t.Run("unauthenticated_401", func(t *testing.T) {
		env := newEnv(t, configUpdateSet(), 1000, contentConfig())
		env.api.actor = fixedActor{err: errors.New("expired")}
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/test", "")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
	})
}

// ——— V03524: GET /admin/ai/content/tasks/:id ———

func testV03524Task(t *testing.T) {
	t.Run("done_with_result_200", func(t *testing.T) {
		env := newEnv(t, suggestionReadSet(), 1000, contentConfig())
		// Stage a done ai_content task directly.
		id, err := env.repo.Insert(context.Background(), task.EnqueueInput{
			Prompt: "p", PromptVersion: contentgen.PromptVersion, Scope: contentgen.ScopeAIContent,
			Driver: driver.DriverOpenAICompatible, Model: "gpt-4o-mini",
		})
		if err != nil {
			t.Fatalf("Insert: %v", err)
		}
		if _, err := env.repo.MarkProcessing(context.Background(), id); err != nil {
			t.Fatalf("MarkProcessing: %v", err)
		}
		if _, err := env.repo.MarkDone(context.Background(), id, task.DoneInput{Output: `{"description":"d","tags":["a"],"seo_title":"s"}`}); err != nil {
			t.Fatalf("MarkDone: %v", err)
		}

		w := do(t, env.engine, http.MethodGet, "/admin/ai/content/tasks/"+strconv.FormatInt(id, 10), "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env2 := decodeEnv(t, w)
		var data struct {
			ID     int64  `json:"id"`
			State  string `json:"state"`
			Result any    `json:"result"`
		}
		if err := json.Unmarshal(env2.Data, &data); err != nil {
			t.Fatalf("decode task view: %v", err)
		}
		if data.ID != id || data.State != "done" || data.Result == nil {
			t.Fatalf("view = %+v", data)
		}
	})

	t.Run("missing_404", func(t *testing.T) {
		env := newEnv(t, suggestionReadSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodGet, "/admin/ai/content/tasks/999", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
		assertErrorCode(t, w, "not_found")
	})

	t.Run("out_of_scope_404", func(t *testing.T) {
		env := newEnv(t, suggestionReadSet(), 1000, contentConfig())
		id, err := env.repo.Insert(context.Background(), task.EnqueueInput{Prompt: "p", PromptVersion: "v", Scope: "theme_ai"})
		if err != nil {
			t.Fatalf("Insert: %v", err)
		}
		w := do(t, env.engine, http.MethodGet, "/admin/ai/content/tasks/"+strconv.FormatInt(id, 10), "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
		assertErrorCode(t, w, "not_found")
	})

	t.Run("non_numeric_id_404", func(t *testing.T) {
		env := newEnv(t, suggestionReadSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodGet, "/admin/ai/content/tasks/abc", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
		assertErrorCode(t, w, "not_found")
	})

	t.Run("no_permission_403", func(t *testing.T) {
		env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
		w := do(t, env.engine, http.MethodGet, "/admin/ai/content/tasks/1", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
	})

	t.Run("unauthenticated_401", func(t *testing.T) {
		env := newEnv(t, suggestionReadSet(), 1000, contentConfig())
		env.api.actor = fixedActor{err: errors.New("expired")}
		w := do(t, env.engine, http.MethodGet, "/admin/ai/content/tasks/1", "")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
	})
}

// ——— 429 ai_daily_quota_exceeded ———

// TestAIContentDailyQuota429 proves generate over the daily-call ceiling returns
// 429 ai_daily_quota_exceeded without calling the model (v11 AiBudgetGuard:128;
// G06).
func TestAIContentDailyQuota429(t *testing.T) {
	env := newEnv(t, suggestionCreateSet(), 1, contentConfig())
	first := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":"X"}}`)
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200 (body %s)", first.Code, first.Body.String())
	}
	second := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":"Y"}}`)
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("second status = %d, want 429 (body %s)", second.Code, second.Body.String())
	}
	assertErrorCode(t, second, "ai_daily_quota_exceeded")
	if len(env.driver.Calls) != 1 {
		t.Fatalf("model calls = %d, want 1 (over-budget call must not reach the model)", len(env.driver.Calls))
	}
}

// ——— 429 too_many_requests (per-admin fixed window) ———

// TestAIContentRateLimit proves the per-admin fixed window (20/min generate):
// the 21st generate in the same minute is 429 too_many_requests with a real
// Retry-After, and the rate-limited call does not reach the model.
func TestAIContentRateLimit(t *testing.T) {
	env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
	for i := 0; i < contentgen.GeneratePerMinute; i++ {
		w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":"X"}}`)
		if w.Code != http.StatusOK {
			t.Fatalf("call %d status = %d, want 200 (body %s)", i+1, w.Code, w.Body.String())
		}
	}
	w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":"X"}}`)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("21st call status = %d, want 429 (body %s)", w.Code, w.Body.String())
	}
	assertErrorCode(t, w, "too_many_requests")
	if ra := w.Header().Get("Retry-After"); ra == "" || ra == "0" {
		t.Fatalf("Retry-After = %q, want a positive integer", ra)
	}
	if len(env.driver.Calls) != contentgen.GeneratePerMinute {
		t.Fatalf("model calls = %d, want %d (rate-limited call must not reach the model)", len(env.driver.Calls), contentgen.GeneratePerMinute)
	}
}

// ——— permission separation ———

// TestAIContentPermissionSeparation pins the coarse point separation across the
// five endpoints: ai_suggestion.create authorizes generate/batch but NOT
// models/test/task; config.read authorizes models but NOT test/task; etc.
func TestAIContentPermissionSeparation(t *testing.T) {
	cases := []struct {
		name   string
		method string
		path   string
		body   string
		set    *permissions.Set
		want   int
	}{
		{"create_allows_generate", http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":"X"}}`, suggestionCreateSet(), http.StatusOK},
		{"create_allows_batch", http.MethodPost, "/admin/ai/content/batch", `{"ids":[1]}`, suggestionCreateSet(), http.StatusOK},
		{"create_denies_models", http.MethodGet, "/admin/ai/content/models?provider=openai", "", suggestionCreateSet(), http.StatusForbidden},
		{"create_denies_test", http.MethodPost, "/admin/ai/content/test", "", suggestionCreateSet(), http.StatusForbidden},
		{"create_denies_task", http.MethodGet, "/admin/ai/content/tasks/1", "", suggestionCreateSet(), http.StatusForbidden},
		{"read_allows_task", http.MethodGet, "/admin/ai/content/tasks/1", "", suggestionReadSet(), http.StatusOK},
		{"read_denies_generate", http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":"X"}}`, suggestionReadSet(), http.StatusForbidden},
		{"config_read_allows_models", http.MethodGet, "/admin/ai/content/models?provider=openai", "", configReadSet(), http.StatusOK},
		{"config_read_denies_test", http.MethodPost, "/admin/ai/content/test", "", configReadSet(), http.StatusForbidden},
		{"config_update_allows_test", http.MethodPost, "/admin/ai/content/test", "", configUpdateSet(), http.StatusOK},
		{"config_update_denies_models", http.MethodGet, "/admin/ai/content/models?provider=openai", "", configUpdateSet(), http.StatusForbidden},
		{"scope_allows_models", http.MethodGet, "/admin/ai/content/models?provider=openai", "", configScopeAiContentSet(), http.StatusOK},
		{"scope_allows_test", http.MethodPost, "/admin/ai/content/test", "", configScopeAiContentSet(), http.StatusOK},
		{"wildcard_allows_all", http.MethodGet, "/admin/ai/content/models?provider=openai", "", wildcard(), http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, tc.set, 1000, contentConfig())
			w := do(t, env.engine, tc.method, tc.path, tc.body)
			if w.Code != tc.want {
				t.Fatalf("%s %s status = %d, want %d (body %s)", tc.method, tc.path, w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// ——— service error mapping (500 / upstream 502 / dependency 503) ———

// errService simulates a non-contentgen failure (e.g. a DB outage), which must
// map to 500 internal_error without leaking the detail.
type errService struct{}

func (errService) Generate(context.Context, int64, string, int64, string, map[string]string) (contentgen.GenerateResult, error) {
	return contentgen.GenerateResult{}, errors.New("boom")
}
func (errService) Batch(context.Context, int64, string, []int64) (contentgen.BatchResult, error) {
	return contentgen.BatchResult{}, errors.New("boom")
}
func (errService) Models(string) ([]contentgen.Model, error) { return nil, errors.New("boom") }
func (errService) Test(context.Context, int64) (contentgen.TestResult, error) {
	return contentgen.TestResult{}, errors.New("boom")
}
func (errService) TaskStatus(context.Context, int64) (contentgen.TaskStatus, error) {
	return contentgen.TaskStatus{}, errors.New("boom")
}

func TestAIContentServiceErrorMapsInternalError(t *testing.T) {
	api := NewApi(&errService{}, fixedActor{id: 1, set: wildcard()})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAiContentRouter(r.Group("/admin"), api)

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":"X"}}`},
		{http.MethodPost, "/admin/ai/content/batch", `{"ids":[1]}`},
		{http.MethodGet, "/admin/ai/content/models?provider=openai", ""},
		{http.MethodPost, "/admin/ai/content/test", ""},
		{http.MethodGet, "/admin/ai/content/tasks/1", ""},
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

// TestAIContentUpstreamFailure502 proves an upstream model failure maps to 502
// assistant_upstream_failed (v11 AiContentGenerateService::generate's
// assistant_upstream_failed path).
func TestAIContentUpstreamFailure502(t *testing.T) {
	env := newEnv(t, suggestionCreateSet(), 1000, contentConfig())
	env.driver.Err = &driver.NetworkError{Kind: driver.KindServerError, StatusCode: 500}

	w := do(t, env.engine, http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":"X"}}`)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (body %s)", w.Code, w.Body.String())
	}
	assertErrorCode(t, w, "assistant_upstream_failed")
}

// failingBudgetStore emulates a Valkey outage for the budget counter (fail
// closed): every read/write returns an error.
type failingBudgetStore struct{}

func (failingBudgetStore) IncrBy(context.Context, string, int64, time.Duration) (int64, error) {
	return 0, errors.New("valkey down")
}
func (failingBudgetStore) Get(context.Context, string) (int64, bool, error) {
	return 0, false, errors.New("valkey down")
}

// TestAIContentDependencyUnavailable503 proves a budget-counter Valkey failure
// maps to 503 dependency_unavailable (fail closed) with a Retry-After, and the
// model is never called.
func TestAIContentDependencyUnavailable503(t *testing.T) {
	repo := task.NewMemoryRepository()
	jobs := task.New(repo, nil)
	bdg := budget.New(failingBudgetStore{}, budgetConfig(1000), nil)
	store := contentgen.NewMemoryStore()
	fake := &driver.FakeDriver{Result: driver.Result{Text: jsonModelText()}}
	svc := contentgen.New(nil, contentConfig(), jobs, repo, bdg, fake, store)
	api := NewApi(svc, fixedActor{id: 1, set: suggestionCreateSet()})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAiContentRouter(r.Group("/admin"), api)

	w := do(t, r, http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":"X"}}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %s)", w.Code, w.Body.String())
	}
	assertErrorCode(t, w, "dependency_unavailable")
	if ra := w.Header().Get("Retry-After"); ra == "" || ra == "0" {
		t.Fatalf("Retry-After = %q, want a positive integer", ra)
	}
	if len(fake.Calls) != 0 {
		t.Fatalf("model calls = %d, want 0 (fail closed before the call)", len(fake.Calls))
	}
}

// ——— fakes: error-path service for cross-package validation ———

// TestAIContentCrossPackageValidationMaps422 proves a *task.Error{validation_failed}
// forwarded by the service from its ai/task enqueue boundary maps to 422, not
// 500 (mirrors the themeai adapter's cross-package test).
func TestAIContentCrossPackageValidationMaps422(t *testing.T) {
	// A fake surfacing a task.Error validation_failed from the enqueue boundary.
	api := NewApi(&fakeValidationService{}, fixedActor{id: 1, set: suggestionCreateSet()})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAiContentRouter(r.Group("/admin"), api)

	w := do(t, r, http.MethodPost, "/admin/ai/content/generate", `{"data":{"title":"X"}}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	assertErrorCode(t, w, "validation_failed")
	if strings.Contains(w.Body.String(), "internal_error") {
		t.Fatalf("validation_failed must not surface as internal_error: %s", w.Body.String())
	}
}

type fakeValidationService struct{}

func (fakeValidationService) Generate(context.Context, int64, string, int64, string, map[string]string) (contentgen.GenerateResult, error) {
	return contentgen.GenerateResult{}, &task.Error{Code: task.CodeValidationFailed}
}
func (fakeValidationService) Batch(context.Context, int64, string, []int64) (contentgen.BatchResult, error) {
	return contentgen.BatchResult{}, nil
}
func (fakeValidationService) Models(string) ([]contentgen.Model, error) { return nil, nil }
func (fakeValidationService) Test(context.Context, int64) (contentgen.TestResult, error) {
	return contentgen.TestResult{}, nil
}
func (fakeValidationService) TaskStatus(context.Context, int64) (contentgen.TaskStatus, error) {
	return contentgen.TaskStatus{}, nil
}
