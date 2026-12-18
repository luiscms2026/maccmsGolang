package public

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/links"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/publicapi"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/topicrecommend"
	"github.com/gin-gonic/gin"
)

// TestD03 is the domain-03 entry owned by this package: the HTTP adapter for
// the front-site public catalog endpoints (V15287/V16410-V23350, minus the
// V08970 /api/types, V17350 manga chapters and V23255 website visit entries
// that are separate tasks / out of this slice). It runs against the real
// in-memory service slices over the mounted routes, covering the success
// structure plus the negative branches from the acceptance contract:
//
//   - 不可见/不存在 → 404 not_found;
//   - hit 重放 → 每次请求恰好 +1（适配器不重复调用 Hit）;
//   - digg 同向重投 → 不重复计数（幂等，204 无响应体）;
//   - 密码错 → 422 password_incorrect、未设密码 → 422 password_not_required。
//
// The umbrella must actually RUN and PASS; a missing entry would let the
// domain acceptance gate (`go test -run '^TestD03$'`) pass with zero tests.
func TestD03(t *testing.T) {
	t.Run("V15287/links", testLinks)
	t.Run("V16410/list", testList)
	t.Run("V16604/detail", testDetail)
	t.Run("V16758/page", testArticlePage)
	t.Run("V16836/hit", testHit)
	t.Run("V16877/password", testPassword)
	t.Run("V16959/digg", testDigg)
	t.Run("V17008/score", testScore)
	t.Run("other_kinds", testOtherKinds)
	t.Run("V22902/recommend", testRecommend)
	t.Run("identity_and_deps", testIdentityAndDeps)
}

// ——— test time helpers ———

func t0() time.Time      { return time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC) }
func th(h int) time.Time { return t0().Add(time.Duration(h) * time.Hour) }

func ptr(t time.Time) *time.Time { return &t }

// ——— seeds ———

func seedArtRows() []publicapi.Row {
	recycled := ptr(th(1))
	return []publicapi.Row{
		{Kind: publicapi.KindArt, ID: 1, TypeID: 10, Name: "文章A", Status: 1, UpdatedAt: th(0)},
		{Kind: publicapi.KindArt, ID: 2, TypeID: 10, Name: "未审核", Status: 0, UpdatedAt: th(1)},
		{Kind: publicapi.KindArt, ID: 3, TypeID: 10, Name: "已回收", Status: 1, RecycledAt: recycled, UpdatedAt: th(2)},
		{Kind: publicapi.KindArt, ID: 4, TypeID: 10, Name: "带密码", Status: 1, Pwd: "secret",
			Title: "t1$$$t2", Note: "n1$$$n2", Content: "c1$$$c2", UpdatedAt: th(3)},
	}
}

func seedTopics() []topicrecommend.Topic {
	return []topicrecommend.Topic{
		{ID: 1, Name: "专题甲", En: "a", Status: 1, UpdatedAt: th(0)},
		{ID: 2, Name: "专题乙", En: "b", Status: 1, Hits: 9, UpdatedAt: th(5)},
		{ID: 3, Name: "未发布", Status: 0, Hits: 99, UpdatedAt: th(9)},
	}
}

func seedLinks() []links.Link {
	return []links.Link{
		{ID: 1, Type: 0, Name: "友链A", URL: "https://example.com", Sort: 1, Status: 1},
		{ID: 2, Type: 0, Name: "禁用", URL: "https://example.org", Sort: 2, Status: 0},
		{ID: 3, Type: 1, Name: "友链B", URL: "https://example.net", Sort: 3, Status: 1},
	}
}

// ——— router + envelope helpers ———

// newRouter mounts the public endpoints under /api against the real in-memory
// service slices, returning the router plus the catalog MemoryStore so tests
// can assert the counter side effects.
func newRouter(t *testing.T) (*gin.Engine, *publicapi.MemoryStore) {
	t.Helper()
	store := publicapi.NewMemoryStore(seedArtRows()...)
	api := NewApi(Deps{
		Catalog:     publicapi.New(store),
		Recommend:   topicrecommend.New(topicrecommend.NewMemoryStore(seedTopics()...)),
		Links:       links.New(links.NewMemoryStore(seedLinks()...)),
		Lang:        langFromQuery("zh-Hans"),
		DefaultLang: func(*gin.Context) string { return "zh-Hans" },
	})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitPublicRouter(r.Group("/api"), api)
	return r, store
}

// langFromQuery returns a Lang resolver that honours the v11 `lang` query
// parameter (config/lang.php detect_var='lang'), falling back to def when the
// parameter is absent or empty. It exercises the adapter's lang consumption on
// the list and recommend endpoints (the P1 fix: `lang` must be consumed, not
// rejected 422).
func langFromQuery(def string) func(*gin.Context) string {
	return func(c *gin.Context) string {
		if v := c.Query("lang"); v != "" {
			return v
		}
		return def
	}
}

type pubEnvelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

func do(t *testing.T, r *gin.Engine, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

func doJSON(t *testing.T, r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

func doAuthJSON(t *testing.T, r *gin.Engine, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	r.ServeHTTP(w, req)
	return w
}

func decodeEnv(t *testing.T, w *httptest.ResponseRecorder) pubEnvelope {
	t.Helper()
	var env pubEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return env
}

func decodeData(t *testing.T, raw json.RawMessage, target any) {
	t.Helper()
	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatalf("decode data %q: %v", raw, err)
	}
}

func assertError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d (body %s)", w.Code, status, w.Body.String())
	}
	env := decodeEnv(t, w)
	if env.Status != "error" || env.Error != code {
		t.Fatalf("envelope = %+v, want status=error error=%s", env, code)
	}
	if env.TraceID == "" || w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("trace_id missing or header mismatch: %+v", env)
	}
}

func assertOK(t *testing.T, w *httptest.ResponseRecorder) pubEnvelope {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	if env.Status != "ok" {
		t.Fatalf("envelope status = %q, want ok", env.Status)
	}
	if env.TraceID == "" || w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("trace_id missing or header mismatch: %+v", env)
	}
	return env
}

func assertNoContent(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body %s)", w.Code, w.Body.String())
	}
	if w.Body.Len() != 0 {
		t.Fatalf("204 must have no body, got %q", w.Body.String())
	}
	if w.Header().Get("X-Trace-Id") == "" {
		t.Fatalf("204 missing X-Trace-Id header")
	}
}

// ——— list/detail DTO decode shapes ———

type listPage struct {
	Items      []listItemDTO `json:"items"`
	Pagination struct {
		Page       int   `json:"page"`
		PerPage    int   `json:"per_page"`
		Total      int64 `json:"total"`
		TotalPages int   `json:"total_pages"`
	} `json:"pagination"`
}

// ——— subtests ———

func testLinks(t *testing.T) {
	r, _ := newRouter(t)

	t.Run("list_status1_only_sorted", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/links")
		env := assertOK(t, w)
		if w.Header().Get("Content-Language") != "zh-Hans" {
			t.Fatalf("Content-Language = %q, want zh-Hans", w.Header().Get("Content-Language"))
		}
		var body struct {
			Items []linkDTO `json:"items"`
		}
		decodeData(t, env.Data, &body)
		if len(body.Items) != 2 {
			t.Fatalf("items = %d, want 2 (status=0 excluded)", len(body.Items))
		}
		if body.Items[0].ID != 1 || body.Items[1].ID != 3 {
			t.Fatalf("items = %+v, want sorted [1 3]", body.Items)
		}
	})

	t.Run("type_filter", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/links?type=1")
		var body struct {
			Items []linkDTO `json:"items"`
		}
		decodeData(t, assertOK(t, w).Data, &body)
		if len(body.Items) != 1 || body.Items[0].ID != 3 {
			t.Fatalf("items = %+v, want [3]", body.Items)
		}
	})

	t.Run("invalid_type_422", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/links?type=2")
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
	})
}

func testList(t *testing.T) {
	r, _ := newRouter(t)

	t.Run("visible_only_paginated", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/arts")
		env := assertOK(t, w)
		if w.Header().Get("Content-Language") != "zh-Hans" {
			t.Fatalf("Content-Language = %q, want zh-Hans", w.Header().Get("Content-Language"))
		}
		var body listPage
		decodeData(t, env.Data, &body)
		if body.Pagination.Total != 2 {
			t.Fatalf("total = %d, want 2 (status=0 and recycled excluded)", body.Pagination.Total)
		}
		if len(body.Items) != 2 {
			t.Fatalf("items = %d, want 2", len(body.Items))
		}
		// default order updated_at DESC, id DESC -> 4(3h), 1(0h).
		if body.Items[0].ID != 4 || body.Items[1].ID != 1 {
			t.Fatalf("items ids = [%d %d], want [4 1]", body.Items[0].ID, body.Items[1].ID)
		}
		if body.Items[0].UpdatedAt != "2026-12-16 03:00:00" {
			t.Fatalf("updated_at = %q, want v11 datetime format", body.Items[0].UpdatedAt)
		}
	})

	t.Run("type_id_filter", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/arts?type_id=10")
		var body listPage
		decodeData(t, assertOK(t, w).Data, &body)
		if body.Pagination.Total != 2 {
			t.Fatalf("total = %d, want 2", body.Pagination.Total)
		}
	})

	t.Run("invalid_type_id_422", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/arts?type_id=0")
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("non_integer_page_422", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/arts?page=abc")
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("unknown_key_422", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/arts?author=x")
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("lang_query_consumed_not_rejected", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/arts?lang=en")
		env := assertOK(t, w)
		if w.Header().Get("Content-Language") != "en" {
			t.Fatalf("Content-Language = %q, want en", w.Header().Get("Content-Language"))
		}
		var body listPage
		decodeData(t, env.Data, &body)
		if body.Pagination.Total != 2 {
			t.Fatalf("total = %d, want 2 (lang must not disturb the list)", body.Pagination.Total)
		}
	})
}

func testDetail(t *testing.T) {
	r, _ := newRouter(t)

	t.Run("visible_detail", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/arts/1")
		var d detailDTO
		decodeData(t, assertOK(t, w).Data, &d)
		if d.ID != 1 || d.Name != "文章A" {
			t.Fatalf("detail = %+v, want id 1 name 文章A", d)
		}
		if d.PwdSet || d.Restricted {
			t.Fatalf("pwd flags = %v/%v, want false/false", d.PwdSet, d.Restricted)
		}
	})

	t.Run("password_locked_detail", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/arts/4")
		var d detailDTO
		decodeData(t, assertOK(t, w).Data, &d)
		if !d.PwdSet || !d.Restricted {
			t.Fatalf("pwd flags = %v/%v, want true/true", d.PwdSet, d.Restricted)
		}
		if len(d.Pages) != 2 || d.Pages[0].Title != "t1" {
			t.Fatalf("pages = %+v, want [t1 t2]", d.Pages)
		}
	})

	t.Run("invisible_missing_not_found", func(t *testing.T) {
		for _, id := range []string{"2", "3", "999"} {
			w := do(t, r, http.MethodGet, "/api/arts/"+id)
			assertError(t, w, http.StatusNotFound, codeNotFound)
		}
	})

	t.Run("non_numeric_id_404", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/arts/abc")
		assertError(t, w, http.StatusNotFound, codeNotFound)
	})
}

func testArticlePage(t *testing.T) {
	r, _ := newRouter(t)

	t.Run("page_body", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/arts/4/pages/2")
		var p articlePageDTO
		decodeData(t, assertOK(t, w).Data, &p)
		if p.Page != 2 || p.PageCount != 2 || p.Title != "t2" {
			t.Fatalf("page = %+v, want page 2/2 title t2", p)
		}
		// password locked and not unlocked -> note/content blanked, prev=1 next=null.
		if !p.Restricted || p.Content != "" || p.Note != "" {
			t.Fatalf("restricted body = %+v, want restricted with empty note/content", p)
		}
		if p.Prev == nil || *p.Prev != 1 || p.Next != nil {
			t.Fatalf("prev/next = %v/%v, want 1/nil", p.Prev, p.Next)
		}
	})

	t.Run("out_of_range_404", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/arts/4/pages/3")
		assertError(t, w, http.StatusNotFound, codeNotFound)
	})

	t.Run("page_zero_or_leading_zero_404", func(t *testing.T) {
		for _, p := range []string{"0", "01", "abc"} {
			w := do(t, r, http.MethodGet, "/api/arts/4/pages/"+p)
			assertError(t, w, http.StatusNotFound, codeNotFound)
		}
	})

	t.Run("invisible_or_missing_404", func(t *testing.T) {
		for _, id := range []string{"2", "3", "999"} {
			w := do(t, r, http.MethodGet, "/api/arts/"+id+"/pages/1")
			assertError(t, w, http.StatusNotFound, codeNotFound)
		}
	})
}

func testHit(t *testing.T) {
	r, store := newRouter(t)

	t.Run("visible_snapshot", func(t *testing.T) {
		w := do(t, r, http.MethodPost, "/api/arts/1/hit")
		var h hitDTO
		decodeData(t, assertOK(t, w).Data, &h)
		if h.Hits != 1 || h.HitsDay != 1 || h.HitsWeek != 1 || h.HitsMonth != 1 {
			t.Fatalf("hit = %+v, want all 1", h)
		}
	})

	t.Run("replay_counts_once_per_request", func(t *testing.T) {
		// A second hit increments exactly once more (the adapter calls Hit once
		// per request; it does not double-increment).
		w := do(t, r, http.MethodPost, "/api/arts/1/hit")
		var h hitDTO
		decodeData(t, assertOK(t, w).Data, &h)
		if h.Hits != 2 {
			t.Fatalf("hits after replay = %d, want 2 (one per request)", h.Hits)
		}
		row, _ := store.FindPublic(context.Background(), publicapi.KindArt, 1)
		if row.Hits != 2 {
			t.Fatalf("store hits = %d, want 2", row.Hits)
		}
	})

	t.Run("invisible_missing_not_found", func(t *testing.T) {
		for _, id := range []string{"2", "3", "999"} {
			w := do(t, r, http.MethodPost, "/api/arts/"+id+"/hit")
			assertError(t, w, http.StatusNotFound, codeNotFound)
		}
	})
}

func testPassword(t *testing.T) {
	r, _ := newRouter(t)

	t.Run("correct_unlocks", func(t *testing.T) {
		w := doJSON(t, r, http.MethodPost, "/api/arts/4/password", `{"pwd":"secret"}`)
		var body struct {
			Unlocked bool `json:"unlocked"`
		}
		decodeData(t, assertOK(t, w).Data, &body)
		if !body.Unlocked {
			t.Fatalf("unlocked = false, want true")
		}
	})

	t.Run("wrong_password_incorrect", func(t *testing.T) {
		w := doJSON(t, r, http.MethodPost, "/api/arts/4/password", `{"pwd":"nope"}`)
		assertError(t, w, http.StatusUnprocessableEntity, codePasswordIncorrect)
	})

	t.Run("no_password_not_required", func(t *testing.T) {
		w := doJSON(t, r, http.MethodPost, "/api/arts/1/password", `{"pwd":"x"}`)
		assertError(t, w, http.StatusUnprocessableEntity, codePasswordNotRequired)
	})

	t.Run("missing_recycled_not_found", func(t *testing.T) {
		for _, id := range []string{"3", "999"} {
			w := doJSON(t, r, http.MethodPost, "/api/arts/"+id+"/password", `{"pwd":"x"}`)
			assertError(t, w, http.StatusNotFound, codeNotFound)
		}
	})

	t.Run("unknown_key_422", func(t *testing.T) {
		w := doJSON(t, r, http.MethodPost, "/api/arts/4/password", `{"pwd":"secret","extra":1}`)
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("missing_or_overlong_pwd_422", func(t *testing.T) {
		w := doJSON(t, r, http.MethodPost, "/api/arts/4/password", `{}`)
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
		w = doJSON(t, r, http.MethodPost, "/api/arts/4/password", `{"pwd":"01234567890"}`)
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("non_object_body_422", func(t *testing.T) {
		w := doJSON(t, r, http.MethodPost, "/api/arts/4/password", `"secret"`)
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
	})
}

func testDigg(t *testing.T) {
	r, store := newRouter(t)

	t.Run("first_up_204_with_cookie", func(t *testing.T) {
		w := doJSON(t, r, http.MethodPost, "/api/arts/1/digg", `{"direction":"up"}`)
		assertNoContent(t, w)
		if c := w.Header().Get("Set-Cookie"); !strings.Contains(c, "art-digg-1=t") {
			t.Fatalf("Set-Cookie = %q, want art-digg-1=t", c)
		}
		row, _ := store.FindPublic(context.Background(), publicapi.KindArt, 1)
		if row.Up != 1 || row.Down != 0 {
			t.Fatalf("row = up %d down %d, want 1/0", row.Up, row.Down)
		}
	})

	t.Run("replay_same_direction_no_double_count", func(t *testing.T) {
		w := doJSON(t, r, http.MethodPost, "/api/arts/1/digg", `{"direction":"up"}`)
		assertNoContent(t, w)
		row, _ := store.FindPublic(context.Background(), publicapi.KindArt, 1)
		if row.Up != 1 {
			t.Fatalf("row up after replay = %d, want 1 (idempotent)", row.Up)
		}
		// zero delta -> no cookie attached.
		if c := w.Header().Get("Set-Cookie"); c != "" {
			t.Fatalf("replay Set-Cookie = %q, want empty", c)
		}
	})

	t.Run("swap_direction", func(t *testing.T) {
		w := doJSON(t, r, http.MethodPost, "/api/arts/1/digg", `{"direction":"down"}`)
		assertNoContent(t, w)
		row, _ := store.FindPublic(context.Background(), publicapi.KindArt, 1)
		if row.Up != 0 || row.Down != 1 {
			t.Fatalf("row after swap = up %d down %d, want 0/1", row.Up, row.Down)
		}
	})

	t.Run("invalid_direction_422", func(t *testing.T) {
		w := doJSON(t, r, http.MethodPost, "/api/arts/1/digg", `{"direction":"side"}`)
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("unknown_key_422", func(t *testing.T) {
		w := doJSON(t, r, http.MethodPost, "/api/arts/1/digg", `{"direction":"up","extra":1}`)
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("recycled_not_found", func(t *testing.T) {
		w := doJSON(t, r, http.MethodPost, "/api/arts/3/digg", `{"direction":"up"}`)
		assertError(t, w, http.StatusNotFound, codeNotFound)
	})
}

func testScore(t *testing.T) {
	r, store := newRouter(t)

	t.Run("first_score_204", func(t *testing.T) {
		w := doJSON(t, r, http.MethodPost, "/api/arts/1/score", `{"score":5}`)
		assertNoContent(t, w)
		row, _ := store.FindPublic(context.Background(), publicapi.KindArt, 1)
		if row.ScoreAll != 5 || row.ScoreNum != 1 {
			t.Fatalf("row = %d/%d, want 5/1", row.ScoreAll, row.ScoreNum)
		}
	})

	t.Run("replay_same_score_no_double_count", func(t *testing.T) {
		w := doJSON(t, r, http.MethodPost, "/api/arts/1/score", `{"score":5}`)
		assertNoContent(t, w)
		row, _ := store.FindPublic(context.Background(), publicapi.KindArt, 1)
		if row.ScoreAll != 5 || row.ScoreNum != 1 {
			t.Fatalf("row after replay = %d/%d, want 5/1 (idempotent)", row.ScoreAll, row.ScoreNum)
		}
	})

	t.Run("invalid_score_422", func(t *testing.T) {
		for _, body := range []string{`{"score":0}`, `{"score":-1}`, `{"score":1.5}`, `{"score":"5"}`} {
			w := doJSON(t, r, http.MethodPost, "/api/arts/1/score", body)
			assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
		}
	})

	t.Run("recycled_not_found", func(t *testing.T) {
		w := doJSON(t, r, http.MethodPost, "/api/arts/3/score", `{"score":5}`)
		assertError(t, w, http.StatusNotFound, codeNotFound)
	})
}

// testOtherKinds proves the adapter is kind-generic rather than art-only,
// covering the manga (V17058/V17230/V17430/V17471/V17545/V17595), actor
// (V22076/V22201/V22239/V22276/V22326), role (V22376/V22462/V22501/V22538/
// V22588), topic (V22638/V22710/V22765/V22802/V22852) and website (V23057/
// V23178/V23218/V23300/V23350) V entries.
func testOtherKinds(t *testing.T) {
	// Add one visible row per other kind so the generic endpoints resolve.
	r2, store := func() (*gin.Engine, *publicapi.MemoryStore) {
		seed := append(seedArtRows(),
			publicapi.Row{Kind: publicapi.KindManga, ID: 1, TypeID: 10, Name: "漫画A", Status: 1, Pwd: "mpwd", UpdatedAt: th(0)},
			publicapi.Row{Kind: publicapi.KindActor, ID: 1, TypeID: 10, Name: "演员A", Status: 1, UpdatedAt: th(0)},
			publicapi.Row{Kind: publicapi.KindRole, ID: 1, Name: "角色A", Status: 1, UpdatedAt: th(0)},
			publicapi.Row{Kind: publicapi.KindTopic, ID: 1, Name: "专题A", Status: 1, UpdatedAt: th(0)},
			publicapi.Row{Kind: publicapi.KindWebsite, ID: 1, TypeID: 10, Name: "网站A", Status: 1, UpdatedAt: th(0)},
		)
		s := publicapi.NewMemoryStore(seed...)
		api := NewApi(Deps{
			Catalog:     publicapi.New(s),
			Recommend:   topicrecommend.New(topicrecommend.NewMemoryStore(seedTopics()...)),
			Links:       links.New(links.NewMemoryStore(seedLinks()...)),
			Lang:        func(*gin.Context) string { return "zh-Hans" },
			DefaultLang: func(*gin.Context) string { return "zh-Hans" },
		})
		gin.SetMode(gin.TestMode)
		r := gin.New()
		InitPublicRouter(r.Group("/api"), api)
		return r, s
	}()

	kinds := []struct {
		path string
		kind publicapi.Kind
	}{
		{"mangas", publicapi.KindManga},
		{"actors", publicapi.KindActor},
		{"roles", publicapi.KindRole},
		{"topics", publicapi.KindTopic},
		{"websites", publicapi.KindWebsite},
	}

	for _, k := range kinds {
		t.Run(k.path+"/list_detail_hit_digg_score", func(t *testing.T) {
			w := do(t, r2, http.MethodGet, "/api/"+k.path)
			var body listPage
			decodeData(t, assertOK(t, w).Data, &body)
			if body.Pagination.Total != 1 {
				t.Fatalf("%s list total = %d, want 1", k.path, body.Pagination.Total)
			}

			w = do(t, r2, http.MethodGet, "/api/"+k.path+"/1")
			decodeData(t, assertOK(t, w).Data, &detailDTO{})

			w = do(t, r2, http.MethodPost, "/api/"+k.path+"/1/hit")
			var h hitDTO
			decodeData(t, assertOK(t, w).Data, &h)
			if h.Hits != 1 {
				t.Fatalf("%s hit = %+v, want hits 1", k.path, h)
			}

			w = doJSON(t, r2, http.MethodPost, "/api/"+k.path+"/1/digg", `{"direction":"up"}`)
			assertNoContent(t, w)
			row, _ := store.FindPublic(context.Background(), k.kind, 1)
			if row.Up != 1 {
				t.Fatalf("%s digg up = %d, want 1", k.path, row.Up)
			}

			w = doJSON(t, r2, http.MethodPost, "/api/"+k.path+"/1/score", `{"score":7}`)
			assertNoContent(t, w)
			row, _ = store.FindPublic(context.Background(), k.kind, 1)
			if row.ScoreAll != 7 || row.ScoreNum != 1 {
				t.Fatalf("%s score = %d/%d, want 7/1", k.path, row.ScoreAll, row.ScoreNum)
			}
		})
	}

	t.Run("manga_password", func(t *testing.T) {
		w := doJSON(t, r2, http.MethodPost, "/api/mangas/1/password", `{"pwd":"mpwd"}`)
		var body struct {
			Unlocked bool `json:"unlocked"`
		}
		decodeData(t, assertOK(t, w).Data, &body)
		if !body.Unlocked {
			t.Fatalf("manga unlock = false, want true")
		}
		w = doJSON(t, r2, http.MethodPost, "/api/mangas/1/password", `{"pwd":"bad"}`)
		assertError(t, w, http.StatusUnprocessableEntity, codePasswordIncorrect)
	})

	t.Run("manga_chapters_and_website_visit_not_registered", func(t *testing.T) {
		// V17350 (manga chapters) and V23255 (website visit) are out of this
		// slice; the routes are not mounted, so they must 404 at the router
		// level rather than hit a handler.
		w := do(t, r2, http.MethodGet, "/api/mangas/1/chapters/1/1")
		if w.Code != http.StatusNotFound {
			t.Fatalf("manga chapters status = %d, want 404", w.Code)
		}
		w = do(t, r2, http.MethodPost, "/api/websites/1/visit")
		if w.Code != http.StatusNotFound {
			t.Fatalf("website visit status = %d, want 404", w.Code)
		}
	})
}

func testRecommend(t *testing.T) {
	r, _ := newRouter(t)

	t.Run("popular_default", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/topics/recommend")
		var body struct {
			Items []recommendItemDTO `json:"items"`
			Total int                `json:"total"`
		}
		decodeData(t, assertOK(t, w).Data, &body)
		if body.Total != 2 {
			t.Fatalf("total = %d, want 2 (status=0 excluded)", body.Total)
		}
		if len(body.Items) != 2 || body.Items[0].ID != 2 {
			t.Fatalf("items = %+v, want [2 1] by updated_at DESC", body.Items)
		}
	})

	t.Run("ids_branch_placeholder", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/topics/recommend?ids=1,999&num=2")
		var body struct {
			Items []recommendItemDTO `json:"items"`
		}
		decodeData(t, assertOK(t, w).Data, &body)
		if len(body.Items) != 2 || body.Items[0].ID != 1 || !body.Items[1].Empty {
			t.Fatalf("items = %+v, want [1 placeholder]", body.Items)
		}
	})

	t.Run("unknown_key_422", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/topics/recommend?bogus=1")
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("lang_query_consumed_not_rejected", func(t *testing.T) {
		w := do(t, r, http.MethodGet, "/api/topics/recommend?lang=en")
		env := assertOK(t, w)
		if w.Header().Get("Content-Language") != "en" {
			t.Fatalf("Content-Language = %q, want en", w.Header().Get("Content-Language"))
		}
		var body struct {
			Items []recommendItemDTO `json:"items"`
			Total int                `json:"total"`
		}
		decodeData(t, env.Data, &body)
		if body.Total != 2 {
			t.Fatalf("total = %d, want 2 (lang must not disturb the recommend)", body.Total)
		}
	})
}

// testIdentityAndDeps covers the identity resolution and dependency-failure
// mapping (503 dependency_unavailable).
func testIdentityAndDeps(t *testing.T) {
	t.Run("member_identity_diggs_under_u", func(t *testing.T) {
		store := publicapi.NewMemoryStore(seedArtRows()...)
		api := NewApi(Deps{
			Catalog: publicapi.New(store),
			Users:   fakeUsers{id: 7},
		})
		gin.SetMode(gin.TestMode)
		r := gin.New()
		InitPublicRouter(r.Group("/api"), api)

		w := doAuthJSON(t, r, http.MethodPost, "/api/arts/1/digg", `{"direction":"up"}`, "tok")
		assertNoContent(t, w)
		// The member identity u:7 is distinct from a guest ip identity.
		w = doJSON(t, r, http.MethodPost, "/api/arts/1/digg", `{"direction":"up"}`)
		assertNoContent(t, w)
		row, _ := store.FindPublic(context.Background(), publicapi.KindArt, 1)
		if row.Up != 2 {
			t.Fatalf("up = %d, want 2 (member + guest are distinct identities)", row.Up)
		}
	})

	t.Run("token_with_missing_resolver_503", func(t *testing.T) {
		store := publicapi.NewMemoryStore(seedArtRows()...)
		api := NewApi(Deps{Catalog: publicapi.New(store), Users: nil})
		gin.SetMode(gin.TestMode)
		r := gin.New()
		InitPublicRouter(r.Group("/api"), api)

		w := doAuthJSON(t, r, http.MethodPost, "/api/arts/1/digg", `{"direction":"up"}`, "tok")
		assertError(t, w, http.StatusServiceUnavailable, codeDependencyUnavailable)
		if w.Header().Get("Retry-After") != "3" {
			t.Fatalf("Retry-After = %q, want 3", w.Header().Get("Retry-After"))
		}
	})

	t.Run("password_dependency_failure_503_retry_after", func(t *testing.T) {
		store := publicapi.NewMemoryStore(seedArtRows()...)
		api := NewApi(Deps{
			Catalog: failingPasswordCatalog{Service: publicapi.New(store)},
			Users:   fakeUsers{id: 7},
		})
		gin.SetMode(gin.TestMode)
		r := gin.New()
		InitPublicRouter(r.Group("/api"), api)

		// VerifyPassword writes the unlock evidence and fails on the dependency;
		// writeServiceError must map that to 503 + Retry-After: 3 (PHP
		// PasswordUnlockService throws Retry-After: 3).
		w := doAuthJSON(t, r, http.MethodPost, "/api/arts/4/password", `{"pwd":"secret"}`, "tok")
		assertError(t, w, http.StatusServiceUnavailable, codeDependencyUnavailable)
		if w.Header().Get("Retry-After") != "3" {
			t.Fatalf("Retry-After = %q, want 3", w.Header().Get("Retry-After"))
		}
	})
}

// fakeUsers is a UserResolver fake.
type fakeUsers struct {
	id  int64
	err error
}

func (f fakeUsers) ResolveUserID(_ context.Context, _ string) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	return f.id, nil
}

// failingPasswordCatalog wraps a real *publicapi.Service but forces
// VerifyPassword to report a dependency failure, exercising the
// writeServiceError 503 + Retry-After mapping end-to-end. The embedded
// *publicapi.Service provides the remaining CatalogService methods.
type failingPasswordCatalog struct {
	*publicapi.Service
}

func (failingPasswordCatalog) VerifyPassword(context.Context, publicapi.Kind, int32, string, string) error {
	return publicapi.ErrDependencyUnavailable
}

var (
	_ CatalogService   = (*publicapi.Service)(nil)
	_ CatalogService   = failingPasswordCatalog{}
	_ RecommendService = (*topicrecommend.Service)(nil)
	_ LinkService      = (*links.Service)(nil)
)
