package playfailreport

import (
	"context"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/playfail"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ——— in-memory fakes (synthetic values only; no DB / Valkey / network) ———

// memLimiter implements v11 SocialRateLimiter::assert fixed-window semantics:
// max<=0 or window<=0 is unlimited; otherwise the Nth call for the same
// (domain, identity) succeeds while N <= max and fails afterwards. It has no
// TTL expiry (a single test never crosses a 300s window), so the window only
// ever grows — the same behaviour the cards slice's countingLimiter relies on.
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
		return ErrTooManyRequests
	}
	return nil
}

func (l *memLimiter) count(domain, identity string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.counts[domain+":"+identity]
}

// memRouter implements Router over a synthetic route set, reproducing the v11
// routeExists predicate exactly: the (vod_id, sid) source must exist, and when
// nid != 0 the (vod_id, sid, nid) play URL must also exist. nid == 0 passes on
// the source alone.
type memRouter struct {
	mu      sync.Mutex
	sources map[[2]int]bool // (vod_id, sid)
	urls    map[[3]int]bool // (vod_id, sid, nid)
}

func newMemRouter() *memRouter {
	return &memRouter{
		sources: make(map[[2]int]bool),
		urls:    make(map[[3]int]bool),
	}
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

// newService wires a fresh Service over independent fakes so each test starts
// from a clean limiter/counter/ip state.
func newService() (*Service, *memLimiter, *memRouter, *memCounters, *memIPStore) {
	limiter := newMemLimiter()
	router := newMemRouter()
	counters := &memCounters{}
	ips := newMemIPStore()
	return New(limiter, router, counters, ips), limiter, router, counters, ips
}

// ——— TestD02 / G03 acceptance (v11 cases.tsv TestD02/G03) ———

// TestD02 is the domain-02 integration entry for this slice. G03 holds the
// 「播放失败限流与重放」 acceptance so `go test -run '^TestD02$'` selects
// every case below instead of silently matching zero tests.
func TestD02(t *testing.T) {
	t.Run("G03", func(t *testing.T) {
		t.Run("same_ip_same_route_second_fail_too_many_requests", testSameRouteSecondFailTooManyRequests)
		t.Run("switch_event_increments_switch_count_not_fail_count", testSwitchIncrementsSwitchCount)
		t.Run("nid_pointing_to_missing_episode_validation_failed", testMissingNidValidationFailed)
		t.Run("nid_zero_checks_sid_only", testNidZeroChecksSidOnly)
		t.Run("db_router_route_exists_nid_zero_checks_sid_only", testDBRouterRouteExists)
	})
}

// testSameRouteSecondFailTooManyRequests asserts the per-route window: the
// same IP reporting fail for the same (vod,sid,nid) succeeds once and then
// returns too_many_requests (429) — the 300s/1 per-route limit, not the 60s/30
// generic IP limit (two reports is well below 30).
func testSameRouteSecondFailTooManyRequests(t *testing.T) {
	svc, limiter, router, counters, ips := newService()
	router.addSource(1, 2)
	router.addURL(1, 2, 3)

	r := playfail.Report{VodID: 1, SID: 2, NID: 3, Event: playfail.EventFail}
	ctx := context.Background()

	if err := svc.Report(ctx, "192.168.1.1", r); err != nil {
		t.Fatalf("first fail report = %v, want nil", err)
	}
	if err := svc.Report(ctx, "192.168.1.1", r); err == nil {
		t.Fatal("second fail report = nil, want too_many_requests")
	} else if got := Code(err); got != CodeTooManyRequests {
		t.Fatalf("second fail report code = %q, want %q", got, CodeTooManyRequests)
	}

	// The route limit is what fired: the route identity was counted twice while
	// the generic IP identity is still far below 30.
	if got := limiter.count(DomainRoute, "ip:192.168.1.1:1:2:3"); got != 2 {
		t.Fatalf("route limit count = %d, want 2", got)
	}

	// Only the first report wrote a counter (fail_count) and remembered the IP;
	// the rejected second report must not have produced any extra write.
	incs := counters.snapshot()
	if len(incs) != 1 || incs[0].member != "1:2:3" || incs[0].field != "fail_count" || incs[0].by != 1 {
		t.Fatalf("counter writes = %+v, want exactly one fail_count+1 for 1:2:3", incs)
	}
	if ip, ok := ips.get("1:2:3"); !ok || ip != "192.168.1.1" {
		t.Fatalf("remembered IP = %q (ok=%v), want 192.168.1.1", ip, ok)
	}
}

// testSwitchIncrementsSwitchCount asserts that event=switch increments
// switch_count and does NOT increment fail_count or remember the IP.
func testSwitchIncrementsSwitchCount(t *testing.T) {
	svc, _, router, counters, ips := newService()
	router.addSource(5, 2)
	router.addURL(5, 2, 3)

	r := playfail.Report{VodID: 5, SID: 2, NID: 3, Event: playfail.EventSwitch}

	if err := svc.Report(context.Background(), "10.0.0.1", r); err != nil {
		t.Fatalf("switch report = %v, want nil", err)
	}

	incs := counters.snapshot()
	if len(incs) != 1 {
		t.Fatalf("counter writes = %+v, want exactly one", incs)
	}
	got := incs[0]
	if got.member != "5:2:3" || got.field != "switch_count" || got.by != 1 || got.name != CounterName {
		t.Fatalf("counter write = %+v, want name=%q member=5:2:3 field=switch_count by=1", got, CounterName)
	}
	if _, ok := ips.get("5:2:3"); ok {
		t.Fatal("switch event must not remember last_fail_ip")
	}
}

// testMissingNidValidationFailed asserts the negative case: nid points at a
// play URL that does not exist for an otherwise-existing source, so the report
// is rejected with validation_failed (422) and writes nothing.
func testMissingNidValidationFailed(t *testing.T) {
	svc, _, router, counters, ips := newService()
	router.addSource(9, 1) // source exists, but no play URL for nid=3

	r := playfail.Report{VodID: 9, SID: 1, NID: 3, Event: playfail.EventFail}

	err := svc.Report(context.Background(), "10.0.0.2", r)
	if err == nil {
		t.Fatal("report for missing episode = nil, want validation_failed")
	}
	if got := Code(err); got != CodeValidationFailed {
		t.Fatalf("report code = %q, want %q (err=%v)", got, CodeValidationFailed, err)
	}

	if len(counters.snapshot()) != 0 {
		t.Fatal("missing-episode report must not write a counter")
	}
	if _, ok := ips.get("9:1:3"); ok {
		t.Fatal("missing-episode report must not remember last_fail_ip")
	}
}

// testNidZeroChecksSidOnly asserts routeExists' nid=0 semantics: a whole-line
// report (nid=0) passes when only the (vod_id,sid) source exists, with no
// (vod_id,sid,0) play URL required.
func testNidZeroChecksSidOnly(t *testing.T) {
	svc, _, router, counters, _ := newService()
	router.addSource(7, 4) // no addURL(7,4,0)

	r := playfail.Report{VodID: 7, SID: 4, NID: 0, Event: playfail.EventFail}

	if err := svc.Report(context.Background(), "10.1.1.1", r); err != nil {
		t.Fatalf("whole-line report = %v, want nil", err)
	}
	incs := counters.snapshot()
	if len(incs) != 1 || incs[0].member != "7:4:0" || incs[0].field != "fail_count" {
		t.Fatalf("counter writes = %+v, want fail_count for 7:4:0", incs)
	}
}

// testDBRouterRouteExists exercises the production DBRouter predicate against
// synthetic SQLite tables mirroring v11 vod_play_source/vod_play_url: an
// existing source passes nid=0 without any play-url row; a missing source or a
// missing nid fails.
func testDBRouterRouteExists(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, stmt := range []string{
		`CREATE TABLE vod_play_source (vod_id INTEGER NOT NULL, sid INTEGER NOT NULL)`,
		`CREATE TABLE vod_play_url (vod_id INTEGER NOT NULL, sid INTEGER NOT NULL, nid INTEGER NOT NULL)`,
		`INSERT INTO vod_play_source (vod_id, sid) VALUES (7, 4)`,
		`INSERT INTO vod_play_url (vod_id, sid, nid) VALUES (7, 4, 3)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("setup: %v", err)
		}
	}
	router := NewDBRouter(db)
	ctx := context.Background()
	cases := []struct {
		name            string
		vodID, sid, nid int
		want            bool
	}{
		{"nid zero source exists", 7, 4, 0, true},
		{"existing nid", 7, 4, 3, true},
		{"missing nid", 7, 4, 9, false},
		{"missing sid", 7, 5, 0, false},
		{"missing vod", 99, 4, 3, false},
	}
	for _, tc := range cases {
		got, err := router.RouteExists(ctx, tc.vodID, tc.sid, tc.nid)
		if err != nil {
			t.Fatalf("%s: RouteExists error: %v", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("%s: RouteExists(%d,%d,%d) = %v, want %v", tc.name, tc.vodID, tc.sid, tc.nid, got, tc.want)
		}
	}
}

// ——— unit tests ———

func TestCode(t *testing.T) {
	if got := Code(ErrValidationFailed); got != CodeValidationFailed {
		t.Fatalf("Code(ErrValidationFailed) = %q, want %q", got, CodeValidationFailed)
	}
	if got := Code(ErrTooManyRequests); got != CodeTooManyRequests {
		t.Fatalf("Code(ErrTooManyRequests) = %q, want %q", got, CodeTooManyRequests)
	}
	if got := Code(nil); got != "" {
		t.Fatalf("Code(nil) = %q, want empty", got)
	}
	if got := Code(context.Canceled); got != "" {
		t.Fatalf("Code(non-Error) = %q, want empty", got)
	}
}

func TestRateLimitBucket(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"192.168.1.1", "192.168.1.1"},           // IPv4 unchanged
		{"10.0.0.1", "10.0.0.1"},                 // IPv4 unchanged
		{"::ffff:192.168.1.1", "192.168.1.1"},    // IPv4-mapped unmapped
		{"::ffff:10.0.0.1", "10.0.0.1"},          // IPv4-mapped unmapped
		{"2001:db8::1", "20010db800000000::/64"}, // IPv6 -> first 64 bits
		{"fe80::1", "fe80000000000000::/64"},     // IPv6 -> first 64 bits
		{"not-an-ip", "not-an-ip"},               // invalid unchanged
		{"", ""},                                 // invalid unchanged
	}
	for _, tc := range cases {
		if got := RateLimitBucket(tc.in); got != tc.want {
			t.Errorf("RateLimitBucket(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestRateLimitOrderingPrecedesRouteCheck(t *testing.T) {
	// v11 report() asserts both rate limits before routeExists, so an over-limit
	// identity gets too_many_requests (429) even when the route does not exist —
	// the route check is never reached.
	svc, _, router, counters, _ := newService()
	// No source at all: route would be invalid, but the per-route limit fires
	// first on the second identical report.
	router.addSource(3, 1)
	router.addURL(3, 1, 1)

	r := playfail.Report{VodID: 3, SID: 1, NID: 1, Event: playfail.EventFail}
	ctx := context.Background()

	if err := svc.Report(ctx, "10.9.9.9", r); err != nil {
		t.Fatalf("first report = %v, want nil", err)
	}

	// Second report: generic IP limit is 2/30 (fine), route limit is 2/1 -> 429.
	err := svc.Report(ctx, "10.9.9.9", r)
	if err == nil || Code(err) != CodeTooManyRequests {
		t.Fatalf("second report = %v (code %q), want too_many_requests", err, Code(err))
	}
	if len(counters.snapshot()) != 1 {
		t.Fatalf("counter writes = %d, want 1 (rejected report must not write)", len(counters.snapshot()))
	}
}
