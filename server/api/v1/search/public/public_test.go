package public

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/guard"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/history"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/hot"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/hotflow"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/query"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/recommend"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/recommendflow"
	searchsvc "github.com/flipped-aurora/gin-vue-admin/server/service/search/service"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/singleflight"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/suggestflow"
	"github.com/gin-gonic/gin"
)

// ——— fakes ———

type fakeSearch struct {
	res searchsvc.Result
	err error
	got searchsvc.Input
}

func (f *fakeSearch) Search(_ context.Context, in searchsvc.Input) (searchsvc.Result, error) {
	f.got = in
	if f.err != nil {
		return searchsvc.Result{}, f.err
	}
	return f.res, nil
}

type fakeSuggest struct {
	res suggestflow.Result
	err error
	got suggestflow.Input
}

func (f *fakeSuggest) Suggest(_ context.Context, in suggestflow.Input) (suggestflow.Result, error) {
	f.got = in
	if f.err != nil {
		return suggestflow.Result{}, f.err
	}
	return f.res, nil
}

type fakeHot struct {
	res   hot.Result
	err   error
	limit int
	days  int
}

func (f *fakeHot) Hot(_ context.Context, limit, days int) (hot.Result, error) {
	f.limit, f.days = limit, days
	if f.err != nil {
		return hot.Result{}, f.err
	}
	return f.res, nil
}

type fakeHistory struct {
	items     []history.Item
	err       error
	clearedID int64
	clearErr  error
	gotUID    int64
}

func (f *fakeHistory) UserHistory(_ context.Context, userID int64, _ int) ([]history.Item, error) {
	f.gotUID = userID
	if f.err != nil {
		return nil, f.err
	}
	return f.items, nil
}

func (f *fakeHistory) ClearUserHistory(_ context.Context, userID int64) error {
	f.gotUID = userID
	f.clearedID = userID
	if f.clearErr != nil {
		return f.clearErr
	}
	return nil
}

type fakeRecommend struct {
	items    []recommend.Item
	err      error
	gotLimit int
	gotMid   int
	gotIP    string
	gotUID   *int64
	calls    int
}

func (f *fakeRecommend) List(_ context.Context, ipBucket string, userID *int64, limit, mid int) ([]recommend.Item, error) {
	f.calls++
	f.gotIP = ipBucket
	f.gotUID = userID
	f.gotLimit = limit
	f.gotMid = mid
	if f.err != nil {
		return nil, f.err
	}
	return f.items, nil
}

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

func enabledAlways(context.Context) bool { return true }
func enabledNever(context.Context) bool  { return false }

// ——— real recommendflow.Orchestrator in-memory boundaries ———

type recRepo struct {
	prefer map[int64][]int16
	cands  map[int][]recommend.Candidate
}

func (r *recRepo) PreferTypeIDs(_ context.Context, userID int64) ([]int16, error) {
	return append([]int16(nil), r.prefer[userID]...), nil
}

func (r *recRepo) Candidates(_ context.Context, mid int, typeIDs []int16) ([]recommend.Candidate, error) {
	all := r.cands[mid]
	if len(typeIDs) == 0 {
		return append([]recommend.Candidate(nil), all...), nil
	}
	want := make(map[int16]struct{}, len(typeIDs))
	for _, id := range typeIDs {
		want[id] = struct{}{}
	}
	out := make([]recommend.Candidate, 0, len(all))
	for _, c := range all {
		if _, ok := want[c.TypeID]; ok {
			out = append(out, c)
		}
	}
	return out, nil
}

type recCache struct{}

func (recCache) Get(context.Context, string) ([]recommend.Item, bool, error) {
	return nil, false, nil
}
func (recCache) Set(context.Context, string, []recommend.Item, time.Duration) error {
	return nil
}

type recLimiter struct{}

func (recLimiter) Assert(context.Context, string) error { return nil }

type recVersion struct{}

func (recVersion) Version(context.Context, string) (int64, error) { return 1, nil }

// ——— router + envelope helpers ———

// newRouter mounts the public endpoints under /api.
func newRouter(d Deps) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitPublicRouter(r.Group("/api"), NewApi(d))
	return r
}

// pubEnvelope is the v11 frontend envelope for decoding.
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

func doAuth(t *testing.T, r *gin.Engine, method, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func decodePub(t *testing.T, w *httptest.ResponseRecorder) pubEnvelope {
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

// assertError checks the failure envelope shape and headers.
func assertError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d (body %s)", w.Code, status, w.Body.String())
	}
	env := decodePub(t, w)
	if env.Status != "error" || env.Error != code {
		t.Fatalf("envelope = %+v, want status=error error=%s", env, code)
	}
	if env.TraceID == "" || w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("trace_id missing or header mismatch: %+v", env)
	}
}

// ——— 验收入口 ———

// TestD04 is the domain-04 entry owned by this package: the six public search /
// recommend endpoints (V23562/V24123/V24204/V24275/V24310/V22983) over fake
// service slices, covering the success structure plus the invalid-input and
// identity/switch counter-examples.
func TestD04(t *testing.T) {
	t.Run("V23562/search", testV23562Search)
	t.Run("V24123/suggest", testV24123Suggest)
	t.Run("V24204/hot", testV24204Hot)
	t.Run("V24275/history", testV24275History)
	t.Run("V24310/clear_history", testV24310ClearHistory)
	t.Run("V22983/recommend", testV22983Recommend)
}

func testV23562Search(t *testing.T) {
	t.Run("success_structure", func(t *testing.T) {
		f := &fakeSearch{res: searchsvc.Result{
			Items:   []searchsvc.Item{{ID: 7, Module: "vod", TypeID: 1, Name: "英雄", Pic: "p.jpg", PicThumb: "t.jpg", Remarks: "r", Score: 9.5, Hits: 100, UpdatedAt: time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)}},
			Total:   1,
			Page:    1,
			PerPage: 20,
		}}
		r := newRouter(Deps{Search: f, Enabled: enabledAlways})
		w := do(t, r, http.MethodGet, "/api/search?wd=%E8%8B%B1%E9%9B%84&module=all")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env := decodePub(t, w)
		if env.Status != "ok" {
			t.Fatalf("status field = %q, want ok", env.Status)
		}
		var data struct {
			Items []struct {
				ID        int32   `json:"id"`
				Module    string  `json:"module"`
				TypeID    int16   `json:"type_id"`
				Name      string  `json:"name"`
				Pic       string  `json:"pic"`
				PicThumb  string  `json:"pic_thumb"`
				Remarks   string  `json:"remarks"`
				Score     float64 `json:"score"`
				Hits      int32   `json:"hits"`
				UpdatedAt string  `json:"updated_at"`
			} `json:"items"`
			Pagination struct {
				Page       int `json:"page"`
				PerPage    int `json:"per_page"`
				Total      int `json:"total"`
				TotalPages int `json:"total_pages"`
			} `json:"pagination"`
		}
		decodeData(t, env.Data, &data)
		if data.Pagination.Total != 1 || data.Pagination.TotalPages != 1 || data.Pagination.Page != 1 || data.Pagination.PerPage != 20 {
			t.Fatalf("pagination = %+v, want total 1", data.Pagination)
		}
		if len(data.Items) != 1 || data.Items[0].ID != 7 || data.Items[0].Module != "vod" || data.Items[0].Name != "英雄" {
			t.Fatalf("items = %+v, want single vod item", data.Items)
		}
		if f.got.IP == "" {
			t.Fatalf("handler did not bind client IP: %+v", f.got)
		}
	})

	t.Run("binds_raw_query_including_unknown_key", func(t *testing.T) {
		f := &fakeSearch{err: query.ErrValidationFailed}
		r := newRouter(Deps{Search: f, Enabled: enabledAlways})
		w := do(t, r, http.MethodGet, "/api/search?wd=x&foo=bar")
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
		if f.got.Raw["foo"] != "bar" || f.got.Raw["wd"] != "x" {
			t.Fatalf("Raw = %+v, want foo=bar wd=x passed through (unknown-key rejection is the service's job)", f.got.Raw)
		}
	})

	t.Run("wd_empty_422", func(t *testing.T) {
		f := &fakeSearch{err: query.ErrValidationFailed}
		r := newRouter(Deps{Search: f, Enabled: enabledAlways})
		assertError(t, do(t, r, http.MethodGet, "/api/search?wd="), http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("module_foo_422", func(t *testing.T) {
		f := &fakeSearch{err: query.ErrValidationFailed}
		r := newRouter(Deps{Search: f, Enabled: enabledAlways})
		assertError(t, do(t, r, http.MethodGet, "/api/search?wd=x&module=foo"), http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("search_disabled_403", func(t *testing.T) {
		f := &fakeSearch{err: guard.ErrSearchDisabled}
		r := newRouter(Deps{Search: f, Enabled: enabledAlways})
		assertError(t, do(t, r, http.MethodGet, "/api/search?wd=x"), http.StatusForbidden, codeSearchDisabled)
	})

	t.Run("search_verification_required_403", func(t *testing.T) {
		f := &fakeSearch{err: guard.ErrSearchVerificationRequired}
		r := newRouter(Deps{Search: f, Enabled: enabledAlways})
		assertError(t, do(t, r, http.MethodGet, "/api/search?wd=x"), http.StatusForbidden, codeSearchVerificationRequired)
	})

	t.Run("guard_too_many_requests_429_retry_after", func(t *testing.T) {
		f := &fakeSearch{err: &guard.Error{Code: guard.CodeTooManyRequests, RetryAfter: 5 * time.Second}}
		r := newRouter(Deps{Search: f, Enabled: enabledAlways})
		w := do(t, r, http.MethodGet, "/api/search?wd=x")
		assertError(t, w, http.StatusTooManyRequests, codeTooManyRequests)
		if w.Header().Get("Retry-After") != "5" {
			t.Fatalf("Retry-After = %q, want 5", w.Header().Get("Retry-After"))
		}
	})

	t.Run("singleflight_overload_429_retry_after", func(t *testing.T) {
		f := &fakeSearch{err: &singleflight.Error{Code: singleflight.CodeTooManyRequests, RetryAfter: 5 * time.Second}}
		r := newRouter(Deps{Search: f, Enabled: enabledAlways})
		w := do(t, r, http.MethodGet, "/api/search?wd=x")
		assertError(t, w, http.StatusTooManyRequests, codeTooManyRequests)
		if w.Header().Get("Retry-After") != "5" {
			t.Fatalf("Retry-After = %q, want 5", w.Header().Get("Retry-After"))
		}
	})

	t.Run("unknown_error_500_without_leak", func(t *testing.T) {
		f := &fakeSearch{err: errors.New("db down")}
		r := newRouter(Deps{Search: f, Enabled: enabledAlways})
		w := do(t, r, http.MethodGet, "/api/search?wd=x")
		assertError(t, w, http.StatusInternalServerError, codeInternalError)
		if strings.Contains(w.Body.String(), "db down") {
			t.Fatalf("internal detail leaked: %s", w.Body.String())
		}
	})

	t.Run("bearer_token_without_resolver_503", func(t *testing.T) {
		f := &fakeSearch{}
		r := newRouter(Deps{Search: f, Enabled: enabledAlways})
		w := doAuth(t, r, http.MethodGet, "/api/search?wd=x", "tok")
		assertError(t, w, http.StatusServiceUnavailable, codeDependencyUnavailable)
	})
}

func testV24123Suggest(t *testing.T) {
	t.Run("success_structure", func(t *testing.T) {
		f := &fakeSuggest{res: suggestflow.Result{Items: []suggestflow.Item{{Mid: 1, ID: 7}, {Mid: 2, ID: 9}}}}
		r := newRouter(Deps{Suggest: f, Enabled: enabledAlways})
		w := do(t, r, http.MethodGet, "/api/search/suggest?wd=ab&module=all")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env := decodePub(t, w)
		var data struct {
			Items []struct {
				ID     int32  `json:"id"`
				Module string `json:"module"`
				Name   string `json:"name"`
				Pic    string `json:"pic"`
			} `json:"items"`
		}
		decodeData(t, env.Data, &data)
		if len(data.Items) != 2 || data.Items[0].ID != 7 || data.Items[0].Module != "vod" || data.Items[1].Module != "art" {
			t.Fatalf("items = %+v, want [{7 vod} {9 art}]", data.Items)
		}
	})

	t.Run("module_allowlist_accepts_known_values", func(t *testing.T) {
		for _, m := range []string{"all", "vod", "art", "manga", "topic", "actor", "role", "website"} {
			f := &fakeSuggest{res: suggestflow.Result{Items: []suggestflow.Item{}}}
			r := newRouter(Deps{Suggest: f, Enabled: enabledAlways})
			w := do(t, r, http.MethodGet, "/api/search/suggest?wd=ab&module="+m)
			if w.Code != http.StatusOK {
				t.Fatalf("module=%s status = %d, want 200 (body %s)", m, w.Code, w.Body.String())
			}
			if f.got.Module != m {
				t.Fatalf("module=%s: service got %q", m, f.got.Module)
			}
		}
	})

	t.Run("module_foo_422", func(t *testing.T) {
		f := &fakeSuggest{}
		r := newRouter(Deps{Suggest: f, Enabled: enabledAlways})
		w := do(t, r, http.MethodGet, "/api/search/suggest?wd=ab&module=foo")
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
		if f.got.Wd != "" {
			t.Fatalf("service called despite invalid module: %+v", f.got)
		}
	})

	t.Run("module_empty_422", func(t *testing.T) {
		f := &fakeSuggest{}
		r := newRouter(Deps{Suggest: f, Enabled: enabledAlways})
		w := do(t, r, http.MethodGet, "/api/search/suggest?wd=ab&module=")
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("empty_wd_422", func(t *testing.T) {
		f := &fakeSuggest{err: suggestflow.ErrValidationFailed}
		r := newRouter(Deps{Suggest: f, Enabled: enabledAlways})
		assertError(t, do(t, r, http.MethodGet, "/api/search/suggest?wd="), http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("empty_wd_beats_disabled_422", func(t *testing.T) {
		f := &fakeSuggest{}
		r := newRouter(Deps{Suggest: f, Enabled: enabledNever})
		// v11 suggest() asserts the keyword before assertEnabled: an empty wd is
		// a validation_failed (422), not a search_disabled (403).
		assertError(t, do(t, r, http.MethodGet, "/api/search/suggest?wd="), http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("unknown_key_422", func(t *testing.T) {
		f := &fakeSuggest{}
		r := newRouter(Deps{Suggest: f, Enabled: enabledAlways})
		w := do(t, r, http.MethodGet, "/api/search/suggest?wd=ab&foo=1")
		assertError(t, w, http.StatusUnprocessableEntity, codeValidationFailed)
		if f.got.Wd != "" {
			t.Fatalf("service called despite unknown key: %+v", f.got)
		}
	})

	t.Run("search_disabled_403", func(t *testing.T) {
		f := &fakeSuggest{}
		r := newRouter(Deps{Suggest: f, Enabled: enabledNever})
		w := do(t, r, http.MethodGet, "/api/search/suggest?wd=ab")
		assertError(t, w, http.StatusForbidden, codeSearchDisabled)
	})

	t.Run("no_enabled_checker_fails_closed_403", func(t *testing.T) {
		f := &fakeSuggest{}
		r := newRouter(Deps{Suggest: f})
		assertError(t, do(t, r, http.MethodGet, "/api/search/suggest?wd=ab"), http.StatusForbidden, codeSearchDisabled)
	})

	t.Run("visitor_id_from_user_and_ua", func(t *testing.T) {
		f := &fakeSuggest{res: suggestflow.Result{Items: []suggestflow.Item{}}}
		r := newRouter(Deps{Suggest: f, Users: fakeUsers{id: 42}, Enabled: enabledAlways})
		req := httptest.NewRequest(http.MethodGet, "/api/search/suggest?wd=ab", nil)
		req.Header.Set("Authorization", "Bearer tok")
		req.Header.Set("User-Agent", "ua-x")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		if f.got.VisitorID == "" || f.got.VisitorID == visitorID(0, "ua-x") {
			t.Fatalf("VisitorID = %q, want md5 of u:42|ua-x", f.got.VisitorID)
		}
	})

	t.Run("bearer_token_without_resolver_503", func(t *testing.T) {
		f := &fakeSuggest{}
		r := newRouter(Deps{Suggest: f, Enabled: enabledAlways})
		w := doAuth(t, r, http.MethodGet, "/api/search/suggest?wd=ab", "tok")
		assertError(t, w, http.StatusServiceUnavailable, codeDependencyUnavailable)
	})
}

func testV24204Hot(t *testing.T) {
	t.Run("success_structure", func(t *testing.T) {
		f := &fakeHot{res: hot.Result{
			Items:       []hot.HotWord{{Keyword: "英雄", Count: 5}},
			ConfigItems: []hot.HotWord{{Keyword: "热搜词", Count: 0}},
		}}
		r := newRouter(Deps{Hot: f})
		w := do(t, r, http.MethodGet, "/api/search/hot")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env := decodePub(t, w)
		var data struct {
			Items       []hotWordDTO `json:"items"`
			ConfigItems []hotWordDTO `json:"config_items"`
		}
		decodeData(t, env.Data, &data)
		if len(data.Items) != 1 || data.Items[0].Keyword != "英雄" || data.Items[0].Count != 5 {
			t.Fatalf("items = %+v, want [{英雄 5}]", data.Items)
		}
		if len(data.ConfigItems) != 1 || data.ConfigItems[0].Count != 0 {
			t.Fatalf("config_items = %+v, want [{热搜词 0}]", data.ConfigItems)
		}
		if f.limit != hot.DefaultLimit || f.days != hot.DefaultDays {
			t.Fatalf("defaults = %d/%d, want 15/30", f.limit, f.days)
		}
	})

	t.Run("limit_over_422", func(t *testing.T) {
		f := &fakeHot{}
		r := newRouter(Deps{Hot: f})
		assertError(t, do(t, r, http.MethodGet, "/api/search/hot?limit=51"), http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("days_zero_422", func(t *testing.T) {
		f := &fakeHot{}
		r := newRouter(Deps{Hot: f})
		assertError(t, do(t, r, http.MethodGet, "/api/search/hot?days=0"), http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("search_disabled_403", func(t *testing.T) {
		f := &fakeHot{err: hotflow.ErrSearchDisabled}
		r := newRouter(Deps{Hot: f})
		assertError(t, do(t, r, http.MethodGet, "/api/search/hot"), http.StatusForbidden, codeSearchDisabled)
	})
}

func testV24275History(t *testing.T) {
	t.Run("guest_empty_items", func(t *testing.T) {
		f := &fakeHistory{}
		r := newRouter(Deps{History: f, Enabled: enabledAlways})
		w := do(t, r, http.MethodGet, "/api/search/history")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env := decodePub(t, w)
		var data struct {
			Items []historyItemDTO `json:"items"`
		}
		decodeData(t, env.Data, &data)
		if data.Items == nil || len(data.Items) != 0 {
			t.Fatalf("guest items = %+v, want empty (non-nil) list", data.Items)
		}
		if f.gotUID != 0 {
			t.Fatalf("guest uid = %d, want 0", f.gotUID)
		}
	})

	t.Run("member_items", func(t *testing.T) {
		created := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
		f := &fakeHistory{items: []history.Item{{Keyword: "英雄", Mid: 1, Lang: "zh-Hans", CreatedAt: &created}}}
		r := newRouter(Deps{History: f, Users: fakeUsers{id: 9}, Enabled: enabledAlways})
		w := doAuth(t, r, http.MethodGet, "/api/search/history", "tok")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env := decodePub(t, w)
		var data struct {
			Items []historyItemDTO `json:"items"`
		}
		decodeData(t, env.Data, &data)
		if len(data.Items) != 1 || data.Items[0].Keyword != "英雄" || data.Items[0].CreatedAt == nil || *data.Items[0].CreatedAt != "2026-06-01 10:00:00" {
			t.Fatalf("items = %+v, want one keyword entry", data.Items)
		}
		if f.gotUID != 9 {
			t.Fatalf("uid = %d, want 9", f.gotUID)
		}
	})

	t.Run("search_disabled_403", func(t *testing.T) {
		f := &fakeHistory{}
		r := newRouter(Deps{History: f, Enabled: enabledNever})
		assertError(t, do(t, r, http.MethodGet, "/api/search/history"), http.StatusForbidden, codeSearchDisabled)
	})
}

func testV24310ClearHistory(t *testing.T) {
	t.Run("guest_noop_204", func(t *testing.T) {
		f := &fakeHistory{}
		r := newRouter(Deps{History: f, Enabled: enabledAlways})
		w := do(t, r, http.MethodDelete, "/api/search/history")
		if w.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body %s)", w.Code, w.Body.String())
		}
		if w.Body.Len() != 0 {
			t.Fatalf("204 body = %q, want empty", w.Body.String())
		}
		if f.clearedID != 0 {
			t.Fatalf("clearedID = %d, want 0 (guest no-op)", f.clearedID)
		}
	})

	t.Run("member_clear_204", func(t *testing.T) {
		f := &fakeHistory{}
		r := newRouter(Deps{History: f, Users: fakeUsers{id: 9}, Enabled: enabledAlways})
		w := doAuth(t, r, http.MethodDelete, "/api/search/history", "tok")
		if w.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body %s)", w.Code, w.Body.String())
		}
		if f.clearedID != 9 {
			t.Fatalf("clearedID = %d, want 9", f.clearedID)
		}
	})

	t.Run("search_disabled_403", func(t *testing.T) {
		f := &fakeHistory{}
		r := newRouter(Deps{History: f, Enabled: enabledNever})
		assertError(t, do(t, r, http.MethodDelete, "/api/search/history"), http.StatusForbidden, codeSearchDisabled)
	})
}

func testV22983Recommend(t *testing.T) {
	t.Run("success_structure", func(t *testing.T) {
		f := &fakeRecommend{items: []recommend.Item{{ID: 4, TypeID: 1, Name: "top", Pic: "p.jpg", Score: 99}}}
		r := newRouter(Deps{Recommend: f})
		w := do(t, r, http.MethodGet, "/api/recommend")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env := decodePub(t, w)
		var data struct {
			Items []recommendItemDTO `json:"items"`
		}
		decodeData(t, env.Data, &data)
		if len(data.Items) != 1 || data.Items[0].ID != 4 || data.Items[0].Name != "top" || data.Items[0].Score != 99 {
			t.Fatalf("data = %+v, want single top item under items", data)
		}
		if f.gotMid != recommend.MIDVod || f.gotLimit != recommend.DefaultLimit {
			t.Fatalf("defaults mid/limit = %d/%d, want 1/12", f.gotMid, f.gotLimit)
		}
	})

	t.Run("limit_passed_through_unclamped", func(t *testing.T) {
		f := &fakeRecommend{items: []recommend.Item{}}
		r := newRouter(Deps{Recommend: f})
		for _, lim := range []string{"0", "50"} {
			w := do(t, r, http.MethodGet, "/api/recommend?limit="+lim)
			if w.Code != http.StatusOK {
				t.Fatalf("limit=%s status = %d, want 200 (body %s)", lim, w.Code, w.Body.String())
			}
		}
		// The handler passes the raw limit through; the clamp (<1→12, >30→30)
		// is recommendflow.ResolveLimit's job (covered by its own TestD04 and
		// endpoint-level below).
		if f.gotLimit != 50 {
			t.Fatalf("last limit = %d, want 50 (passed through unclamped)", f.gotLimit)
		}
	})

	t.Run("real_orchestrator_clamps_limit", func(t *testing.T) {
		cands := make([]recommend.Candidate, 35)
		for i := range cands {
			cands[i] = recommend.Candidate{ID: int32(i + 1), Status: 1, TotalScore: float64(35 - i)}
		}
		orch := recommendflow.New(&recRepo{cands: map[int][]recommend.Candidate{recommend.MIDVod: cands}}, recCache{}, recLimiter{}, recVersion{})
		r := newRouter(Deps{Recommend: orch})

		for _, tc := range []struct {
			limit string
			want  int
		}{{"0", recommend.DefaultLimit}, {"50", recommend.LimitMax}} {
			w := do(t, r, http.MethodGet, "/api/recommend?limit="+tc.limit)
			if w.Code != http.StatusOK {
				t.Fatalf("limit=%s status = %d, want 200 (body %s)", tc.limit, w.Code, w.Body.String())
			}
			env := decodePub(t, w)
			var data struct {
				Items []recommendItemDTO `json:"items"`
			}
			decodeData(t, env.Data, &data)
			if len(data.Items) != tc.want {
				t.Fatalf("limit=%s items = %d, want %d (clamped)", tc.limit, len(data.Items), tc.want)
			}
		}
	})

	t.Run("mid_invalid_422_without_service_call", func(t *testing.T) {
		f := &fakeRecommend{}
		r := newRouter(Deps{Recommend: f})
		assertError(t, do(t, r, http.MethodGet, "/api/recommend?mid=99"), http.StatusUnprocessableEntity, codeValidationFailed)
		if f.calls != 0 {
			t.Fatalf("service called %d times for invalid mid, want 0", f.calls)
		}
	})

	t.Run("mid_not_integer_422", func(t *testing.T) {
		f := &fakeRecommend{}
		r := newRouter(Deps{Recommend: f})
		assertError(t, do(t, r, http.MethodGet, "/api/recommend?mid=abc"), http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("limit_not_integer_422", func(t *testing.T) {
		f := &fakeRecommend{}
		r := newRouter(Deps{Recommend: f})
		assertError(t, do(t, r, http.MethodGet, "/api/recommend?limit=abc"), http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("unknown_key_422", func(t *testing.T) {
		f := &fakeRecommend{}
		r := newRouter(Deps{Recommend: f})
		assertError(t, do(t, r, http.MethodGet, "/api/recommend?foo=1"), http.StatusUnprocessableEntity, codeValidationFailed)
	})

	t.Run("rate_limit_429_retry_after", func(t *testing.T) {
		f := &fakeRecommend{err: &recommendflow.RateError{Code: recommendflow.CodeTooManyRequests, RetryAfter: 30 * time.Second}}
		r := newRouter(Deps{Recommend: f})
		w := do(t, r, http.MethodGet, "/api/recommend")
		assertError(t, w, http.StatusTooManyRequests, codeTooManyRequests)
		if w.Header().Get("Retry-After") != "30" {
			t.Fatalf("Retry-After = %q, want 30", w.Header().Get("Retry-After"))
		}
	})

	t.Run("member_passes_user_id", func(t *testing.T) {
		f := &fakeRecommend{items: []recommend.Item{}}
		r := newRouter(Deps{Recommend: f, Users: fakeUsers{id: 9}})
		w := doAuth(t, r, http.MethodGet, "/api/recommend", "tok")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		if f.gotUID == nil || *f.gotUID != 9 {
			t.Fatalf("uid = %v, want 9", f.gotUID)
		}
	})
}
