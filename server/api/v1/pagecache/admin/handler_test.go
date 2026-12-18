package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachestore"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewarm"
	"github.com/gin-gonic/gin"
)

// ==================================================================
// Test fakes: a real cachestore.Service over an in-memory Client, a real
// cachewarm.Service over the in-memory store + recording queue, and synthetic
// ActorResolvers. No network, no real data, no Valkey instance.
// ==================================================================

var errValkeyDown = errors.New("valkey down")

// fakeClient is an in-memory cachestore.Client. It stores physical keys and
// tag sets; setting fail=true makes every command return errValkeyDown so the
// handler's "Valkey unreachable → explicit error" path is exercised against the
// real cachestore.Service.
type fakeClient struct {
	data map[string]string
	sets map[string]map[string]struct{}
	ttls map[string]time.Duration
	fail bool
}

func newFakeClient() *fakeClient {
	return &fakeClient{
		data: map[string]string{},
		sets: map[string]map[string]struct{}{},
		ttls: map[string]time.Duration{},
	}
}

func (c *fakeClient) Get(_ context.Context, key string) (string, error) {
	if c.fail {
		return "", errValkeyDown
	}
	if v, ok := c.data[key]; ok {
		return v, nil
	}
	return "", cachestore.ErrNotFound
}

func (c *fakeClient) Set(_ context.Context, key, value string, ttl time.Duration) error {
	if c.fail {
		return errValkeyDown
	}
	c.data[key] = value
	if ttl > 0 {
		c.ttls[key] = ttl
	}
	return nil
}

func (c *fakeClient) SAdd(_ context.Context, key string, members ...string) error {
	if c.fail {
		return errValkeyDown
	}
	set := c.sets[key]
	if set == nil {
		set = map[string]struct{}{}
		c.sets[key] = set
	}
	for _, m := range members {
		set[m] = struct{}{}
	}
	return nil
}

func (c *fakeClient) SMembers(_ context.Context, key string) ([]string, error) {
	if c.fail {
		return nil, errValkeyDown
	}
	set := c.sets[key]
	out := make([]string, 0, len(set))
	for m := range set {
		out = append(out, m)
	}
	sort.Strings(out)
	return out, nil
}

func (c *fakeClient) TTL(_ context.Context, key string) (time.Duration, error) {
	if c.fail {
		return 0, errValkeyDown
	}
	if ttl, ok := c.ttls[key]; ok {
		return ttl, nil
	}
	if _, ok := c.data[key]; ok {
		return -1 * time.Nanosecond, nil
	}
	if _, ok := c.sets[key]; ok {
		return -1 * time.Nanosecond, nil
	}
	return -2 * time.Nanosecond, nil
}

func (c *fakeClient) Expire(_ context.Context, key string, ttl time.Duration) error {
	if c.fail {
		return errValkeyDown
	}
	c.ttls[key] = ttl
	return nil
}

func (c *fakeClient) Del(_ context.Context, keys ...string) (int64, error) {
	if c.fail {
		return 0, errValkeyDown
	}
	var n int64
	for _, key := range keys {
		removed := false
		if _, ok := c.data[key]; ok {
			delete(c.data, key)
			delete(c.ttls, key)
			removed = true
		}
		if _, ok := c.sets[key]; ok {
			delete(c.sets, key)
			delete(c.ttls, key)
			removed = true
		}
		if removed {
			n++
		}
	}
	return n, nil
}

func (c *fakeClient) Scan(_ context.Context, _ uint64, match string, _ int64) ([]string, uint64, error) {
	if c.fail {
		return nil, 0, errValkeyDown
	}
	prefix := strings.TrimSuffix(match, "*")
	keys := make([]string, 0, len(c.data))
	for k := range c.data {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	// Single page (next cursor 0) is enough for the tests.
	return keys, 0, nil
}

// newCache builds a real cachestore.Service over the in-memory client with
// caching enabled (so Put actually seeds keys).
func newCache(client *fakeClient) *cachestore.Service {
	return cachestore.New(client, cachestore.Config{Enabled: true})
}

// seedPut writes one page-cache key under the given tags through the real
// cachestore.Service, so the purge handler deletes real registered entries.
func seedPut(t *testing.T, svc *cachestore.Service, key string, tags ...string) {
	t.Helper()
	if err := svc.Put(context.Background(), key, "body", tags, time.Hour, false); err != nil {
		t.Fatalf("seed put %q: %v", key, err)
	}
}

func newWarmer(t *testing.T, enabled bool) (*cachewarm.Service, *cachewarm.MemoryStore, *cachewarm.RecordingQueue) {
	t.Helper()
	store := cachewarm.NewMemoryStore()
	queue := cachewarm.NewRecordingQueue()
	return cachewarm.New(store, queue, cachewarm.StaticEnabledProvider(enabled)), store, queue
}

// fakeActor is a synthetic ActorResolver. A nil set denies everything; err
// simulates an unresolved/invalid identity (mapped to 401).
type fakeActor struct {
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) { return 1, f.set, f.err }

func wildcardActor() fakeActor { return fakeActor{set: permissions.NewSet(permissions.Wildcard)} }

func actorWith(actions ...permissions.Action) fakeActor {
	return fakeActor{set: permissions.NewSet(actions...)}
}

type errActor struct{}

func (errActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return 0, nil, errors.New("pagecache/admin: resolve failed")
}

// concrete permission actions, matching the adapter's action constants.
var (
	pageCachePurgeAct   = permissions.Action{Path: "/admin/page-cache/purge", Method: http.MethodPost}
	pageCacheWarmAct    = permissions.Action{Path: "/admin/page-cache/warm", Method: http.MethodPost}
	pageCacheListAct    = permissions.Action{Path: "/admin/page-cache/warms", Method: http.MethodGet}
	pageCacheDetailAct  = permissions.Action{Path: "/admin/page-cache/warms/:id", Method: http.MethodGet}
	pageCacheReadOnly   = permissions.NewSet(pageCacheListAct, pageCacheDetailAct)
	pageCacheUpdateOnly = permissions.NewSet(pageCachePurgeAct, pageCacheWarmAct)
)

// newRouter mounts the admin page-cache router under /admin with a wildcard
// actor by default (tests swap in restricted actors via newAPI).
func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitPageCacheAdminRouter(r.Group("/admin"), api)
	return r
}

func newAPI(purger Purger, warmer Warmer, actor ActorResolver) *Api {
	return NewApi(purger, warmer, actor)
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

func doJSON(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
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
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

func errCode(env envelope) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// ==================================================================
// TestD05 — the domain acceptance entry (docs/AGENTS.md). Run with
// -run '^TestD05$'; each trace row is a named subtest with a success assertion
// plus the required identity/permission/validation counter-example.
// ==================================================================

func TestD05(t *testing.T) {
	t.Run("V15054/purge_full_and_by_tag", testV15054Purge)
	t.Run("V15118/warm_register_dedup_single_run", testV15118Warm)
	t.Run("V15211/warms_list_pagination", testV15211Warms)
	t.Run("V15253/warms_detail_progress_and_404", testV15253WarmDetail)
}

// ==================================================================
// V15054 — POST /admin/page-cache/purge.
// ==================================================================

func testV15054Purge(t *testing.T) {
	// Success: full purge deletes every page-cache key and reports the count.
	client := newFakeClient()
	svc := newCache(client)
	seedPut(t, svc, "cmsai:page:k1", "home")
	seedPut(t, svc, "cmsai:page:k2", "content:vod:1")
	seedPut(t, svc, "cmsai:page:k3")

	w, env := doJSON(t, newRouter(newAPI(svc, mustWarmer(t, true), wildcardActor())),
		http.MethodPost, "/admin/page-cache/purge", `{"all":true}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("purge all = %d / %+v", w.Code, env)
	}
	if env.Data["mode"] != "all" || env.Data["purged"] != float64(3) {
		t.Fatalf("purge all data = %#v, want mode=all purged=3", env.Data)
	}
	for _, k := range []string{"cmsai:page:k1", "cmsai:page:k2", "cmsai:page:k3"} {
		if _, hit, err := svc.Get(context.Background(), k); err != nil || hit {
			t.Fatalf("key %q survived purge: hit=%v err=%v", k, hit, err)
		}
	}

	// Success: per-tag purge deletes only the tagged keys and reports the sum.
	client2 := newFakeClient()
	svc2 := newCache(client2)
	seedPut(t, svc2, "cmsai:page:t1", "home")
	seedPut(t, svc2, "cmsai:page:t2", "content:vod:1")
	seedPut(t, svc2, "cmsai:page:keep", "content:vod:2")
	w, env = doJSON(t, newRouter(newAPI(svc2, mustWarmer(t, true), wildcardActor())),
		http.MethodPost, "/admin/page-cache/purge", `{"tags":["home","content:vod:1"]}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("purge tags = %d / %+v", w.Code, env)
	}
	if env.Data["mode"] != "tags" || env.Data["purged"] != float64(2) {
		t.Fatalf("purge tags data = %#v, want mode=tags purged=2", env.Data)
	}
	if _, hit, _ := svc2.Get(context.Background(), "cmsai:page:keep"); !hit {
		t.Fatalf("untagged key was wrongly purged")
	}
	if _, hit, _ := svc2.Get(context.Background(), "cmsai:page:t1"); hit {
		t.Fatalf("tagged key t1 survived tag purge")
	}

	// Valkey unreachable → explicit 500 internal_error (never a silent success).
	client3 := newFakeClient()
	svc3 := newCache(client3)
	seedPut(t, svc3, "cmsai:page:k1", "home")
	client3.fail = true
	api := newAPI(svc3, mustWarmer(t, true), wildcardActor())
	for _, body := range []string{`{"all":true}`, `{"tags":["home"]}`} {
		w, env = doJSON(t, newRouter(api), http.MethodPost, "/admin/page-cache/purge", body)
		if w.Code != http.StatusInternalServerError || errCode(env) != "internal_error" {
			t.Fatalf("purge %s with valkey down = %d/%q, want 500 internal_error", body, w.Code, errCode(env))
		}
	}

	// Validation counter-examples → 422 validation_failed.
	clientV := newFakeClient()
	svcV := newCache(clientV)
	seedPut(t, svcV, "cmsai:page:k1", "home")
	apiV := newAPI(svcV, mustWarmer(t, true), wildcardActor())
	rV := newRouter(apiV)
	for _, body := range []string{
		`{}`,                           // neither all nor tags
		`{"all":true,"tags":["home"]}`, // both
		`{"all":false}`,                // all !== true
		`{"all":1}`,                    // all not a bool
		`{"all":"true"}`,               // all not the JSON bool
		`{"tags":[]}`,                  // empty tags
		`{"tags":[""]}`,                // blank tag
		`{"tags":["  "]}`,              // whitespace-only tag
		`{"tags":"home"}`,              // tags not an array
		`{"tags":[1]}`,                 // non-string element
		`{"tags":["home"],"extra":1}`,  // unknown key
		`{"all":true,"nope":1}`,        // unknown key alongside all
	} {
		w, env := doJSON(t, rV, http.MethodPost, "/admin/page-cache/purge", body)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("purge %s = %d/%q, want 422 validation_failed", body, w.Code, errCode(env))
		}
	}
	// Query parameter → 422 (purge accepts no query).
	w, env = doJSON(t, rV, http.MethodPost, "/admin/page-cache/purge?foo=1", `{"all":true}`)
	if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
		t.Fatalf("purge with query = %d/%q, want 422", w.Code, errCode(env))
	}

	// Permission counter-examples: read-only actor → 403; nil actor → 403;
	// failing actor → 401.
	ro := newAPI(svcV, mustWarmer(t, true), fakeActor{set: pageCacheReadOnly})
	if w, _ := doJSON(t, newRouter(ro), http.MethodPost, "/admin/page-cache/purge", `{"all":true}`); w.Code != http.StatusForbidden {
		t.Fatalf("purge with read-only actor = %d, want 403", w.Code)
	}
	if w, _ := doJSON(t, newRouter(newAPI(svcV, mustWarmer(t, true), nil)), http.MethodPost, "/admin/page-cache/purge", `{"all":true}`); w.Code != http.StatusForbidden {
		t.Fatalf("purge with nil actor = %d, want 403", w.Code)
	}
	if w, _ := doJSON(t, newRouter(newAPI(svcV, mustWarmer(t, true), errActor{})), http.MethodPost, "/admin/page-cache/purge", `{"all":true}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("purge with failing actor = %d, want 401", w.Code)
	}
}

// ==================================================================
// V15118 — POST /admin/page-cache/warm.
// ==================================================================

func testV15118Warm(t *testing.T) {
	// Success: register dedups URLs, stores force_refresh (task source) and
	// requested_by, enqueues exactly one static.warm job, returns 201.
	warmer, store, queue := newWarmer(t, true)
	api := newAPI(mustCache(t), warmer, wildcardActor())
	w, env := doJSON(t, newRouter(api), http.MethodPost, "/admin/page-cache/warm",
		`{"urls":["/vod/1.html","/vod/2.html","/vod/1.html"],"force_refresh":true}`)
	if w.Code != http.StatusCreated || env.Code != 0 {
		t.Fatalf("warm = %d / %+v", w.Code, env)
	}
	view := env.Data
	if view["status"] != "queued" || view["total_planned"] != float64(2) || view["force_refresh"] != true {
		t.Fatalf("warm view = %#v, want queued/2/force_refresh=true", view)
	}
	if view["requested_by"] != float64(1) {
		t.Fatalf("warm requested_by = %#v, want actor id 1", view["requested_by"])
	}
	if queue.Count() != 1 || queue.Pushes()[0].Queue != cachewarm.QueueName {
		t.Fatalf("enqueue = %d on %q, want 1 on %q", queue.Count(), queue.Pushes()[0].Queue, cachewarm.QueueName)
	}
	var payload cachewarm.WarmPayload
	if err := json.Unmarshal(queue.Pushes()[0].Payload, &payload); err != nil || payload.TaskID != 1 {
		t.Fatalf("payload = %+v err=%v, want task_id=1", payload, err)
	}
	rows := store.Tasks()
	if len(rows) != 1 || len(rows[0].URLs) != 2 {
		t.Fatalf("stored rows = %+v, want one row with 2 deduped urls", rows)
	}

	// Single-run protection: a second register while running → 422
	// static_warm_already_running with no side effect (不双跑).
	before := store.TaskCount()
	w, env = doJSON(t, newRouter(api), http.MethodPost, "/admin/page-cache/warm", `{"urls":["/vod/3.html"]}`)
	if w.Code != http.StatusUnprocessableEntity || errCode(env) != "static_warm_already_running" {
		t.Fatalf("second warm = %d/%q, want 422 static_warm_already_running", w.Code, errCode(env))
	}
	if store.TaskCount() != before || queue.Count() != 1 {
		t.Fatalf("422 warm had side effects: rows=%d enqueues=%d", store.TaskCount(), queue.Count())
	}

	// static_disabled → 403 with no side effect.
	disabled, dstore, dqueue := newWarmer(t, false)
	apiD := newAPI(mustCache(t), disabled, wildcardActor())
	w, env = doJSON(t, newRouter(apiD), http.MethodPost, "/admin/page-cache/warm", `{"urls":["/vod/1.html"]}`)
	if w.Code != http.StatusForbidden || errCode(env) != "static_disabled" {
		t.Fatalf("disabled warm = %d/%q, want 403 static_disabled", w.Code, errCode(env))
	}
	if dstore.TaskCount() != 0 || dqueue.Count() != 0 {
		t.Fatalf("disabled warm had side effects: rows=%d enqueues=%d", dstore.TaskCount(), dqueue.Count())
	}

	// Validation counter-examples → 422 validation_failed.
	vWarmer, vStore, vQueue := newWarmer(t, true)
	apiV := newAPI(mustCache(t), vWarmer, wildcardActor())
	rV := newRouter(apiV)
	for _, body := range []string{
		`{"urls":[]}`,                           // empty urls (service rejects)
		`{}`,                                    // missing urls
		`{"urls":"/vod/1.html"}`,                // urls not an array
		`{"urls":[1]}`,                          // non-string element
		`{"urls":["/a"],"extra":1}`,             // unknown key
		`{"urls":["/a"],"force_refresh":"yes"}`, // non-bool force_refresh
	} {
		w, env := doJSON(t, rV, http.MethodPost, "/admin/page-cache/warm", body)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("warm %s = %d/%q, want 422 validation_failed", body, w.Code, errCode(env))
		}
	}
	if vStore.TaskCount() != 0 || vQueue.Count() != 0 {
		t.Fatalf("invalid warm wrote rows/enqueued: rows=%d enqueues=%d", vStore.TaskCount(), vQueue.Count())
	}

	// Permission counter-examples.
	ro := newAPI(mustCache(t), mustWarmer(t, true), fakeActor{set: pageCacheReadOnly})
	if w, _ := doJSON(t, newRouter(ro), http.MethodPost, "/admin/page-cache/warm", `{"urls":["/a"]}`); w.Code != http.StatusForbidden {
		t.Fatalf("warm with read-only actor = %d, want 403", w.Code)
	}
	if w, _ := doJSON(t, newRouter(newAPI(mustCache(t), mustWarmer(t, true), nil)), http.MethodPost, "/admin/page-cache/warm", `{"urls":["/a"]}`); w.Code != http.StatusForbidden {
		t.Fatalf("warm with nil actor = %d, want 403", w.Code)
	}
	if w, _ := doJSON(t, newRouter(newAPI(mustCache(t), mustWarmer(t, true), errActor{})), http.MethodPost, "/admin/page-cache/warm", `{"urls":["/a"]}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("warm with failing actor = %d, want 401", w.Code)
	}
}

// ==================================================================
// V15211 — GET /admin/page-cache/warms.
// ==================================================================

func testV15211Warms(t *testing.T) {
	warmer, store, _ := newWarmer(t, true)
	seedTask(t, store, cachewarm.Task{Status: cachewarm.StatusQueued, URLs: []string{"/a"}})
	seedTask(t, store, cachewarm.Task{Status: cachewarm.StatusFailed, URLs: []string{"/b"}})
	seedTask(t, store, cachewarm.Task{Status: cachewarm.StatusDone, URLs: []string{"/c"}})
	api := newAPI(mustCache(t), warmer, wildcardActor())
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/page-cache/warms?page=1&per_page=2", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("list = %d / %+v", w.Code, env)
	}
	items, _ := env.Data["items"].([]any)
	pagination, _ := env.Data["pagination"].(map[string]any)
	if len(items) != 2 || pagination["total"] != float64(3) || pagination["total_pages"] != float64(2) {
		t.Fatalf("list items=%d pagination=%#v, want 2 items total=3 total_pages=2", len(items), pagination)
	}
	// id desc: first item is the newest (id 3).
	first, _ := items[0].(map[string]any)
	if first["id"] != float64(3) {
		t.Fatalf("first item id = %#v, want 3 (id desc)", first["id"])
	}

	// Validation: out-of-bound page/per_page → 422.
	for _, q := range []string{"page=0", "per_page=101", "page=-1", "per_page=0"} {
		w, env := doJSON(t, r, http.MethodGet, "/admin/page-cache/warms?"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("list %s = %d/%q, want 422", q, w.Code, errCode(env))
		}
	}

	// Permission counter-example: update-only actor (no read) → 403.
	uo := newAPI(mustCache(t), warmer, fakeActor{set: pageCacheUpdateOnly})
	if w, _ := doJSON(t, newRouter(uo), http.MethodGet, "/admin/page-cache/warms", ""); w.Code != http.StatusForbidden {
		t.Fatalf("list with update-only actor = %d, want 403", w.Code)
	}
}

// ==================================================================
// V15253 — GET /admin/page-cache/warms/:id.
// ==================================================================

func testV15253WarmDetail(t *testing.T) {
	warmer, store, _ := newWarmer(t, true)
	planned := 10
	started := time.Date(2026, 12, 16, 10, 31, 0, 0, time.UTC)
	row := seedTask(t, store, cachewarm.Task{
		Status:       cachewarm.StatusRunning,
		URLs:         []string{"/vod/1.html", "/vod/2.html"},
		TotalPlanned: &planned,
		SuccessCount: 4,
		FailedCount:  1,
		StartedAt:    &started,
	})
	api := newAPI(mustCache(t), warmer, wildcardActor())
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/page-cache/warms/"+itoa(row.ID), "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("detail = %d / %+v", w.Code, env)
	}
	if env.Data["status"] != "running" || env.Data["success_count"] != float64(4) || env.Data["failed_count"] != float64(1) {
		t.Fatalf("detail data = %#v, want running/4/1", env.Data)
	}
	if env.Data["total_planned"] != float64(10) {
		t.Fatalf("detail total_planned = %#v, want 10", env.Data["total_planned"])
	}

	// Missing id → 404 not_found.
	w, env = doJSON(t, r, http.MethodGet, "/admin/page-cache/warms/999999", "")
	if w.Code != http.StatusNotFound || errCode(env) != "not_found" {
		t.Fatalf("missing detail = %d/%q, want 404 not_found", w.Code, errCode(env))
	}

	// Malformed id → 422 validation_failed (positive-integer path param).
	w, env = doJSON(t, r, http.MethodGet, "/admin/page-cache/warms/abc", "")
	if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
		t.Fatalf("detail abc = %d/%q, want 422", w.Code, errCode(env))
	}

	// Permission counter-example: update-only actor → 403.
	uo := newAPI(mustCache(t), warmer, fakeActor{set: pageCacheUpdateOnly})
	if w, _ := doJSON(t, newRouter(uo), http.MethodGet, "/admin/page-cache/warms/"+itoa(row.ID), ""); w.Code != http.StatusForbidden {
		t.Fatalf("detail with update-only actor = %d, want 403", w.Code)
	}
}

// ==================================================================
// Shared test helpers.
// ==================================================================

// mustCache returns a real cachestore.Service over a fresh in-memory client
// (the purger boundary for warm/list/detail tests, which never purge).
func mustCache(t *testing.T) *cachestore.Service {
	t.Helper()
	return newCache(newFakeClient())
}

// mustWarmer returns a real cachewarm.Service over a fresh in-memory store.
func mustWarmer(t *testing.T, enabled bool) *cachewarm.Service {
	t.Helper()
	w, _, _ := newWarmer(t, enabled)
	return w
}

// seedTask inserts a task row via the memory store (test fixture stand-in for
// rows committed by earlier registers or by the D16 worker).
func seedTask(t *testing.T, store *cachewarm.MemoryStore, row cachewarm.Task) cachewarm.Task {
	t.Helper()
	return store.SeedTask(row)
}
