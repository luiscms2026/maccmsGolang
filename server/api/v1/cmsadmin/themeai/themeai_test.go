package themeai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/task"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"

	themeaisvc "github.com/flipped-aurora/gin-vue-admin/server/service/ai/themeai"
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

// fakeJobs records enqueue calls (the only path that could ever trigger a model
// call downstream); err simulates a persistence failure.
type fakeJobs struct {
	next int64
	got  []task.EnqueueInput
	err  error
}

func (f *fakeJobs) Enqueue(_ context.Context, in task.EnqueueInput) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	f.next++
	f.got = append(f.got, in)
	return f.next, nil
}

// fakeQueue records ai.task pushes.
type fakeQueue struct {
	got []int64
	err error
}

func (f *fakeQueue) Push(_ context.Context, _ string, taskID int64) error {
	if f.err != nil {
		return f.err
	}
	f.got = append(f.got, taskID)
	return nil
}

// fakeDesign is the D06 boundary fake. It never touches content tables; applied
// counts the number of theme-object writes.
type fakeDesign struct {
	base    map[string]any
	applied int
	preview string
	err     error
}

func (f *fakeDesign) BaseDraft(context.Context) (map[string]any, error) { return f.base, nil }

func (f *fakeDesign) ApplyDesignConfig(_ context.Context, _, targetDir string, _ map[string]any, _ themeaisvc.ThemeMeta) (themeaisvc.BoundaryResult, error) {
	if f.err != nil {
		return themeaisvc.BoundaryResult{}, f.err
	}
	f.applied++
	return themeaisvc.BoundaryResult{Dir: targetDir, Version: "v1", Created: true}, nil
}

func (f *fakeDesign) PreviewLink(context.Context, string) (string, error) { return f.preview, nil }
func (f *fakeDesign) IsAllowedNewDir(string) bool                         { return true }

// fakeTasks is the task-polling finder fake.
type fakeTasks struct {
	rec   *themeaisvc.TaskRecord
	found bool
	err   error
}

func (f *fakeTasks) FindRaw(context.Context, int64) (*themeaisvc.TaskRecord, bool, error) {
	return f.rec, f.found, f.err
}

// fixedClock pins the rate-limiter window index so the 6-call 429 assertion is
// deterministic (no real-minute boundary flakiness).
type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

var fixedTime = time.Unix(1700000000, 0)

func enabledConfig() themeaisvc.Config {
	return themeaisvc.Config{
		ThemeAI:  themeaisvc.ThemeAIConfig{Enabled: true, APIKey: "k", APIBase: "https://example.invalid/v1"},
		Cover:    themeaisvc.CoverConfig{Enabled: true, APIKey: "ck", APIBase: "https://cover.invalid/v1", Model: "gpt-image-1"},
		Site:     themeaisvc.SiteConfig{Name: "TestSite"},
		Template: themeaisvc.TemplateConfig{Active: "default"},
	}
}

// ——— permission fixtures ———

// generateSet is theme_ai.generate alone: the full five-endpoint action set
// (v11 route.php:1291-1302), with NO theme_design.write / theme_design.publish
// actions. It authorizes detect / generate-image / task, but NOT
// generate-design / generate-apply, which stack the designer points.
func generateSet() *permissions.Set {
	return permissions.NewSet(
		actionGenerateDesign, actionDetect, actionGenerateApply,
		actionGenerateImage, actionTask,
	)
}

// fullSet is theme_ai.generate + theme_design.write + theme_design.publish:
// every theme-ai endpoint including generate-design / generate-apply.
func fullSet() *permissions.Set {
	s := generateSet()
	for _, a := range themeDesignWriteActions {
		s.Add(a)
	}
	for _, a := range themeDesignPublishActions {
		s.Add(a)
	}
	return s
}

// generatePlusWriteSet is theme_ai.generate + theme_design.write (missing
// publish): generate-design / generate-apply must still be 403.
func generatePlusWriteSet() *permissions.Set {
	s := generateSet()
	for _, a := range themeDesignWriteActions {
		s.Add(a)
	}
	return s
}

// generatePlusPublishSet is theme_ai.generate + theme_design.publish (missing
// write): generate-design / generate-apply must still be 403.
func generatePlusPublishSet() *permissions.Set {
	s := generateSet()
	for _, a := range themeDesignPublishActions {
		s.Add(a)
	}
	return s
}

func wildcardSet() *permissions.Set {
	return permissions.NewSet(permissions.Wildcard)
}

// ——— wiring ———

type testEnv struct {
	api    *Api
	jobs   *fakeJobs
	queue  *fakeQueue
	design *fakeDesign
	tasks  *fakeTasks
	engine *gin.Engine
}

// newEnv builds a real themeaisvc.Service over in-memory fakes with a fixed
// clock rate limiter, wired into the adapter under a test gin router.
func newEnv(t *testing.T, set *permissions.Set, cfg themeaisvc.Config) *testEnv {
	t.Helper()
	jobs := &fakeJobs{}
	queue := &fakeQueue{}
	design := &fakeDesign{base: map[string]any{}, preview: "https://preview.invalid/x"}
	tasks := &fakeTasks{}
	rate := themeaisvc.NewRateLimiter(themeaisvc.NewMemoryStore(), fixedClock{t: fixedTime})
	svc := themeaisvc.New(rate, func() themeaisvc.Config { return cfg }, jobs, queue, design, nil, tasks)
	api := NewApi(svc, fixedActor{id: 1, set: set})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitThemeAiRouter(r.Group("/admin"), api)
	return &testEnv{api: api, jobs: jobs, queue: queue, design: design, tasks: tasks, engine: r}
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
	if !strings.Contains(string(env.Data), code) {
		t.Fatalf("data = %s, want %q", env.Data, code)
	}
}

func taskID(t *testing.T, w *httptest.ResponseRecorder) int64 {
	t.Helper()
	env := decodeEnv(t, w)
	var data struct {
		TaskID int64 `json:"task_id"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode task_id %q: %v", env.Data, err)
	}
	return data.TaskID
}

// ——— 验收入口（TestD14） ———

// TestD14 is the D14 domain entry for the theme-ai HTTP slice (V40733/V40796/
// V40857/V40898/V40975), each with its positive case and its identity /
// permission / validation / not-found / rate-limit counter-examples.
func TestD14(t *testing.T) {
	t.Run("V40733", testV40733GenerateDesign)
	t.Run("V40796", testV40796Detect)
	t.Run("V40857", testV40857GenerateApply)
	t.Run("V40898", testV40898GenerateImage)
	t.Run("V40975", testV40975Task)
}

// ——— V40733: POST /admin/theme-ai/generate-design ———

func testV40733GenerateDesign(t *testing.T) {
	t.Run("success_201_enqueue", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-design", `{"spec":"a dark sci-fi theme","new_name":"Neo","new_dir":"neo"}`)
		if w.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
		}
		env2 := decodeEnv(t, w)
		if env2.Code != 0 {
			t.Fatalf("code = %d, want 0", env2.Code)
		}
		if id := taskID(t, w); id != 1 {
			t.Fatalf("task_id = %d, want 1", id)
		}
		if len(env.jobs.got) != 1 || len(env.queue.got) != 1 {
			t.Fatalf("enqueue/queue = %d/%d, want 1/1", len(env.jobs.got), len(env.queue.got))
		}
		in := env.jobs.got[0]
		if in.Scope != "theme_ai" || in.TaskKind != "theme_a" {
			t.Fatalf("scope/task_kind = %q/%q, want theme_ai/theme_a", in.Scope, in.TaskKind)
		}
		if !strings.Contains(in.SystemPrompt, "CATEGORIES") {
			t.Fatalf("system prompt missing CATEGORIES")
		}
	})
	t.Run("empty_spec_422", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-design", `{"spec":""}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
		if len(env.jobs.got) != 0 {
			t.Fatal("empty spec must not enqueue")
		}
	})
	t.Run("unknown_key_422", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-design", `{"spec":"x","evil":1}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})
	t.Run("bad_new_dir_422", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-design", `{"spec":"x","new_dir":"Not-Lower"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})
	t.Run("no_permission_403", func(t *testing.T) {
		// theme_ai.generate alone must NOT authorize generate-design (designer
		// write/publish points are stacked and enforced in-slice).
		env := newEnv(t, generateSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-design", `{"spec":"x"}`)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		if len(env.jobs.got) != 0 {
			t.Fatal("denied request must not enqueue")
		}
	})
	t.Run("unauthenticated_401", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		env.api.actor = fixedActor{err: errors.New("expired")}
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-design", `{"spec":"x"}`)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
		assertErrorCode(t, w, "unauthorized")
	})
	t.Run("theme_ai_disabled_403", func(t *testing.T) {
		cfg := enabledConfig()
		cfg.ThemeAI.Enabled = false
		env := newEnv(t, fullSet(), cfg)
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-design", `{"spec":"x"}`)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		assertErrorCode(t, w, "theme_ai_disabled")
		if len(env.jobs.got) != 0 {
			t.Fatal("disabled must not enqueue")
		}
	})
	t.Run("theme_ai_key_missing_422", func(t *testing.T) {
		cfg := enabledConfig()
		cfg.ThemeAI.APIKey = ""
		env := newEnv(t, fullSet(), cfg)
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-design", `{"spec":"x"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "theme_ai_key_missing")
	})
}

// ——— V40796: POST /admin/theme-ai/detect ———

func testV40796Detect(t *testing.T) {
	t.Run("text_success_201", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/detect", `{"mode":"text","spec":"red rounded cards"}`)
		if w.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
		}
		if id := taskID(t, w); id != 1 {
			t.Fatalf("task_id = %d, want 1", id)
		}
		if len(env.jobs.got) != 1 {
			t.Fatalf("enqueue = %d, want 1", len(env.jobs.got))
		}
	})
	t.Run("url_success_201", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/detect", `{"mode":"url","url":"example.com/design"}`)
		if w.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
		}
		if len(env.jobs.got) != 1 {
			t.Fatalf("enqueue = %d, want 1", len(env.jobs.got))
		}
	})
	t.Run("bad_mode_422", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/detect", `{"mode":"bogus","spec":"x"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})
	t.Run("empty_text_spec_422", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/detect", `{"mode":"text"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
		}
		assertErrorCode(t, w, "validation_failed")
	})
	t.Run("bad_image_type_422", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/detect", `{"mode":"image","image_type":"image/bmp","image_data":"aGVsbG8="}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})
	t.Run("bad_base64_422", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/detect", `{"mode":"image","image_type":"image/png","image_data":"not*base64!"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})
}

// ——— V40857: POST /admin/theme-ai/generate-apply ———

func testV40857GenerateApply(t *testing.T) {
	t.Run("success_sync_no_ai", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-apply",
			`{"colors":{"accent":"#ff0000","bg":"#000000"},"font_family":"Inter, 'Noto Sans SC', system-ui, sans-serif","font_size":18,"new_name":"My Theme","new_dir":"mytheme"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env2 := decodeEnv(t, w)
		if env2.Code != 0 {
			t.Fatalf("code = %d, want 0", env2.Code)
		}
		var out themeaisvc.ApplyOutcome
		if err := json.Unmarshal(env2.Data, &out); err != nil {
			t.Fatalf("decode apply outcome: %v", err)
		}
		if out.NewTheme != "mytheme" || !out.NewCreated || out.Applied.Colors != 2 || out.Applied.Font != 1 || out.Applied.FontSize != 18 {
			t.Fatalf("outcome = %+v", out)
		}
		// 正例核心：generate-apply 同步返回、不改内容、零模型调用——只写主题对象
		// 边界（design.applied==1），绝不入队 AI 任务、绝不投递队列。
		if len(env.jobs.got) != 0 || len(env.queue.got) != 0 {
			t.Fatalf("apply made AI calls: enqueue=%d queue=%d, want 0/0", len(env.jobs.got), len(env.queue.got))
		}
		if env.design.applied != 1 {
			t.Fatalf("design writes = %d, want 1", env.design.applied)
		}
	})
	t.Run("empty_body_applies_default_font_size", func(t *testing.T) {
		// v11 `(array) post()` on an empty body → colors=[], font_family='',
		// font_size=16 → sanitize applies only font_size=16 → 200, no AI call.
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-apply", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var out themeaisvc.ApplyOutcome
		if err := json.Unmarshal(decodeEnv(t, w).Data, &out); err != nil {
			t.Fatalf("decode apply outcome: %v", err)
		}
		if out.Applied.FontSize != 16 || out.Applied.Colors != 0 || out.Applied.Font != 0 {
			t.Fatalf("applied = %+v, want only font_size=16", out.Applied)
		}
		if len(env.jobs.got) != 0 || len(env.queue.got) != 0 {
			t.Fatal("empty-body apply must not enqueue AI jobs")
		}
		if env.design.applied != 1 {
			t.Fatalf("design writes = %d, want 1", env.design.applied)
		}
	})
	t.Run("invalid_colors_font_still_applies_font_size", func(t *testing.T) {
		// 消毒器对无效 colors/font_family 容忍：只 font_size（默认 16）生效时仍
		// 200（v11 同——HTTP 层 font_size 恒在 12..22，故“全字段无效→422”只存在
		// 于 service 消毒层，由 service 自测覆盖）。核心不变量仍是零 AI 调用。
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-apply",
			`{"colors":{"accent":"not-a-color","bg":"#12345z"},"font_family":"Comic Sans","font_size":16}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env2 := decodeEnv(t, w)
		var out themeaisvc.ApplyOutcome
		if err := json.Unmarshal(env2.Data, &out); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if out.Applied.FontSize != 16 || out.Applied.Colors != 0 || out.Applied.Font != 0 {
			t.Fatalf("applied = %+v, want only font_size=16", out.Applied)
		}
		if len(env.jobs.got) != 0 || len(env.queue.got) != 0 {
			t.Fatal("apply must not enqueue AI jobs")
		}
		if env.design.applied != 1 {
			t.Fatalf("design writes = %d, want 1", env.design.applied)
		}
	})
	t.Run("font_size_out_of_range_422", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-apply",
			`{"colors":{"accent":"#ff0000"},"font_size":99}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})
	t.Run("colors_non_object_422", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-apply", `{"colors":"red"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})
	t.Run("no_permission_403", func(t *testing.T) {
		env := newEnv(t, generateSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-apply", `{"colors":{"accent":"#ff0000"}}`)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
	})
}

// ——— V40898: POST /admin/theme-ai/generate-image ———

func testV40898GenerateImage(t *testing.T) {
	t.Run("logo_success_201", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-image", `{"kind":"logo","message":"蓝色系"}`)
		if w.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
		}
		if id := taskID(t, w); id != 1 {
			t.Fatalf("task_id = %d, want 1", id)
		}
		if len(env.jobs.got) != 1 || env.jobs.got[0].TaskKind != "theme_image" {
			t.Fatalf("enqueue kind = %+v, want theme_image", env.jobs.got)
		}
	})
	t.Run("avatar_success_201", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-image", `{"kind":"avatar"}`)
		if w.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
		}
	})
	t.Run("bad_kind_422", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-image", `{"kind":"banner"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
	})
	t.Run("kind_case_sensitive_422", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-image", `{"kind":"Logo"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
	})
	t.Run("message_over_600_422", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		long := strings.Repeat("图", 601)
		body, _ := json.Marshal(map[string]any{"kind": "logo", "message": long})
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-image", string(body))
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
	})
	t.Run("unknown_key_422", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-image", `{"kind":"logo","size":"2048x2048"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
	})
	t.Run("theme_ai_image_disabled_403", func(t *testing.T) {
		cfg := enabledConfig()
		cfg.ThemeAI.Enabled = false
		cfg.Cover.Enabled = false
		env := newEnv(t, fullSet(), cfg)
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-image", `{"kind":"logo"}`)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		assertErrorCode(t, w, "theme_ai_image_disabled")
	})
}

// ——— V40975: GET /admin/theme-ai/tasks/:id ———

func testV40975Task(t *testing.T) {
	t.Run("done_with_result", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		env.tasks.found = true
		env.tasks.rec = &themeaisvc.TaskRecord{ID: 5, Status: themeaisvc.StatusDone, Scope: "theme_ai", TaskKind: "theme_a", Result: `{"theme_name":"x"}`}
		w := do(t, env.engine, http.MethodGet, "/admin/theme-ai/tasks/5", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env2 := decodeEnv(t, w)
		var data struct {
			ID     int64  `json:"id"`
			State  string `json:"state"`
			Kind   string `json:"kind"`
			Result any    `json:"result"`
		}
		if err := json.Unmarshal(env2.Data, &data); err != nil {
			t.Fatalf("decode task view: %v", err)
		}
		if data.ID != 5 || data.State != "done" || data.Kind != "theme_a" || data.Result == nil {
			t.Fatalf("view = %+v", data)
		}
	})
	t.Run("missing_404", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		env.tasks.found = false
		w := do(t, env.engine, http.MethodGet, "/admin/theme-ai/tasks/999", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
		assertErrorCode(t, w, "not_found")
	})
	t.Run("out_of_scope_404", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		env.tasks.found = true
		env.tasks.rec = &themeaisvc.TaskRecord{ID: 6, Status: themeaisvc.StatusDone, Scope: "ai"}
		w := do(t, env.engine, http.MethodGet, "/admin/theme-ai/tasks/6", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
		assertErrorCode(t, w, "not_found")
	})
	t.Run("non_numeric_id_404", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		w := do(t, env.engine, http.MethodGet, "/admin/theme-ai/tasks/abc", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
		assertErrorCode(t, w, "not_found")
	})
	t.Run("no_permission_403", func(t *testing.T) {
		env := newEnv(t, fullSet(), enabledConfig())
		env.api.actor = fixedActor{id: 1, set: permissions.NewSet(actionGenerateDesign, actionDetect, actionGenerateApply, actionGenerateImage)}
		w := do(t, env.engine, http.MethodGet, "/admin/theme-ai/tasks/1", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
	})
}

// ——— 限频 429（5 次/分共用桶） ———

// TestThemeAiRateLimit proves the per-admin shared fixed window (5/min): the
// 6th generate-design in the same minute is 429 too_many_requests with a real
// Retry-After, and the rate-limited call does not enqueue.
func TestThemeAiRateLimit(t *testing.T) {
	env := newEnv(t, fullSet(), enabledConfig())
	for i := 0; i < 5; i++ {
		w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-design", `{"spec":"ok"}`)
		if w.Code != http.StatusCreated {
			t.Fatalf("call %d status = %d, want 201 (body %s)", i+1, w.Code, w.Body.String())
		}
	}
	w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-design", `{"spec":"ok"}`)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("6th call status = %d, want 429 (body %s)", w.Code, w.Body.String())
	}
	assertErrorCode(t, w, "too_many_requests")
	if ra := w.Header().Get("Retry-After"); ra == "" || ra == "0" {
		t.Fatalf("Retry-After = %q, want a positive integer", ra)
	}
	if len(env.jobs.got) != 5 {
		t.Fatalf("enqueues = %d, want 5 (rate-limited call must not enqueue)", len(env.jobs.got))
	}
}

// ——— 权限点分离 ———

// TestThemeAiPermissionSeparation pins the coarse point separation: theme_ai
// .generate alone authorizes detect / generate-image / task but NOT
// generate-design / generate-apply (those additionally require the designer
// write + publish points, enforced in-slice).
func TestThemeAiPermissionSeparation(t *testing.T) {
	cases := []struct {
		name   string
		method string
		path   string
		body   string
		set    *permissions.Set
		want   int
	}{
		{"generate_allows_detect", http.MethodPost, "/admin/theme-ai/detect", `{"mode":"text","spec":"x"}`, generateSet(), http.StatusCreated},
		{"generate_allows_image", http.MethodPost, "/admin/theme-ai/generate-image", `{"kind":"logo"}`, generateSet(), http.StatusCreated},
		{"generate_allows_task", http.MethodGet, "/admin/theme-ai/tasks/1", "", generateSet(), http.StatusOK},
		{"generate_denies_design", http.MethodPost, "/admin/theme-ai/generate-design", `{"spec":"x"}`, generateSet(), http.StatusForbidden},
		{"generate_denies_apply", http.MethodPost, "/admin/theme-ai/generate-apply", `{"colors":{"accent":"#ff0000"}}`, generateSet(), http.StatusForbidden},
		{"full_allows_design", http.MethodPost, "/admin/theme-ai/generate-design", `{"spec":"x"}`, fullSet(), http.StatusCreated},
		{"full_allows_apply", http.MethodPost, "/admin/theme-ai/generate-apply", `{"colors":{"accent":"#ff0000"}}`, fullSet(), http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, tc.set, enabledConfig())
			env.tasks.found = true
			env.tasks.rec = &themeaisvc.TaskRecord{ID: 1, Status: themeaisvc.StatusDone, Scope: "theme_ai"}
			w := do(t, env.engine, tc.method, tc.path, tc.body)
			if w.Code != tc.want {
				t.Fatalf("%s %s status = %d, want %d", tc.method, tc.path, w.Code, tc.want)
			}
		})
	}
}

// TestThemeAiStackedPermission pins the three-point stack for generate-design /
// generate-apply: each of theme_design.write and theme_design.publish is
// independently required on top of theme_ai.generate (v11 route.php:1291-1299),
// so missing either designer point is 403 even when the other two points are
// held. The super-admin Wildcard authorizes everything.
func TestThemeAiStackedPermission(t *testing.T) {
	cases := []struct {
		name string
		set  *permissions.Set
		path string
		body string
		want int
	}{
		{"design_missing_both_403", generateSet(), "/admin/theme-ai/generate-design", `{"spec":"x"}`, http.StatusForbidden},
		{"design_missing_write_403", generatePlusPublishSet(), "/admin/theme-ai/generate-design", `{"spec":"x"}`, http.StatusForbidden},
		{"design_missing_publish_403", generatePlusWriteSet(), "/admin/theme-ai/generate-design", `{"spec":"x"}`, http.StatusForbidden},
		{"apply_missing_both_403", generateSet(), "/admin/theme-ai/generate-apply", `{"colors":{"accent":"#ff0000"}}`, http.StatusForbidden},
		{"apply_missing_write_403", generatePlusPublishSet(), "/admin/theme-ai/generate-apply", `{"colors":{"accent":"#ff0000"}}`, http.StatusForbidden},
		{"apply_missing_publish_403", generatePlusWriteSet(), "/admin/theme-ai/generate-apply", `{"colors":{"accent":"#ff0000"}}`, http.StatusForbidden},
		{"design_full_201", fullSet(), "/admin/theme-ai/generate-design", `{"spec":"x"}`, http.StatusCreated},
		{"apply_full_200", fullSet(), "/admin/theme-ai/generate-apply", `{"colors":{"accent":"#ff0000"}}`, http.StatusOK},
		{"design_wildcard_201", wildcardSet(), "/admin/theme-ai/generate-design", `{"spec":"x"}`, http.StatusCreated},
		{"apply_wildcard_200", wildcardSet(), "/admin/theme-ai/generate-apply", `{"colors":{"accent":"#ff0000"}}`, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, tc.set, enabledConfig())
			w := do(t, env.engine, http.MethodPost, tc.path, tc.body)
			if w.Code != tc.want {
				t.Fatalf("POST %s status = %d, want %d (body %s)", tc.path, w.Code, tc.want, w.Body.String())
			}
			if tc.want == http.StatusForbidden && len(env.jobs.got) != 0 {
				t.Fatalf("denied request must not enqueue (enqueue=%d)", len(env.jobs.got))
			}
		})
	}
}

// ——— 服务错误映射（500 / 依赖不可用 / 跨包校验） ———

// errService simulates a non-themeai failure (e.g. a DB outage), which must map
// to 500 internal_error without leaking the detail.
type errService struct{}

func (errService) GenerateDesign(context.Context, int64, themeaisvc.GenerateDesignInput) (int64, error) {
	return 0, errors.New("boom")
}
func (errService) Detect(context.Context, int64, themeaisvc.DetectInput) (int64, error) {
	return 0, errors.New("boom")
}
func (errService) GenerateImage(context.Context, int64, themeaisvc.GenerateImageInput) (int64, error) {
	return 0, errors.New("boom")
}
func (errService) ApplyDetected(context.Context, themeaisvc.ApplyInput) (themeaisvc.ApplyOutcome, error) {
	return themeaisvc.ApplyOutcome{}, errors.New("boom")
}
func (errService) TaskView(context.Context, int64) (themeaisvc.TaskView, error) {
	return themeaisvc.TaskView{}, errors.New("boom")
}

func TestThemeAiServiceErrorMapsInternalError(t *testing.T) {
	api := NewApi(&errService{}, fixedActor{id: 1, set: fullSet()})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitThemeAiRouter(r.Group("/admin"), api)

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/admin/theme-ai/generate-design", `{"spec":"x"}`},
		{http.MethodPost, "/admin/theme-ai/detect", `{"mode":"text","spec":"x"}`},
		{http.MethodPost, "/admin/theme-ai/generate-apply", `{"colors":{"accent":"#ff0000"}}`},
		{http.MethodPost, "/admin/theme-ai/generate-image", `{"kind":"logo"}`},
		{http.MethodGet, "/admin/theme-ai/tasks/1", ""},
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

// TestThemeAiCrossPackageValidationMaps422 proves a *task.Error{validation_failed}
// forwarded unchanged by the themeai service from its ai/task enqueue boundary
// (e.g. task.Enqueue's control-character / empty-prompt guard) maps to 422, not
// 500 (review P2-1).
func TestThemeAiCrossPackageValidationMaps422(t *testing.T) {
	env := newEnv(t, fullSet(), enabledConfig())
	env.jobs.err = &task.Error{Code: task.CodeValidationFailed}

	w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-design", `{"spec":"x"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	assertErrorCode(t, w, "validation_failed")
	if strings.Contains(w.Body.String(), "internal_error") {
		t.Fatalf("validation_failed must not surface as internal_error: %s", w.Body.String())
	}
}

// TestDependencyUnavailable503 proves a rate-limiter Valkey failure maps to 503
// dependency_unavailable (fail-closed) with a Retry-After.
func TestDependencyUnavailable503(t *testing.T) {
	env := newEnv(t, fullSet(), enabledConfig())
	// Replace the service's limiter with a failing store via a fresh Service.
	rate := themeaisvc.NewRateLimiter(alwaysErrStore{}, fixedClock{t: fixedTime})
	svc := themeaisvc.New(rate, func() themeaisvc.Config { return enabledConfig() }, env.jobs, env.queue, env.design, nil, env.tasks)
	env.api.svc = svc

	w := do(t, env.engine, http.MethodPost, "/admin/theme-ai/generate-design", `{"spec":"x"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %s)", w.Code, w.Body.String())
	}
	assertErrorCode(t, w, "dependency_unavailable")
	if ra := w.Header().Get("Retry-After"); ra == "" || ra == "0" {
		t.Fatalf("Retry-After = %q, want a positive integer", ra)
	}
}

// alwaysErrStore implements themeaisvc.Store and always fails, forcing the
// rate limiter to fail closed.
type alwaysErrStore struct{}

func (alwaysErrStore) Consume(context.Context, string, string, int, int, time.Duration, time.Duration) (int, error) {
	return 0, errors.New("valkey down")
}
func (alwaysErrStore) Get(context.Context, string) (int64, bool, error) {
	return 0, false, errors.New("valkey down")
}
