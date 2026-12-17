package aitask

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/taskboard"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// ——— fixtures ———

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

// allActions is a permission set holding every ai-task/ai-feedback action.
func allActions() *permissions.Set {
	return permissions.NewSet(
		aiTasksListAction, aiTasksShowAction,
		aiTasksDeleteAction, aiTasksDeleteOneAction,
		aiFeedbackListAction,
	)
}

// readActions is the ai_suggestion.read + ai_feedback.read set (no deletes).
func readActions() *permissions.Set {
	return permissions.NewSet(aiTasksListAction, aiTasksShowAction, aiFeedbackListAction)
}

// reviewActions is the ai_suggestion.review set (deletes only).
func reviewActions() *permissions.Set {
	return permissions.NewSet(aiTasksDeleteAction, aiTasksDeleteOneAction)
}

// newWired builds the adapter over a real taskboard.BoardService +
// FeedbackService backed by an in-memory store, with a full-permission actor.
func newWired(t *testing.T) (*AiTaskApi, *taskboard.MemoryStore) {
	t.Helper()
	store := taskboard.NewMemoryStore()
	api := NewAiTaskApi(taskboard.NewBoard(store), taskboard.NewFeedback(store), fixedActor{set: allActions()})
	return api, store
}

func newRouter(api *AiTaskApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAiTaskRouter(r.Group("/admin"), api)
	return r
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

func decodeData(t *testing.T, env envelope, target any) {
	t.Helper()
	if err := json.Unmarshal(env.Data, target); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
}

// ——— 验收入口（TestD14） ———

// TestD14 is the domain acceptance entry owned by this package: the admin AI
// task board (V44802/V44902/V44851/V44932) and the admin AI feedback list
// (V13642) HTTP endpoints over the real taskboard.BoardService + FeedbackService.
func TestD14(t *testing.T) {
	t.Run("V13642", testV13642Feedback)
	t.Run("V44802", testV44802List)
	t.Run("V44851", testV44851BatchDelete)
	t.Run("V44902", testV44902Show)
	t.Run("V44932", testV44932Delete)
}

// ——— V44802: GET /admin/ai/tasks ———

func testV44802List(t *testing.T) {
	t.Run("stats_items_pagination", testListStatsAndItems)
	t.Run("status_filter_does_not_change_stats", testListStatusFilter)
	t.Run("unknown_key_422", func(t *testing.T) { testListBadQuery(t, "foo=1") })
	t.Run("page_zero_422", func(t *testing.T) { testListBadQuery(t, "page=0") })
	t.Run("page_non_integer_422", func(t *testing.T) { testListBadQuery(t, "page=abc") })
	t.Run("page_negative_422", func(t *testing.T) { testListBadQuery(t, "page=-1") })
	t.Run("bad_status_422", func(t *testing.T) { testListBadQuery(t, "status=bogus") })
	t.Run("no_permission_403", func(t *testing.T) { testNoActor403(t, http.MethodGet, "/admin/ai/tasks", "") })
	t.Run("unauthenticated_401", func(t *testing.T) { testUnauthenticated(t, http.MethodGet, "/admin/ai/tasks", "") })
}

func testListStatsAndItems(t *testing.T) {
	api, store := newWired(t)
	r := newRouter(api)
	store.SeedTask(taskboard.Scope, taskboard.TaskRow{ID: 1, Status: taskboard.StatusQueued, Driver: "d", Model: "m"})
	store.SeedTask(taskboard.Scope, taskboard.TaskRow{ID: 2, Status: taskboard.StatusProcessing, Driver: "d", Model: "m"})
	store.SeedTask(taskboard.Scope, taskboard.TaskRow{ID: 3, Status: taskboard.StatusDone, Driver: "d", Model: "m"})
	store.SeedTask(taskboard.Scope, taskboard.TaskRow{ID: 4, Status: taskboard.StatusFailed, Driver: "d", Model: "m"})
	// Out-of-scope row: must not count or appear.
	store.SeedTask("ai", taskboard.TaskRow{ID: 5, Status: taskboard.StatusDone, Driver: "d", Model: "m"})

	w := do(t, r, http.MethodGet, "/admin/ai/tasks", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0", env.Code)
	}
	var data struct {
		Stats struct {
			Total   int `json:"total"`
			Done    int `json:"done"`
			Pending int `json:"pending"`
			Failed  int `json:"failed"`
		} `json:"stats"`
		Items []struct {
			ID     int64  `json:"id"`
			Status string `json:"status"`
			State  string `json:"state"`
		} `json:"items"`
		Pagination struct {
			Page       int `json:"page"`
			PerPage    int `json:"per_page"`
			Total      int `json:"total"`
			TotalPages int `json:"total_pages"`
		} `json:"pagination"`
	}
	decodeData(t, env, &data)
	if data.Stats.Total != 4 || data.Stats.Done != 1 || data.Stats.Pending != 2 || data.Stats.Failed != 1 {
		t.Fatalf("stats = %+v, want {4 1 2 1}", data.Stats)
	}
	if data.Pagination.Total != 4 || data.Pagination.Page != 1 || data.Pagination.PerPage != taskboard.PerPage || data.Pagination.TotalPages != 1 {
		t.Fatalf("pagination = %+v", data.Pagination)
	}
	if len(data.Items) != 4 {
		t.Fatalf("items = %d, want 4", len(data.Items))
	}
	// id DESC: first item is the highest id (4, failed).
	if data.Items[0].ID != 4 || data.Items[0].Status != "failed" || data.Items[0].State != "failed" {
		t.Fatalf("first item = %+v, want id 4 failed", data.Items[0])
	}
	// The list must never expose prompt/context/params material.
	if strings.Contains(string(env.Data), "prompt") || strings.Contains(string(env.Data), "params") {
		t.Fatalf("list leaked raw prompt/params: %s", env.Data)
	}
}

func testListStatusFilter(t *testing.T) {
	api, store := newWired(t)
	r := newRouter(api)
	store.SeedTask(taskboard.Scope, taskboard.TaskRow{ID: 1, Status: taskboard.StatusDone, Driver: "d", Model: "m"})
	store.SeedTask(taskboard.Scope, taskboard.TaskRow{ID: 2, Status: taskboard.StatusFailed, Driver: "d", Model: "m"})
	store.SeedTask(taskboard.Scope, taskboard.TaskRow{ID: 3, Status: taskboard.StatusQueued, Driver: "d", Model: "m"})

	w := do(t, r, http.MethodGet, "/admin/ai/tasks?status=done", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		Stats struct {
			Total int `json:"total"`
		} `json:"stats"`
		Items []struct {
			ID int64 `json:"id"`
		} `json:"items"`
		Pagination struct {
			Total int `json:"total"`
		} `json:"pagination"`
	}
	decodeData(t, env, &data)
	// Stats are NOT affected by the filter (v11 统计不受状态筛选影响).
	if data.Stats.Total != 3 {
		t.Fatalf("stats.total = %d, want 3 (unfiltered)", data.Stats.Total)
	}
	if data.Pagination.Total != 1 || len(data.Items) != 1 || data.Items[0].ID != 1 {
		t.Fatalf("done page total=%d items=%v, want only id 1", data.Pagination.Total, data.Items)
	}
}

func testListBadQuery(t *testing.T, query string) {
	api, _ := newWired(t)
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/ai/tasks?"+query, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 for %q", w.Code, query)
	}
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), "validation_failed") {
		t.Fatalf("data = %s, want validation_failed", env.Data)
	}
}

// ——— V44902: GET /admin/ai/tasks/:id ———

func testV44902Show(t *testing.T) {
	t.Run("show_with_content_ref", testShowContentRef)
	t.Run("show_decoded_output", testShowDecodedOutput)
	t.Run("missing_id_404", func(t *testing.T) { testShowNotFound(t, "/admin/ai/tasks/999") })
	t.Run("out_of_scope_404", testShowOutOfScope)
	t.Run("non_numeric_id_404", func(t *testing.T) { testShowNotFound(t, "/admin/ai/tasks/abc") })
	t.Run("no_permission_403", func(t *testing.T) { testNoActor403(t, http.MethodGet, "/admin/ai/tasks/1", "") })
}

func testShowContentRef(t *testing.T) {
	api, store := newWired(t)
	r := newRouter(api)
	store.SeedContentName(1, 7, "科幻片")
	store.SeedTask(taskboard.Scope, taskboard.TaskRow{
		ID:      2,
		Status:  taskboard.StatusProcessing,
		Driver:  "d",
		Model:   "m",
		Context: sptr(`{"mid":1,"rid":7,"type":"summary"}`),
	})

	w := do(t, r, http.MethodGet, "/admin/ai/tasks/2", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		ID      int64  `json:"id"`
		Status  string `json:"status"`
		Content *struct {
			Mid  int64   `json:"mid"`
			RID  int64   `json:"rid"`
			Name *string `json:"name"`
		} `json:"content"`
		Kind *string `json:"kind"`
	}
	decodeData(t, env, &data)
	if data.ID != 2 || data.Status != "pending" {
		t.Fatalf("row = %+v, want id 2 pending", data)
	}
	if data.Content == nil || data.Content.Mid != 1 || data.Content.RID != 7 || data.Content.Name == nil || *data.Content.Name != "科幻片" {
		t.Fatalf("content = %+v, want mid 1 rid 7 name 科幻片", data.Content)
	}
	if data.Kind == nil || *data.Kind != "summary" {
		t.Fatalf("kind = %v, want summary", data.Kind)
	}
	// output/prompt/params must never leak raw material.
	if strings.Contains(string(env.Data), "prompt") || strings.Contains(string(env.Data), `"params"`) {
		t.Fatalf("show leaked raw prompt/params: %s", env.Data)
	}
}

func testShowDecodedOutput(t *testing.T) {
	api, store := newWired(t)
	r := newRouter(api)
	store.SeedTask(taskboard.Scope, taskboard.TaskRow{
		ID:     1,
		Status: taskboard.StatusDone,
		Driver: "d",
		Model:  "m",
		Output: sptr(`{"title":"gen"}`),
	})

	w := do(t, r, http.MethodGet, "/admin/ai/tasks/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	env := decodeEnv(t, w)
	var data struct {
		Output map[string]any `json:"output"`
	}
	decodeData(t, env, &data)
	if data.Output["title"] != "gen" {
		t.Fatalf("output = %#v, want decoded {title:gen}", data.Output)
	}
}

func testShowOutOfScope(t *testing.T) {
	api, store := newWired(t)
	r := newRouter(api)
	store.SeedTask("ai", taskboard.TaskRow{ID: 1, Status: taskboard.StatusDone, Driver: "d", Model: "m"})

	w := do(t, r, http.MethodGet, "/admin/ai/tasks/1", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (out-of-scope)", w.Code)
	}
	assertErrorCode(t, w, "not_found")
}

func testShowNotFound(t *testing.T, path string) {
	api, _ := newWired(t)
	r := newRouter(api)
	w := do(t, r, http.MethodGet, path, "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for %s", w.Code, path)
	}
	assertErrorCode(t, w, "not_found")
}

// ——— V44851: DELETE /admin/ai/tasks (batch) ———

func testV44851BatchDelete(t *testing.T) {
	t.Run("deletes_owned_and_pending_suggestions", testBatchDeleteOwned)
	t.Run("skips_out_of_scope", testBatchDeleteSkipsOutOfScope)
	t.Run("empty_ids_422", func(t *testing.T) { testBatchDeleteBadBody(t, `{"ids":[]}`) })
	t.Run("missing_ids_422", func(t *testing.T) { testBatchDeleteBadBody(t, `{}`) })
	t.Run("non_list_ids_422", func(t *testing.T) { testBatchDeleteBadBody(t, `{"ids":"1"}`) })
	t.Run("non_positive_ids_422", func(t *testing.T) { testBatchDeleteBadBody(t, `{"ids":[0]}`) })
	t.Run("negative_ids_422", func(t *testing.T) { testBatchDeleteBadBody(t, `{"ids":[-1]}`) })
	t.Run("fractional_ids_422", func(t *testing.T) { testBatchDeleteBadBody(t, `{"ids":[1.5]}`) })
	t.Run("too_many_ids_422", testBatchDeleteTooMany)
	t.Run("no_permission_403", func(t *testing.T) { testNoActor403(t, http.MethodDelete, "/admin/ai/tasks", `{"ids":[1]}`) })
}

func testBatchDeleteOwned(t *testing.T) {
	api, store := newWired(t)
	r := newRouter(api)
	store.SeedTask(taskboard.Scope, taskboard.TaskRow{ID: 1, Status: taskboard.StatusDone, Driver: "d", Model: "m"})
	store.SeedTask(taskboard.Scope, taskboard.TaskRow{ID: 2, Status: taskboard.StatusDone, Driver: "d", Model: "m"})
	store.SeedSuggestion(1, 0) // pending
	store.SeedSuggestion(2, 0) // pending
	store.SeedSuggestion(1, 1) // accepted → kept

	w := do(t, r, http.MethodDelete, "/admin/ai/tasks", `{"ids":[1,2]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		Deleted            int `json:"deleted"`
		SuggestionsDeleted int `json:"suggestions_deleted"`
	}
	decodeData(t, env, &data)
	if data.Deleted != 2 || data.SuggestionsDeleted != 2 {
		t.Fatalf("result = %+v, want deleted=2 suggestions_deleted=2", data)
	}
	if store.TaskExists(1) || store.TaskExists(2) {
		t.Fatal("owned tasks must be deleted")
	}
}

func testBatchDeleteSkipsOutOfScope(t *testing.T) {
	api, store := newWired(t)
	r := newRouter(api)
	store.SeedTask(taskboard.Scope, taskboard.TaskRow{ID: 1, Status: taskboard.StatusDone, Driver: "d", Model: "m"})
	store.SeedTask("ai", taskboard.TaskRow{ID: 2, Status: taskboard.StatusDone, Driver: "d", Model: "m"})

	w := do(t, r, http.MethodDelete, "/admin/ai/tasks", `{"ids":[1,2]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	env := decodeEnv(t, w)
	var data struct {
		Deleted int `json:"deleted"`
	}
	decodeData(t, env, &data)
	if data.Deleted != 1 {
		t.Fatalf("deleted = %d, want 1 (out-of-scope skipped)", data.Deleted)
	}
	if !store.TaskExists(2) {
		t.Fatal("out-of-scope task must be kept")
	}
}

func testBatchDeleteBadBody(t *testing.T, body string) {
	api, _ := newWired(t)
	r := newRouter(api)
	w := do(t, r, http.MethodDelete, "/admin/ai/tasks", body)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 for %s", w.Code, body)
	}
	assertErrorCode(t, w, "validation_failed")
}

func testBatchDeleteTooMany(t *testing.T) {
	api, _ := newWired(t)
	r := newRouter(api)
	big := make([]int, idsMax+1)
	for i := range big {
		big[i] = i + 1
	}
	body, _ := json.Marshal(map[string]any{"ids": big})
	w := do(t, r, http.MethodDelete, "/admin/ai/tasks", string(body))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 for >%d ids", w.Code, idsMax)
	}
}

// ——— V44932: DELETE /admin/ai/tasks/:id ———

func testV44932Delete(t *testing.T) {
	t.Run("deletes_single", testDeleteSingle)
	t.Run("missing_id_404", func(t *testing.T) { testDeleteNotFound(t, "/admin/ai/tasks/999") })
	t.Run("out_of_scope_404", testDeleteOutOfScope)
	t.Run("non_numeric_id_404", func(t *testing.T) { testDeleteNotFound(t, "/admin/ai/tasks/abc") })
	t.Run("read_only_403", testDeleteReadOnlyDenied)
}

func testDeleteSingle(t *testing.T) {
	api, store := newWired(t)
	r := newRouter(api)
	store.SeedTask(taskboard.Scope, taskboard.TaskRow{ID: 1, Status: taskboard.StatusDone, Driver: "d", Model: "m"})
	store.SeedSuggestion(1, 0)

	w := do(t, r, http.MethodDelete, "/admin/ai/tasks/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		Deleted            int `json:"deleted"`
		SuggestionsDeleted int `json:"suggestions_deleted"`
	}
	decodeData(t, env, &data)
	if data.Deleted != 1 || data.SuggestionsDeleted != 1 {
		t.Fatalf("result = %+v, want deleted=1 suggestions_deleted=1", data)
	}
	if store.TaskExists(1) {
		t.Fatal("task 1 must be deleted")
	}
}

func testDeleteOutOfScope(t *testing.T) {
	api, store := newWired(t)
	r := newRouter(api)
	store.SeedTask("ai", taskboard.TaskRow{ID: 1, Status: taskboard.StatusDone, Driver: "d", Model: "m"})

	w := do(t, r, http.MethodDelete, "/admin/ai/tasks/1", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (out-of-scope)", w.Code)
	}
	if !store.TaskExists(1) {
		t.Fatal("out-of-scope task must be kept")
	}
}

func testDeleteNotFound(t *testing.T, path string) {
	api, _ := newWired(t)
	r := newRouter(api)
	w := do(t, r, http.MethodDelete, path, "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for %s", w.Code, path)
	}
	assertErrorCode(t, w, "not_found")
}

// testDeleteReadOnlyDenied proves ai_suggestion.read does NOT authorize delete:
// a read-only role gets 403 before any service call.
func testDeleteReadOnlyDenied(t *testing.T) {
	store := taskboard.NewMemoryStore()
	api := NewAiTaskApi(taskboard.NewBoard(store), taskboard.NewFeedback(store), fixedActor{set: readActions()})
	r := newRouter(api)
	for _, path := range []string{"/admin/ai/tasks/1", "/admin/ai/tasks"} {
		w := do(t, r, http.MethodDelete, path, `{"ids":[1]}`)
		if w.Code != http.StatusForbidden {
			t.Fatalf("DELETE %s status = %d, want 403", path, w.Code)
		}
	}
}

// ——— V13642: GET /admin/ai-feedback ———

func testV13642Feedback(t *testing.T) {
	t.Run("list_defaults_and_order", testFeedbackListDefaults)
	t.Run("filters", testFeedbackFilters)
	t.Run("answer_truncated_and_user_id", testFeedbackAnswer)
	t.Run("unknown_key_422", func(t *testing.T) { testFeedbackBadQuery(t, "foo=1") })
	t.Run("bad_kind_422", func(t *testing.T) { testFeedbackBadQuery(t, "kind=bogus") })
	t.Run("bad_rating_422", func(t *testing.T) { testFeedbackBadQuery(t, "rating=sideways") })
	t.Run("bad_response_id_422", func(t *testing.T) { testFeedbackBadQuery(t, "response_id=not-a-response-id") })
	t.Run("page_zero_422", func(t *testing.T) { testFeedbackBadQuery(t, "page=0") })
	t.Run("per_page_over_422", func(t *testing.T) { testFeedbackBadQuery(t, "per_page=101") })
	t.Run("no_permission_403", func(t *testing.T) { testNoActor403(t, http.MethodGet, "/admin/ai-feedback", "") })
}

func testFeedbackListDefaults(t *testing.T) {
	api, store := newWired(t)
	r := newRouter(api)
	store.SeedFeedback(taskboard.FeedbackRow{ID: 1, ResponseID: "resp_000000000000000000000001", Kind: taskboard.KindFeedback, Rating: "up"})
	store.SeedFeedback(taskboard.FeedbackRow{ID: 2, ResponseID: "resp_000000000000000000000002", Kind: taskboard.KindBugReport})

	w := do(t, r, http.MethodGet, "/admin/ai-feedback", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		Items []struct {
			ID int64 `json:"id"`
		} `json:"items"`
		Pagination struct {
			Page       int `json:"page"`
			PerPage    int `json:"per_page"`
			Total      int `json:"total"`
			TotalPages int `json:"total_pages"`
		} `json:"pagination"`
	}
	decodeData(t, env, &data)
	if data.Pagination.Total != 2 || data.Pagination.Page != 1 || data.Pagination.PerPage != 20 || data.Pagination.TotalPages != 1 {
		t.Fatalf("pagination = %+v, want total 2 / page 1 / per_page 20", data.Pagination)
	}
	if len(data.Items) != 2 || data.Items[0].ID != 2 || data.Items[1].ID != 1 {
		t.Fatalf("items = %v, want id DESC [2 1]", data.Items)
	}
}

func testFeedbackFilters(t *testing.T) {
	api, store := newWired(t)
	r := newRouter(api)
	store.SeedFeedback(taskboard.FeedbackRow{ID: 1, ResponseID: "resp_000000000000000000000001", Kind: taskboard.KindFeedback, Rating: "up"})
	store.SeedFeedback(taskboard.FeedbackRow{ID: 2, ResponseID: "resp_000000000000000000000002", Kind: taskboard.KindFeedback, Rating: "down"})
	store.SeedFeedback(taskboard.FeedbackRow{ID: 3, ResponseID: "resp_000000000000000000000003", Kind: taskboard.KindBugReport, Rating: "down"})

	cases := []struct {
		query string
		want  int
	}{
		{"kind=feedback", 2},
		{"rating=down", 2},
		{"response_id=resp_000000000000000000000003", 1},
	}
	for _, tc := range cases {
		w := do(t, r, http.MethodGet, "/admin/ai-feedback?"+tc.query, "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", tc.query, w.Code)
		}
		env := decodeEnv(t, w)
		var data struct {
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		}
		decodeData(t, env, &data)
		if data.Pagination.Total != tc.want {
			t.Fatalf("%s total = %d, want %d", tc.query, data.Pagination.Total, tc.want)
		}
	}
}

func testFeedbackAnswer(t *testing.T) {
	api, store := newWired(t)
	r := newRouter(api)
	rid := "resp_000000000000000000000001"
	long := strings.Repeat("答", 250)
	store.SeedAnswer(rid, long)
	store.SeedFeedback(taskboard.FeedbackRow{ID: 1, ResponseID: rid, Kind: taskboard.KindFeedback, Rating: "up", UserID: 42})

	w := do(t, r, http.MethodGet, "/admin/ai-feedback", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	env := decodeEnv(t, w)
	var data struct {
		Items []struct {
			UserID int64  `json:"user_id"`
			Answer string `json:"answer"`
		} `json:"items"`
	}
	decodeData(t, env, &data)
	if len(data.Items) != 1 || data.Items[0].UserID != 42 {
		t.Fatalf("items = %+v, want one row with user_id 42", data.Items)
	}
	if got := []rune(data.Items[0].Answer); len(got) != taskboard.AnswerTruncate {
		t.Fatalf("answer runes = %d, want truncated to %d", len(got), taskboard.AnswerTruncate)
	}
}

func testFeedbackBadQuery(t *testing.T, query string) {
	api, _ := newWired(t)
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/ai-feedback?"+query, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 for %q", w.Code, query)
	}
	assertErrorCode(t, w, "validation_failed")
}

// ——— 通用反例 / 错误路径 ———

// testNoActor403 drives an endpoint with a nil actor (default deny) and
// asserts 403 forbidden without touching the service.
func testNoActor403(t *testing.T, method, path, body string) {
	store := taskboard.NewMemoryStore()
	api := NewAiTaskApi(taskboard.NewBoard(store), taskboard.NewFeedback(store), nil)
	r := newRouter(api)
	w := do(t, r, method, path, body)
	if w.Code != http.StatusForbidden {
		t.Fatalf("%s %s status = %d, want 403", method, path, w.Code)
	}
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), "forbidden") {
		t.Fatalf("data = %s, want forbidden", env.Data)
	}
}

// testUnauthenticated proves a failed Resolve maps to 401 unauthorized.
func testUnauthenticated(t *testing.T, method, path, body string) {
	store := taskboard.NewMemoryStore()
	api := NewAiTaskApi(taskboard.NewBoard(store), taskboard.NewFeedback(store), fixedActor{err: errors.New("expired")})
	r := newRouter(api)
	w := do(t, r, method, path, body)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("%s %s status = %d, want 401", method, path, w.Code)
	}
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), "unauthorized") {
		t.Fatalf("data = %s, want unauthorized", env.Data)
	}
}

// ——— 权限点分离 ———

// TestAiTaskPermissionSeparation pins the coarse point separation:
// ai_suggestion.read authorizes list/show but not delete; ai_suggestion.review
// authorizes delete but not list; ai_feedback.read authorizes only feedback.
func TestAiTaskPermissionSeparation(t *testing.T) {
	cases := []struct {
		name   string
		method string
		path   string
		body   string
		set    *permissions.Set
		want   int
	}{
		{"read_allows_list", http.MethodGet, "/admin/ai/tasks", "", readActions(), http.StatusOK},
		{"read_allows_show", http.MethodGet, "/admin/ai/tasks/1", "", readActions(), http.StatusOK},
		{"read_denies_delete", http.MethodDelete, "/admin/ai/tasks", `{"ids":[1]}`, readActions(), http.StatusForbidden},
		{"read_denies_delete_one", http.MethodDelete, "/admin/ai/tasks/1", "", readActions(), http.StatusForbidden},
		{"read_allows_feedback", http.MethodGet, "/admin/ai-feedback", "", readActions(), http.StatusOK},
		{"review_allows_delete", http.MethodDelete, "/admin/ai/tasks", `{"ids":[1]}`, reviewActions(), http.StatusOK},
		{"review_allows_delete_one", http.MethodDelete, "/admin/ai/tasks/1", "", reviewActions(), http.StatusOK},
		{"review_denies_list", http.MethodGet, "/admin/ai/tasks", "", reviewActions(), http.StatusForbidden},
		{"review_denies_feedback", http.MethodGet, "/admin/ai-feedback", "", reviewActions(), http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// A fresh store per case: the delete cases mutate the store, so a
			// shared one would make a later delete of the same id see 404.
			store := taskboard.NewMemoryStore()
			store.SeedTask(taskboard.Scope, taskboard.TaskRow{ID: 1, Status: taskboard.StatusDone, Driver: "d", Model: "m"})
			store.SeedFeedback(taskboard.FeedbackRow{ID: 1, ResponseID: "resp_000000000000000000000001", Kind: taskboard.KindFeedback})
			api := NewAiTaskApi(taskboard.NewBoard(store), taskboard.NewFeedback(store), fixedActor{set: tc.set})
			r := newRouter(api)
			w := do(t, r, tc.method, tc.path, tc.body)
			if w.Code != tc.want {
				t.Fatalf("%s %s status = %d, want %d", tc.method, tc.path, w.Code, tc.want)
			}
		})
	}
}

// ——— 服务错误映射 ———

// spyBoard returns a plain error from every call (for the 500 path).
type spyBoard struct{}

func (spyBoard) List(context.Context, string, int) (taskboard.BoardPage, error) {
	return taskboard.BoardPage{}, errors.New("boom")
}
func (spyBoard) Show(context.Context, int64) (*taskboard.TaskDetail, error) {
	return nil, errors.New("boom")
}
func (spyBoard) Delete(context.Context, []int64) (taskboard.DeleteResult, error) {
	return taskboard.DeleteResult{}, errors.New("boom")
}

type spyFeedback struct{}

func (spyFeedback) AdminList(context.Context, taskboard.FeedbackQuery) (taskboard.FeedbackPage, error) {
	return taskboard.FeedbackPage{}, errors.New("boom")
}

// TestAiTaskServiceErrorMapsInternalError proves a service failure maps to 500
// internal_error without leaking the underlying error text.
func TestAiTaskServiceErrorMapsInternalError(t *testing.T) {
	api := NewAiTaskApi(&spyBoard{}, &spyFeedback{}, fixedActor{set: allActions()})
	r := newRouter(api)

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/admin/ai/tasks", ""},
		{http.MethodGet, "/admin/ai/tasks/1", ""},
		{http.MethodDelete, "/admin/ai/tasks", `{"ids":[1]}`},
		{http.MethodDelete, "/admin/ai/tasks/1", ""},
		{http.MethodGet, "/admin/ai-feedback", ""},
	} {
		w := do(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("%s %s status = %d, want 500", tc.method, tc.path, w.Code)
		}
		env := decodeEnv(t, w)
		if !strings.Contains(string(env.Data), "internal_error") {
			t.Fatalf("data = %s, want internal_error", env.Data)
		}
		if strings.Contains(w.Body.String(), "boom") {
			t.Fatalf("internal detail leaked: %s", w.Body.String())
		}
	}
}

// assertErrorCode asserts the envelope data carries the v11 machine code.
func assertErrorCode(t *testing.T, w *httptest.ResponseRecorder, code string) {
	t.Helper()
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), code) {
		t.Fatalf("data = %s, want %q", env.Data, code)
	}
}

func sptr(s string) *string { return &s }
