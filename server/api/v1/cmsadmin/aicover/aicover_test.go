package aicover

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/budget"
	coverpkg "github.com/flipped-aurora/gin-vue-admin/server/service/ai/cover"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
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

// fakeService scripts the cover service surface for error-mapping tests; it
// never touches a store, bucket or model.
type fakeService struct {
	prepareErr  error
	generateErr error
	revertErr   error
	payload     coverpkg.Payload
	result      coverpkg.Result
}

func (f fakeService) Prepare(context.Context, int64, string) (coverpkg.Payload, error) {
	if f.prepareErr != nil {
		return coverpkg.Payload{}, f.prepareErr
	}
	return f.payload, nil
}
func (f fakeService) Generate(context.Context, coverpkg.Payload) (coverpkg.Result, error) {
	if f.generateErr != nil {
		return coverpkg.Result{}, f.generateErr
	}
	return f.result, nil
}
func (f fakeService) Revert(context.Context, int64) (coverpkg.Result, error) {
	if f.revertErr != nil {
		return coverpkg.Result{}, f.revertErr
	}
	return f.result, nil
}

// ——— permission fixtures ———

// vodUpdateSet holds exactly the two cover actions (what the vod.update point
// grants for these endpoints).
func vodUpdateSet() *permissions.Set {
	return permissions.NewSet(actionGenerate, actionRevert)
}

func wildcardSet() *permissions.Set {
	return permissions.NewSet(permissions.Wildcard)
}

// unrelatedSet holds some other admin action — it must NOT authorize the cover
// endpoints.
func unrelatedSet() *permissions.Set {
	return permissions.NewSet(permissions.Action{Path: "/admin/ai/suggestions", Method: http.MethodPost})
}

// ——— wiring ———

func enabledConfig() coverpkg.Config {
	return coverpkg.Config{Enabled: true, APIKey: "synthetic-key", PromptSuffix: ""}
}

func pngDataURL(b []byte) string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b)
}

func annexImageStore() *coverpkg.AnnexImageStore {
	return &coverpkg.AnnexImageStore{Annex: annex.New(annex.NewMemoryStore(), annex.NewMemoryObjectStore())}
}

type testEnv struct {
	api    *Api
	store  *coverpkg.MemoryStore
	img    *coverpkg.FakeImageGenerator
	engine *gin.Engine
}

// newEnv builds a real cover.Service over an in-memory store + in-memory annex
// image store (no real model / bucket / network), wired into the adapter under
// a test gin router.
func newEnv(t *testing.T, set *permissions.Set, cfg coverpkg.Config) *testEnv {
	t.Helper()
	store := coverpkg.NewMemoryStore()
	store.Seed(coverpkg.Vod{ID: 1, Name: "Interstellar", Pic: "old.jpg", PicThumb: "old-thumb.jpg", TypeID: 2})
	img := &coverpkg.FakeImageGenerator{Result: coverpkg.ImageResult{Pic: pngDataURL([]byte("synthetic-png-bytes")), OutputTokens: 0}}
	svc := coverpkg.New(store, func() coverpkg.Config { return cfg }, img, annexImageStore(), nil, nil)
	api := NewApi(svc, fixedActor{id: 1, set: set})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/admin"), api)
	return &testEnv{api: api, store: store, img: img, engine: r}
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

// decodeCover extracts the nested cover object from a success data payload.
func decodeCover(t *testing.T, w *httptest.ResponseRecorder) coverView {
	t.Helper()
	env := decodeEnv(t, w)
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (body %s)", env.Code, w.Body.String())
	}
	var data struct {
		State  *string   `json:"state"`
		Cover  coverView `json:"cover"`
		TaskID *int64    `json:"task_id"`
		SEO    *string   `json:"seo"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	return data.Cover
}

// ——— 验收入口（TestD14） ———

// TestD14 is the D14 domain entry for the vod-cover HTTP slice (V03428
// generate, V03477 revert), each with its positive case and identity /
// permission / gate / validation / not-found / quota counter-examples.
func TestD14(t *testing.T) {
	t.Run("V03428", testV03428GenerateCover)
	t.Run("V03477", testV03477RevertCover)
}

// ——— V03428: POST /admin/ai/vods/:id/cover ———

func testV03428GenerateCover(t *testing.T) {
	t.Run("success_200_updates_pic_and_backs_up_original", func(t *testing.T) {
		env := newEnv(t, vodUpdateSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/vods/1/cover", `{"extra_prompt":"night city"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var data struct {
			State  string    `json:"state"`
			Cover  coverView `json:"cover"`
			TaskID *int64    `json:"task_id"`
			SEO    *string   `json:"seo"`
		}
		if err := json.Unmarshal(decodeEnv(t, w).Data, &data); err != nil {
			t.Fatalf("decode data: %v", err)
		}
		if data.State != "done" {
			t.Fatalf("state = %q, want done", data.State)
		}
		if data.TaskID != nil || data.SEO != nil {
			t.Fatalf("task_id/seo = %v/%v, want null/null", data.TaskID, data.SEO)
		}
		if data.Cover.Pic == "" {
			t.Fatal("cover.pic is empty")
		}
		if data.Cover.PicOriginal != "old.jpg" {
			t.Fatalf("cover.pic_original = %q, want first-generation backup %q", data.Cover.PicOriginal, "old.jpg")
		}
		// 正例核心：生成后 vod.pic 已更新且 pic_original 备份了首代前封面。
		v, ok := env.store.Vod(1)
		if !ok {
			t.Fatal("vod 1 missing")
		}
		if v.Pic != data.Cover.Pic || v.PicOriginal != "old.jpg" {
			t.Fatalf("vod = pic %q original %q, want %q / old.jpg", v.Pic, v.PicOriginal, data.Cover.Pic)
		}
		// 提示词确实带入正文（含 extra_prompt 尾缀）。
		if len(env.img.Calls) != 1 || !strings.Contains(env.img.Calls[0], "Title: Interstellar") || !strings.Contains(env.img.Calls[0], "night city") {
			t.Fatalf("image prompt = %q, want title + extra_prompt", env.img.Calls)
		}
	})
	t.Run("empty_body_ok", func(t *testing.T) {
		env := newEnv(t, vodUpdateSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/vods/1/cover", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
	})
	t.Run("non_string_extra_prompt_ok", func(t *testing.T) {
		// v11 is_string guard: non-string extra_prompt is silently empty, not 422.
		env := newEnv(t, vodUpdateSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/vods/1/cover", `{"extra_prompt":123}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
	})
	t.Run("unknown_body_key_422", func(t *testing.T) {
		env := newEnv(t, vodUpdateSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/vods/1/cover", `{"extra_prompt":"x","evil":1}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "validation_failed")
		if len(env.img.Calls) != 0 {
			t.Fatal("unknown-key request must not generate")
		}
	})
	t.Run("ai_cover_disabled_403", func(t *testing.T) {
		cfg := enabledConfig()
		cfg.Enabled = false
		env := newEnv(t, vodUpdateSet(), cfg)
		w := do(t, env.engine, http.MethodPost, "/admin/ai/vods/1/cover", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		assertErrorCode(t, w, "ai_cover_disabled")
		if len(env.img.Calls) != 0 {
			t.Fatal("disabled must not generate")
		}
	})
	t.Run("ai_cover_key_missing_422", func(t *testing.T) {
		cfg := enabledConfig()
		cfg.APIKey = "  "
		env := newEnv(t, vodUpdateSet(), cfg)
		w := do(t, env.engine, http.MethodPost, "/admin/ai/vods/1/cover", "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "ai_cover_key_missing")
	})
	t.Run("not_found_404", func(t *testing.T) {
		env := newEnv(t, vodUpdateSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/vods/999/cover", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
		assertErrorCode(t, w, "not_found")
	})
	t.Run("non_numeric_id_404", func(t *testing.T) {
		env := newEnv(t, vodUpdateSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/vods/abc/cover", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
	})
	t.Run("no_permission_403", func(t *testing.T) {
		env := newEnv(t, unrelatedSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/vods/1/cover", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		if len(env.img.Calls) != 0 {
			t.Fatal("denied request must not generate")
		}
	})
	t.Run("nil_actor_403", func(t *testing.T) {
		env := newEnv(t, vodUpdateSet(), enabledConfig())
		env.api.actor = nil
		w := do(t, env.engine, http.MethodPost, "/admin/ai/vods/1/cover", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
	})
	t.Run("unauthenticated_401", func(t *testing.T) {
		env := newEnv(t, vodUpdateSet(), enabledConfig())
		env.api.actor = fixedActor{err: errors.New("expired")}
		w := do(t, env.engine, http.MethodPost, "/admin/ai/vods/1/cover", "")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
		assertErrorCode(t, w, "unauthorized")
	})
	t.Run("wildcard_200", func(t *testing.T) {
		env := newEnv(t, wildcardSet(), enabledConfig())
		w := do(t, env.engine, http.MethodPost, "/admin/ai/vods/1/cover", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
	})
}

// ——— V03477: DELETE /admin/ai/vods/:id/cover ———

func testV03477RevertCover(t *testing.T) {
	t.Run("success_200_restores_original", func(t *testing.T) {
		env := newEnv(t, vodUpdateSet(), enabledConfig())
		// 首次生成已发生过：pic 是生成图，pic_original 是首代前封面。
		env.store.Seed(coverpkg.Vod{ID: 1, Name: "Interstellar", Pic: "gen.png", PicThumb: "gen-thumb.png", PicOriginal: "orig.jpg", TypeID: 2})
		w := do(t, env.engine, http.MethodDelete, "/admin/ai/vods/1/cover", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		cv := decodeCover(t, w)
		if cv.Pic != "orig.jpg" || cv.PicOriginal != "" {
			t.Fatalf("cover = %+v, want pic=orig.jpg original=''", cv)
		}
		v, _ := env.store.Vod(1)
		if v.Pic != "orig.jpg" || v.PicOriginal != "" {
			t.Fatalf("vod = pic %q original %q, want orig.jpg / ''", v.Pic, v.PicOriginal)
		}
		// revert 绝不触发生成（零 image 调用）。
		if len(env.img.Calls) != 0 {
			t.Fatalf("revert made image calls: %d", len(env.img.Calls))
		}
	})
	t.Run("ai_cover_original_missing_422", func(t *testing.T) {
		env := newEnv(t, vodUpdateSet(), enabledConfig())
		w := do(t, env.engine, http.MethodDelete, "/admin/ai/vods/1/cover", "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		assertErrorCode(t, w, "ai_cover_original_missing")
	})
	t.Run("not_found_404", func(t *testing.T) {
		env := newEnv(t, vodUpdateSet(), enabledConfig())
		w := do(t, env.engine, http.MethodDelete, "/admin/ai/vods/999/cover", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
	})
	t.Run("no_permission_403", func(t *testing.T) {
		env := newEnv(t, unrelatedSet(), enabledConfig())
		w := do(t, env.engine, http.MethodDelete, "/admin/ai/vods/1/cover", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
	})
	t.Run("unauthenticated_401", func(t *testing.T) {
		env := newEnv(t, vodUpdateSet(), enabledConfig())
		env.api.actor = fixedActor{err: errors.New("expired")}
		w := do(t, env.engine, http.MethodDelete, "/admin/ai/vods/1/cover", "")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
	})
}

// ——— 每日额度 429（真实 budget.Service 接线） ———

// TestGenerateDailyQuota429 proves the generate endpoint maps the cover
// service's ai_daily_quota_exceeded (a real budget.Service with
// daily_call_limit=1) to 429, and the over-limit call does not invoke the image
// generator a second time.
func TestGenerateDailyQuota429(t *testing.T) {
	store := coverpkg.NewMemoryStore()
	store.Seed(coverpkg.Vod{ID: 1, Name: "Foo", Pic: "old.jpg"})
	bg := budget.New(budget.NewMemoryStore(), func(string) budget.Config {
		return budget.Config{MaxOutputTokens: 100, DailyCallLimit: 1, DailySpendLimitCents: 100000}
	}, nil)
	img := &coverpkg.FakeImageGenerator{Result: coverpkg.ImageResult{Pic: pngDataURL([]byte("x"))}}
	svc := coverpkg.New(store, func() coverpkg.Config { return enabledConfig() }, img, annexImageStore(), bg, nil)
	api := NewApi(svc, fixedActor{id: 1, set: vodUpdateSet()})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/admin"), api)

	w := do(t, r, http.MethodPost, "/admin/ai/vods/1/cover", "")
	if w.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	w = do(t, r, http.MethodPost, "/admin/ai/vods/1/cover", "")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("second status = %d, want 429 (body %s)", w.Code, w.Body.String())
	}
	assertErrorCode(t, w, "ai_daily_quota_exceeded")
	if len(img.Calls) != 1 {
		t.Fatalf("image calls = %d, want 1 (over-limit call must not generate)", len(img.Calls))
	}
}

// ——— 服务错误映射 ———

// TestServiceErrorMapping pins every cover sentinel code to its HTTP status
// through the adapter, and that a non-cover error maps to 500 without leaking
// detail.
func TestServiceErrorMapping(t *testing.T) {
	cases := []struct {
		name     string
		svc      fakeService
		method   string
		path     string
		want     int
		wantCode string
	}{
		{"generate_disabled_403", fakeService{prepareErr: coverpkg.ErrDisabled}, http.MethodPost, "/admin/ai/vods/1/cover", http.StatusForbidden, "ai_cover_disabled"},
		{"generate_key_missing_422", fakeService{prepareErr: coverpkg.ErrKeyMissing}, http.MethodPost, "/admin/ai/vods/1/cover", http.StatusUnprocessableEntity, "ai_cover_key_missing"},
		{"generate_not_found_404", fakeService{prepareErr: coverpkg.ErrNotFound}, http.MethodPost, "/admin/ai/vods/1/cover", http.StatusNotFound, "not_found"},
		{"generate_response_invalid_422", fakeService{generateErr: coverpkg.ErrResponseInvalid}, http.MethodPost, "/admin/ai/vods/1/cover", http.StatusUnprocessableEntity, "ai_cover_response_invalid"},
		{"generate_rate_limited_429", fakeService{generateErr: &coverpkg.Error{Code: coverpkg.CodeRateLimited}}, http.MethodPost, "/admin/ai/vods/1/cover", http.StatusTooManyRequests, "ai_cover_rate_limited"},
		{"generate_daily_quota_429", fakeService{generateErr: coverpkg.ErrDailyQuotaExceeded}, http.MethodPost, "/admin/ai/vods/1/cover", http.StatusTooManyRequests, "ai_daily_quota_exceeded"},
		{"generate_dependency_503", fakeService{generateErr: coverpkg.ErrDependencyUnavailable}, http.MethodPost, "/admin/ai/vods/1/cover", http.StatusServiceUnavailable, "dependency_unavailable"},
		{"revert_original_missing_422", fakeService{revertErr: coverpkg.ErrOriginalMissing}, http.MethodDelete, "/admin/ai/vods/1/cover", http.StatusUnprocessableEntity, "ai_cover_original_missing"},
		{"revert_not_found_404", fakeService{revertErr: coverpkg.ErrNotFound}, http.MethodDelete, "/admin/ai/vods/1/cover", http.StatusNotFound, "not_found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := NewApi(tc.svc, fixedActor{id: 1, set: vodUpdateSet()})
			gin.SetMode(gin.TestMode)
			r := gin.New()
			InitRouter(r.Group("/admin"), api)

			w := do(t, r, tc.method, tc.path, "")
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.want, w.Body.String())
			}
			assertErrorCode(t, w, tc.wantCode)
		})
	}
}

// TestServiceErrorMapsInternalError proves a non-cover error (e.g. a DB outage)
// maps to 500 internal_error without leaking the detail.
func TestServiceErrorMapsInternalError(t *testing.T) {
	api := NewApi(fakeService{generateErr: errors.New("boom"), revertErr: errors.New("boom")}, fixedActor{id: 1, set: vodUpdateSet()})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/admin"), api)

	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/admin/ai/vods/1/cover"},
		{http.MethodDelete, "/admin/ai/vods/1/cover"},
	} {
		w := do(t, r, tc.method, tc.path, "")
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("%s %s status = %d, want 500", tc.method, tc.path, w.Code)
		}
		assertErrorCode(t, w, "internal_error")
		if strings.Contains(w.Body.String(), "boom") {
			t.Fatalf("internal detail leaked: %s", w.Body.String())
		}
	}
}

// TestCoverPermissionSeparation pins the coarse point gate: only vod.update (or
// the super-admin wildcard) authorizes the cover endpoints; an unrelated point
// denies 403 without any side effect.
func TestCoverPermissionSeparation(t *testing.T) {
	cases := []struct {
		name   string
		method string
		set    *permissions.Set
		want   int
	}{
		{"generate_vod_update_200", http.MethodPost, vodUpdateSet(), http.StatusOK},
		{"generate_wildcard_200", http.MethodPost, wildcardSet(), http.StatusOK},
		{"generate_unrelated_403", http.MethodPost, unrelatedSet(), http.StatusForbidden},
		{"revert_vod_update_200", http.MethodDelete, vodUpdateSet(), http.StatusOK},
		{"revert_wildcard_200", http.MethodDelete, wildcardSet(), http.StatusOK},
		{"revert_unrelated_403", http.MethodDelete, unrelatedSet(), http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, tc.set, enabledConfig())
			env.store.Seed(coverpkg.Vod{ID: 1, Name: "Foo", Pic: "gen.png", PicOriginal: "orig.jpg", TypeID: 2})
			w := do(t, env.engine, tc.method, "/admin/ai/vods/1/cover", "")
			if w.Code != tc.want {
				t.Fatalf("%s status = %d, want %d (body %s)", tc.method, w.Code, tc.want, w.Body.String())
			}
			if tc.want == http.StatusForbidden && len(env.img.Calls) != 0 {
				t.Fatal("denied request must not generate")
			}
		})
	}
}
