package shortdrama

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"
)

type fakeUsers struct{ id int64 }

func (f fakeUsers) ResolveUser(*gin.Context) int64 { return f.id }

type fakeIdentity struct{ s string }

func (f fakeIdentity) Resolve(*gin.Context, int64) string { return f.s }

func newRouter(svc *Service, users UserResolver, identity IdentityResolver) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitPublicRouter(r.Group("/api"), NewApi(svc, users, identity))
	return r
}

func doGet(t *testing.T, r *gin.Engine, path string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	r.ServeHTTP(w, req)
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("GET %s: bad JSON %v: %s", path, err, w.Body.String())
	}
	return w, body
}

func TestFeedEndpointEnvelope(t *testing.T) {
	store := NewMemoryStore()
	store.SeedVod(1, "短剧", 100, true)
	store.SetLikeCount(1, 3)
	svc := New(store, &fakeConfig{tid: 1})

	r := newRouter(svc, nil, nil)
	w, body := doGet(t, r, "/api/plugins/lulutheme/short-drama/feed")

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if body["status"] != "ok" {
		t.Fatalf("status = %v, want ok", body["status"])
	}
	if body["trace_id"] == "" || body["trace_id"] == nil {
		t.Fatalf("trace_id missing: %v", body)
	}
	if w.Header().Get("X-Trace-Id") != body["trace_id"] {
		t.Fatalf("X-Trace-Id header = %q, body trace_id = %v", w.Header().Get("X-Trace-Id"), body["trace_id"])
	}
	data, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("data = %T, want object", body["data"])
	}
	items, ok := data["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("items = %v, want 1 item", data["items"])
	}
	item := items[0].(map[string]any)
	if item["vod_id"] != float64(1) {
		t.Fatalf("vod_id = %v, want 1", item["vod_id"])
	}
	if item["like_count"] != float64(3) {
		t.Fatalf("like_count = %v, want 3", item["like_count"])
	}
	if item["viewer_vote"] != nil {
		t.Fatalf("viewer_vote = %v, want null", item["viewer_vote"])
	}
	if _, hasNext := data["next_cursor"]; !hasNext || data["next_cursor"] != nil {
		t.Fatalf("next_cursor = %v, want present null", data["next_cursor"])
	}
	if data["source"] != "type_id:1" {
		t.Fatalf("source = %v, want type_id:1", data["source"])
	}
}

func TestFeedLimitClampViaQuery(t *testing.T) {
	store := NewMemoryStore()
	for id, hits := range map[int64]int64{1: 100, 2: 90, 3: 80} {
		store.SeedVod(id, "vod", hits, true)
	}
	svc := New(store, &fakeConfig{tid: 1})
	r := newRouter(svc, nil, nil)

	_, body := doGet(t, r, "/api/plugins/lulutheme/short-drama/feed?limit=1")
	data := body["data"].(map[string]any)
	if items := data["items"].([]any); len(items) != 1 {
		t.Fatalf("limit=1 -> items = %d, want 1", len(items))
	}
	// next_cursor must be non-null because more rows exist.
	if data["next_cursor"] == nil {
		t.Fatalf("limit=1 -> next_cursor = nil, want a cursor")
	}
}

func TestFeedInvalidLimitDefaultsToOne(t *testing.T) {
	store := NewMemoryStore()
	for id, hits := range map[int64]int64{1: 100, 2: 90} {
		store.SeedVod(id, "vod", hits, true)
	}
	svc := New(store, &fakeConfig{tid: 1})
	r := newRouter(svc, nil, nil)

	// "abc" -> (int)0 -> clamp 1, mirroring v11.
	_, body := doGet(t, r, "/api/plugins/lulutheme/short-drama/feed?limit=abc")
	data := body["data"].(map[string]any)
	if items := data["items"].([]any); len(items) != 1 {
		t.Fatalf("limit=abc -> items = %d, want 1", len(items))
	}
}

func TestLikeCountsEndpointBatchDedup(t *testing.T) {
	store := NewMemoryStore()
	store.SetLikeCount(1, 5)
	store.SetLikeCount(2, 2)
	svc := New(store, &fakeConfig{tid: 1})
	r := newRouter(svc, nil, nil)

	w, body := doGet(t, r, "/api/plugins/lulutheme/short-drama/like-counts?ids=1,2,1,abc,3")

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if body["status"] != "ok" {
		t.Fatalf("status = %v, want ok", body["status"])
	}
	data := body["data"].(map[string]any)
	counts := data["counts"].(map[string]any)
	// 3 present with default 0, duplicates and non-digit dropped.
	if !reflect.DeepEqual(sortedKeys(counts), []string{"1", "2", "3"}) {
		t.Fatalf("counts keys = %v, want {1,2,3} (去重)", sortedKeys(counts))
	}
	if counts["1"] != float64(5) || counts["2"] != float64(2) || counts["3"] != float64(0) {
		t.Fatalf("counts = %v", counts)
	}
	votes := data["viewer_votes"].(map[string]any)
	if votes["1"] != nil || votes["2"] != nil || votes["3"] != nil {
		t.Fatalf("viewer_votes = %v, want all null (guest)", votes)
	}
}

func TestLikeCountsMemberVote(t *testing.T) {
	store := NewMemoryStore()
	store.SetViewerVote("u:9", 1, VoteUp)
	svc := New(store, &fakeConfig{tid: 1})
	r := newRouter(svc, fakeUsers{id: 9}, fakeIdentity{s: "u:9"})

	_, body := doGet(t, r, "/api/plugins/lulutheme/short-drama/like-counts?ids=1")
	data := body["data"].(map[string]any)
	votes := data["viewer_votes"].(map[string]any)
	if votes["1"] != VoteUp {
		t.Fatalf("viewer_votes[1] = %v, want up", votes["1"])
	}
}

func TestLikeCountsEmptyIDs(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store, &fakeConfig{tid: 1})
	r := newRouter(svc, nil, nil)

	_, body := doGet(t, r, "/api/plugins/lulutheme/short-drama/like-counts")
	data := body["data"].(map[string]any)
	if len(data["counts"].(map[string]any)) != 0 {
		t.Fatalf("counts = %v, want empty", data["counts"])
	}
	if len(data["viewer_votes"].(map[string]any)) != 0 {
		t.Fatalf("viewer_votes = %v, want empty", data["viewer_votes"])
	}
}

func TestFeedStoreFailureEnvelope(t *testing.T) {
	store := NewMemoryStore()
	store.SetFeedErr(errors.New("db down"))
	svc := New(store, &fakeConfig{tid: 1})
	r := newRouter(svc, nil, nil)

	w, body := doGet(t, r, "/api/plugins/lulutheme/short-drama/feed")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	if body["status"] != "error" || body["error"] != "internal_error" {
		t.Fatalf("body = %v, want status=error error=internal_error", body)
	}
	if body["message"] == "" {
		t.Fatalf("message missing: %v", body)
	}
}

func TestTraceIDReusesHeader(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store, &fakeConfig{tid: 0})
	r := newRouter(svc, nil, nil)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/plugins/lulutheme/short-drama/feed", nil)
	req.Header.Set("X-Trace-Id", "0123456789abcdef0123456789abcdef")
	r.ServeHTTP(w, req)

	if got := w.Header().Get("X-Trace-Id"); got != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("X-Trace-Id = %q, want the request header value reused", got)
	}
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body["trace_id"] != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("trace_id = %v, want the request header value", body["trace_id"])
	}
}

func TestParseIDs(t *testing.T) {
	got := parseIDs("1, 2 ,1,abc,-3, 0,999999999999999999999")
	want := []int64{1, 2, 0}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseIDs = %v, want %v", got, want)
	}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	// sort for deterministic comparison
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	return keys
}
