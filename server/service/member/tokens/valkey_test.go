package tokens

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"testing"
	"time"
)

// errBoom is a sentinel used by the in-memory Valkey double for fault-injection
// tests (per-command failure surfaces as an error, never a panic).
var errBoom = errors.New("memValkey: boom")

// memValkey is an in-memory valkeyClient double. It stores physical keys (the
// adapter always passes prefixed keys), tracks per-key TTLs and per-user index
// sets, honours Valkey lazy expiry (an expired key or set reads as absent), and
// executes the exported InvalidateAllTokensLua with the same SMEMBERS+DEL+DEL
// semantics as Valkey — asserting the script text matches verbatim, so a
// re-derived script or a wrong KEYS/ARGV mapping is caught.
type memValkey struct {
	data   map[string]string
	exp    map[string]time.Time // string-key expireAt
	sets   map[string]map[string]struct{}
	setExp map[string]time.Time // set-key expireAt

	now     func() time.Time
	fail    map[string]bool // command -> inject errBoom
	evalLog []evalCall
}

type evalCall struct {
	script string
	keys   []string
	args   []any
}

// newMemValkey returns a double whose clock is real time (time.Now) by default,
// so RunContractTests' wall-clock sliding-renewal assertion sees real time
// elapse. Deterministic tests override m.now with a controllable clock.
func newMemValkey() *memValkey {
	return &memValkey{
		data:   map[string]string{},
		exp:    map[string]time.Time{},
		sets:   map[string]map[string]struct{}{},
		setExp: map[string]time.Time{},
		now:    time.Now,
		fail:   map[string]bool{},
	}
}

func (m *memValkey) failCmd(cmd string) { m.fail[cmd] = true }

func (m *memValkey) Get(_ context.Context, key string) (string, error) {
	if m.fail["get"] {
		return "", errBoom
	}
	if m.stringExpired(key) {
		m.reapString(key)
		return "", errKeyNotFound
	}
	if v, ok := m.data[key]; ok {
		return v, nil
	}
	return "", errKeyNotFound
}

func (m *memValkey) Set(_ context.Context, key, value string, ttl time.Duration) error {
	if m.fail["set"] {
		return errBoom
	}
	m.data[key] = value
	if ttl > 0 {
		m.exp[key] = m.now().Add(ttl)
	} else {
		delete(m.exp, key)
	}
	return nil
}

func (m *memValkey) Expire(_ context.Context, key string, ttl time.Duration) error {
	if m.fail["expire"] {
		return errBoom
	}
	// EXPIRE on a missing key is a no-op (Valkey returns 0); on a live string
	// key or live set key it (re)sets the TTL. It must never resurrect a key.
	switch {
	case m.stringExists(key):
		m.exp[key] = m.now().Add(ttl)
	case m.setExists(key):
		m.setExp[key] = m.now().Add(ttl)
	}
	return nil
}

func (m *memValkey) Exists(_ context.Context, keys ...string) (int64, error) {
	if m.fail["exists"] {
		return 0, errBoom
	}
	var n int64
	for _, key := range keys {
		if m.stringExists(key) || m.setExists(key) {
			n++
		}
	}
	return n, nil
}

func (m *memValkey) Del(_ context.Context, keys ...string) (int64, error) {
	if m.fail["del"] {
		return 0, errBoom
	}
	var n int64
	for _, key := range keys {
		if m.reapString(key) {
			n++
			continue
		}
		if m.reapSet(key) {
			n++
		}
	}
	return n, nil
}

func (m *memValkey) SAdd(_ context.Context, key string, members ...string) error {
	if m.fail["sadd"] {
		return errBoom
	}
	if m.setExpired(key) {
		m.reapSet(key)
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

func (m *memValkey) SMembers(_ context.Context, key string) ([]string, error) {
	if m.fail["smembers"] {
		return nil, errBoom
	}
	if m.setExpired(key) {
		m.reapSet(key)
		return nil, nil
	}
	set := m.sets[key]
	out := make([]string, 0, len(set))
	for member := range set {
		out = append(out, member)
	}
	sort.Strings(out)
	return out, nil
}

func (m *memValkey) SRem(_ context.Context, key string, members ...string) error {
	if m.fail["srem"] {
		return errBoom
	}
	if m.setExpired(key) {
		m.reapSet(key)
		return nil
	}
	set := m.sets[key]
	if set == nil {
		return nil
	}
	for _, member := range members {
		delete(set, member)
	}
	return nil
}

func (m *memValkey) PTTL(_ context.Context, key string) (time.Duration, error) {
	if m.fail["pttl"] {
		return 0, errBoom
	}
	if m.stringExpired(key) {
		m.reapString(key)
		return -2 * time.Nanosecond, nil // absent
	}
	if v, ok := m.data[key]; ok {
		_ = v
		if exp, ok := m.exp[key]; ok {
			return exp.Sub(m.now()), nil
		}
		return -1 * time.Nanosecond, nil // persistent (never written here)
	}
	return -2 * time.Nanosecond, nil
}

// Eval implements the Valkey double's scripting surface. It only knows the one
// script this package ships: it requires the exact InvalidateAllTokensLua text
// (so the adapter is proven to use the v11 Lua verbatim, not a re-derivation),
// then reproduces the SMEMBERS → per-hash DEL → DEL set → count behaviour with
// the physical keys the adapter passed.
func (m *memValkey) Eval(_ context.Context, script string, keys []string, args ...any) (int64, error) {
	if m.fail["eval"] {
		return 0, errBoom
	}
	if script != InvalidateAllTokensLua {
		return 0, fmt.Errorf("memValkey: eval got script %q, want InvalidateAllTokensLua verbatim", script)
	}
	if len(keys) != 1 {
		return 0, fmt.Errorf("memValkey: eval got %d KEYS, want 1", len(keys))
	}
	if len(args) != 1 {
		return 0, fmt.Errorf("memValkey: eval got %d ARGV, want 1", len(args))
	}
	prefix, ok := args[0].(string)
	if !ok {
		return 0, fmt.Errorf("memValkey: eval ARGV[1] is %T, want string", args[0])
	}
	m.evalLog = append(m.evalLog, evalCall{script: script, keys: append([]string(nil), keys...), args: append([]any(nil), args...)})

	hashes, err := m.SMembers(context.Background(), keys[0])
	if err != nil {
		return 0, err
	}
	for _, h := range hashes {
		if _, err := m.Del(context.Background(), prefix+h); err != nil {
			return 0, err
		}
	}
	if _, err := m.Del(context.Background(), keys[0]); err != nil {
		return 0, err
	}
	return int64(len(hashes)), nil
}

// --- expiry helpers ---

func (m *memValkey) stringExpired(key string) bool {
	exp, ok := m.exp[key]
	return ok && !m.now().Before(exp)
}

func (m *memValkey) stringExists(key string) bool {
	if m.stringExpired(key) {
		m.reapString(key)
		return false
	}
	_, ok := m.data[key]
	return ok
}

func (m *memValkey) setExpired(key string) bool {
	exp, ok := m.setExp[key]
	return ok && !m.now().Before(exp)
}

func (m *memValkey) setExists(key string) bool {
	if m.setExpired(key) {
		m.reapSet(key)
		return false
	}
	_, ok := m.sets[key]
	return ok
}

func (m *memValkey) reapString(key string) bool {
	_, dataOK := m.data[key]
	delete(m.data, key)
	delete(m.exp, key)
	return dataOK
}

func (m *memValkey) reapSet(key string) bool {
	_, setOK := m.sets[key]
	delete(m.sets, key)
	delete(m.setExp, key)
	return setOK
}

// --- tests ---

// TestContractValkeyStore runs the shared member-token contract assertions
// against the real production adapter (ValkeyStore over an in-memory Valkey
// double with the `cmsai:` prefix). This is the proof that set/get/renewal/
// invalidate semantics match the MemoryStore contract exactly.
func TestContractValkeyStore(t *testing.T) {
	RunContractTests(t, func() Store {
		return NewValkeyStore(newMemValkey(), "cmsai:")
	})
}

// TestValkeyStorePhysicalKeys verifies the adapter applies the `cmsai:` prefix
// to both logical key shapes and passes the prefixed KEYS/ARGV into the Lua
// EVAL, so the revocation reconstructs the very same physical token keys.
func TestValkeyStorePhysicalKeys(t *testing.T) {
	ctx := context.Background()
	m := newMemValkey()
	s := NewValkeyStore(m, "cmsai:")

	const token = "tok-prefix"
	const userID uint32 = 42
	if err := s.Set(ctx, token, userID); err != nil {
		t.Fatalf("Set: %v", err)
	}

	hash := TokenHash(token)
	tokenKey := "cmsai:" + TokenKeyPrefix + hash
	indexKey := "cmsai:" + IndexKeyPrefix + "42"

	if got, ok := m.data[tokenKey]; !ok || got != "42" {
		t.Fatalf("token key %q = (%q, %v), want (\"42\", true)", tokenKey, got, ok)
	}
	if _, ok := m.sets[indexKey]; !ok {
		t.Fatalf("index set key %q absent", indexKey)
	}
	if got := m.sets[indexKey]; got[hash] != struct{}{} {
		t.Fatalf("index set member: hash %q not registered (members=%v)", hash, got)
	}

	if n, err := s.InvalidateAllTokens(ctx, userID); err != nil || n != 1 {
		t.Fatalf("InvalidateAllTokens = (%d, %v), want (1, nil)", n, err)
	}
	if len(m.evalLog) != 1 {
		t.Fatalf("eval calls = %d, want 1", len(m.evalLog))
	}
	call := m.evalLog[0]
	if call.script != InvalidateAllTokensLua {
		t.Fatalf("eval script mismatch")
	}
	if len(call.keys) != 1 || call.keys[0] != indexKey {
		t.Fatalf("eval KEYS = %v, want [%q]", call.keys, indexKey)
	}
	if len(call.args) != 1 || call.args[0] != "cmsai:"+TokenKeyPrefix {
		t.Fatalf("eval ARGV = %v, want [%q]", call.args, "cmsai:"+TokenKeyPrefix)
	}
}

// TestValkeyStoreDeterministicExpiry verifies expiry and sliding renewal with a
// controllable clock (no sleeping): a token misses after its TTL lapses, and a
// successful Get renews both the token key and the index set.
func TestValkeyStoreDeterministicExpiry(t *testing.T) {
	ctx := context.Background()
	m := newMemValkey()
	now := time.Unix(1_700_000_000, 0)
	m.now = func() time.Time { return now }
	s := NewValkeyStore(m, "cmsai:")

	if err := s.Set(ctx, "tok", 5); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if d, err := s.TTL(ctx, "tok"); err != nil || d != TokenTTL {
		t.Fatalf("TTL = %v, err=%v, want %v", d, err, TokenTTL)
	}

	// Advance 120s: the remaining TTL shrinks.
	now = now.Add(120 * time.Second)
	before, err := s.TTL(ctx, "tok")
	if err != nil || before != TokenTTL-120*time.Second {
		t.Fatalf("TTL before renewal = %v, err=%v, want %v", before, err, TokenTTL-120*time.Second)
	}

	// A hit renews: remaining TTL returns to the full contract TTL.
	if got, ok, err := s.Get(ctx, "tok"); err != nil || !ok || got != 5 {
		t.Fatalf("Get renewal = (%d, %v, %v), want (5, true, nil)", got, ok, err)
	}
	after, err := s.TTL(ctx, "tok")
	if err != nil || after != TokenTTL {
		t.Fatalf("TTL after renewal = %v, err=%v, want %v", after, err, TokenTTL)
	}
	if after <= before {
		t.Fatalf("remaining TTL did not increase: before=%v after=%v", before, after)
	}

	// The index set shares the token's TTL and is renewed alongside it.
	indexKey := "cmsai:" + IndexKey(5)
	if !m.now().Before(m.setExp[indexKey]) {
		t.Fatalf("index set expired, want live")
	}

	// Advance past the TTL: the token expires and Get misses.
	now = now.Add(TokenTTL + time.Second)
	if _, ok, err := s.Get(ctx, "tok"); err != nil || ok {
		t.Fatalf("Get after expiry = (ok=%v, err=%v), want miss", ok, err)
	}
	if _, ok := m.data["cmsai:"+TokenKey("tok")]; ok {
		t.Fatalf("token key not reaped after expiry")
	}
}

// TestValkeyStoreStalePrune verifies Set prunes index members whose token key
// has lapsed (the EXISTS sweep in addToTokenIndex), mirroring MemoryStore.Set.
func TestValkeyStoreStalePrune(t *testing.T) {
	ctx := context.Background()
	m := newMemValkey()
	now := time.Unix(1_700_000_000, 0)
	m.now = func() time.Time { return now }
	s := NewValkeyStore(m, "cmsai:")

	if err := s.Set(ctx, "old", 7); err != nil {
		t.Fatalf("Set old: %v", err)
	}
	// "old" expires, but its hash stays in the index (no prune has run).
	now = now.Add(TokenTTL + time.Second)
	if err := s.Set(ctx, "new", 7); err != nil {
		t.Fatalf("Set new: %v", err)
	}

	indexKey := "cmsai:" + IndexKey(7)
	set := m.sets[indexKey]
	if _, ok := set[TokenHash("old")]; ok {
		t.Fatalf("stale member for expired token still in index after Set")
	}
	if _, ok := set[TokenHash("new")]; !ok {
		t.Fatalf("new member missing from index after Set")
	}
}

// TestValkeyStoreLuaAtomicity verifies InvalidateAllTokens runs one EVAL that
// deletes the index set and every user token while another user's token
// survives — the Lua-atomic cross-process contract.
func TestValkeyStoreLuaAtomicity(t *testing.T) {
	ctx := context.Background()
	m := newMemValkey()
	s := NewValkeyStore(m, "cmsai:")

	for _, tok := range []string{"a", "b", "c"} {
		if err := s.Set(ctx, tok, 9); err != nil {
			t.Fatalf("Set %s: %v", tok, err)
		}
	}
	if err := s.Set(ctx, "other", 10); err != nil {
		t.Fatalf("Set other: %v", err)
	}

	n, err := s.InvalidateAllTokens(ctx, 9)
	if err != nil || n != 3 {
		t.Fatalf("InvalidateAllTokens = (%d, %v), want (3, nil)", n, err)
	}
	if len(m.evalLog) != 1 {
		t.Fatalf("expected exactly one EVAL, got %d", len(m.evalLog))
	}
	if _, ok := m.sets["cmsai:"+IndexKey(9)]; ok {
		t.Fatalf("index set not deleted by Lua")
	}
	for _, tok := range []string{"a", "b", "c"} {
		if _, ok, err := s.Get(ctx, tok); err != nil || ok {
			t.Fatalf("Get(%s) = (ok=%v, err=%v), want miss", tok, ok, err)
		}
	}
	if got, ok, err := s.Get(ctx, "other"); err != nil || !ok || got != 10 {
		t.Fatalf("other user's token = (%d, %v, %v), want (10, true, nil)", got, ok, err)
	}
}

// TestValkeyStoreFailureSurfacesError proves a Valkey failure is returned to
// the caller (never a panic, never a silent success) — the fail-closed
// behaviour the member domain requires.
func TestValkeyStoreFailureSurfacesError(t *testing.T) {
	ctx := context.Background()
	m := newMemValkey()
	s := NewValkeyStore(m, "cmsai:")

	m.failCmd("set")
	if err := s.Set(ctx, "tok", 1); !errors.Is(err, errBoom) {
		t.Fatalf("Set with failing client = %v, want errBoom", err)
	}
	m.fail = map[string]bool{}

	if err := s.Set(ctx, "tok", 1); err != nil {
		t.Fatalf("Set: %v", err)
	}
	m.failCmd("get")
	if _, _, err := s.Get(ctx, "tok"); !errors.Is(err, errBoom) {
		t.Fatalf("Get with failing client = %v, want errBoom", err)
	}
	m.fail = map[string]bool{}

	m.failCmd("eval")
	if _, err := s.InvalidateAllTokens(ctx, 1); !errors.Is(err, errBoom) {
		t.Fatalf("InvalidateAllTokens with failing client = %v, want errBoom", err)
	}
}
