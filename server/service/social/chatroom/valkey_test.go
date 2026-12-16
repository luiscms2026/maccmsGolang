// Regression tests for the Valkey Cache adapter (valkey.go): the production
// mute-authority boundary over a go-redis command surface. The command mapping
// (EXISTS / SET value EX ttl / DEL on chatroom:mute:<uid>), the nil-client
// fail-closed behaviour and the "Valkey unavailable → Send fails, never
// guesses" negative are asserted with a stateful fake and, for the over-the-wire
// path, against a real synthetic Valkey (VALKEY_ADDR) or an unreachable client.
package chatroom

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// fakeMuteClient is a stateful in-memory muteValkeyClient: it records SET
// values and TTLs and can be told to fail, so the adapter's key shape, command
// mapping and fail-closed behaviour are asserted without a Valkey instance.
type fakeMuteClient struct {
	mu     sync.Mutex
	keys   map[string]bool
	ttls   map[string]time.Duration
	values map[string]string
	fail   error
}

func newFakeMuteClient() *fakeMuteClient {
	return &fakeMuteClient{
		keys:   map[string]bool{},
		ttls:   map[string]time.Duration{},
		values: map[string]string{},
	}
}

func (f *fakeMuteClient) Exists(_ context.Context, key string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return false, f.fail
	}
	return f.keys[key], nil
}

func (f *fakeMuteClient) Set(_ context.Context, key string, value any, ttl time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.keys[key] = true
	f.ttls[key] = ttl
	f.values[key] = fmt.Sprint(value)
	return nil
}

func (f *fakeMuteClient) Del(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	delete(f.keys, key)
	delete(f.ttls, key)
	delete(f.values, key)
	return nil
}

// snapshot returns the recorded state of key (present, ttl, value).
func (f *fakeMuteClient) snapshot(key string) (bool, time.Duration, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.keys[key], f.ttls[key], f.values[key]
}

// TestMuteCacheSetIsMutedDelete asserts the adapter maps IsMuted→EXISTS,
// SetMute→SET value EX ttlSec and DeleteMute→DEL on the exact
// chatroom:mute:<uid> key.
func TestMuteCacheSetIsMutedDelete(t *testing.T) {
	client := newFakeMuteClient()
	cache := NewMuteCache(client)
	ctx := context.Background()

	if muted, err := cache.IsMuted(ctx, 42); err != nil || muted {
		t.Fatalf("IsMuted(42) = %t, %v; want false, nil", muted, err)
	}

	if err := cache.SetMute(ctx, 42, 600); err != nil {
		t.Fatalf("SetMute error = %v", err)
	}
	present, ttl, value := client.snapshot("chatroom:mute:42")
	if !present || ttl != 600*time.Second || value != "1" {
		t.Fatalf("set key = present=%t ttl=%v value=%q, want present, 10m, \"1\"", present, ttl, value)
	}

	if muted, err := cache.IsMuted(ctx, 42); err != nil || !muted {
		t.Fatalf("IsMuted(42) after set = %t, %v; want true, nil", muted, err)
	}

	if err := cache.DeleteMute(ctx, 42); err != nil {
		t.Fatalf("DeleteMute error = %v", err)
	}
	if muted, err := cache.IsMuted(ctx, 42); err != nil || muted {
		t.Fatalf("IsMuted(42) after del = %t, %v; want false, nil", muted, err)
	}
}

// TestMuteCacheDeleteMissingKeyIdempotent asserts DEL on a missing key is a
// no-op (v11 delete()), so repeated unmute is idempotent.
func TestMuteCacheDeleteMissingKeyIdempotent(t *testing.T) {
	cache := NewMuteCache(newFakeMuteClient())
	if err := cache.DeleteMute(context.Background(), 7); err != nil {
		t.Fatalf("DeleteMute(missing) error = %v, want nil (idempotent no-op)", err)
	}
}

// TestMuteCacheSetNonPositiveTTLRejected asserts the adapter refuses to mint a
// persistent (non-expiring) mute key from a non-positive TTL.
func TestMuteCacheSetNonPositiveTTLRejected(t *testing.T) {
	client := newFakeMuteClient()
	cache := NewMuteCache(client)
	if err := cache.SetMute(context.Background(), 42, 0); err == nil {
		t.Fatal("SetMute(ttl=0) error = nil, want error (no persistent mute)")
	}
	if present, _, _ := client.snapshot("chatroom:mute:42"); present {
		t.Fatal("SetMute(ttl=0) must not set the key")
	}
}

// TestMuteCacheNilClientFailsClosed asserts a nil client fails closed on every
// method: IsMuted returns an error, never "not muted".
func TestMuteCacheNilClientFailsClosed(t *testing.T) {
	cache := NewMuteCache(nil)
	ctx := context.Background()
	if _, err := cache.IsMuted(ctx, 42); err == nil {
		t.Fatal("IsMuted(nil client) error = nil, want error (fail closed)")
	}
	if err := cache.SetMute(ctx, 42, 600); err == nil {
		t.Fatal("SetMute(nil client) error = nil, want error")
	}
	if err := cache.DeleteMute(ctx, 42); err == nil {
		t.Fatal("DeleteMute(nil client) error = nil, want error")
	}
}

// TestMuteCacheFromRedisNilFailsClosed pins the exported production
// constructor: NewMuteCacheFromRedis(nil) must fail closed rather than panic on
// a nil go-redis command surface.
func TestMuteCacheFromRedisNilFailsClosed(t *testing.T) {
	cache := NewMuteCacheFromRedis(nil)
	if _, err := cache.IsMuted(context.Background(), 42); err == nil {
		t.Fatal("IsMuted(nil redis client) error = nil, want error (fail closed)")
	}
}

// TestMuteCacheAuthorityFailureFailsSend is the negative-example anchor
// "Valkey 不可用时 Send 失败而非猜测放行 (fail 不 guess)": a mute authority that
// returns an error makes Send fail — no message written, no publish — instead of
// guessing "not muted" and letting the send through.
func TestMuteCacheAuthorityFailureFailsSend(t *testing.T) {
	repo := newMemRepo(1)
	client := newFakeMuteClient()
	client.fail = errors.New("valkey down")
	svc := New(repo, NewMuteCache(client), &recordingBroadcaster{}, &recordingLogger{}, func() Config {
		return Config{Enabled: true, Login: true, MaxLength: 500}
	})

	_, err := svc.Send(context.Background(), &Viewer{ID: 1, Name: "alice"}, "10.0.0.1", SendRequest{VodID: 42, Content: "hi"})
	if err == nil {
		t.Fatal("Send() error = nil, want error (authority unavailable must not guess)")
	}
	if Code(err) != "" {
		t.Fatalf("Send() code = %q, want a raw authority error, not a mapped mute code", Code(err))
	}
	if rows := repo.messageSnapshot(); len(rows) != 0 {
		t.Fatalf("failed Send wrote messages = %+v, want none", rows)
	}
}

// TestMuteCacheAuthorityDrivesMute is the positive-example anchor over the
// adapter: Mute sets the Valkey TTL key as the sole authority (SET value EX
// minutes*60), Unmute deletes it, and Send is gated by that authority.
func TestMuteCacheAuthorityDrivesMute(t *testing.T) {
	repo := newMemRepo(1)
	client := newFakeMuteClient()
	svc := New(repo, NewMuteCache(client), &recordingBroadcaster{}, &recordingLogger{}, func() Config {
		return Config{Enabled: true, Login: true, MaxLength: 500, MuteDefaultMinutes: 60}
	})
	svc.now = fixedNow

	if _, err := svc.Mute(context.Background(), 1, 9, 10); err != nil {
		t.Fatalf("Mute() error = %v", err)
	}
	if present, ttl, _ := client.snapshot("chatroom:mute:1"); !present || ttl != 600*time.Second {
		t.Fatalf("authority key = present=%t ttl=%v, want present, 10m", present, ttl)
	}

	if _, err := svc.Send(context.Background(), &Viewer{ID: 1, Name: "alice"}, "10.0.0.1", SendRequest{VodID: 42, Content: "hi"}); Code(err) != CodeChatroomMuted {
		t.Fatalf("Send(muted) code = %q, want %q (err=%v)", Code(err), CodeChatroomMuted, err)
	}

	if _, err := svc.Unmute(context.Background(), 1, 9); err != nil {
		t.Fatalf("Unmute() error = %v", err)
	}
	if present, _, _ := client.snapshot("chatroom:mute:1"); present {
		t.Fatal("authority key must be deleted after Unmute")
	}
	if _, err := svc.Send(context.Background(), &Viewer{ID: 1, Name: "alice"}, "10.0.0.1", SendRequest{VodID: 42, Content: "hi"}); err != nil {
		t.Fatalf("Send(after unmute) error = %v, want nil", err)
	}
}

// TestMuteCacheUnreachableFailsClosed proves the real go-redis client surfaces
// a connection failure as an error (fail-closed), not "not muted" — a genuine
// "Valkey down" negative over the wire adapter, with no Valkey instance needed.
func TestMuteCacheUnreachableFailsClosed(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{
		Addr:         "127.0.0.1:1",
		DialTimeout:  200 * time.Millisecond,
		ReadTimeout:  200 * time.Millisecond,
		WriteTimeout: 200 * time.Millisecond,
		MaxRetries:   -1,
	})
	t.Cleanup(func() { _ = rdb.Close() })

	cache := NewMuteCacheFromRedis(rdb)
	if _, err := cache.IsMuted(context.Background(), 42); err == nil {
		t.Fatal("IsMuted(unreachable valkey) error = nil, want error (fail closed)")
	}
}

// TestMuteCacheRealValkey exercises the production MuteCache against a real
// isolated Valkey, proving the observable TTL authority over the wire: after
// SetMute the key chatroom:mute:<uid> exists with a TTL in (0, minutes*60],
// IsMuted reports true, and after DeleteMute it is gone.
//
// It needs a standalone synthetic Valkey/Redis instance: set VALKEY_ADDR=
// host:port (the test uses DB 12 and FlushDB at the start to isolate itself).
// Unset → skip; set but unreachable → fail (a mis-configured run cannot
// masquerade as a pass).
func TestMuteCacheRealValkey(t *testing.T) {
	addr := os.Getenv("VALKEY_ADDR")
	if addr == "" {
		t.Skip("VALKEY_ADDR not set; needs a standalone synthetic Valkey instance")
	}
	ctx := context.Background()
	rdb := redis.NewClient(&redis.Options{Addr: addr, DB: 12})
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("Valkey ping %s: %v", addr, err)
	}
	if err := rdb.FlushDB(ctx).Err(); err != nil {
		t.Fatalf("Valkey flushdb: %v", err)
	}

	cache := NewMuteCacheFromRedis(rdb)

	if muted, err := cache.IsMuted(ctx, 42); err != nil || muted {
		t.Fatalf("IsMuted(42) = %t, %v; want false, nil", muted, err)
	}

	if err := cache.SetMute(ctx, 42, 600); err != nil {
		t.Fatalf("SetMute error = %v", err)
	}
	if muted, err := cache.IsMuted(ctx, 42); err != nil || !muted {
		t.Fatalf("IsMuted(42) after set = %t, %v; want true, nil", muted, err)
	}
	ttl, err := rdb.TTL(ctx, "chatroom:mute:42").Result()
	if err != nil {
		t.Fatalf("TTL: %v", err)
	}
	if ttl <= 0 || ttl > 600*time.Second {
		t.Fatalf("TTL = %v, want in (0, 10m]", ttl)
	}

	if err := cache.DeleteMute(ctx, 42); err != nil {
		t.Fatalf("DeleteMute error = %v", err)
	}
	if muted, err := cache.IsMuted(ctx, 42); err != nil || muted {
		t.Fatalf("IsMuted(42) after del = %t, %v; want false, nil", muted, err)
	}

	_ = rdb.Del(ctx, "chatroom:mute:42")
}
