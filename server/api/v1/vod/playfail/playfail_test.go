package playfail

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/playfailreport"
	"github.com/gin-gonic/gin"
)

// ——— in-memory fakes (synthetic values only; no DB / Valkey / network) ———

// memLimiter implements playfailreport.RateLimiter fixed-window semantics:
// max<=0 || window<=0 is unlimited; otherwise the Nth call for the same
// (domain, identity) succeeds while N <= max and fails afterwards. It has no
// TTL expiry (a single test never crosses a 300s window).
type memLimiter struct {
	mu     sync.Mutex
	counts map[string]int
}

func newMemLimiter() *memLimiter {
	return &memLimiter{counts: make(map[string]int)}
}

func (l *memLimiter) Assert(domain, identity string, max, window int) error {
	if max <= 0 || window <= 0 {
		return nil
	}
	key := domain + ":" + identity
	l.mu.Lock()
	defer l.mu.Unlock()
	l.counts[key]++
	if l.counts[key] > max {
		return playfailreport.ErrTooManyRequests
	}
	return nil
}

// memRouter implements playfailreport.Router over a synthetic route set: the
// (vod_id, sid) source must exist, and when nid != 0 the (vod_id, sid, nid)
// play URL must also exist; nid == 0 passes on the source alone.
type memRouter struct {
	mu      sync.Mutex
	sources map[[2]int]bool
	urls    map[[3]int]bool
}

func newMemRouter() *memRouter {
	return &memRouter{sources: make(map[[2]int]bool), urls: make(map[[3]int]bool)}
}

func (r *memRouter) addSource(vodID, sid int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sources[[2]int{vodID, sid}] = true
}

func (r *memRouter) addURL(vodID, sid, nid int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.urls[[3]int{vodID, sid, nid}] = true
}

func (r *memRouter) RouteExists(_ context.Context, vodID, sid, nid int) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.sources[[2]int{vodID, sid}] {
		return false, nil
	}
	return nid == 0 || r.urls[[3]int{vodID, sid, nid}], nil
}

// incrCall is one recorded CounterBuffer::incr invocation.
type incrCall struct {
	name, member, field string
	by                  int
}

// memCounters records every Incr call for later assertion.
type memCounters struct {
	mu   sync.Mutex
	incs []incrCall
}

func (c *memCounters) Incr(_ context.Context, name, member, field string, by int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.incs = append(c.incs, incrCall{name: name, member: member, field: field, by: by})
	return nil
}

func (c *memCounters) snapshot() []incrCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]incrCall, len(c.incs))
	copy(out, c.incs)
	return out
}

// memIPStore records every Remember call (member -> remembered IP).
type memIPStore struct {
	mu   sync.Mutex
	seen map[string]string
}

func newMemIPStore() *memIPStore {
	return &memIPStore{seen: make(map[string]string)}
}

func (s *memIPStore) Remember(_ context.Context, member, ip string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen[member] = ip
	return nil
}

func (s *memIPStore) get(member string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ip, ok := s.seen[member]
	return ip, ok
}

func (s *memIPStore) empty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.seen) == 0
}

// ——— test harness ———

// harness wires a fresh adapter + service over independent fakes and mounts the
// two routes, so each test starts from a clean limiter/counter/ip state.
type harness struct {
	api      *Api
	router   *gin.Engine
	routes   *memRouter
	counters *memCounters
	ips      *memIPStore
}

func newHarness() *harness {
	gin.SetMode(gin.TestMode)
	routes := newMemRouter()
	counters := &memCounters{}
	ips := newMemIPStore()
	svc := playfailreport.New(newMemLimiter(), routes, counters, ips)
	api := NewApi(svc)
	engine := gin.New()
	InitPlayFailRouter(engine.Group("/api"), api)
	return &harness{api: api, router: engine, routes: routes, counters: counters, ips: ips}
}

// post issues a POST to /api + path with the given JSON body. Every request
// shares the default httptest.RemoteAddr (192.0.2.1), so consecutive requests
// are the "same client IP" the acceptance needs.
func (h *harness) post(path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.router.ServeHTTP(w, req)
	return w
}

// errorBody decodes the failure envelope {"status":"error","error":…,…}.
func errorBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode error body %q: %v", w.Body.String(), err)
	}
	return m
}

// ——— TestD02 / G03 acceptance (v11 cases.tsv TestD02/G03, V15334/V15926) ———

// TestD02 is the domain-02 HTTP entry for this slice. G03 holds the 「播放失败
// 限流与重放」 acceptance so `go test -run '^TestD02$'` selects every case
// below instead of silently matching zero tests.
func TestD02(t *testing.T) {
	t.Run("G03", func(t *testing.T) {
		t.Run("V15334_same_ip_same_route_second_fail_too_many_requests", testTopLevelSecondFailTooManyRequests)
		t.Run("V15334_switch_increments_switch_count_not_fail_count", testSwitchIncrementsSwitchCount)
		t.Run("V15334_missing_nid_validation_failed", testMissingNidValidationFailed)
		t.Run("V15926_legacy_converges_on_shared_report", testLegacyConverges)
		t.Run("V15926_legacy_path_vod_id_wins_over_body", testLegacyPathWins)
		t.Run("V15926_legacy_sid_out_of_range_validation_failed", testLegacySidOutOfRange)
		t.Run("V15926_legacy_non_digit_id_404", testLegacyNonDigitID)
		t.Run("V15334_unknown_key_validation_failed", testUnknownKeyValidationFailed)
	})
}

// testTopLevelSecondFailTooManyRequests asserts the per-route window over HTTP:
// the same IP reporting fail for the same (vod,sid,nid) succeeds once (204) and
// then returns 429 too_many_requests with the v11 error envelope + Retry-After.
func testTopLevelSecondFailTooManyRequests(t *testing.T) {
	h := newHarness()
	h.routes.addSource(1, 2)
	h.routes.addURL(1, 2, 3)

	body := `{"vod_id":1,"sid":2,"nid":3,"event":"fail"}`

	w1 := h.post("/play-fails", body)
	if w1.Code != http.StatusNoContent {
		t.Fatalf("first report status = %d, want 204 (body=%s)", w1.Code, w1.Body.String())
	}

	w2 := h.post("/play-fails", body)
	if w2.Code != http.StatusTooManyRequests {
		t.Fatalf("second report status = %d, want 429 (body=%s)", w2.Code, w2.Body.String())
	}
	e := errorBody(t, w2)
	if e["status"] != "error" || e["error"] != "too_many_requests" {
		t.Fatalf("second report envelope = %v, want error/too_many_requests", e)
	}
	if e["trace_id"] == "" || w2.Header().Get("X-Trace-Id") != e["trace_id"] {
		t.Fatalf("trace_id mismatch: header=%q body=%v", w2.Header().Get("X-Trace-Id"), e["trace_id"])
	}
	if w2.Header().Get("Retry-After") == "" {
		t.Fatal("429 must carry a Retry-After header")
	}

	// Only the first report wrote a counter (fail_count) and remembered the IP;
	// the rejected second report must not have produced any extra write.
	incs := h.counters.snapshot()
	if len(incs) != 1 || incs[0].member != "1:2:3" || incs[0].field != "fail_count" || incs[0].by != 1 {
		t.Fatalf("counter writes = %+v, want exactly one fail_count+1 for 1:2:3", incs)
	}
	if ip, ok := h.ips.get("1:2:3"); !ok || ip != "192.0.2.1" {
		t.Fatalf("remembered IP = %q (ok=%v), want 192.0.2.1", ip, ok)
	}
}

// testSwitchIncrementsSwitchCount asserts event=switch over HTTP increments
// switch_count and does NOT increment fail_count or remember the IP.
func testSwitchIncrementsSwitchCount(t *testing.T) {
	h := newHarness()
	h.routes.addSource(5, 2)
	h.routes.addURL(5, 2, 3)

	w := h.post("/play-fails", `{"vod_id":5,"sid":2,"nid":3,"event":"switch"}`)
	if w.Code != http.StatusNoContent {
		t.Fatalf("switch report status = %d, want 204 (body=%s)", w.Code, w.Body.String())
	}

	incs := h.counters.snapshot()
	if len(incs) != 1 {
		t.Fatalf("counter writes = %+v, want exactly one", incs)
	}
	got := incs[0]
	if got.member != "5:2:3" || got.field != "switch_count" || got.by != 1 || got.name != playfailreport.CounterName {
		t.Fatalf("counter write = %+v, want name=%q member=5:2:3 field=switch_count by=1", got, playfailreport.CounterName)
	}
	if !h.ips.empty() {
		t.Fatal("switch event must not remember last_fail_ip")
	}
}

// testMissingNidValidationFailed asserts the negative case over HTTP: nid points
// at a play URL that does not exist for an otherwise-existing source, so the
// report is rejected with validation_failed (422) and writes nothing.
func testMissingNidValidationFailed(t *testing.T) {
	h := newHarness()
	h.routes.addSource(9, 1) // source exists, but no play URL for nid=3

	w := h.post("/play-fails", `{"vod_id":9,"sid":1,"nid":3,"event":"fail"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing-episode report status = %d, want 422 (body=%s)", w.Code, w.Body.String())
	}
	e := errorBody(t, w)
	if e["error"] != "validation_failed" {
		t.Fatalf("missing-episode envelope = %v, want validation_failed", e)
	}
	if len(h.counters.snapshot()) != 0 {
		t.Fatal("missing-episode report must not write a counter")
	}
	if !h.ips.empty() {
		t.Fatal("missing-episode report must not remember last_fail_ip")
	}
}

// testLegacyConverges asserts the deprecated entry converges on the same report
// pipeline: POST /api/vods/9/play-fail with {sid,nid,event} writes the same
// fail_count member (9:sid:nid) as the top-level entry would.
func testLegacyConverges(t *testing.T) {
	h := newHarness()
	h.routes.addSource(9, 2)
	h.routes.addURL(9, 2, 3)

	w := h.post("/vods/9/play-fail", `{"sid":2,"nid":3,"event":"fail"}`)
	if w.Code != http.StatusNoContent {
		t.Fatalf("legacy report status = %d, want 204 (body=%s)", w.Code, w.Body.String())
	}

	incs := h.counters.snapshot()
	if len(incs) != 1 || incs[0].member != "9:2:3" || incs[0].field != "fail_count" {
		t.Fatalf("legacy counter writes = %+v, want exactly one fail_count+1 for 9:2:3", incs)
	}
	if ip, ok := h.ips.get("9:2:3"); !ok || ip != "192.0.2.1" {
		t.Fatalf("legacy remembered IP = %q (ok=%v), want 192.0.2.1", ip, ok)
	}
}

// testLegacyPathWins asserts the path vod_id overrides any body vod_id (v11
// array_merge order), so a client cannot spoof the reported vod_id.
func testLegacyPathWins(t *testing.T) {
	h := newHarness()
	h.routes.addSource(2, 1)
	h.routes.addURL(2, 1, 0)

	w := h.post("/vods/2/play-fail", `{"vod_id":999,"sid":1,"nid":0,"event":"fail"}`)
	if w.Code != http.StatusNoContent {
		t.Fatalf("legacy report status = %d, want 204 (body=%s)", w.Code, w.Body.String())
	}
	incs := h.counters.snapshot()
	if len(incs) != 1 || incs[0].member != "2:1:0" {
		t.Fatalf("legacy counter writes = %+v, want member 2:1:0 (path must win over body 999)", incs)
	}
}

// testLegacySidOutOfRange asserts the legacy VodPlayFailValidate range caps: a
// sid > 255 is rejected 422 (the top-level entry has no such cap in v11).
func testLegacySidOutOfRange(t *testing.T) {
	h := newHarness()

	w := h.post("/vods/1/play-fail", `{"sid":256,"nid":3,"event":"fail"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("legacy sid=256 status = %d, want 422 (body=%s)", w.Code, w.Body.String())
	}
	if e := errorBody(t, w); e["error"] != "validation_failed" {
		t.Fatalf("legacy sid=256 envelope = %v, want validation_failed", e)
	}
	if len(h.counters.snapshot()) != 0 {
		t.Fatal("legacy out-of-range sid must not write a counter")
	}
}

// testLegacyNonDigitID asserts a non-digit :id segment is a route miss (404),
// mirroring v11's `\d+` route pattern.
func testLegacyNonDigitID(t *testing.T) {
	h := newHarness()

	w := h.post("/vods/abc/play-fail", `{"sid":1,"nid":3,"event":"fail"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("legacy non-digit id status = %d, want 404 (body=%s)", w.Code, w.Body.String())
	}
	if e := errorBody(t, w); e["error"] != "not_found" {
		t.Fatalf("legacy non-digit id envelope = %v, want not_found", e)
	}
}

// testUnknownKeyValidationFailed asserts the shared report() unknown-key
// rejection surfaces as 422 over HTTP.
func testUnknownKeyValidationFailed(t *testing.T) {
	h := newHarness()

	w := h.post("/play-fails", `{"vod_id":1,"sid":1,"nid":3,"event":"fail","foo":1}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown-key report status = %d, want 422 (body=%s)", w.Code, w.Body.String())
	}
	if e := errorBody(t, w); e["error"] != "validation_failed" {
		t.Fatalf("unknown-key envelope = %v, want validation_failed", e)
	}
	if len(h.counters.snapshot()) != 0 {
		t.Fatal("unknown-key report must not write a counter")
	}
}
