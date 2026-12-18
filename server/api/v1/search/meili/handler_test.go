package meili

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meiliadmin"
	"github.com/gin-gonic/gin"
)

// fixedActor resolves a fixed identity + permission set (or a fixed error).
type fixedActor struct {
	set *permissions.Set
	err error
}

func (a fixedActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	if a.err != nil {
		return 0, nil, a.err
	}
	return 1, a.set, nil
}

// readSet holds the three meili.read (path, method) actions.
func readSet() *permissions.Set {
	return permissions.NewSet(meiliStatusAction, meiliSelfcheckAction, meiliOrphanListAction)
}

// manageSet holds the four meili.manage (path, method) actions.
func manageSet() *permissions.Set {
	return permissions.NewSet(meiliReindexAction, meiliSetupAction, meiliClearAction, meiliOrphanDeleteAction)
}

// readManageSet holds both points.
func readManageSet() *permissions.Set {
	return permissions.NewSet(
		meiliStatusAction, meiliSelfcheckAction, meiliOrphanListAction,
		meiliReindexAction, meiliSetupAction, meiliClearAction, meiliOrphanDeleteAction,
	)
}

// fakeSvc is a controllable AdminService fake that records the calls so tests
// can assert the handler actually drives the service with the bound parameters.
type fakeSvc struct {
	statusRes meiliadmin.StatusResult
	statusErr error

	selfcheckRes meiliadmin.SelfcheckResult
	selfcheckWd  string

	setupRes meiliadmin.SetupResult

	reindexRes   meiliadmin.ReindexResult
	reindexErr   error
	reindexBatch int

	clearRes meiliadmin.ClearResult
	clearErr error

	orphanListRes []meiliadmin.Index
	orphanListErr error

	orphanDeleteRes  meiliadmin.DeleteOrphansResult
	orphanDeleteErr  error
	orphanDeleteUids []string
}

func (f *fakeSvc) Status(context.Context) (meiliadmin.StatusResult, error) {
	return f.statusRes, f.statusErr
}
func (f *fakeSvc) Selfcheck(_ context.Context, wd string) meiliadmin.SelfcheckResult {
	f.selfcheckWd = wd
	return f.selfcheckRes
}
func (f *fakeSvc) Setup(context.Context) meiliadmin.SetupResult { return f.setupRes }
func (f *fakeSvc) Reindex(_ context.Context, batchSize int) (meiliadmin.ReindexResult, error) {
	f.reindexBatch = batchSize
	return f.reindexRes, f.reindexErr
}
func (f *fakeSvc) Clear(context.Context) (meiliadmin.ClearResult, error) {
	return f.clearRes, f.clearErr
}
func (f *fakeSvc) ListOrphanIndexes(context.Context) ([]meiliadmin.Index, error) {
	return f.orphanListRes, f.orphanListErr
}
func (f *fakeSvc) DeleteOrphanIndexes(_ context.Context, uids []string) (meiliadmin.DeleteOrphansResult, error) {
	f.orphanDeleteUids = append([]string(nil), uids...)
	return f.orphanDeleteRes, f.orphanDeleteErr
}

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitMeiliRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	return doJSON(t, r, method, path, "")
}

func doJSON(t *testing.T, r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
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

func decodeData(t *testing.T, env envelope, target any) {
	t.Helper()
	if err := json.Unmarshal(env.Data, target); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
}

func intPtr(n int) *int { return &n }

// assertError checks an error envelope: HTTP status, data.error machine code,
// and (optionally) that the body does not contain a leaked detail.
func assertError(t *testing.T, w *httptest.ResponseRecorder, wantStatus int, wantCode string) {
	t.Helper()
	if w.Code != wantStatus {
		t.Fatalf("status = %d, want %d (body %s)", w.Code, wantStatus, w.Body.String())
	}
	env := decodeEnv(t, w)
	if env.Code != 7 {
		t.Fatalf("envelope code = %d, want 7", env.Code)
	}
	var data struct {
		Error string `json:"error"`
	}
	decodeData(t, env, &data)
	if data.Error != wantCode {
		t.Fatalf("data.error = %q, want %q", data.Error, wantCode)
	}
}

// ——— 验收入口（TestD04） ———

// TestD04 is the domain-04 entry owned by this package: the seven
// /admin/meili HTTP endpoints (V21584/V21615/V21666/V21700/V21730/V21766/
// V21805) over a controllable service spy, covering success shapes and the
// negative cases (401/403/409/422/503) from trace.tsv.
func TestD04(t *testing.T) {
	t.Run("V21584/status", testV21584Status)
	t.Run("V21615/reindex", testV21615Reindex)
	t.Run("V21666/selfcheck", testV21666Selfcheck)
	t.Run("V21700/setup", testV21700Setup)
	t.Run("V21730/clear", testV21730Clear)
	t.Run("V21766/orphan_indexes_get", testV21766OrphanGet)
	t.Run("V21805/orphan_indexes_delete", testV21805OrphanDelete)
}

func testV21584Status(t *testing.T) {
	t.Run("success_shape", func(t *testing.T) {
		api := NewApi(&fakeSvc{statusRes: meiliadmin.StatusResult{
			Enabled:          true,
			IndexUID:         "content_zh-hans",
			Health:           meiliadmin.Health{OK: true},
			Stats:            &meiliadmin.Stats{NumberOfDocuments: 3, IsIndexing: false},
			OrphanIndexCount: intPtr(0),
			Reindexing:       false,
			SettingsCheck:    &meiliadmin.SettingsCheck{OK: true},
			APIKey:           meiliadmin.KeyInfo{Source: "config", Tail: "abc123"},
		}}, fixedActor{set: readSet()})
		r := newRouter(api)

		w := do(t, r, http.MethodGet, "/admin/meili/status")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env := decodeEnv(t, w)
		if env.Code != 0 {
			t.Fatalf("envelope code = %d, want 0", env.Code)
		}
		var d statusDTO
		decodeData(t, env, &d)
		if !d.Enabled || d.IndexUID != "content_zh-hans" {
			t.Fatalf("enabled/index_uid = %v/%q", d.Enabled, d.IndexUID)
		}
		if !d.Health.OK || d.Health.Message != nil {
			t.Fatalf("health = %+v, want ok=true message=null", d.Health)
		}
		if d.Stats == nil || d.Stats.NumberOfDocuments != 3 || d.Stats.IsIndexing {
			t.Fatalf("stats = %+v", d.Stats)
		}
		if d.OrphanIndexCount == nil || *d.OrphanIndexCount != 0 {
			t.Fatalf("orphan_index_count = %v", d.OrphanIndexCount)
		}
		if d.Reindexing {
			t.Fatalf("reindexing = true, want false")
		}
		if d.SettingsCheck == nil || !d.SettingsCheck.OK {
			t.Fatalf("settings_check = %+v", d.SettingsCheck)
		}
		if d.APIKey.Source != "config" || d.APIKey.Tail != "abc123" {
			t.Fatalf("api_key = %+v", d.APIKey)
		}
	})

	t.Run("unreachable_is_inband_200", func(t *testing.T) {
		api := NewApi(&fakeSvc{statusRes: meiliadmin.StatusResult{
			Enabled:  true,
			IndexUID: "content_zh-hans",
			Health:   meiliadmin.Health{OK: false, Message: "dial tcp 127.0.0.1:1: connection refused"},
		}}, fixedActor{set: readSet()})
		r := newRouter(api)

		w := do(t, r, http.MethodGet, "/admin/meili/status")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (self-check is not an exception)", w.Code)
		}
		var d statusDTO
		decodeData(t, decodeEnv(t, w), &d)
		if d.Health.OK || d.Health.Message == nil {
			t.Fatalf("health = %+v, want ok=false with message", d.Health)
		}
		if d.Stats != nil {
			t.Fatalf("stats = %+v, want null", d.Stats)
		}
	})

	t.Run("status_error_500", func(t *testing.T) {
		api := NewApi(&fakeSvc{statusErr: errors.New("valkey down")}, fixedActor{set: readSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodGet, "/admin/meili/status")
		assertError(t, w, http.StatusInternalServerError, "internal_error")
		if strings.Contains(w.Body.String(), "valkey down") {
			t.Fatalf("internal detail leaked: %s", w.Body.String())
		}
	})

	t.Run("unauthenticated_401", func(t *testing.T) {
		api := NewApi(&fakeSvc{}, fixedActor{err: errors.New("expired")})
		r := newRouter(api)
		assertError(t, do(t, r, http.MethodGet, "/admin/meili/status"), http.StatusUnauthorized, "unauthorized")
	})

	t.Run("no_permission_403", func(t *testing.T) {
		api := NewApi(&fakeSvc{}, fixedActor{set: manageSet()})
		r := newRouter(api)
		assertError(t, do(t, r, http.MethodGet, "/admin/meili/status"), http.StatusForbidden, "forbidden")
	})
}

func testV21615Reindex(t *testing.T) {
	t.Run("success_with_module_breakdown", func(t *testing.T) {
		svc := &fakeSvc{reindexRes: meiliadmin.ReindexResult{
			IndexUID:       "content_zh-hans",
			Interrupted:    false,
			TotalProcessed: 3,
			ElapsedMS:      12,
			Modules: []meiliadmin.ModuleResult{
				{Table: "vod", TotalVisible: 2, Processed: 2, Failed: false},
				{Table: "art", TotalVisible: 1, Processed: 1, Failed: false},
			},
		}}
		api := NewApi(svc, fixedActor{set: manageSet()})
		r := newRouter(api)

		w := do(t, r, http.MethodPost, "/admin/meili/reindex")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env := decodeEnv(t, w)
		if env.Code != 0 {
			t.Fatalf("envelope code = %d, want 0", env.Code)
		}
		var d reindexDTO
		decodeData(t, env, &d)
		if d.IndexUID != "content_zh-hans" || d.Interrupted || d.TotalProcessed != 3 {
			t.Fatalf("reindex = %+v", d)
		}
		if len(d.Modules) != 2 || d.Modules[0].Table != "vod" || d.Modules[0].Processed != 2 || d.Modules[0].Error != nil {
			t.Fatalf("modules = %+v", d.Modules)
		}
		if svc.reindexBatch != meiliadmin.DefaultBatchSize {
			t.Fatalf("batch_size passed = %d, want default %d", svc.reindexBatch, meiliadmin.DefaultBatchSize)
		}
	})

	t.Run("batch_size_bound", func(t *testing.T) {
		svc := &fakeSvc{reindexRes: meiliadmin.ReindexResult{IndexUID: "content_zh-hans"}}
		api := NewApi(svc, fixedActor{set: manageSet()})
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPost, "/admin/meili/reindex", `{"batch_size":100}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		if svc.reindexBatch != 100 {
			t.Fatalf("batch_size passed = %d, want 100", svc.reindexBatch)
		}
	})

	t.Run("batch_size_invalid_422", func(t *testing.T) {
		api := NewApi(&fakeSvc{}, fixedActor{set: manageSet()})
		r := newRouter(api)
		for _, body := range []string{
			`{"batch_size":0}`,
			`{"batch_size":5001}`,
			`{"batch_size":1.5}`,
			`{"batch_size":"5"}`,
			`{"batch_size":null}`,
			`{"batch_size":-1}`,
		} {
			w := doJSON(t, r, http.MethodPost, "/admin/meili/reindex", body)
			assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
		}
	})

	t.Run("lock_contention_409", func(t *testing.T) {
		api := NewApi(&fakeSvc{reindexErr: meiliadmin.ErrMeiliOperationInProgress}, fixedActor{set: manageSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodPost, "/admin/meili/reindex")
		assertError(t, w, http.StatusConflict, "meili_operation_in_progress")
		env := decodeEnv(t, w)
		if env.Msg != meiliadmin.MessageMeiliOperationInProgress {
			t.Fatalf("msg = %q, want unified %q", env.Msg, meiliadmin.MessageMeiliOperationInProgress)
		}
	})

	t.Run("unreachable_503_no_host_leak", func(t *testing.T) {
		// A meiliadmin.Error whose Message field (were the adapter to echo it)
		// would leak the host; the adapter must emit the fixed constant instead.
		leaky := &meiliadmin.Error{Code: meiliadmin.CodeMeiliUnreachable, Message: "dial tcp 10.99.99.99:7700: connection refused"}
		api := NewApi(&fakeSvc{reindexErr: leaky}, fixedActor{set: manageSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodPost, "/admin/meili/reindex")
		assertError(t, w, http.StatusServiceUnavailable, "meili_unreachable")
		env := decodeEnv(t, w)
		if env.Msg != meiliadmin.MessageMeiliUnreachable {
			t.Fatalf("msg = %q, want unified %q", env.Msg, meiliadmin.MessageMeiliUnreachable)
		}
		if strings.Contains(w.Body.String(), "10.99.99.99") {
			t.Fatalf("host leaked: %s", w.Body.String())
		}
	})

	t.Run("unauthenticated_401", func(t *testing.T) {
		api := NewApi(&fakeSvc{}, fixedActor{err: errors.New("expired")})
		r := newRouter(api)
		assertError(t, do(t, r, http.MethodPost, "/admin/meili/reindex"), http.StatusUnauthorized, "unauthorized")
	})

	t.Run("no_permission_403", func(t *testing.T) {
		api := NewApi(&fakeSvc{}, fixedActor{set: readSet()})
		r := newRouter(api)
		assertError(t, do(t, r, http.MethodPost, "/admin/meili/reindex"), http.StatusForbidden, "forbidden")
	})
}

func testV21666Selfcheck(t *testing.T) {
	t.Run("success_shape", func(t *testing.T) {
		svc := &fakeSvc{selfcheckRes: meiliadmin.SelfcheckResult{
			Cfg:             meiliadmin.SelfcheckCfg{Enabled: true, Scheme: "http", Host: "meili", Port: 7700, IndexUID: "content_zh-hans", Timeout: 30, SSLVerify: false, APIKeySource: "config"},
			Health:          meiliadmin.Health{OK: true},
			SettingsCheck:   &meiliadmin.SettingsCheck{OK: true},
			IndexStats:      meiliadmin.IndexStats{OK: true, NumberOfDocuments: 7, IsIndexing: false},
			ChineseVariants: meiliadmin.ChineseVariants{SampleS2T: "軟件", SampleT2S: "软件"},
			SampleQuery:     "软件",
			SampleSearch:    meiliadmin.SearchCheck{OK: true, EstimatedTotalHits: 1, Hits: []meiliadmin.SearchHit{{Mid: 1, Rid: 2, Name: "x"}}},
			FilteredSearch:  meiliadmin.SearchCheck{OK: true, Filter: "mid = 1 AND status = 1"},
		}}
		api := NewApi(svc, fixedActor{set: readSet()})
		r := newRouter(api)

		w := do(t, r, http.MethodGet, "/admin/meili/selfcheck?wd="+strings.Repeat("好", 150))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var d selfcheckDTO
		decodeData(t, decodeEnv(t, w), &d)
		if d.Cfg.IndexUID != "content_zh-hans" || d.Cfg.Port != 7700 {
			t.Fatalf("cfg = %+v", d.Cfg)
		}
		if !d.Health.OK || d.Health.Message != nil {
			t.Fatalf("health = %+v", d.Health)
		}
		if d.IndexStats.NumberOfDocuments != 7 || !d.IndexStats.OK {
			t.Fatalf("index_stats = %+v", d.IndexStats)
		}
		if d.ChineseVariants.SampleS2T != "軟件" || d.ChineseVariants.SampleT2S != "软件" {
			t.Fatalf("chinese_variants = %+v", d.ChineseVariants)
		}
		if d.FilteredSearch.Filter != "mid = 1 AND status = 1" {
			t.Fatalf("filtered_search.filter = %q", d.FilteredSearch.Filter)
		}
		// wd must be truncated to 100 runes before reaching the service.
		if svc.selfcheckWd != strings.Repeat("好", 100) {
			t.Fatalf("selfcheck wd = %d runes, want 100", len([]rune(svc.selfcheckWd)))
		}
		if d.SampleSearch.Hits[0].Mid != 1 {
			t.Fatalf("sample_search hits = %+v", d.SampleSearch.Hits)
		}
	})

	t.Run("unauthenticated_401", func(t *testing.T) {
		api := NewApi(&fakeSvc{}, fixedActor{err: errors.New("expired")})
		r := newRouter(api)
		assertError(t, do(t, r, http.MethodGet, "/admin/meili/selfcheck"), http.StatusUnauthorized, "unauthorized")
	})

	t.Run("no_permission_403", func(t *testing.T) {
		api := NewApi(&fakeSvc{}, fixedActor{set: manageSet()})
		r := newRouter(api)
		assertError(t, do(t, r, http.MethodGet, "/admin/meili/selfcheck"), http.StatusForbidden, "forbidden")
	})
}

func testV21700Setup(t *testing.T) {
	t.Run("success_steps_object", func(t *testing.T) {
		svc := &fakeSvc{setupRes: meiliadmin.SetupResult{
			OK:      true,
			Message: "ok",
			Steps: []meiliadmin.SetupStep{
				{Name: "ensure_index", OK: true, Created: true},
				{Name: "update_settings", OK: true, TaskUID: 7},
				{Name: "wait_task", OK: true, Status: "succeeded"},
				{Name: "get_settings", OK: true},
				{Name: "verify_settings", OK: true, MissingFilterable: []string{}, MissingSearchable: []string{}},
				{Name: "filter_search_test", OK: true, Filter: "mid = 1 AND status = 1"},
			},
		}}
		api := NewApi(svc, fixedActor{set: manageSet()})
		r := newRouter(api)

		w := do(t, r, http.MethodPost, "/admin/meili/setup")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var d setupDTO
		decodeData(t, decodeEnv(t, w), &d)
		if !d.OK || d.Message != "ok" {
			t.Fatalf("ok/message = %v/%q", d.OK, d.Message)
		}
		steps, ok := d.Steps.(map[string]any)
		if !ok {
			t.Fatalf("steps = %T, want object keyed by step name", d.Steps)
		}
		if _, ok := steps["ensure_index"]; !ok {
			t.Fatalf("steps missing ensure_index: %v", steps)
		}
		if _, ok := steps["filter_search_test"]; !ok {
			t.Fatalf("steps missing filter_search_test: %v", steps)
		}
	})

	t.Run("disabled_steps_empty_array", func(t *testing.T) {
		api := NewApi(&fakeSvc{setupRes: meiliadmin.SetupResult{OK: false, Message: "disabled"}}, fixedActor{set: manageSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodPost, "/admin/meili/setup")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		var d setupDTO
		decodeData(t, decodeEnv(t, w), &d)
		arr, ok := d.Steps.([]any)
		if !ok || len(arr) != 0 {
			t.Fatalf("steps = %v (%T), want empty array", d.Steps, d.Steps)
		}
	})

	t.Run("unauthenticated_401", func(t *testing.T) {
		api := NewApi(&fakeSvc{}, fixedActor{err: errors.New("expired")})
		r := newRouter(api)
		assertError(t, do(t, r, http.MethodPost, "/admin/meili/setup"), http.StatusUnauthorized, "unauthorized")
	})

	t.Run("no_permission_403", func(t *testing.T) {
		api := NewApi(&fakeSvc{}, fixedActor{set: readSet()})
		r := newRouter(api)
		assertError(t, do(t, r, http.MethodPost, "/admin/meili/setup"), http.StatusForbidden, "forbidden")
	})
}

func testV21730Clear(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		api := NewApi(&fakeSvc{clearRes: meiliadmin.ClearResult{IndexUID: "content_zh-hans", Cleared: true}}, fixedActor{set: manageSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodPost, "/admin/meili/clear")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var d clearDTO
		decodeData(t, decodeEnv(t, w), &d)
		if d.IndexUID != "content_zh-hans" || !d.Cleared {
			t.Fatalf("clear = %+v", d)
		}
	})

	t.Run("lock_contention_409", func(t *testing.T) {
		api := NewApi(&fakeSvc{clearErr: meiliadmin.ErrMeiliOperationInProgress}, fixedActor{set: manageSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodPost, "/admin/meili/clear")
		assertError(t, w, http.StatusConflict, "meili_operation_in_progress")
	})

	t.Run("unreachable_503_no_host_leak", func(t *testing.T) {
		leaky := &meiliadmin.Error{Code: meiliadmin.CodeMeiliUnreachable, Message: "dial tcp meili-internal:7700: no route to host"}
		api := NewApi(&fakeSvc{clearErr: leaky}, fixedActor{set: manageSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodPost, "/admin/meili/clear")
		assertError(t, w, http.StatusServiceUnavailable, "meili_unreachable")
		if strings.Contains(w.Body.String(), "meili-internal") {
			t.Fatalf("host leaked: %s", w.Body.String())
		}
	})

	t.Run("unauthenticated_401", func(t *testing.T) {
		api := NewApi(&fakeSvc{}, fixedActor{err: errors.New("expired")})
		r := newRouter(api)
		assertError(t, do(t, r, http.MethodPost, "/admin/meili/clear"), http.StatusUnauthorized, "unauthorized")
	})

	t.Run("no_permission_403", func(t *testing.T) {
		api := NewApi(&fakeSvc{}, fixedActor{set: readSet()})
		r := newRouter(api)
		assertError(t, do(t, r, http.MethodPost, "/admin/meili/clear"), http.StatusForbidden, "forbidden")
	})
}

func testV21766OrphanGet(t *testing.T) {
	t.Run("success_items", func(t *testing.T) {
		api := NewApi(&fakeSvc{orphanListRes: []meiliadmin.Index{
			{UID: "content_en", PrimaryKey: "id", CreatedAt: "", UpdatedAt: ""},
			{UID: "content_ja", PrimaryKey: "", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: ""},
		}}, fixedActor{set: readSet()})
		r := newRouter(api)

		w := do(t, r, http.MethodGet, "/admin/meili/orphan-indexes")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var d struct {
			Items []orphanIndexDTO `json:"items"`
		}
		decodeData(t, decodeEnv(t, w), &d)
		if len(d.Items) != 2 || d.Items[0].UID != "content_en" {
			t.Fatalf("items = %+v", d.Items)
		}
		if d.Items[0].PrimaryKey == nil || *d.Items[0].PrimaryKey != "id" {
			t.Fatalf("primary_key = %v, want 'id'", d.Items[0].PrimaryKey)
		}
		if d.Items[0].CreatedAt != nil {
			t.Fatalf("created_at = %v, want null", d.Items[0].CreatedAt)
		}
		if d.Items[1].CreatedAt == nil {
			t.Fatal("created_at = null, want set")
		}
	})

	t.Run("unreachable_503_no_host_leak", func(t *testing.T) {
		leaky := &meiliadmin.Error{Code: meiliadmin.CodeMeiliUnreachable, Message: "dial tcp meili:7700: connection refused"}
		api := NewApi(&fakeSvc{orphanListErr: leaky}, fixedActor{set: readSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodGet, "/admin/meili/orphan-indexes")
		assertError(t, w, http.StatusServiceUnavailable, "meili_unreachable")
		if strings.Contains(w.Body.String(), "meili:7700") {
			t.Fatalf("host leaked: %s", w.Body.String())
		}
	})

	t.Run("unauthenticated_401", func(t *testing.T) {
		api := NewApi(&fakeSvc{}, fixedActor{err: errors.New("expired")})
		r := newRouter(api)
		assertError(t, do(t, r, http.MethodGet, "/admin/meili/orphan-indexes"), http.StatusUnauthorized, "unauthorized")
	})

	t.Run("no_permission_403", func(t *testing.T) {
		api := NewApi(&fakeSvc{}, fixedActor{set: manageSet()})
		r := newRouter(api)
		assertError(t, do(t, r, http.MethodGet, "/admin/meili/orphan-indexes"), http.StatusForbidden, "forbidden")
	})
}

func testV21805OrphanDelete(t *testing.T) {
	t.Run("success_deleted_and_skipped", func(t *testing.T) {
		svc := &fakeSvc{orphanDeleteRes: meiliadmin.DeleteOrphansResult{
			Deleted: []string{"content_en"},
			Skipped: []meiliadmin.SkippedOrphan{{UID: "content_zh-hans", Reason: "current_index"}},
		}}
		api := NewApi(svc, fixedActor{set: manageSet()})
		r := newRouter(api)

		w := doJSON(t, r, http.MethodDelete, "/admin/meili/orphan-indexes", `{"uids":["content_en","content_zh-hans"]}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var d orphanDeleteDTO
		decodeData(t, decodeEnv(t, w), &d)
		if len(d.Deleted) != 1 || d.Deleted[0] != "content_en" {
			t.Fatalf("deleted = %v", d.Deleted)
		}
		if len(d.Skipped) != 1 || d.Skipped[0].Reason != "current_index" {
			t.Fatalf("skipped = %+v", d.Skipped)
		}
		if len(svc.orphanDeleteUids) != 2 || svc.orphanDeleteUids[1] != "content_zh-hans" {
			t.Fatalf("uids passed = %v", svc.orphanDeleteUids)
		}
	})

	t.Run("uids_invalid_422", func(t *testing.T) {
		api := NewApi(&fakeSvc{}, fixedActor{set: manageSet()})
		r := newRouter(api)
		body101 := `{"uids":[` + strings.TrimSuffix(strings.Repeat(`"c",`, 101), ",") + `]}`
		for _, body := range []string{
			`{}`,
			`{"uids":[]}`,
			`{"uids":"content_en"}`,
			`{"uids":{"0":"content_en"}}`,
			`{"uids":["UPPER"]}`,
			`{"uids":["content_en",""]}`,
			`{"uids":[""]}`,
			body101,
		} {
			w := doJSON(t, r, http.MethodDelete, "/admin/meili/orphan-indexes", body)
			assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
		}
	})

	t.Run("unreachable_503_no_host_leak", func(t *testing.T) {
		leaky := &meiliadmin.Error{Code: meiliadmin.CodeMeiliUnreachable, Message: "dial tcp meili:7700: connection refused"}
		api := NewApi(&fakeSvc{orphanDeleteErr: leaky}, fixedActor{set: manageSet()})
		r := newRouter(api)
		w := doJSON(t, r, http.MethodDelete, "/admin/meili/orphan-indexes", `{"uids":["content_en"]}`)
		assertError(t, w, http.StatusServiceUnavailable, "meili_unreachable")
		if strings.Contains(w.Body.String(), "meili:7700") {
			t.Fatalf("host leaked: %s", w.Body.String())
		}
	})

	t.Run("unauthenticated_401", func(t *testing.T) {
		api := NewApi(&fakeSvc{}, fixedActor{err: errors.New("expired")})
		r := newRouter(api)
		assertError(t, doJSON(t, r, http.MethodDelete, "/admin/meili/orphan-indexes", `{"uids":["content_en"]}`), http.StatusUnauthorized, "unauthorized")
	})

	t.Run("no_permission_403", func(t *testing.T) {
		api := NewApi(&fakeSvc{}, fixedActor{set: readSet()})
		r := newRouter(api)
		assertError(t, doJSON(t, r, http.MethodDelete, "/admin/meili/orphan-indexes", `{"uids":["content_en"]}`), http.StatusForbidden, "forbidden")
	})
}

// ——— 权限分离 / 空依赖 ———

// TestMeiliPermissionSeparation pins the two coarse permission points:
// meili.read authorizes status/selfcheck/orphan-list and nothing else;
// meili.manage authorizes reindex/setup/clear/orphan-delete and nothing else;
// the wildcard super-admin authorizes all seven.
func TestMeiliPermissionSeparation(t *testing.T) {
	svc := &fakeSvc{
		statusRes:       meiliadmin.StatusResult{Enabled: true, IndexUID: "content_zh-hans", Health: meiliadmin.Health{OK: true}},
		selfcheckRes:    meiliadmin.SelfcheckResult{},
		setupRes:        meiliadmin.SetupResult{OK: true, Message: "ok"},
		reindexRes:      meiliadmin.ReindexResult{IndexUID: "content_zh-hans"},
		clearRes:        meiliadmin.ClearResult{IndexUID: "content_zh-hans", Cleared: true},
		orphanListRes:   []meiliadmin.Index{},
		orphanDeleteRes: meiliadmin.DeleteOrphansResult{},
	}
	cases := []struct {
		name string
		meth string
		path string
		body string
		set  *permissions.Set
		want int
	}{
		{"read_allows_status", http.MethodGet, "/admin/meili/status", "", readSet(), http.StatusOK},
		{"read_allows_selfcheck", http.MethodGet, "/admin/meili/selfcheck", "", readSet(), http.StatusOK},
		{"read_allows_orphan_list", http.MethodGet, "/admin/meili/orphan-indexes", "", readSet(), http.StatusOK},
		{"read_denies_reindex", http.MethodPost, "/admin/meili/reindex", "", readSet(), http.StatusForbidden},
		{"read_denies_clear", http.MethodPost, "/admin/meili/clear", "", readSet(), http.StatusForbidden},
		{"manage_allows_reindex", http.MethodPost, "/admin/meili/reindex", "", manageSet(), http.StatusOK},
		{"manage_allows_setup", http.MethodPost, "/admin/meili/setup", "", manageSet(), http.StatusOK},
		{"manage_allows_clear", http.MethodPost, "/admin/meili/clear", "", manageSet(), http.StatusOK},
		{"manage_allows_orphan_delete", http.MethodDelete, "/admin/meili/orphan-indexes", `{"uids":["content_en"]}`, manageSet(), http.StatusOK},
		{"manage_denies_status", http.MethodGet, "/admin/meili/status", "", manageSet(), http.StatusForbidden},
		{"manage_denies_orphan_list", http.MethodGet, "/admin/meili/orphan-indexes", "", manageSet(), http.StatusForbidden},
		{"empty_denies_all", http.MethodGet, "/admin/meili/status", "", permissions.NewSet(), http.StatusForbidden},
		{"wildcard_allows_all", http.MethodGet, "/admin/meili/status", "", permissions.NewSet(permissions.Wildcard), http.StatusOK},
		{"wildcard_allows_write", http.MethodPost, "/admin/meili/reindex", "", permissions.NewSet(permissions.Wildcard), http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := NewApi(svc, fixedActor{set: tc.set})
			r := newRouter(api)
			w := doJSON(t, r, tc.meth, tc.path, tc.body)
			if w.Code != tc.want {
				t.Fatalf("%s %s status = %d, want %d (body %s)", tc.meth, tc.path, w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// TestMeiliNilActorDenies proves a nil actor resolver denies by default (403)
// without touching the service.
func TestMeiliNilActorDenies(t *testing.T) {
	api := NewApi(&fakeSvc{}, nil)
	r := newRouter(api)
	for _, req := range [][2]string{
		{http.MethodGet, "/admin/meili/status"},
		{http.MethodPost, "/admin/meili/reindex"},
		{http.MethodGet, "/admin/meili/selfcheck"},
		{http.MethodPost, "/admin/meili/setup"},
		{http.MethodPost, "/admin/meili/clear"},
		{http.MethodGet, "/admin/meili/orphan-indexes"},
		{http.MethodDelete, "/admin/meili/orphan-indexes"},
	} {
		w := do(t, r, req[0], req[1])
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s status = %d, want 403", req[0], req[1], w.Code)
		}
	}
}

// TestMeiliNilServiceFailsClosed proves a mis-wired adapter (nil service) fails
// closed with 500 rather than a silent success.
func TestMeiliNilServiceFailsClosed(t *testing.T) {
	api := NewApi(nil, fixedActor{set: readManageSet()})
	r := newRouter(api)
	for _, req := range [][2]string{
		{http.MethodGet, "/admin/meili/status"},
		{http.MethodPost, "/admin/meili/reindex"},
		{http.MethodGet, "/admin/meili/selfcheck"},
		{http.MethodPost, "/admin/meili/setup"},
		{http.MethodPost, "/admin/meili/clear"},
		{http.MethodGet, "/admin/meili/orphan-indexes"},
	} {
		w := do(t, r, req[0], req[1])
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("%s %s status = %d, want 500", req[0], req[1], w.Code)
		}
	}
	// orphan DELETE needs a valid body to reach the nil-service check.
	w := doJSON(t, r, http.MethodDelete, "/admin/meili/orphan-indexes", `{"uids":["content_en"]}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("DELETE orphan status = %d, want 500", w.Code)
	}
}
