package ipblock

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// ---------------------------------------------------------------------------
// in-memory valkey double
// ---------------------------------------------------------------------------

type fakeValkey struct {
	mu      sync.Mutex
	entries map[string]string        // key -> JSON entry value
	active  map[string]struct{}      // active-set members (id strings)
	ttl     map[string]time.Duration // key -> ttl
	fail    func(method string) error

	smembersCalls int
	getCalls      int
}

func newFakeValkey() *fakeValkey {
	return &fakeValkey{
		entries: make(map[string]string),
		active:  make(map[string]struct{}),
		ttl:     make(map[string]time.Duration),
	}
}

func (f *fakeValkey) err(method string) error {
	if f.fail == nil {
		return nil
	}
	return f.fail(method)
}

func (f *fakeValkey) SMembers(_ context.Context, key string) *redis.StringSliceCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.smembersCalls++
	if err := f.err("smembers"); err != nil {
		return redis.NewStringSliceResult(nil, err)
	}
	if key != ActiveSetKey {
		return redis.NewStringSliceResult(nil, nil)
	}
	out := make([]string, 0, len(f.active))
	for id := range f.active {
		out = append(out, id)
	}
	sort.Strings(out)
	return redis.NewStringSliceResult(out, nil)
}

func (f *fakeValkey) SAdd(_ context.Context, key string, members ...interface{}) *redis.IntCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err("sadd"); err != nil {
		return redis.NewIntResult(0, err)
	}
	var added int64
	for _, m := range members {
		id := m.(string)
		if _, ok := f.active[id]; !ok {
			f.active[id] = struct{}{}
			added++
		}
	}
	return redis.NewIntResult(added, nil)
}

func (f *fakeValkey) SRem(_ context.Context, key string, members ...interface{}) *redis.IntCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err("srem"); err != nil {
		return redis.NewIntResult(0, err)
	}
	var removed int64
	for _, m := range members {
		id := m.(string)
		if _, ok := f.active[id]; ok {
			delete(f.active, id)
			removed++
		}
	}
	return redis.NewIntResult(removed, nil)
}

func (f *fakeValkey) Get(_ context.Context, key string) *redis.StringCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.getCalls++
	if err := f.err("get"); err != nil {
		return redis.NewStringResult("", err)
	}
	v, ok := f.entries[key]
	if !ok {
		return redis.NewStringResult("", redis.Nil)
	}
	return redis.NewStringResult(v, nil)
}

func (f *fakeValkey) Set(_ context.Context, key string, value interface{}, expiration time.Duration) *redis.StatusCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err("set"); err != nil {
		return redis.NewStatusResult("", err)
	}
	f.entries[key] = stringVal(value)
	f.ttl[key] = expiration
	return redis.NewStatusResult("OK", nil)
}

func stringVal(v interface{}) string {
	switch t := v.(type) {
	case string:
		return t
	case []byte:
		return string(t)
	default:
		return ""
	}
}

func (f *fakeValkey) Del(_ context.Context, keys ...string) *redis.IntCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err("del"); err != nil {
		return redis.NewIntResult(0, err)
	}
	var n int64
	for _, k := range keys {
		if _, ok := f.entries[k]; ok {
			delete(f.entries, k)
			delete(f.ttl, k)
			n++
		}
	}
	return redis.NewIntResult(n, nil)
}

// expireEntry simulates Valkey TTL expiry: the entry key is gone but its id may
// still be referenced by the active set.
func (f *fakeValkey) expireEntry(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.entries, key)
	delete(f.ttl, key)
}

func (f *fakeValkey) entry(key string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.entries[key]
	return v, ok
}

func (f *fakeValkey) inActive(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.active[id]
	return ok
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func fixedClock(layout string) func() time.Time {
	t, err := time.ParseInLocation(layout, "2026-09-21 10:00:00", time.UTC)
	if err != nil {
		panic(err)
	}
	return func() time.Time { return t }
}

func newTestService(v *fakeValkey, st Store) (*IpBlockService, *fakeValkey) {
	return New(v, st, WithClock(fixedClock(DateTimeLayout))), v
}

func ctxbg() context.Context { return context.Background() }

// ---------------------------------------------------------------------------
// IP/CIDR helpers
// ---------------------------------------------------------------------------

func TestIsValidIPOrCIDR(t *testing.T) {
	valid := []string{
		"203.0.113.5", "10.0.0.1", "::1", "2001:db8::1",
		"203.0.113.0/24", "10.0.0.0/8", "::1/128", "2001:db8::/32", "0.0.0.0/0",
		"1.2.3.4/8", // non-canonical subnet is still syntactically valid (v11 inet_pton)
	}
	for _, s := range valid {
		if !IsValidIPOrCIDR(s) {
			t.Fatalf("IsValidIPOrCIDR(%q) = false, want true", s)
		}
	}
	invalid := []string{
		"not-an-ip", "", "203.0.113.5/33", "2001:db8::/129",
		"203.0.113.5/", "/24", "203.0.113.5/abc", "203.0.113.5/-1",
	}
	for _, s := range invalid {
		if IsValidIPOrCIDR(s) {
			t.Fatalf("IsValidIPOrCIDR(%q) = true, want false", s)
		}
	}
}

func TestIPMatches(t *testing.T) {
	cases := []struct {
		ip, entry string
		want      bool
	}{
		{"203.0.113.5", "203.0.113.5", true},
		{"203.0.113.5", "203.0.113.6", false},
		{"203.0.113.200", "203.0.113.0/24", true},
		{"203.0.114.1", "203.0.113.0/24", false},
		{"0.0.0.0", "0.0.0.0/0", true},
		{"255.255.255.255", "0.0.0.0/0", true},
		{"1.2.3.4", "1.2.3.4/8", true}, // non-canonical subnet still matches its own prefix
		{"::1", "::1/128", true},
		{"2001:db8::1", "2001:db8::/32", true},
		{"2001:db9::1", "2001:db8::/32", false},
		{"::1", "127.0.0.1", false},
		{"203.0.113.5", "2001:db8::/32", false}, // family mismatch
		{"203.0.113.5", "bad-cidr/x", false},
	}
	for _, tc := range cases {
		if got := IPMatches(tc.ip, tc.entry); got != tc.want {
			t.Fatalf("IPMatches(%q, %q) = %v, want %v", tc.ip, tc.entry, got, tc.want)
		}
	}
}

// ---------------------------------------------------------------------------
// IsBlocked
// ---------------------------------------------------------------------------

func TestIsBlockedHitAndSources(t *testing.T) {
	v := newFakeValkey()
	svc, _ := newTestService(v, NewMemoryStore())

	row, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "203.0.113.5", Reason: "测试封禁原因", Source: SourceManual, CreatedBy: "tester",
		DurationSeconds: ptr(3600),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if hit := svc.IsBlocked(ctxbg(), "203.0.113.5", nil); hit == nil {
		t.Fatal("IsBlocked = nil, want hit")
	} else if hit.ID != row.ID || hit.Reason != "测试封禁原因" || hit.Source != SourceManual {
		t.Fatalf("IsBlocked = %+v, want id=%d reason=测试封禁原因 source=manual", hit, row.ID)
	}

	// Source filter: asking only for auto excludes the manual block.
	if hit := svc.IsBlocked(ctxbg(), "203.0.113.5", []string{SourceAuto}); hit != nil {
		t.Fatalf("IsBlocked(auto only) = %+v, want nil", hit)
	}
	// No match at all.
	if hit := svc.IsBlocked(ctxbg(), "198.51.100.9", nil); hit != nil {
		t.Fatalf("IsBlocked(unrelated) = %+v, want nil", hit)
	}
}

func TestIsBlockedCIDR(t *testing.T) {
	v := newFakeValkey()
	svc, _ := newTestService(v, NewMemoryStore())

	if _, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "203.0.113.0/24", Reason: "网段封禁", Source: SourceManual, CreatedBy: "tester",
		DurationSeconds: ptr(3600),
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if svc.IsBlocked(ctxbg(), "203.0.113.200", nil) == nil {
		t.Fatal("IsBlocked(203.0.113.200) = nil, want hit")
	}
	if svc.IsBlocked(ctxbg(), "203.0.114.1", nil) != nil {
		t.Fatal("IsBlocked(203.0.114.1) != nil, want nil")
	}
}

func TestIsBlockedFailOpenValkeyDown(t *testing.T) {
	v := newFakeValkey()
	st := NewMemoryStore()
	svc, _ := newTestService(v, st)

	row, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "203.0.113.5", Reason: "待降级", Source: SourceManual, CreatedBy: "tester",
		DurationSeconds: ptr(3600),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// Positive control: blocked while Valkey is up.
	if svc.IsBlocked(ctxbg(), "203.0.113.5", nil) == nil {
		t.Fatal("IsBlocked = nil before fault, want hit")
	}

	// Valkey down: SMembers fails.
	v.fail = func(method string) error { return errors.New("模拟 Valkey 不可达") }
	if hit := svc.IsBlocked(ctxbg(), "203.0.113.5", nil); hit != nil {
		t.Fatalf("IsBlocked under Valkey failure = %+v, want nil (fail-open)", hit)
	}

	// The block is still in the DB (audit record), proving IsBlocked did not
	// fall back to the database: the decision source is Valkey-only.
	if _, err := st.FindByID(ctxbg(), row.ID); err != nil {
		t.Fatalf("DB row missing after fail-open: %v", err)
	}
}

func TestIsBlockedFailOpenMidScanGet(t *testing.T) {
	v := newFakeValkey()
	svc, _ := newTestService(v, NewMemoryStore())

	if _, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "203.0.113.5", Reason: "x", Source: SourceManual, CreatedBy: "tester",
		DurationSeconds: ptr(3600),
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	// SMembers succeeds but Get fails (e.g. timeout after the set read).
	v.fail = func(method string) error {
		if method == "get" {
			return errors.New("模拟 Valkey 不可达")
		}
		return nil
	}
	if hit := svc.IsBlocked(ctxbg(), "203.0.113.5", nil); hit != nil {
		t.Fatalf("IsBlocked(mid-scan get failure) = %+v, want nil", hit)
	}
}

func TestIsBlockedStaleIndexEntry(t *testing.T) {
	v := newFakeValkey()
	svc, _ := newTestService(v, NewMemoryStore())

	row, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "203.0.113.5", Reason: "x", Source: SourceManual, CreatedBy: "tester",
		DurationSeconds: ptr(60),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !v.inActive(strconv.FormatInt(row.ID, 10)) {
		t.Fatal("active set missing id after Create")
	}

	// Simulate TTL expiry: entry gone, id still in the index set.
	v.expireEntry(entryKey(row.ID))

	if hit := svc.IsBlocked(ctxbg(), "203.0.113.5", nil); hit != nil {
		t.Fatalf("IsBlocked(expired) = %+v, want nil", hit)
	}
	// The stale id was cleaned from the active set.
	if v.inActive(strconv.FormatInt(row.ID, 10)) {
		t.Fatal("stale id still in active set after IsBlocked")
	}
}

func TestIsBlockedRevoked(t *testing.T) {
	v := newFakeValkey()
	svc, _ := newTestService(v, NewMemoryStore())

	row, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "203.0.113.5", Reason: "待解封", Source: SourceManual, CreatedBy: "tester",
		DurationSeconds: ptr(3600),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if svc.IsBlocked(ctxbg(), "203.0.113.5", nil) == nil {
		t.Fatal("IsBlocked = nil before revoke, want hit")
	}

	if err := svc.Revoke(ctxbg(), row.ID, "reviewer"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if svc.IsBlocked(ctxbg(), "203.0.113.5", nil) != nil {
		t.Fatal("IsBlocked after revoke != nil, want nil")
	}
}

// ---------------------------------------------------------------------------
// Create
// ---------------------------------------------------------------------------

func TestCreateValidation(t *testing.T) {
	svc, _ := newTestService(newFakeValkey(), NewMemoryStore())

	// permanent + duration together → validation_failed.
	if _, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "203.0.113.5", Reason: "x", Source: SourceManual, CreatedBy: "t",
		DurationSeconds: ptr(3600), Permanent: true,
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("permanent+duration err = %v, want ErrValidationFailed", err)
	}
	// invalid IP → validation_failed.
	if _, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "not-an-ip", Reason: "x", Source: SourceManual, CreatedBy: "t",
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("invalid ip err = %v, want ErrValidationFailed", err)
	}
	// invalid source → validation_failed.
	if _, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "203.0.113.5", Reason: "x", Source: "other", CreatedBy: "t",
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("invalid source err = %v, want ErrValidationFailed", err)
	}
	// manual self-block → ip_block_self.
	if _, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "203.0.113.0/24", Reason: "x", Source: SourceManual, CreatedBy: "t",
		OperatorIP: "203.0.113.9",
	}); !errors.Is(err, ErrIPBlockSelf) {
		t.Fatalf("self-block err = %v, want ErrIPBlockSelf", err)
	}
	if Code(ErrIPBlockSelf) != CodeIPBlockSelf {
		t.Fatalf("Code(ErrIPBlockSelf) = %q", Code(ErrIPBlockSelf))
	}
}

func TestCreateIdempotentRecreate(t *testing.T) {
	v := newFakeValkey()
	st := NewMemoryStore()
	svc, _ := newTestService(v, st)

	first, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "203.0.113.5", Reason: "x", Source: SourceManual, CreatedBy: "t",
		DurationSeconds: ptr(3600),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	second, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "203.0.113.5", Reason: "y", Source: SourceManual, CreatedBy: "t",
		DurationSeconds: ptr(9999),
	})
	if err != nil {
		t.Fatalf("second Create: %v", err)
	}
	if second.ID != first.ID {
		t.Fatalf("re-create id = %d, want %d (existing row returned)", second.ID, first.ID)
	}
	// Only one row persisted.
	res, err := svc.List(ctxbg(), ListFilter{}, 1, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if res.Total != 1 {
		t.Fatalf("List total = %d, want 1", res.Total)
	}
}

func TestCreatePermanentSentinel(t *testing.T) {
	v := newFakeValkey()
	st := NewMemoryStore()
	svc, _ := newTestService(v, st)

	row, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "203.0.113.5", Reason: "永久", Source: SourceManual, CreatedBy: "t",
		Permanent: true,
	})
	if err != nil {
		t.Fatalf("Create permanent: %v", err)
	}
	if row.ExpiresAt != PermanentExpiresAt {
		t.Fatalf("ExpiresAt = %q, want sentinel %q", row.ExpiresAt, PermanentExpiresAt)
	}
	if !row.Permanent() {
		t.Fatal("Permanent() = false, want true")
	}
	// Active far in the future.
	if !row.Active(time.Date(9998, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("permanent row Active(far future) = false, want true")
	}
	// The Valkey entry carries no TTL.
	if ttl, ok := v.ttl[entryKey(row.ID)]; !ok || ttl != 0 {
		t.Fatalf("permanent entry ttl = %v (ok=%v), want 0 (no expiry)", ttl, ok)
	}
	// And it still blocks.
	if svc.IsBlocked(ctxbg(), "203.0.113.5", nil) == nil {
		t.Fatal("IsBlocked(permanent) = nil, want hit")
	}
}

// ---------------------------------------------------------------------------
// Revoke / RevokeByTarget
// ---------------------------------------------------------------------------

func TestRevokeIdempotentAndNotFound(t *testing.T) {
	v := newFakeValkey()
	st := NewMemoryStore()
	svc, _ := newTestService(v, st)

	row, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "203.0.113.5", Reason: "x", Source: SourceManual, CreatedBy: "t",
		DurationSeconds: ptr(3600),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := svc.Revoke(ctxbg(), row.ID, "reviewer"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	got, err := st.FindByID(ctxbg(), row.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if got.RevokedAt == nil || *got.RevokedAt == "" || got.RevokedBy == nil || *got.RevokedBy != "reviewer" {
		t.Fatalf("revoked row = %+v, want revoked_at/revoked_by=reviewer", got)
	}

	// Idempotent: revoking again succeeds, no error.
	if err := svc.Revoke(ctxbg(), row.ID, "reviewer-2"); err != nil {
		t.Fatalf("second Revoke: %v", err)
	}

	// Unknown id → not_found.
	if err := svc.Revoke(ctxbg(), 999999999, "reviewer"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Revoke(unknown) err = %v, want ErrNotFound", err)
	}
	if Code(ErrNotFound) != CodeNotFound {
		t.Fatalf("Code(ErrNotFound) = %q", Code(ErrNotFound))
	}
}

func TestRevokeValkeyDownStillMarksDB(t *testing.T) {
	v := newFakeValkey()
	st := NewMemoryStore()
	svc, _ := newTestService(v, st)

	row, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "203.0.113.5", Reason: "x", Source: SourceManual, CreatedBy: "t",
		DurationSeconds: ptr(3600),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	v.fail = func(method string) error { return errors.New("模拟 Valkey 不可达") }
	if err := svc.Revoke(ctxbg(), row.ID, "reviewer"); err != nil {
		t.Fatalf("Revoke under Valkey failure: %v", err)
	}
	got, err := st.FindByID(ctxbg(), row.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if got.RevokedAt == nil {
		t.Fatal("DB row not marked revoked under Valkey failure")
	}
}

func TestRevokeByTargetIdempotent(t *testing.T) {
	svc, _ := newTestService(newFakeValkey(), NewMemoryStore())

	// Nothing to unban → 0, no error.
	n, err := svc.RevokeByTarget(ctxbg(), "203.0.113.5", "reviewer")
	if err != nil {
		t.Fatalf("RevokeByTarget(empty) err = %v, want nil", err)
	}
	if n != 0 {
		t.Fatalf("RevokeByTarget(empty) = %d, want 0", n)
	}

	if _, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "203.0.113.5", Reason: "x", Source: SourceManual, CreatedBy: "t",
		DurationSeconds: ptr(3600),
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "203.0.113.5", Reason: "x2", Source: SourceAuto, CreatedBy: "system",
		DurationSeconds: ptr(3600),
	}); err != nil {
		t.Fatalf("Create(auto): %v", err)
	}

	// revokeByTarget only unbans manual blocks, one active row.
	n, err = svc.RevokeByTarget(ctxbg(), "203.0.113.5", "reviewer")
	if err != nil {
		t.Fatalf("RevokeByTarget: %v", err)
	}
	if n != 1 {
		t.Fatalf("RevokeByTarget = %d, want 1", n)
	}
	// Idempotent: second call → 0.
	n, err = svc.RevokeByTarget(ctxbg(), "203.0.113.5", "reviewer")
	if err != nil {
		t.Fatalf("second RevokeByTarget: %v", err)
	}
	if n != 0 {
		t.Fatalf("second RevokeByTarget = %d, want 0", n)
	}
	// Invalid target → validation_failed.
	if _, err := svc.RevokeByTarget(ctxbg(), "bad", "reviewer"); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("RevokeByTarget(invalid) err = %v, want ErrValidationFailed", err)
	}
}

// ---------------------------------------------------------------------------
// List (read-only) / Find
// ---------------------------------------------------------------------------

func TestListReadOnlyFiltersAndPagination(t *testing.T) {
	v := newFakeValkey()
	st := NewMemoryStore()
	svc, _ := newTestService(v, st)

	// Seed: two manual active, one auto expired, one manual revoked.
	if _, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "198.51.100.1", Reason: "a", Source: SourceManual, CreatedBy: "t",
		DurationSeconds: ptr(3600),
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "198.51.100.2", Reason: "b", Source: SourceManual, CreatedBy: "t",
		DurationSeconds: ptr(3600),
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	// Seed an already-expired auto block directly (expires_at in the past).
	if err := st.Insert(ctxbg(), &BlockRow{
		IPOrCIDR: "198.51.100.3", Reason: "c", Source: SourceAuto, CreatedBy: "system",
		ExpiresAt: "2026-09-21 09:00:00", CreatedAt: "2026-09-21 08:00:00",
	}); err != nil {
		t.Fatalf("Insert expired: %v", err)
	}
	revoked, err := svc.Create(ctxbg(), CreateRequest{
		IPOrCIDR: "198.51.100.4", Reason: "d", Source: SourceManual, CreatedBy: "t",
		DurationSeconds: ptr(3600),
	})
	if err != nil {
		t.Fatalf("Create revoked: %v", err)
	}
	if err := svc.Revoke(ctxbg(), revoked.ID, "r"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}

	// All rows (id desc).
	res, err := svc.List(ctxbg(), ListFilter{}, 1, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if res.Total != 4 {
		t.Fatalf("List total = %d, want 4", res.Total)
	}
	for i := 1; i < len(res.Items); i++ {
		if res.Items[i-1].ID <= res.Items[i].ID {
			t.Fatalf("items not ordered id desc: %d then %d", res.Items[i-1].ID, res.Items[i].ID)
		}
	}

	// Active filter.
	active := true
	res, err = svc.List(ctxbg(), ListFilter{Active: &active}, 1, 100)
	if err != nil {
		t.Fatalf("List(active): %v", err)
	}
	if res.Total != 2 {
		t.Fatalf("List(active) total = %d, want 2", res.Total)
	}
	for _, it := range res.Items {
		if it.RevokedAt != nil || !it.Active(fixedClock(DateTimeLayout)()) {
			t.Fatalf("active list contains inactive row %+v", it)
		}
	}

	// Inactive filter: expired + revoked.
	inactive := false
	res, err = svc.List(ctxbg(), ListFilter{Active: &inactive}, 1, 100)
	if err != nil {
		t.Fatalf("List(inactive): %v", err)
	}
	if res.Total != 2 {
		t.Fatalf("List(inactive) total = %d, want 2", res.Total)
	}

	// Source filter.
	src := SourceAuto
	res, err = svc.List(ctxbg(), ListFilter{Source: &src}, 1, 100)
	if err != nil {
		t.Fatalf("List(source=auto): %v", err)
	}
	if res.Total != 1 || res.Items[0].Source != SourceAuto {
		t.Fatalf("List(source=auto) = %+v, want exactly the auto row", res)
	}

	// Pagination: page 2 of size 1 (id desc → second-newest).
	res, err = svc.List(ctxbg(), ListFilter{}, 2, 1)
	if err != nil {
		t.Fatalf("List(page 2): %v", err)
	}
	if res.Total != 4 || len(res.Items) != 1 {
		t.Fatalf("List(page 2) total=%d len=%d, want 4/1", res.Total, len(res.Items))
	}
}

func TestFindNotFound(t *testing.T) {
	svc, _ := newTestService(newFakeValkey(), NewMemoryStore())
	if _, err := svc.Find(ctxbg(), 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Find(unknown) err = %v, want ErrNotFound", err)
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func ptr(v int64) *int64 { return &v }
