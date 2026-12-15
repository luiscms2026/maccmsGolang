package cachestore

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagekey"
)

var errBoom = errors.New("boom")

// memClient is an in-memory Client for tests. It stores physical keys (the
// Service always passes prefixed keys), records a command log, tracks TTLs and
// tag sets, and can fail individual commands for fault-injection assertions.
// The Scan implementation returns matching keys in deterministic order and can
// page them (scanChunk > 0) to exercise the cursor loop.
type memClient struct {
	data map[string]string
	sets map[string]map[string]struct{}
	ttls map[string]time.Duration

	log       []string
	fail      map[string]bool
	scanChunk int

	scanSnapshot        []string
	scanSnapshotPattern string
}

func newMemClient() *memClient {
	return &memClient{
		data:      map[string]string{},
		sets:      map[string]map[string]struct{}{},
		ttls:      map[string]time.Duration{},
		fail:      map[string]bool{},
		scanChunk: 0,
	}
}

func (m *memClient) Get(_ context.Context, key string) (string, error) {
	m.log = append(m.log, "get")
	if m.fail["get"] {
		return "", errBoom
	}
	if v, ok := m.data[key]; ok {
		return v, nil
	}
	return "", ErrNotFound
}

func (m *memClient) Set(_ context.Context, key, value string, ttl time.Duration) error {
	m.log = append(m.log, "set")
	if m.fail["set"] {
		return errBoom
	}
	m.data[key] = value
	if ttl > 0 {
		m.ttls[key] = ttl
	} else {
		m.ttls[key] = -1 * time.Nanosecond
	}
	return nil
}

func (m *memClient) SAdd(_ context.Context, key string, members ...string) error {
	m.log = append(m.log, "sadd")
	if m.fail["sadd"] {
		return errBoom
	}
	set := m.sets[key]
	if set == nil {
		set = map[string]struct{}{}
		m.sets[key] = set
	}
	for _, member := range members {
		set[member] = struct{}{}
	}
	return nil
}

func (m *memClient) SMembers(_ context.Context, key string) ([]string, error) {
	m.log = append(m.log, "smembers")
	if m.fail["smembers"] {
		return nil, errBoom
	}
	set := m.sets[key]
	out := make([]string, 0, len(set))
	for member := range set {
		out = append(out, member)
	}
	sort.Strings(out)
	return out, nil
}

func (m *memClient) TTL(_ context.Context, key string) (time.Duration, error) {
	m.log = append(m.log, "ttl")
	if m.fail["ttl"] {
		return 0, errBoom
	}
	if ttl, ok := m.ttls[key]; ok {
		return ttl, nil
	}
	// Key exists (data or set) but has no explicit TTL → "no expiry" (-1ns).
	if _, ok := m.data[key]; ok {
		return -1 * time.Nanosecond, nil
	}
	if _, ok := m.sets[key]; ok {
		return -1 * time.Nanosecond, nil
	}
	// Absent → -2ns.
	return -2 * time.Nanosecond, nil
}

func (m *memClient) Expire(_ context.Context, key string, ttl time.Duration) error {
	m.log = append(m.log, "expire")
	if m.fail["expire"] {
		return errBoom
	}
	m.ttls[key] = ttl
	return nil
}

func (m *memClient) Del(_ context.Context, keys ...string) (int64, error) {
	m.log = append(m.log, "del")
	if m.fail["del"] {
		return 0, errBoom
	}
	var n int64
	for _, key := range keys {
		removed := false
		if _, ok := m.data[key]; ok {
			delete(m.data, key)
			delete(m.ttls, key)
			removed = true
		}
		if _, ok := m.sets[key]; ok {
			delete(m.sets, key)
			delete(m.ttls, key)
			removed = true
		}
		if removed {
			n++
		}
	}
	return n, nil
}

func (m *memClient) Scan(_ context.Context, cursor uint64, match string, count int64) ([]string, uint64, error) {
	m.log = append(m.log, "scan")
	if m.fail["scan"] {
		return nil, 0, errBoom
	}

	// Snapshot the matching keys at cursor 0 so the cursor stays stable even as
	// the service deletes keys between SCAN pages (mirroring Valkey's opaque
	// server-side cursor). The service deletes a page immediately, so a live
	// re-scan would shrink the list and break the loop.
	if cursor == 0 || m.scanSnapshotPattern != match {
		keys := make([]string, 0, len(m.data))
		for key := range m.data {
			if globMatch(match, key) {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		m.scanSnapshot = keys
		m.scanSnapshotPattern = match
	}

	keys := m.scanSnapshot
	if m.scanChunk <= 0 {
		return keys, 0, nil
	}
	start := int(cursor)
	if start >= len(keys) {
		return nil, 0, nil
	}
	end := start + m.scanChunk
	if end >= len(keys) {
		end = len(keys)
		return keys[start:end], 0, nil
	}
	return keys[start:end], uint64(end), nil
}

func (m *memClient) countLog(name string) int {
	n := 0
	for _, e := range m.log {
		if e == name {
			n++
		}
	}
	return n
}

// globMatch implements glob matching with '*' (any run of characters) and '?'
// (single character). Used by the fake Scan; production SCAN match semantics
// are provided by go-redis/Valkey.
func globMatch(pattern, s string) bool {
	return globMatchRunes([]rune(pattern), []rune(s))
}

func globMatchRunes(p, s []rune) bool {
	for len(p) > 0 {
		switch p[0] {
		case '*':
			for len(p) > 1 && p[1] == '*' {
				p = p[1:]
			}
			if len(p) == 1 {
				return true
			}
			for i := 0; i <= len(s); i++ {
				if globMatchRunes(p[1:], s[i:]) {
					return true
				}
			}
			return false
		case '?':
			if len(s) == 0 {
				return false
			}
			p, s = p[1:], s[1:]
		default:
			if len(s) == 0 || s[0] != p[0] {
				return false
			}
			p, s = p[1:], s[1:]
		}
	}
	return len(s) == 0
}

func boolPtr(b bool) *bool { return &b }

func enabledCfg(prefix string) Config {
	return Config{Enabled: true, Prefix: prefix}
}

// TestD05 is the domain-05 entry for this slice. G07's page-cache fault
// assertions are grouped under TestD05/G07 so `go test -run '^TestD05$/^G07$'`
// selects them explicitly (a run that matches zero tests must not pass).
func TestD05(t *testing.T) {
	t.Run("G07", func(t *testing.T) {
		t.Run("get_read_failure_degrades_to_miss", TestGetReadFailureDegradesToMiss)
		t.Run("put_failure_silent", TestPutFailureSilent)
		t.Run("put_tag_failure_silent", TestPutTagRegistrationFailureSilent)
		t.Run("invalidate_tag_failure_explicit", TestInvalidateTagFailureExplicit)
		t.Run("invalidate_tag_del_failure_explicit", TestInvalidateTagDelFailureExplicit)
		t.Run("purge_all_failure_explicit", TestPurgeAllFailureExplicit)
		t.Run("purge_all_scan_del_no_flush", TestPurgeAllScanDelNoFlush)
	})
}

// --- Get ---

func TestGetHit(t *testing.T) {
	m := newMemClient()
	svc := New(m, enabledCfg(""))
	if err := svc.Put(context.Background(), "cmsai:page:k", "payload", nil, time.Minute, false); err != nil {
		t.Fatalf("Put: %v", err)
	}
	value, hit, err := svc.Get(context.Background(), "cmsai:page:k")
	if err != nil || !hit {
		t.Fatalf("Get = (%q, %t, %v), want hit", value, hit, err)
	}
	if value != "payload" {
		t.Fatalf("Get value = %q, want payload", value)
	}
}

func TestGetGenuineMissHasNoError(t *testing.T) {
	svc := New(newMemClient(), enabledCfg(""))
	value, hit, err := svc.Get(context.Background(), "cmsai:page:absent")
	if err != nil {
		t.Fatalf("genuine miss err = %v, want nil", err)
	}
	if hit || value != "" {
		t.Fatalf("genuine miss = (%q, %t), want (\"\", false)", value, hit)
	}
}

func TestGetDisabledMissesWithoutTouchingClient(t *testing.T) {
	m := newMemClient()
	svc := New(m, Config{Enabled: false})
	value, hit, err := svc.Get(context.Background(), "cmsai:page:k")
	if err != nil || hit || value != "" {
		t.Fatalf("disabled Get = (%q, %t, %v), want miss", value, hit, err)
	}
	if len(m.log) != 0 {
		t.Fatalf("disabled Get must not touch Valkey, log = %v", m.log)
	}
}

// TestGetReadFailureDegradesToMiss is the D05 G07 fault-replay assertion at the
// adapter level: a Valkey read failure must degrade to a miss (hit=false) so
// the gate re-renders and returns 200. The non-nil error only marks the miss
// as "degraded" (distinguishable from a genuine miss, cross-rules rule 9).
func TestGetReadFailureDegradesToMiss(t *testing.T) {
	m := newMemClient()
	m.fail["get"] = true
	svc := New(m, enabledCfg(""))

	value, hit, err := svc.Get(context.Background(), "cmsai:page:k")
	if hit {
		t.Fatal("read failure must degrade to a miss (hit=false)")
	}
	if value != "" {
		t.Fatalf("degraded miss value = %q, want empty", value)
	}
	if err == nil {
		t.Fatal("degraded miss must carry a non-nil error to distinguish it from a genuine miss")
	}
}

// --- Put ---

func TestPutDisabledNoWrite(t *testing.T) {
	m := newMemClient()
	svc := New(m, Config{Enabled: false})
	if err := svc.Put(context.Background(), "cmsai:page:k", "v", []string{"home"}, time.Minute, false); err != nil {
		t.Fatalf("Put disabled err = %v, want nil", err)
	}
	if len(m.log) != 0 {
		t.Fatalf("disabled Put must not touch Valkey, log = %v", m.log)
	}
}

func TestPutAuthenticatedBannedByDefault(t *testing.T) {
	m := newMemClient()
	svc := New(m, enabledCfg(""))
	if err := svc.Put(context.Background(), "cmsai:page:k", "v", []string{"home"}, time.Minute, true); err != nil {
		t.Fatalf("Put authenticated err = %v, want nil", err)
	}
	if len(m.log) != 0 {
		t.Fatalf("authenticated Put must not write, log = %v", m.log)
	}
}

func TestPutAuthenticatedAllowedWhenOptedOut(t *testing.T) {
	m := newMemClient()
	svc := New(m, Config{Enabled: true, DisableForAuthenticated: boolPtr(false)})
	if err := svc.Put(context.Background(), "cmsai:page:k", "v", nil, time.Minute, true); err != nil {
		t.Fatalf("Put opted-out authenticated err = %v, want nil", err)
	}
	if _, ok := m.data["cmsai:page:k"]; !ok {
		t.Fatal("opted-out authenticated Put must write")
	}
}

// TestPutFailureSilent is the "Put 失败静默" assertion: a write failure (here
// on SET) must be swallowed — Put returns nil and never blocks the response.
func TestPutFailureSilent(t *testing.T) {
	m := newMemClient()
	m.fail["set"] = true
	svc := New(m, enabledCfg(""))
	if err := svc.Put(context.Background(), "cmsai:page:k", "v", []string{"home"}, time.Minute, false); err != nil {
		t.Fatalf("Put must be silent on failure, got %v", err)
	}
}

func TestPutTagRegistrationFailureSilent(t *testing.T) {
	m := newMemClient()
	m.fail["sadd"] = true
	svc := New(m, enabledCfg(""))
	if err := svc.Put(context.Background(), "cmsai:page:k", "v", []string{"home"}, time.Minute, false); err != nil {
		t.Fatalf("Put tag failure must be silent, got %v", err)
	}
}

// --- Tag registration ---

func TestPutRegistersTagAndExtendsNotShortens(t *testing.T) {
	m := newMemClient()
	svc := New(m, enabledCfg(""))
	ctx := context.Background()

	// First write: tag set is created, no TTL yet → expire to ttl+60s.
	if err := svc.Put(ctx, "cmsai:page:a", "a", []string{"home"}, 100*time.Second, false); err != nil {
		t.Fatalf("Put: %v", err)
	}
	setKey := "cmsai:pagetag:home"
	if !m.setHas(setKey, "cmsai:page:a") {
		t.Fatal("tag set must register the logical key")
	}
	if got := m.ttls[setKey]; got != 160*time.Second {
		t.Fatalf("first tag TTL = %v, want 160s", got)
	}

	// Second write with a shorter TTL: the set TTL must not be shortened.
	if err := svc.Put(ctx, "cmsai:page:b", "b", []string{"home"}, 5*time.Second, false); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got := m.ttls[setKey]; got != 160*time.Second {
		t.Fatalf("tag TTL must only extend, got %v (was 160s)", got)
	}

	// Third write with a longer TTL: the set TTL extends.
	if err := svc.Put(ctx, "cmsai:page:c", "c", []string{"home"}, 300*time.Second, false); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got := m.ttls[setKey]; got != 360*time.Second {
		t.Fatalf("tag TTL must extend to 360s, got %v", got)
	}
}

func (m *memClient) setHas(setKey, member string) bool {
	set, ok := m.sets[setKey]
	if !ok {
		return false
	}
	_, ok = set[member]
	return ok
}

// TestKeyContainsSixPagekeyComponents verifies the adapter consumes the
// canonical six-component key built by pagekey (domain|lang|route|queryStr|auth|tpl)
// and round-trips it through Valkey under the configured store prefix.
func TestKeyContainsSixPagekeyComponents(t *testing.T) {
	m := newMemClient()
	svc := New(m, enabledCfg("proj:"))
	ctx := context.Background()

	key := pagekey.BuildKey(
		"main.example", "zh-Hans", "/vod/123",
		map[string]any{"page": "2", "evil": "ignored"},
		[]string{"page"}, true,
		pagekey.TemplateKeyComponent("default", "html", "mobile"),
	)
	wantIdentity := "main.example|zh-Hans|/vod/123|page=2|auth1|tpldefault/html#ads=mobile"
	if !strings.Contains(key, wantIdentity) {
		t.Fatalf("key = %q, want six-component identity %q", key, wantIdentity)
	}
	if strings.Contains(key, "evil") {
		t.Fatalf("key leaked non-whitelisted query param: %q", key)
	}

	if err := svc.Put(ctx, key, "body", []string{"home", "domain:main.example"}, time.Minute, false); err != nil {
		t.Fatalf("Put: %v", err)
	}
	value, hit, err := svc.Get(ctx, key)
	if err != nil || !hit || value != "body" {
		t.Fatalf("Get = (%q, %t, %v), want hit body", value, hit, err)
	}
	if _, ok := m.data["proj:"+key]; !ok {
		t.Fatalf("physical key missing store prefix: %v", m.data)
	}
}

// --- InvalidateTag ---

func TestInvalidateTagDeletesMembersAndSet(t *testing.T) {
	m := newMemClient()
	svc := New(m, enabledCfg(""))
	ctx := context.Background()

	if err := svc.Put(ctx, "cmsai:page:a", "a", []string{"home"}, time.Minute, false); err != nil {
		t.Fatalf("Put a: %v", err)
	}
	if err := svc.Put(ctx, "cmsai:page:b", "b", []string{"home"}, time.Minute, false); err != nil {
		t.Fatalf("Put b: %v", err)
	}
	if err := svc.Put(ctx, "cmsai:page:c", "c", []string{"other"}, time.Minute, false); err != nil {
		t.Fatalf("Put c: %v", err)
	}

	n, err := svc.InvalidateTag(ctx, "home")
	if err != nil {
		t.Fatalf("InvalidateTag: %v", err)
	}
	if n != 2 {
		t.Fatalf("InvalidateTag deleted %d, want 2", n)
	}
	if _, ok := m.data["cmsai:page:a"]; ok {
		t.Fatal("key a must be deleted")
	}
	if _, ok := m.data["cmsai:page:b"]; ok {
		t.Fatal("key b must be deleted")
	}
	if _, ok := m.data["cmsai:page:c"]; !ok {
		t.Fatal("key c (different tag) must survive")
	}
	if _, ok := m.sets["cmsai:pagetag:home"]; ok {
		t.Fatal("tag set must be deleted after invalidation")
	}
}

// TestInvalidateTagChunksDel verifies the 500-key-per-DEL batching: with 1200
// members the adapter issues three content DELs (500+500+200) plus one for the
// tag set.
func TestInvalidateTagChunksDel(t *testing.T) {
	m := newMemClient()
	setKey := "cmsai:pagetag:big"
	for i := 0; i < 1200; i++ {
		member := fmt.Sprintf("cmsai:page:k%d", i)
		m.data[member] = "v"
		if m.sets[setKey] == nil {
			m.sets[setKey] = map[string]struct{}{}
		}
		m.sets[setKey][member] = struct{}{}
	}
	m.log = nil

	svc := New(m, enabledCfg(""))
	n, err := svc.InvalidateTag(context.Background(), "big")
	if err != nil {
		t.Fatalf("InvalidateTag: %v", err)
	}
	if n != 1200 {
		t.Fatalf("deleted %d, want 1200", n)
	}
	if got := m.countLog("del"); got != 4 {
		t.Fatalf("DEL calls = %d, want 4 (3 content chunks + 1 tag set)", got)
	}
}

// TestInvalidateTagFailureExplicit is the "InvalidateTag 失败返回显式 error"
// assertion: unlike Get/Put, a Valkey failure must surface to the caller.
func TestInvalidateTagFailureExplicit(t *testing.T) {
	m := newMemClient()
	m.fail["smembers"] = true
	svc := New(m, enabledCfg(""))
	if _, err := svc.InvalidateTag(context.Background(), "home"); err == nil {
		t.Fatal("InvalidateTag must return an explicit error on failure")
	}
}

// TestInvalidateTagDelFailureExplicit covers the second failure point: the
// member set was read but deleting the page keys fails. It must also surface
// explicitly rather than silently look like a successful invalidation.
func TestInvalidateTagDelFailureExplicit(t *testing.T) {
	m := newMemClient()
	svc := New(m, enabledCfg(""))
	ctx := context.Background()
	if err := svc.Put(ctx, "cmsai:page:k", "v", []string{"home"}, time.Minute, false); err != nil {
		t.Fatalf("Put: %v", err)
	}
	m.fail["del"] = true
	if _, err := svc.InvalidateTag(ctx, "home"); err == nil {
		t.Fatal("InvalidateTag must return an explicit error when DEL fails")
	}
}

// --- PurgeAll ---

// TestPurgeAllScanDelNoFlush is the "PurgeAll 用 SCAN+DEL 禁 FLUSHDB" assertion:
// only page-cache keys are deleted (non-matching keys survive), the adapter
// issues SCAN + DEL and never a flush command. The Client interface has no
// flush method, so a FLUSHDB/FLUSHALL cannot even be expressed.
func TestPurgeAllScanDelNoFlush(t *testing.T) {
	m := newMemClient()
	svc := New(m, enabledCfg(""))
	ctx := context.Background()

	m.data["cmsai:page:a"] = "a"
	m.data["cmsai:page:b"] = "b"
	m.data["cmsai:pagetag:home"] = "irrelevant-value" // tag-set key must not match the page pattern
	m.data["other:domain:key"] = "keep"

	n, err := svc.PurgeAll(ctx)
	if err != nil {
		t.Fatalf("PurgeAll: %v", err)
	}
	if n != 2 {
		t.Fatalf("PurgeAll deleted %d keys, want 2", n)
	}
	if _, ok := m.data["cmsai:page:a"]; ok {
		t.Fatal("page key a must be deleted")
	}
	if _, ok := m.data["cmsai:page:b"]; ok {
		t.Fatal("page key b must be deleted")
	}
	if _, ok := m.data["other:domain:key"]; !ok {
		t.Fatal("non-page key must survive PurgeAll")
	}
	if m.countLog("scan") == 0 {
		t.Fatal("PurgeAll must use SCAN")
	}
	if m.countLog("del") == 0 {
		t.Fatal("PurgeAll must use DEL")
	}
	if strings.Contains(strings.Join(m.log, ","), "flush") {
		t.Fatal("PurgeAll must never issue a flush command")
	}
}

// TestPurgeAllMultiCursor verifies the SCAN loop follows a non-zero cursor
// until it returns 0, deleting keys across every page.
func TestPurgeAllMultiCursor(t *testing.T) {
	m := newMemClient()
	m.scanChunk = 2
	for i := 0; i < 5; i++ {
		m.data[fmt.Sprintf("cmsai:page:k%d", i)] = "v"
	}
	svc := New(m, enabledCfg(""))

	n, err := svc.PurgeAll(context.Background())
	if err != nil {
		t.Fatalf("PurgeAll: %v", err)
	}
	if n != 5 {
		t.Fatalf("PurgeAll deleted %d, want 5", n)
	}
	if m.countLog("scan") < 3 {
		t.Fatalf("SCAN calls = %d, want >= 3 (paged cursor)", m.countLog("scan"))
	}
}

// TestPurgeAllFailureExplicit is the "PurgeAll 失败返回显式 error" assertion.
func TestPurgeAllFailureExplicit(t *testing.T) {
	m := newMemClient()
	m.fail["scan"] = true
	svc := New(m, enabledCfg(""))
	if _, err := svc.PurgeAll(context.Background()); err == nil {
		t.Fatal("PurgeAll must return an explicit error on failure")
	}
}

// TestStorePrefixIsolatesNamespaces verifies the store-level prefix is applied
// uniformly to content keys, tag sets and the purge scan pattern.
func TestStorePrefixIsolatesNamespaces(t *testing.T) {
	m := newMemClient()
	svc := New(m, enabledCfg("cmsai:"))
	ctx := context.Background()

	if err := svc.Put(ctx, "cmsai:page:k", "v", []string{"home"}, time.Minute, false); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if _, ok := m.data["cmsai:cmsai:page:k"]; !ok {
		t.Fatalf("physical key must carry the store prefix, got keys %v", m.data)
	}
	if !m.setHas("cmsai:cmsai:pagetag:home", "cmsai:page:k") {
		t.Fatal("tag set must carry the store prefix while members stay logical")
	}

	n, err := svc.PurgeAll(ctx)
	if err != nil {
		t.Fatalf("PurgeAll: %v", err)
	}
	if n != 1 {
		t.Fatalf("PurgeAll deleted %d, want 1", n)
	}
	if _, ok := m.data["cmsai:cmsai:page:k"]; ok {
		t.Fatal("prefixed page key must be deleted")
	}
}
