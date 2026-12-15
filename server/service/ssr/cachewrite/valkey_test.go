package cachewrite

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachestore"
)

// fakeValkeyClient simulates the narrow Valkey surface the CAS store uses: a
// value map, a version-marker map, tag member sets and per-key TTLs. Its Eval
// reproduces the casScript semantics in Go (read marker, compare, write value
// and marker together), so the tests assert on the real store behaviour rather
// than on a recording of arguments. Individual commands can be failed for
// fault-injection assertions.
type fakeValkeyClient struct {
	values   map[string]string
	versions map[string]int64
	sets     map[string]map[string]struct{}
	ttls     map[string]time.Duration

	failEval    bool
	failSAdd    bool
	evalErr     error
	sawEvalKeys []string
}

func newFakeValkeyClient() *fakeValkeyClient {
	return &fakeValkeyClient{
		values:   map[string]string{},
		versions: map[string]int64{},
		sets:     map[string]map[string]struct{}{},
		ttls:     map[string]time.Duration{},
	}
}

func (f *fakeValkeyClient) Eval(_ context.Context, _ string, keys []string, args ...any) (int64, error) {
	if f.failEval {
		return 0, f.evalErr
	}
	f.sawEvalKeys = append([]string{}, keys...)
	// keys[0]=value key, keys[1]=version marker key; args[0]=version, args[1]=value.
	valueKey, versionKey := keys[0], keys[1]
	version := args[0].(int64)
	value := args[1].(string)
	if cur, ok := f.versions[versionKey]; ok && cur >= version {
		return 0, nil
	}
	f.values[valueKey] = value
	f.versions[versionKey] = version
	return 1, nil
}

func (f *fakeValkeyClient) SAdd(_ context.Context, key string, members ...string) error {
	if f.failSAdd {
		return errors.New("sadd failed")
	}
	if f.sets[key] == nil {
		f.sets[key] = map[string]struct{}{}
	}
	for _, m := range members {
		f.sets[key][m] = struct{}{}
	}
	return nil
}

func (f *fakeValkeyClient) TTL(_ context.Context, key string) (time.Duration, error) {
	return f.ttls[key], nil
}

func (f *fakeValkeyClient) Expire(_ context.Context, key string, ttl time.Duration) error {
	f.ttls[key] = ttl
	return nil
}

func testPayload() Payload {
	return Payload{Body: []byte("<html>rendered</html>"), ResponseType: ResponseTypeHTML, Tags: []string{"domain:example.com", "content:vod:42"}}
}

func testKey() string {
	return "cmsai:page:example.com|zh-Hans|/vod/42||auth0|tpldefault"
}

// decodeValue parses the stored value JSON and returns body + response_type.
func decodeValue(t *testing.T, raw string) (string, string) {
	t.Helper()
	var v struct {
		Body         string `json:"body"`
		ResponseType string `json:"response_type"`
	}
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("stored value %q is not the {body, response_type} JSON shape: %v", raw, err)
	}
	return v.Body, v.ResponseType
}

// TestValkeyStoreCompareAndSet pins the atomic version CAS against the fake
// Valkey: an older or equal version never overwrites a newer stored entry, and
// the value stays in the v11 {body, response_type} shape with the version kept
// out of the value.
func TestValkeyStoreCompareAndSet(t *testing.T) {
	client := newFakeValkeyClient()
	store := NewValkeyStore(client, "")
	ctx := context.Background()
	key := testKey()

	// First write (version 5) lands.
	written, err := store.Put(ctx, key, 5, testPayload(), time.Minute)
	if err != nil || !written {
		t.Fatalf("first Put = written=%t err=%v, want written=true nil", written, err)
	}
	body, rt := decodeValue(t, client.values[key])
	if body != "<html>rendered</html>" || rt != ResponseTypeHTML {
		t.Fatalf("stored value = body %q type %q, want rendered/html", body, rt)
	}
	if client.versions[key+versionKeySuffix] != 5 {
		t.Fatalf("version marker = %d, want 5", client.versions[key+versionKeySuffix])
	}
	if strings.Contains(client.values[key], "version") {
		t.Fatalf("value %q must not embed the write-side version", client.values[key])
	}

	// Same version is not re-written.
	written, err = store.Put(ctx, key, 5, Payload{Body: []byte("again")}, time.Minute)
	if err != nil || written {
		t.Fatalf("same-version Put = written=%t err=%v, want written=false nil", written, err)
	}

	// Older version must not overwrite (版本过旧不得覆盖).
	written, err = store.Put(ctx, key, 3, Payload{Body: []byte("STALE")}, time.Minute)
	if err != nil || written {
		t.Fatalf("older-version Put = written=%t err=%v, want written=false nil", written, err)
	}
	body, _ = decodeValue(t, client.values[key])
	if body != "<html>rendered</html>" {
		t.Fatalf("older backfill overwrote the newer render: body %q", body)
	}

	// Newer version overwrites.
	written, err = store.Put(ctx, key, 7, Payload{Body: []byte("newer"), ResponseType: ResponseTypeHTML}, time.Minute)
	if err != nil || !written {
		t.Fatalf("newer-version Put = written=%t err=%v, want written=true nil", written, err)
	}
	if client.versions[key+versionKeySuffix] != 7 {
		t.Fatalf("version marker = %d, want 7", client.versions[key+versionKeySuffix])
	}
	body, _ = decodeValue(t, client.values[key])
	if body != "newer" {
		t.Fatalf("stored body = %q, want newer", body)
	}
}

// TestValkeyStoreDistinctKeysHaveIndependentVersions asserts the marker is per
// key: a CAS skip on one key never affects another key's version.
func TestValkeyStoreDistinctKeysHaveIndependentVersions(t *testing.T) {
	client := newFakeValkeyClient()
	store := NewValkeyStore(client, "")
	ctx := context.Background()

	if written, err := store.Put(ctx, "k1", 5, testPayload(), time.Minute); err != nil || !written {
		t.Fatalf("k1 Put = %t %v, want written", written, err)
	}
	// k2 has no marker yet: an old version is the first write and must land.
	if written, err := store.Put(ctx, "k2", 2, testPayload(), time.Minute); err != nil || !written {
		t.Fatalf("k2 first Put(2) = %t %v, want written (absent marker)", written, err)
	}
	if client.versions["k2"+versionKeySuffix] != 2 {
		t.Fatalf("k2 marker = %d, want 2", client.versions["k2"+versionKeySuffix])
	}
	// k1 marker is untouched by k2's write.
	if client.versions["k1"+versionKeySuffix] != 5 {
		t.Fatalf("k1 marker = %d, want 5", client.versions["k1"+versionKeySuffix])
	}
}

// TestValkeyStoreRegistersTags asserts the payload tags land in the shared
// cmsai:pagetag:{tag} member sets (the same namespace cachestore.InvalidateTag
// reads), and the set TTL is extended, never shortened.
func TestValkeyStoreRegistersTags(t *testing.T) {
	client := newFakeValkeyClient()
	// A pre-existing set with a long TTL must not be shortened by a short-TTL write.
	domainSetKey := cachestore.TagPrefix + "domain:example.com"
	client.sets[domainSetKey] = map[string]struct{}{"old-key": {}}
	client.ttls[domainSetKey] = 3600 * time.Second

	store := NewValkeyStore(client, "")
	ctx := context.Background()
	key := testKey()

	written, err := store.Put(ctx, key, 5, testPayload(), 300*time.Second)
	if err != nil || !written {
		t.Fatalf("Put = %t %v, want written", written, err)
	}

	for _, tag := range []string{"domain:example.com", "content:vod:42"} {
		setKey := cachestore.TagPrefix + tag
		members := client.sets[setKey]
		if _, ok := members[key]; !ok {
			t.Fatalf("tag set %q missing member %q (members %v)", setKey, key, members)
		}
	}

	// domain set already had a 3600s TTL: must not be shortened to 300+60=360s.
	if got := client.ttls[domainSetKey]; got != 3600*time.Second {
		t.Fatalf("domain set TTL = %v, want 3600s (never shortened)", got)
	}
	// content set was absent: TTL extended to page TTL + buffer.
	contentSetKey := cachestore.TagPrefix + "content:vod:42"
	if got := client.ttls[contentSetKey]; got != 300*time.Second+cachestore.TagSetTTLBuffer {
		t.Fatalf("content set TTL = %v, want %v", got, 300*time.Second+cachestore.TagSetTTLBuffer)
	}
}

// TestValkeyStoreTagFailureDoesNotFailWrite asserts the best-effort tag
// registration: a tag SADD failure never fails the value write (v11 put()).
func TestValkeyStoreTagFailureDoesNotFailWrite(t *testing.T) {
	client := newFakeValkeyClient()
	client.failSAdd = true
	store := NewValkeyStore(client, "")
	ctx := context.Background()

	written, err := store.Put(ctx, testKey(), 5, testPayload(), time.Minute)
	if err != nil || !written {
		t.Fatalf("Put with tag failure = written=%t err=%v, want written=true nil (tags best-effort)", written, err)
	}
	if _, ok := client.values[testKey()]; !ok {
		t.Fatalf("value not persisted despite tag failure")
	}
}

// TestValkeyStoreEvalFailureReturnsError asserts a Valkey failure is surfaced
// as an error (which Service.Write maps to ReasonStoreFailure) and does not
// claim written.
func TestValkeyStoreEvalFailureReturnsError(t *testing.T) {
	client := newFakeValkeyClient()
	client.failEval = true
	client.evalErr = errors.New("valkey unavailable")
	store := NewValkeyStore(client, "")
	ctx := context.Background()

	written, err := store.Put(ctx, testKey(), 5, testPayload(), time.Minute)
	if err == nil || written {
		t.Fatalf("Put with eval failure = written=%t err=%v, want written=false non-nil error", written, err)
	}
}

// TestValkeyStoreNilClientReturnsError asserts a nil client fails closed (an
// error, never a panic), so a mis-wired store degrades the page gracefully.
func TestValkeyStoreNilClientReturnsError(t *testing.T) {
	store := NewValkeyStore(nil, "")
	written, err := store.Put(context.Background(), testKey(), 5, testPayload(), time.Minute)
	if err == nil || written {
		t.Fatalf("nil-client Put = written=%t err=%v, want written=false non-nil error", written, err)
	}
}

// TestValkeyStoreAppliesPrefix asserts the store prefix is applied uniformly
// to the value key, the marker and the tag set, so project isolation and the
// read side's physical keys stay consistent.
func TestValkeyStoreAppliesPrefix(t *testing.T) {
	client := newFakeValkeyClient()
	store := NewValkeyStore(client, "proj:")
	ctx := context.Background()

	written, err := store.Put(ctx, testKey(), 5, testPayload(), time.Minute)
	if err != nil || !written {
		t.Fatalf("Put = %t %v, want written", written, err)
	}
	if _, ok := client.values["proj:"+testKey()]; !ok {
		t.Fatalf("prefixed value key %q not written", "proj:"+testKey())
	}
	if client.versions["proj:"+testKey()+versionKeySuffix] != 5 {
		t.Fatalf("prefixed marker missing or wrong")
	}
	if _, ok := client.sets["proj:"+cachestore.TagPrefix+"domain:example.com"]; !ok {
		t.Fatalf("prefixed tag set not written")
	}
}

// TestValkeyStoreNoExpiryTTL asserts a non-positive TTL writes without expiry
// (mirroring cachestore.Put's ttl <= 0), rather than erroring or expiring
// immediately.
func TestValkeyStoreNoExpiryTTL(t *testing.T) {
	client := newFakeValkeyClient()
	store := NewValkeyStore(client, "")
	ctx := context.Background()

	written, err := store.Put(ctx, testKey(), 5, testPayload(), 0)
	if err != nil || !written {
		t.Fatalf("Put(ttl=0) = %t %v, want written", written, err)
	}
	if _, ok := client.values[testKey()]; !ok {
		t.Fatalf("value not written for ttl=0")
	}
}

// TestValkeyStoreRoundTripsThroughService wires the production ValkeyStore into
// cachewrite.Service.Write and asserts the end-to-end contract: a valid write
// lands under the server-derived key, and a delayed old-version backfill (whose
// state re-check observed an older version) is skipped without clobbering the
// newer render — all while the generated response is always returned verbatim.
func TestValkeyStoreRoundTripsThroughService(t *testing.T) {
	client := newFakeValkeyClient()
	store := NewValkeyStore(client, "")
	checker := &stubState{state: State{Version: 5, Online: true}}
	svc := newService(store, checker, enabledPolicy(), 0)

	req := defaultRequest()
	req.License.Version = 5
	out := svc.Write(context.Background(), req)
	if !out.Written || out.Reason != ReasonWritten {
		t.Fatalf("first Write = %+v, want written", out)
	}

	key, err := expectedKey(defaultLicense())
	if err != nil {
		t.Fatalf("expectedKey: %v", err)
	}
	if _, ok := client.values[key]; !ok {
		t.Fatalf("value missing under derived key %q", key)
	}

	// Backfill whose state re-check observed the old version 3.
	checker.state = State{Version: 3, Online: true}
	req.License.Version = 3
	req.Body = []byte("STALE-BACKFILL")
	out = svc.Write(context.Background(), req)
	if out.Written || out.Reason != ReasonStoreSkipped {
		t.Fatalf("old backfill = %+v, want written=false reason=store_skipped", out)
	}
	body, _ := decodeValue(t, client.values[key])
	if body != "<html>rendered</html>" {
		t.Fatalf("stale backfill overwrote the newer render: %q", body)
	}
	if string(out.Body) != "STALE-BACKFILL" {
		t.Fatalf("skipped backfill must still return its generated response, got %q", out.Body)
	}
}

// TestValkeyStoreFailureThroughService asserts the degrade invariant end to
// end: a Valkey EVAL failure surfaces as ReasonStoreFailure while the rendered
// response is returned verbatim (写失败不影响页面).
func TestValkeyStoreFailureThroughService(t *testing.T) {
	client := newFakeValkeyClient()
	client.failEval = true
	client.evalErr = errors.New("valkey down")
	store := NewValkeyStore(client, "")
	svc := newService(store, &stubState{state: State{Version: 5, Online: true}}, enabledPolicy(), 0)

	out := svc.Write(context.Background(), defaultRequest())
	if out.Written || out.Reason != ReasonStoreFailure {
		t.Fatalf("Write = %+v, want written=false reason=store_failure", out)
	}
	if string(out.Body) != "<html>rendered</html>" || out.ContentType != "text/html; charset=utf-8" {
		t.Fatalf("store failure must return the generated response verbatim, got body=%q type=%q", out.Body, out.ContentType)
	}
}

// TestTTLSeconds pins the TTL→seconds conversion for the Lua script.
func TestTTLSeconds(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want int64
	}{
		{time.Minute, 60},
		{300 * time.Second, 300},
		{0, 0},
		{-time.Second, 0},
		{1500 * time.Millisecond, 1}, // 1.5s floors to 1
	}
	for _, tc := range cases {
		if got := ttlSeconds(tc.in); got != tc.want {
			t.Errorf("ttlSeconds(%v) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

var _ Store = (*ValkeyStore)(nil)
