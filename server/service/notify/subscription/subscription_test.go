package subscription

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func ctx() context.Context { return context.Background() }

func newSvc(store Store) *Service { return New(store) }

// fixedClock returns a controllable clock for deterministic timestamps.
func fixedClock(t *testing.T, start time.Time) (*MemoryStore, *time.Time) {
	t.Helper()
	store := NewMemoryStore()
	now := start
	store.now = func() time.Time { return now }
	return store, &now
}

func TestCodeHelper(t *testing.T) {
	if Code(ErrPushEndpointBlocked) != CodePushEndpointBlocked {
		t.Fatalf("Code(ErrPushEndpointBlocked) = %q, want %q", Code(ErrPushEndpointBlocked), CodePushEndpointBlocked)
	}
	if Code(nil) != "" {
		t.Fatal("Code(nil) must be empty")
	}
	if Code(errors.New("boom")) != "" {
		t.Fatal("unknown error must map to empty code")
	}
}

// --- G.3 重放·幂等订阅 ---

func TestSubscribeIdempotentUpsert(t *testing.T) {
	store, now := fixedClock(t, time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC))
	svc := newSvc(store)
	ep := "https://push.example.com/fcm/send/abc"

	if err := svc.Subscribe(ctx(), 0, ep, "p256dh-1", "auth-1", "ua-1"); err != nil {
		t.Fatalf("first Subscribe: %v", err)
	}
	first := store.Snapshot()
	if len(first) != 1 {
		t.Fatalf("after first subscribe: %d rows, want 1", len(first))
	}
	id := first[0].ID
	created := first[0].CreatedAt

	*now = now.Add(time.Hour)
	if err := svc.Subscribe(ctx(), 0, ep, "p256dh-2", "auth-2", "ua-2"); err != nil {
		t.Fatalf("second Subscribe: %v", err)
	}

	rows := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("repeat subscribe produced %d rows, want 1 (no second row)", len(rows))
	}
	r := rows[0]
	if r.ID != id {
		t.Fatalf("id changed on refresh: %d -> %d, want unchanged", id, r.ID)
	}
	if !r.CreatedAt.Equal(created) {
		t.Fatalf("created_at changed on refresh: %v -> %v, want unchanged", created, r.CreatedAt)
	}
	if r.P256DH != "p256dh-2" || r.Auth != "auth-2" || r.UserAgent != "ua-2" {
		t.Fatalf("refresh did not update p256dh/auth/user_agent: %+v", r)
	}
	if !r.UpdatedAt.After(created) {
		t.Fatalf("updated_at not advanced on refresh: %v (created %v)", r.UpdatedAt, created)
	}
}

// --- G.6 反例·SSRF 与协议 ---

func TestSubscribeEndpointBlocked(t *testing.T) {
	blocked := []string{
		"http://push.example.com/x", // non-https scheme
		"ftp://push.example.com/x",  // non-https scheme
		"example.com",               // no scheme
		"https://",                  // empty host
		"",                          // empty
		"https://127.0.0.1/x",       // loopback v4
		"https://10.0.0.1/x",        // private v4
		"https://172.16.0.5/x",      // private v4 (172.16/12)
		"https://192.168.1.1/x",     // private v4
		"https://169.254.169.254/x", // link-local metadata
		"https://100.64.0.1/x",      // CGNAT shared space
		"https://198.18.0.1/x",      // RFC 2544 benchmark
		"https://0.0.0.0/x",         // "this" network
		"https://224.0.0.1/x",       // multicast
		"https://240.0.0.1/x",       // reserved
		"https://[::1]/x",           // IPv6 loopback
		"https://[fe80::1]/x",       // IPv6 link-local
		"https://[fc00::1]/x",       // IPv6 ULA
		"https://2130706433/x",      // decimal integer literal (127.0.0.1)
		"https://0x7f.0.0.1/x",      // hex segment literal
		"https://010.0.0.1/x",       // octal segment literal
		"https://10.0.0/x",          // 3-segment dotted decimal
	}
	for _, ep := range blocked {
		store := NewMemoryStore()
		svc := newSvc(store)
		err := svc.Subscribe(ctx(), 0, ep, "p", "a", "ua")
		if Code(err) != CodePushEndpointBlocked {
			t.Errorf("Subscribe(%q) code = %q, want %q (err=%v)", ep, Code(err), CodePushEndpointBlocked, err)
		}
		if got := len(store.Snapshot()); got != 0 {
			t.Errorf("Subscribe(%q) wrote %d row(s), want 0 (blocked before write)", ep, got)
		}
	}

	allowed := []string{
		"https://push.example.com/x",
		"https://fcm.googleapis.com/fcm/send/xyz",
		"https://updates.push.services.mozilla.com/wpush/v2/xyz",
		"https://sub.example.com:8443/x",
	}
	for _, ep := range allowed {
		store := NewMemoryStore()
		svc := newSvc(store)
		if err := svc.Subscribe(ctx(), 0, ep, "p", "a", "ua"); err != nil {
			t.Errorf("Subscribe(%q) unexpected error: %v", ep, err)
		}
		if got := len(store.Snapshot()); got != 1 {
			t.Errorf("Subscribe(%q) wrote %d row(s), want 1", ep, got)
		}
	}
}

// --- MAX_PER_USER 配额淘汰 ---

func TestSubscribeMaxPerUserEviction(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(store)
	for i := 0; i < MaxPerUser; i++ {
		ep := fmt.Sprintf("https://push.example.com/sub/%d", i)
		if err := svc.Subscribe(ctx(), 7, ep, "p", "a", "ua"); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}

	if err := svc.Subscribe(ctx(), 7, "https://push.example.com/sub/new", "p", "a", "ua"); err != nil {
		t.Fatalf("11th subscribe: %v", err)
	}

	rows := store.Snapshot()
	if len(rows) != MaxPerUser {
		t.Fatalf("after 11 subscribes: %d rows, want %d", len(rows), MaxPerUser)
	}
	for _, r := range rows {
		if r.Endpoint == "https://push.example.com/sub/0" {
			t.Fatalf("oldest subscription (sub/0) was not evicted")
		}
	}
	foundNew := false
	for _, r := range rows {
		if r.Endpoint == "https://push.example.com/sub/new" {
			foundNew = true
		}
	}
	if !foundNew {
		t.Fatal("new subscription missing after eviction")
	}
}

// Guests (user_id=0) share one id and are not capped: repeated distinct
// endpoints for user 0 never trigger eviction (they are all distinct keys).
func TestSubscribeGuestNotCapped(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(store)
	for i := 0; i < MaxPerUser+2; i++ {
		ep := fmt.Sprintf("https://push.example.com/guest/%d", i)
		if err := svc.Subscribe(ctx(), 0, ep, "p", "a", "ua"); err != nil {
			t.Fatalf("guest subscribe %d: %v", i, err)
		}
	}
	if got := len(store.Snapshot()); got != MaxPerUser+2 {
		t.Fatalf("guest rows = %d, want %d (no cap)", got, MaxPerUser+2)
	}
}

// --- user_agent 截断 ---

func TestSubscribeUserAgentTruncated(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(store)
	longUA := strings.Repeat("a", 300)
	if err := svc.Subscribe(ctx(), 0, "https://push.example.com/x", "p", "a", longUA); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	rows := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if got := len([]rune(rows[0].UserAgent)); got != UserAgentColLen {
		t.Fatalf("stored user_agent length = %d runes, want %d", got, UserAgentColLen)
	}
	if rows[0].UserAgent != strings.Repeat("a", UserAgentColLen) {
		t.Fatalf("stored user_agent = %q, want %d 'a's", rows[0].UserAgent, UserAgentColLen)
	}
}

// --- 191 前缀唯一键（文档化行为差异） ---

func TestEndpointKey191Collision(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(store)
	// Two distinct endpoints that share their first 191 characters collide on
	// uk_user_endpoint(user_id, endpoint(191)) and refresh one row in place.
	prefix := "https://push.example.com/" + strings.Repeat("a", 191)
	ep1 := prefix + "1"
	ep2 := prefix + "2"

	if err := svc.Subscribe(ctx(), 0, ep1, "p1", "a1", "ua1"); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := svc.Subscribe(ctx(), 0, ep2, "p2", "a2", "ua2"); err != nil {
		t.Fatalf("second: %v", err)
	}

	rows := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("191-prefix collision produced %d rows, want 1", len(rows))
	}
	r := rows[0]
	if r.Endpoint != ep1 {
		t.Fatalf("endpoint = %q, want original %q (endpoint not in duplicate() update list)", r.Endpoint, ep1)
	}
	if r.P256DH != "p2" || r.Auth != "a2" || r.UserAgent != "ua2" {
		t.Fatalf("collision did not refresh p256dh/auth/user_agent: %+v", r)
	}
}

// TestSubscribeExactFindIndependentOfPrefixKey reproduces the v11 divergence
// between the exact-endpoint look-up used for member-cap eviction and the
// (user_id, endpoint(191)) unique key used for the upsert. When a member is at
// MaxPerUser and the new endpoint collides on the 191-prefix with an existing
// row (but differs in the full string), the exact Find misses, the oldest row
// is evicted, yet the upsert refreshes the colliding row in place instead of
// inserting. Net: one fewer row, no duplicate, and the colliding row keeps its
// original endpoint (endpoint is not in v11 duplicate() update list).
func TestSubscribeExactFindIndependentOfPrefixKey(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(store)

	const uid = int64(7)
	prefix := "https://push.example.com/" + strings.Repeat("a", 191)
	// 9 distinct short endpoints occupy ids 1..9.
	for i := 0; i < MaxPerUser-1; i++ {
		ep := fmt.Sprintf("https://push.example.com/short/%d", i)
		if err := svc.Subscribe(ctx(), uid, ep, "p", "a", "ua"); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}
	// The 10th (newest) row has a long endpoint sharing the 191-prefix.
	existing := prefix + "OLD"
	if err := svc.Subscribe(ctx(), uid, existing, "p-old", "a-old", "ua-old"); err != nil {
		t.Fatalf("seed existing: %v", err)
	}
	if got := len(store.Snapshot()); got != MaxPerUser {
		t.Fatalf("seed rows = %d, want %d", got, MaxPerUser)
	}

	// A new endpoint sharing the 191-prefix with `existing` but differing in
	// the full string: the exact Find misses, so eviction runs, but the upsert
	// collides on the prefix key and refreshes in place (no insert).
	colliding := prefix + "NEW"
	if err := svc.Subscribe(ctx(), uid, colliding, "p-new", "a-new", "ua-new"); err != nil {
		t.Fatalf("colliding subscribe: %v", err)
	}

	rows := store.Snapshot()
	if len(rows) != MaxPerUser-1 {
		t.Fatalf("rows after prefix-collision at cap = %d, want %d (oldest evicted, no insert)", len(rows), MaxPerUser-1)
	}
	// The evicted row is the oldest (lowest id), not the colliding row.
	for _, r := range rows {
		if r.Endpoint == "https://push.example.com/short/0" {
			t.Fatalf("oldest subscription (short/0) not evicted")
		}
	}
	// The colliding row keeps its original endpoint but is refreshed in place.
	found := false
	for _, r := range rows {
		if r.Endpoint == existing {
			found = true
			if r.P256DH != "p-new" || r.Auth != "a-new" || r.UserAgent != "ua-new" {
				t.Fatalf("colliding row not refreshed in place: %+v", r)
			}
		}
	}
	if !found {
		t.Fatalf("colliding row (%q) missing after upsert", existing)
	}
}

func TestEndpointKey191(t *testing.T) {
	short := "https://push.example.com/x"
	if got := endpointKey191(short); got != short {
		t.Fatalf("endpointKey191(short) = %q, want %q", got, short)
	}
	long := strings.Repeat("a", 250)
	got := endpointKey191(long)
	if len([]rune(got)) != EndpointKeyLen {
		t.Fatalf("endpointKey191(long) length = %d, want %d", len([]rune(got)), EndpointKeyLen)
	}
	if got != strings.Repeat("a", EndpointKeyLen) {
		t.Fatalf("endpointKey191(long) = %q, want first %d runes", got, EndpointKeyLen)
	}
}

// --- SSRF 判定单元测试 ---

func TestIsBlockedIP(t *testing.T) {
	blocked := []string{
		"0.0.0.0", "10.0.0.1", "100.64.0.1", "127.0.0.1", "169.254.169.254",
		"172.16.0.1", "172.31.255.255", "192.168.0.1", "198.18.0.1", "224.0.0.1",
		"240.0.0.1", "255.255.255.255",
		"::", "::1", "fe80::1", "fc00::1", "ff00::1",
		"::ffff:10.0.0.1",   // IPv4-mapped private
		"64:ff9b::10.0.0.1", // NAT64 embedded private
	}
	allowed := []string{
		"8.8.8.8", "1.1.1.1", "93.184.216.34",
		"2001:4860:4860::8888", "2606:4700:4700::1111",
	}
	for _, s := range blocked {
		a, err := netip.ParseAddr(s)
		if err != nil {
			t.Fatalf("bad test addr %q: %v", s, err)
		}
		if !isBlockedIP(a) {
			t.Errorf("isBlockedIP(%q) = false, want true", s)
		}
	}
	for _, s := range allowed {
		a, err := netip.ParseAddr(s)
		if err != nil {
			t.Fatalf("bad test addr %q: %v", s, err)
		}
		if isBlockedIP(a) {
			t.Errorf("isBlockedIP(%q) = true, want false", s)
		}
	}
}

func TestIsNonCanonicalIPLiteral(t *testing.T) {
	yes := []string{
		"0", "2130706433", "017700000001",
		"0x7f000001", "0X7F000001",
		"0x7f.0.0.1", "010.0.0.1", "10.0.0", "1.2.3",
	}
	no := []string{
		"example.com", "push.example.com",
		"10.0.0.1", "::1", "10.0.0.0.1", "a.b.c.d", "1.2.3.4",
	}
	for _, s := range yes {
		if !isNonCanonicalIPLiteral(s) {
			t.Errorf("isNonCanonicalIPLiteral(%q) = false, want true", s)
		}
	}
	for _, s := range no {
		if isNonCanonicalIPLiteral(s) {
			t.Errorf("isNonCanonicalIPLiteral(%q) = true, want false", s)
		}
	}
}

// failStore wraps a working MemoryStore and injects a failure into one
// specific method, to pin the failure-path contract of Service.storeOne: the
// Store is the persistence boundary, so a persistence failure must surface to
// the caller (mapped to 500 by the HTTP adapter) — never be swallowed, never
// panic. Every non-failing method delegates to the embedded MemoryStore.
type failStore struct {
	*MemoryStore
	failFind   error
	failCount  error
	failEvict  error
	failUpsert error
}

func (f *failStore) Find(ctx context.Context, userID int64, endpoint string) (*Subscription, bool, error) {
	if f.failFind != nil {
		return nil, false, f.failFind
	}
	return f.MemoryStore.Find(ctx, userID, endpoint)
}

func (f *failStore) CountByUser(ctx context.Context, userID int64) (int, error) {
	if f.failCount != nil {
		return 0, f.failCount
	}
	return f.MemoryStore.CountByUser(ctx, userID)
}

func (f *failStore) EvictOldest(ctx context.Context, userID int64, n int) (int, error) {
	if f.failEvict != nil {
		return 0, f.failEvict
	}
	return f.MemoryStore.EvictOldest(ctx, userID, n)
}

func (f *failStore) Upsert(ctx context.Context, sub Subscription) (*Subscription, bool, error) {
	if f.failUpsert != nil {
		return nil, false, f.failUpsert
	}
	return f.MemoryStore.Upsert(ctx, sub)
}

// TestStoreErrorsPropagate pins the failure-path regression for storeOne: a
// persistence failure from any Store method (Find / CountByUser / EvictOldest
// / Upsert) must surface to Subscribe's caller, and the service must not write
// past a failed eviction. This is the DB-down path of the dedup rule; it is
// exercised by no other test because the happy-path fixtures never return
// errors.
func TestStoreErrorsPropagate(t *testing.T) {
	sentinel := errors.New("subscription: synthetic store failure")

	t.Run("Find", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(), failFind: sentinel}
		if err := newSvc(f).Subscribe(ctx(), 8, "https://push.example.com/x", "p", "a", "ua"); !errors.Is(err, sentinel) {
			t.Fatalf("Subscribe error = %v, want sentinel", err)
		}
		if got := len(f.Snapshot()); got != 0 {
			t.Fatalf("wrote %d rows after Find failure, want 0", got)
		}
	})

	t.Run("CountByUser", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(), failCount: sentinel}
		if err := newSvc(f).Subscribe(ctx(), 8, "https://push.example.com/x", "p", "a", "ua"); !errors.Is(err, sentinel) {
			t.Fatalf("Subscribe error = %v, want sentinel", err)
		}
		if got := len(f.Snapshot()); got != 0 {
			t.Fatalf("wrote %d rows after CountByUser failure, want 0", got)
		}
	})

	t.Run("EvictOldest", func(t *testing.T) {
		seeds := make([]Subscription, MaxPerUser)
		for i := range seeds {
			seeds[i] = Subscription{
				ID:       int64(i + 1),
				UserID:   7,
				Endpoint: fmt.Sprintf("https://push.example.com/seed/%d", i),
			}
		}
		f := &failStore{MemoryStore: NewMemoryStore(seeds...), failEvict: sentinel}
		if err := newSvc(f).Subscribe(ctx(), 7, "https://push.example.com/new", "p", "a", "ua"); !errors.Is(err, sentinel) {
			t.Fatalf("Subscribe error = %v, want sentinel", err)
		}
		if got := len(f.Snapshot()); got != MaxPerUser {
			t.Fatalf("rows = %d, want %d (no eviction, no upsert after failed eviction)", got, MaxPerUser)
		}
	})

	t.Run("Upsert", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(), failUpsert: sentinel}
		if err := newSvc(f).Subscribe(ctx(), 8, "https://push.example.com/x", "p", "a", "ua"); !errors.Is(err, sentinel) {
			t.Fatalf("Subscribe error = %v, want sentinel", err)
		}
		if got := len(f.Snapshot()); got != 0 {
			t.Fatalf("wrote %d rows after Upsert failure, want 0", got)
		}
	})
}
