package aisuggestion

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/suggestion"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/suggestiongen"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// staticActor is a synthetic ActorResolver returning a fixed permission set and
// optional error, mirroring the test stand-ins of the sibling cmsadmin
// adapters.
type staticActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (s staticActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return s.id, s.set, s.err
}

var errResolve = errors.New("aisuggestion: resolve failed")

func wildcard() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }

func setOf(actions ...permissions.Action) *permissions.Set {
	return permissions.NewSet(actions...)
}

// enabledConfig is an enabled ai_content scope (batch 20, revoke window 60m).
func enabledConfig() suggestion.Config {
	return suggestion.Config{Enabled: true, BatchSize: 20, RevokeWindowMinutes: 60}
}

// newTestApi builds the adapter over fresh in-memory stores (suggestion +
// suggestiongen) with the given actor. It returns the api, both stores (for
// seeding) and a ready router.
func newTestApi(actor ActorResolver) (*Api, *suggestion.MemoryStore, *suggestiongen.MemoryStore, *gin.Engine) {
	return newTestApiWithConfig(actor, enabledConfig())
}

func newTestApiWithConfig(actor ActorResolver, cfg suggestion.Config) (*Api, *suggestion.MemoryStore, *suggestiongen.MemoryStore, *gin.Engine) {
	sStore := suggestion.NewMemoryStore()
	sSvc := suggestion.New(sStore, func() suggestion.Config { return cfg }, nil, nil)
	gStore := suggestiongen.NewMemoryStore()
	gSvc := suggestiongen.New(sSvc, gStore, func() suggestion.Config { return cfg }, nil)
	api := NewApi(sSvc, gSvc, actor)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAiSuggestionRouter(r.Group("/admin"), api)
	return api, sStore, gStore, r
}

type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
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
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	return w, env
}

func errorCode(t *testing.T, env envelope) string {
	t.Helper()
	var d struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(env.Data, &d); err != nil {
		t.Fatalf("decode error envelope %q: %v", env.Data, err)
	}
	return d.Error
}

func assertStatus(t *testing.T, w *httptest.ResponseRecorder, env envelope, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d (body %s)", w.Code, status, w.Body.String())
	}
	if env.Code != 7 || errorCode(t, env) != code {
		t.Fatalf("envelope = %+v, want code 7 / error %s", env, code)
	}
}

func assertForbidden(t *testing.T, w *httptest.ResponseRecorder, env envelope) {
	t.Helper()
	assertStatus(t, w, env, http.StatusForbidden, "forbidden")
}

func assertUnauthorized(t *testing.T, w *httptest.ResponseRecorder, env envelope) {
	t.Helper()
	assertStatus(t, w, env, http.StatusUnauthorized, "unauthorized")
}

func assertValidationFailed(t *testing.T, w *httptest.ResponseRecorder, env envelope) {
	t.Helper()
	assertStatus(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
}

func assertNotFound(t *testing.T, w *httptest.ResponseRecorder, env envelope) {
	t.Helper()
	assertStatus(t, w, env, http.StatusNotFound, "not_found")
}

func ptr(s string) *string { return &s }

func int64Ptr(n int64) *int64 { return &n }

// seedPending seeds content + a ready pending suggestion row and returns the
// assigned id and the row's confirm_token (computed from the store snapshot).
func seedPending(store *suggestion.MemoryStore, id, mid, rid int64, typ, original, suggestedValue string) string {
	store.SeedContent(mid, rid, map[string]string{fieldKey(typ): original})
	store.SeedSuggestion(suggestion.Suggestion{
		ID:             id,
		Mid:            mid,
		RID:            rid,
		Type:           typ,
		Status:         suggestion.StatusPending,
		OriginalValue:  original,
		SuggestedValue: ptr(suggestedValue),
		CreatedAt:      "2026-01-02 03:04:05",
		UpdatedAt:      "2026-01-02 03:04:05",
	})
	return suggestion.ConfirmToken(*store.Snapshot(id))
}

// fieldKey maps an ai_suggestion type to its content field key for seeding.
func fieldKey(typ string) string {
	switch typ {
	case suggestion.TypeSummary:
		return "blurb"
	case suggestion.TypeSeoTitle:
		return "seo_title"
	case suggestion.TypeSeoDescription:
		return "seo_des"
	case suggestion.TypeTitle:
		return "name"
	case suggestion.TypeBody:
		return "content"
	case suggestion.TypeTypeID:
		return "type_id"
	default:
		return "tag"
	}
}

// TestD14 is the D14 domain entry for the 后台 AI 建议 HTTP slice. It
// aggregates the eight acceptance slices the task pins (V44657/V44738/V44963/
// V45042/V45101/V45169/V45220/V45266), each with its positive case and its
// identity / permission / validation / not-found counter-examples.
func TestD14(t *testing.T) {
	t.Run("V44657", testV44657Store)
	t.Run("V44738", testV44738Index)
	t.Run("V44963", testV44963Generate)
	t.Run("V45042", testV45042Regenerate)
	t.Run("V45101", testV45101BatchAccept)
	t.Run("V45169", testV45169Accept)
	t.Run("V45220", testV45220Reject)
	t.Run("V45266", testV45266Revoke)
}

func testV44657Store(t *testing.T) {
	t.Run("success_enqueue", func(t *testing.T) {
		_, sStore, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		sStore.SeedContent(1, 100, map[string]string{"blurb": "old"})

		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions", `{"mid":1,"type":"summary","rids":[100,100]}`)
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
		}
		var data enqueueView
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode: %v", err)
		}
		// rids are deduped to [100]; one pending row registered.
		if len(data.Enqueued) != 1 || data.Enqueued[0] != 1 {
			t.Fatalf("enqueued = %v, want [1]", data.Enqueued)
		}
		if len(data.Skipped) != 0 {
			t.Fatalf("skipped = %v, want empty", data.Skipped)
		}
		if snap := sStore.Snapshot(1); snap == nil || snap.Status != suggestion.StatusPending || snap.OriginalValue != "old" {
			t.Fatalf("row = %+v, want pending with original_value=old", snap)
		}
	})

	t.Run("content_disabled_403", func(t *testing.T) {
		_, _, _, r := newTestApiWithConfig(staticActor{id: 1, set: wildcard()}, suggestion.Config{Enabled: false, BatchSize: 20, RevokeWindowMinutes: 60})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions", `{"mid":1,"type":"summary","rids":[100]}`)
		assertStatus(t, w, env, http.StatusForbidden, "ai_content_disabled")
	})

	t.Run("unknown_mid_422", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions", `{"mid":3,"type":"summary","rids":[100]}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("unknown_type_422", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions", `{"mid":1,"type":"bogus","rids":[100]}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("empty_rids_422", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions", `{"mid":1,"type":"summary","rids":[]}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("missing_field_422", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions", `{"mid":1,"type":"summary"}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("forbidden_without_ai_suggestion_create_403", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: setOf(actionIndex)})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions", `{"mid":1,"type":"summary","rids":[100]}`)
		assertForbidden(t, w, env)
	})

	t.Run("unauthorized_401", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, err: errResolve})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions", `{"mid":1,"type":"summary","rids":[100]}`)
		assertUnauthorized(t, w, env)
	})

	t.Run("default_deny_without_actor", func(t *testing.T) {
		_, _, _, r := newTestApi(nil)
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions", `{"mid":1,"type":"summary","rids":[100]}`)
		assertForbidden(t, w, env)
	})
}

func testV44738Index(t *testing.T) {
	_, sStore, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
	seedPending(sStore, 1, 1, 100, suggestion.TypeSummary, "old", "new")

	t.Run("success_structure", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/ai/suggestions", "")
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
		}
		var data struct {
			Items      []suggestionView `json:"items"`
			Pagination paginationView   `json:"pagination"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(data.Items) != 1 {
			t.Fatalf("items = %d, want 1", len(data.Items))
		}
		it := data.Items[0]
		if it.ID != 1 || it.Status != "pending" || it.Type != "summary" || it.OriginalValue != "old" {
			t.Fatalf("item = %+v", it)
		}
		if it.SuggestedValue == nil || *it.SuggestedValue != "new" {
			t.Fatalf("suggested_value = %v, want new", it.SuggestedValue)
		}
		if len(it.ConfirmToken) != 64 {
			t.Fatalf("confirm_token length = %d, want 64", len(it.ConfirmToken))
		}
		if data.Pagination.Page != 1 || data.Pagination.PerPage != 20 || data.Pagination.Total != 1 || data.Pagination.TotalPages != 1 {
			t.Fatalf("pagination = %+v", data.Pagination)
		}
	})

	t.Run("status_filter_default_pending", func(t *testing.T) {
		sStore.SeedSuggestion(suggestion.Suggestion{
			ID: 2, Mid: 1, RID: 101, Type: suggestion.TypeSummary,
			Status: suggestion.StatusRejected, OriginalValue: "x", CreatedAt: "2026-01-02 03:04:05", UpdatedAt: "2026-01-02 03:04:05",
		})
		_, env := do(t, r, http.MethodGet, "/admin/ai/suggestions", "")
		var data struct {
			Pagination paginationView `json:"pagination"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode: %v", err)
		}
		// Default status=pending excludes the rejected row.
		if data.Pagination.Total != 1 {
			t.Fatalf("total = %d, want 1 (pending only)", data.Pagination.Total)
		}

		_, env = do(t, r, http.MethodGet, "/admin/ai/suggestions?status=all", "")
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if data.Pagination.Total != 2 {
			t.Fatalf("status=all total = %d, want 2", data.Pagination.Total)
		}
	})

	t.Run("unknown_query_key_422", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/ai/suggestions?foo=1", "")
		assertValidationFailed(t, w, env)
	})

	t.Run("bad_status_422", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/ai/suggestions?status=bogus", "")
		assertValidationFailed(t, w, env)
	})

	t.Run("bad_type_422", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/ai/suggestions?type=bogus", "")
		assertValidationFailed(t, w, env)
	})

	t.Run("bad_page_422", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/ai/suggestions?page=0", "")
		assertValidationFailed(t, w, env)
	})

	t.Run("bad_per_page_422", func(t *testing.T) {
		w, env := do(t, r, http.MethodGet, "/admin/ai/suggestions?per_page=101", "")
		assertValidationFailed(t, w, env)
	})

	t.Run("forbidden_without_ai_suggestion_read_403", func(t *testing.T) {
		_, _, _, r2 := newTestApi(staticActor{id: 1, set: setOf(actionStore)})
		w, env := do(t, r2, http.MethodGet, "/admin/ai/suggestions", "")
		assertForbidden(t, w, env)
	})
}

func testV44963Generate(t *testing.T) {
	t.Run("success_explicit_rids", func(t *testing.T) {
		_, sStore, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		sStore.SeedContent(1, 100, map[string]string{"blurb": "old"})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/generate", `{"mid":1,"types":["summary"],"rids":[100]}`)
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
		}
		var data generateView
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(data.Enqueued) != 1 {
			t.Fatalf("enqueued = %v, want 1 item", data.Enqueued)
		}
	})

	t.Run("success_auto_pick", func(t *testing.T) {
		_, sStore, gStore, r := newTestApi(staticActor{id: 1, set: wildcard()})
		gStore.SeedContent(1, 300, true)
		sStore.SeedContent(1, 300, map[string]string{"tag": "a,b", "blurb": "x", "type_id": "5"})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/generate", `{"mid":1}`)
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
		}
		var data generateView
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode: %v", err)
		}
		// Default types = [tag, summary, type_id]; rid 300 picked for each.
		if len(data.Enqueued) != 3 {
			t.Fatalf("enqueued = %v, want 3 items (default types)", data.Enqueued)
		}
	})

	t.Run("unknown_mid_422", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/generate", `{"mid":9}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("bad_type_422", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/generate", `{"mid":1,"types":["bogus"]}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("forbidden_without_ai_suggestion_create_403", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: setOf(actionIndex)})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/generate", `{"mid":1,"types":["summary"],"rids":[100]}`)
		assertForbidden(t, w, env)
	})
}

func testV45042Regenerate(t *testing.T) {
	t.Run("success_rebind_failed", func(t *testing.T) {
		_, _, gStore, r := newTestApi(staticActor{id: 1, set: wildcard()})
		gStore.SeedSuggestion(suggestion.Suggestion{
			ID: 1, Mid: 1, RID: 100, Type: suggestion.TypeSummary, Status: suggestion.StatusPending,
			AITaskID: 7, OriginalValue: "old", GenerationError: ptr("upstream_failed"),
			CreatedAt: "2026-01-02 03:04:05", UpdatedAt: "2026-01-02 03:04:05",
		})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/1/regenerate", "")
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
		}
		var v suggestionView
		if err := json.Unmarshal(env.Data, &v); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if v.ID != 1 || v.Status != "pending" || v.GenerationError != nil {
			t.Fatalf("view = %+v, want pending with generation_error cleared", v)
		}
		snap := gStore.Snapshot(1)
		if snap == nil || snap.GenerationError != nil || snap.AITaskID == 7 {
			t.Fatalf("snapshot = %+v, want rebind to new task id and cleared error", snap)
		}
	})

	t.Run("not_failed_422", func(t *testing.T) {
		_, _, gStore, r := newTestApi(staticActor{id: 1, set: wildcard()})
		gStore.SeedSuggestion(suggestion.Suggestion{
			ID: 1, Mid: 1, RID: 100, Type: suggestion.TypeSummary, Status: suggestion.StatusPending,
			AITaskID: 7, OriginalValue: "old",
			CreatedAt: "2026-01-02 03:04:05", UpdatedAt: "2026-01-02 03:04:05",
		})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/1/regenerate", "")
		assertStatus(t, w, env, http.StatusUnprocessableEntity, "ai_suggestion_not_failed")
	})

	t.Run("not_pending_422", func(t *testing.T) {
		_, _, gStore, r := newTestApi(staticActor{id: 1, set: wildcard()})
		gStore.SeedSuggestion(suggestion.Suggestion{
			ID: 1, Mid: 1, RID: 100, Type: suggestion.TypeSummary, Status: suggestion.StatusAccepted,
			GenerationError: ptr("upstream_failed"),
			CreatedAt:       "2026-01-02 03:04:05", UpdatedAt: "2026-01-02 03:04:05",
		})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/1/regenerate", "")
		assertStatus(t, w, env, http.StatusUnprocessableEntity, "ai_suggestion_not_pending")
	})

	t.Run("not_found_404", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/999/regenerate", "")
		assertNotFound(t, w, env)
	})

	t.Run("non_numeric_id_404", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/abc/regenerate", "")
		assertNotFound(t, w, env)
	})

	t.Run("forbidden_without_ai_suggestion_create_403", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: setOf(actionIndex)})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/1/regenerate", "")
		assertForbidden(t, w, env)
	})
}

func testV45101BatchAccept(t *testing.T) {
	t.Run("success_two_rows", func(t *testing.T) {
		_, sStore, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		tok1 := seedPending(sStore, 1, 1, 100, suggestion.TypeSummary, "old1", "new1")
		tok2 := seedPending(sStore, 2, 1, 101, suggestion.TypeSummary, "old2", "new2")

		body := fmt.Sprintf(`{"items":[{"id":1,"confirm_token":"%s"},{"id":2,"confirm_token":"%s"}],"expected_count":2}`, tok1, tok2)
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/batch-accept", body)
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
		}
		var data batchAcceptView
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(data.Accepted) != 2 || len(data.Failed) != 0 {
			t.Fatalf("result = %+v, want accepted [1,2], failed empty", data)
		}
	})

	t.Run("tampered_token_whole_batch_409", func(t *testing.T) {
		_, sStore, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		tok1 := seedPending(sStore, 1, 1, 100, suggestion.TypeSummary, "old1", "new1")
		seedPending(sStore, 2, 1, 101, suggestion.TypeSummary, "old2", "new2")

		body := fmt.Sprintf(`{"items":[{"id":1,"confirm_token":"%s"},{"id":2,"confirm_token":"%s"}],"expected_count":2}`, tok1, strings.Repeat("0", 64))
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/batch-accept", body)
		assertStatus(t, w, env, http.StatusConflict, "ai_suggestion_batch_confirm_stale")

		// Whole batch untouched: no content overwritten, no status flipped.
		if v, ok := sStore.ContentField(1, 100, "blurb"); !ok || v != "old1" {
			t.Fatalf("content 100 blurb = %q/%v, want old1 (untouched)", v, ok)
		}
		if v, ok := sStore.ContentField(1, 101, "blurb"); !ok || v != "old2" {
			t.Fatalf("content 101 blurb = %q/%v, want old2 (untouched)", v, ok)
		}
		if snap := sStore.Snapshot(1); snap == nil || snap.Status != suggestion.StatusPending {
			t.Fatalf("row 1 status = %v, want pending", snap)
		}
		if snap := sStore.Snapshot(2); snap == nil || snap.Status != suggestion.StatusPending {
			t.Fatalf("row 2 status = %v, want pending", snap)
		}
	})

	t.Run("expected_count_mismatch_422", func(t *testing.T) {
		_, sStore, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		tok1 := seedPending(sStore, 1, 1, 100, suggestion.TypeSummary, "old1", "new1")
		body := fmt.Sprintf(`{"items":[{"id":1,"confirm_token":"%s"}],"expected_count":2}`, tok1)
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/batch-accept", body)
		assertValidationFailed(t, w, env)
	})

	t.Run("bad_token_length_422", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/batch-accept", `{"items":[{"id":1,"confirm_token":"short"}],"expected_count":1}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("empty_items_422", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/batch-accept", `{"items":[],"expected_count":1}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("forbidden_without_ai_suggestion_review_403", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: setOf(actionStore)})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/batch-accept", `{"items":[{"id":1,"confirm_token":"`+strings.Repeat("0", 64)+`"}],"expected_count":1}`)
		assertForbidden(t, w, env)
	})
}

func testV45169Accept(t *testing.T) {
	t.Run("success_content_overwritten", func(t *testing.T) {
		_, sStore, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		seedPending(sStore, 1, 1, 100, suggestion.TypeSummary, "old", "new summary")

		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/1/accept", "")
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
		}
		var v suggestionView
		if err := json.Unmarshal(env.Data, &v); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if v.ID != 1 || v.Status != "accepted" {
			t.Fatalf("view = %+v, want accepted", v)
		}
		// 验收：accept 后内容列覆盖。
		if got, ok := sStore.ContentField(1, 100, "blurb"); !ok || got != "new summary" {
			t.Fatalf("blurb = %q/%v, want new summary", got, ok)
		}
		if snap := sStore.Snapshot(1); snap == nil || snap.Status != suggestion.StatusAccepted || snap.ProcessedBy == nil || *snap.ProcessedBy != 1 {
			t.Fatalf("snapshot = %+v, want accepted with processed_by=1", snap)
		}
	})

	t.Run("not_pending_422", func(t *testing.T) {
		_, sStore, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		sStore.SeedContent(1, 100, map[string]string{"blurb": "old"})
		sStore.SeedSuggestion(suggestion.Suggestion{
			ID: 1, Mid: 1, RID: 100, Type: suggestion.TypeSummary, Status: suggestion.StatusRejected,
			OriginalValue: "old", SuggestedValue: ptr("new"),
			CreatedAt: "2026-01-02 03:04:05", UpdatedAt: "2026-01-02 03:04:05",
		})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/1/accept", "")
		assertStatus(t, w, env, http.StatusUnprocessableEntity, "ai_suggestion_not_pending")
	})

	t.Run("not_ready_422", func(t *testing.T) {
		_, sStore, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		sStore.SeedContent(1, 100, map[string]string{"blurb": "old"})
		sStore.SeedSuggestion(suggestion.Suggestion{
			ID: 1, Mid: 1, RID: 100, Type: suggestion.TypeSummary, Status: suggestion.StatusPending,
			OriginalValue: "old", // SuggestedValue nil → not ready
			CreatedAt:     "2026-01-02 03:04:05", UpdatedAt: "2026-01-02 03:04:05",
		})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/1/accept", "")
		assertStatus(t, w, env, http.StatusUnprocessableEntity, "ai_suggestion_not_ready")
	})

	t.Run("not_found_404", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/999/accept", "")
		assertNotFound(t, w, env)
	})

	t.Run("forbidden_without_ai_suggestion_review_403", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: setOf(actionStore)})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/1/accept", "")
		assertForbidden(t, w, env)
	})
}

func testV45220Reject(t *testing.T) {
	t.Run("success_content_untouched", func(t *testing.T) {
		_, sStore, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		seedPending(sStore, 1, 1, 100, suggestion.TypeSummary, "old", "new")

		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/1/reject", "")
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
		}
		var v suggestionView
		if err := json.Unmarshal(env.Data, &v); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if v.ID != 1 || v.Status != "rejected" {
			t.Fatalf("view = %+v, want rejected", v)
		}
		if got, ok := sStore.ContentField(1, 100, "blurb"); !ok || got != "old" {
			t.Fatalf("blurb = %q/%v, want old (untouched)", got, ok)
		}
	})

	t.Run("not_pending_422", func(t *testing.T) {
		_, sStore, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		sStore.SeedSuggestion(suggestion.Suggestion{
			ID: 1, Mid: 1, RID: 100, Type: suggestion.TypeSummary, Status: suggestion.StatusAccepted,
			CreatedAt: "2026-01-02 03:04:05", UpdatedAt: "2026-01-02 03:04:05",
		})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/1/reject", "")
		assertStatus(t, w, env, http.StatusUnprocessableEntity, "ai_suggestion_not_pending")
	})

	t.Run("not_found_404", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/999/reject", "")
		assertNotFound(t, w, env)
	})

	t.Run("forbidden_without_ai_suggestion_review_403", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: setOf(actionStore)})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/1/reject", "")
		assertForbidden(t, w, env)
	})
}

func testV45266Revoke(t *testing.T) {
	t.Run("success_restore_original", func(t *testing.T) {
		_, sStore, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		// Accepted row: content already carries the suggested value (as accept wrote).
		sStore.SeedContent(1, 100, map[string]string{"blurb": "new"})
		processedAt := time.Now().UTC().Format(suggestion.DateTimeLayout)
		sStore.SeedSuggestion(suggestion.Suggestion{
			ID: 1, Mid: 1, RID: 100, Type: suggestion.TypeSummary, Status: suggestion.StatusAccepted,
			OriginalValue: "old", SuggestedValue: ptr("new"), ProcessedBy: int64Ptr(1), ProcessedAt: &processedAt,
			CreatedAt: "2026-01-02 03:04:05", UpdatedAt: "2026-01-02 03:04:05",
		})

		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/1/revoke", "")
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
		}
		var v suggestionView
		if err := json.Unmarshal(env.Data, &v); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if v.ID != 1 || v.Status != "reverted" {
			t.Fatalf("view = %+v, want reverted", v)
		}
		if got, ok := sStore.ContentField(1, 100, "blurb"); !ok || got != "old" {
			t.Fatalf("blurb = %q/%v, want old (restored)", got, ok)
		}
	})

	t.Run("expired_window_422", func(t *testing.T) {
		_, sStore, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		sStore.SeedContent(1, 100, map[string]string{"blurb": "new"})
		processedAt := time.Now().UTC().Add(-61 * time.Minute).Format(suggestion.DateTimeLayout)
		sStore.SeedSuggestion(suggestion.Suggestion{
			ID: 1, Mid: 1, RID: 100, Type: suggestion.TypeSummary, Status: suggestion.StatusAccepted,
			OriginalValue: "old", SuggestedValue: ptr("new"), ProcessedBy: int64Ptr(1), ProcessedAt: &processedAt,
			CreatedAt: "2026-01-02 03:04:05", UpdatedAt: "2026-01-02 03:04:05",
		})

		// 验收：过期 revoke 422。
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/1/revoke", "")
		assertStatus(t, w, env, http.StatusUnprocessableEntity, "ai_suggestion_revoke_window_closed")
	})

	t.Run("value_stale_409", func(t *testing.T) {
		_, sStore, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		// Content diverged from the accepted value → value_stale.
		sStore.SeedContent(1, 100, map[string]string{"blurb": "someone edited"})
		processedAt := time.Now().UTC().Format(suggestion.DateTimeLayout)
		sStore.SeedSuggestion(suggestion.Suggestion{
			ID: 1, Mid: 1, RID: 100, Type: suggestion.TypeSummary, Status: suggestion.StatusAccepted,
			OriginalValue: "old", SuggestedValue: ptr("new"), ProcessedBy: int64Ptr(1), ProcessedAt: &processedAt,
			CreatedAt: "2026-01-02 03:04:05", UpdatedAt: "2026-01-02 03:04:05",
		})

		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/1/revoke", "")
		assertStatus(t, w, env, http.StatusConflict, "ai_suggestion_value_stale")
	})

	t.Run("not_accepted_422", func(t *testing.T) {
		_, sStore, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		sStore.SeedSuggestion(suggestion.Suggestion{
			ID: 1, Mid: 1, RID: 100, Type: suggestion.TypeSummary, Status: suggestion.StatusPending,
			CreatedAt: "2026-01-02 03:04:05", UpdatedAt: "2026-01-02 03:04:05",
		})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/1/revoke", "")
		assertStatus(t, w, env, http.StatusUnprocessableEntity, "ai_suggestion_not_accepted")
	})

	t.Run("not_found_404", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: wildcard()})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/999/revoke", "")
		assertNotFound(t, w, env)
	})

	t.Run("forbidden_without_ai_suggestion_review_403", func(t *testing.T) {
		_, _, _, r := newTestApi(staticActor{id: 1, set: setOf(actionStore)})
		w, env := do(t, r, http.MethodPost, "/admin/ai/suggestions/1/revoke", "")
		assertForbidden(t, w, env)
	})
}
