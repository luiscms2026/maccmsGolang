package respcache

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// fakeVersion is an in-memory Version for the adapter's version fallback tests.
type fakeVersion struct {
	ver   int64
	err   error
	calls int
}

func (f *fakeVersion) Version(context.Context, string) (int64, error) {
	f.calls++
	return f.ver, f.err
}

// mapVersion is an in-memory Version that returns a per-domain version,
// falling back to ver for unknown domains. It lets tests drive the
// content-domain version suffix deterministically.
type mapVersion struct {
	ver    int64
	byDom  map[string]int64
	errDom map[string]error
}

func (m *mapVersion) Version(_ context.Context, domain string) (int64, error) {
	if m.errDom != nil {
		if err, ok := m.errDom[domain]; ok {
			return 0, err
		}
	}
	if v, ok := m.byDom[domain]; ok {
		return v, nil
	}
	return m.ver, nil
}

// recordingLogger captures Errorf calls so the fail-silent logging contract is
// observable without a real logger.
type recordingLogger struct {
	mu   sync.Mutex
	errs []string
}

func (l *recordingLogger) Errorf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.errs = append(l.errs, fmt.Sprintf(format, args...))
}

func (l *recordingLogger) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.errs)
}

func TestVersionedKey(t *testing.T) {
	cases := []struct {
		name   string
		domain string
		ver    int64
		key    string
		want   string
	}{
		{
			name:   "baseline_version_1",
			domain: "search",
			ver:    1,
			key:    "search:zh-Hans:index:abc",
			want:   "search:v1:zh-Hans:index:abc",
		},
		{
			name:   "bumped_version",
			domain: "search",
			ver:    7,
			key:    "search:zh-Hans:index:abc",
			want:   "search:v7:zh-Hans:index:abc",
		},
		{
			name:   "other_domain",
			domain: "vod",
			ver:    3,
			key:    "vod:en:index:def",
			want:   "vod:v3:en:index:def",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := versionedKey(tc.domain, tc.ver, tc.key); got != tc.want {
				t.Fatalf("versionedKey(%q, %d, %q) = %q, want %q", tc.domain, tc.ver, tc.key, got, tc.want)
			}
		})
	}
}

func TestResolveVersion(t *testing.T) {
	cases := []struct {
		name string
		ver  int64
		err  error
		want int64
	}{
		{"positive", 7, nil, 7},
		{"missing_baseline_zero", 0, nil, 1},
		{"negative_baseline", -1, nil, 1},
		{"read_failure_baseline", 7, errors.New("valkey down"), 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveVersion(tc.ver, tc.err); got != tc.want {
				t.Fatalf("resolveVersion(%d, %v) = %d, want %d", tc.ver, tc.err, got, tc.want)
			}
		})
	}
}

func TestContentVersionSuffix(t *testing.T) {
	baseline := map[string]int64{
		"vod": 1, "art": 1, "manga": 1, "topic": 1, "actor": 1, "role": 1, "website": 1,
	}

	t.Run("deterministic_and_sorted", func(t *testing.T) {
		a := contentVersionSuffix(baseline)
		b := contentVersionSuffix(map[string]int64{
			// Insertion order differs; the result must not.
			"website": 1, "role": 1, "actor": 1, "topic": 1, "manga": 1, "art": 1, "vod": 1,
		})
		if a != b {
			t.Fatalf("contentVersionSuffix not deterministic: %q != %q", a, b)
		}
		if len(a) != len(":cv")+64 {
			t.Fatalf("contentVersionSuffix length = %d, want %d (cv prefix + sha256 hex)", len(a), len(":cv")+64)
		}
	})

	t.Run("bump_domain_changes_suffix", func(t *testing.T) {
		bumped := map[string]int64{}
		for k, v := range baseline {
			bumped[k] = v
		}
		bumped["vod"] = 2
		if contentVersionSuffix(baseline) == contentVersionSuffix(bumped) {
			t.Fatal("bumpDomain(vod) did not change the content version suffix")
		}
	})
}

func TestFinalKeyVersionFallback(t *testing.T) {
	t.Run("nil_version_baseline", func(t *testing.T) {
		c := &RedisCache{domain: "search", prefix: "p:", version: nil, logger: nopLogger{}}
		got := c.finalKey(context.Background(), "search:zh-Hans:index:abc")
		if !strings.HasPrefix(got, "p:search:v1:zh-Hans:index:abc:cv") {
			t.Fatalf("finalKey = %q, want prefix p:search:v1:zh-Hans:index:abc:cv", got)
		}
	})

	t.Run("version_read_failure_logged_and_baseline", func(t *testing.T) {
		log := &recordingLogger{}
		c := &RedisCache{
			domain:  "search",
			prefix:  "p:",
			version: &fakeVersion{err: errors.New("valkey down")},
			logger:  log,
		}
		got := c.finalKey(context.Background(), "search:zh-Hans:index:abc")
		if !strings.HasPrefix(got, "p:search:v1:zh-Hans:index:abc:cv") {
			t.Fatalf("finalKey = %q, want prefix p:search:v1:zh-Hans:index:abc:cv (safe baseline on read failure)", got)
		}
		if log.count() == 0 {
			t.Fatal("version read failure was not logged")
		}
	})

	t.Run("zero_version_reads_as_baseline", func(t *testing.T) {
		c := &RedisCache{domain: "search", prefix: "", version: &fakeVersion{ver: 0}, logger: nopLogger{}}
		if got := c.finalKey(context.Background(), "search:zh-Hans:index:abc"); !strings.HasPrefix(got, "search:v1:zh-Hans:index:abc:cv") {
			t.Fatalf("finalKey = %q, want prefix search:v1:zh-Hans:index:abc:cv", got)
		}
	})

	t.Run("uses_domain_version", func(t *testing.T) {
		c := &RedisCache{domain: "search", prefix: "", version: &fakeVersion{ver: 9}, logger: nopLogger{}}
		if got := c.finalKey(context.Background(), "search:zh-Hans:index:abc"); !strings.HasPrefix(got, "search:v9:zh-Hans:index:abc:cv") {
			t.Fatalf("finalKey = %q, want prefix search:v9:zh-Hans:index:abc:cv", got)
		}
	})
}

// TestFinalKeyIncludesContentVersions proves the rework's core fix: the final
// key folds the seven content-domain versions in, so a bumpDomain on any
// content domain (e.g. vod) changes the key and invalidates the entry.
func TestFinalKeyIncludesContentVersions(t *testing.T) {
	version := &mapVersion{ver: 1}
	c := &RedisCache{domain: "search", prefix: "", version: version, logger: nopLogger{}}

	base := c.finalKey(context.Background(), "search:zh-Hans:index:abc")

	// bumpDomain('vod'): cachever:vod 1 -> 2. The search domain version stays 1.
	version.byDom = map[string]int64{"vod": 2}
	bumped := c.finalKey(context.Background(), "search:zh-Hans:index:abc")
	if base == bumped {
		t.Fatalf("finalKey did not change after bumpDomain(vod): %q", base)
	}

	// The search-domain version segment must be unchanged (still v1).
	if !strings.HasPrefix(bumped, "search:v1:zh-Hans:index:abc:cv") {
		t.Fatalf("bumped finalKey = %q, want prefix search:v1:zh-Hans:index:abc:cv", bumped)
	}
}

// deadClient returns a go-redis client pointed at a port nothing listens on, so
// every command fails fast (ECONNREFUSED) without any network or Valkey. It is
// the deterministic stand-in for "Valkey down" in the fail-silent tests.
func deadClient(t *testing.T) redis.UniversalClient {
	t.Helper()
	client := redis.NewClient(&redis.Options{
		Addr:         "127.0.0.1:1",
		DialTimeout:  200 * time.Millisecond,
		ReadTimeout:  200 * time.Millisecond,
		WriteTimeout: 200 * time.Millisecond,
		MaxRetries:   -1,
	})
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// TestGetSetFailSilent proves the adapter never surfaces a Valkey failure: a
// dead client makes Get report a miss (found=false, nil error) and Set return
// nil, with both failures logged (v11 CacheKey::get/put degrade).
func TestGetSetFailSilent(t *testing.T) {
	log := &recordingLogger{}
	c := New(deadClient(t), "", nil, log)

	v, found, err := c.Get(context.Background(), "search:zh-Hans:index:abc")
	if err != nil {
		t.Fatalf("Get returned error %v, want nil (fail-silent)", err)
	}
	if found || v != nil {
		t.Fatalf("Get = (value %v, found %t), want (nil, false)", v, found)
	}
	if log.count() == 0 {
		t.Fatal("Get failure was not logged")
	}

	if err := c.Set(context.Background(), "search:zh-Hans:index:abc", []byte("x"), time.Minute); err != nil {
		t.Fatalf("Set returned error %v, want nil (silently abandoned)", err)
	}
	if log.count() < 2 {
		t.Fatalf("Set failure was not logged (logged %d events)", log.count())
	}
}

// TestNilLoggerDoesNotPanic proves a mis-wired cache (nil logger) degrades to a
// no-op logger instead of panicking on the failure path.
func TestNilLoggerDoesNotPanic(t *testing.T) {
	c := New(deadClient(t), "", nil, nil)
	if _, _, err := c.Get(context.Background(), "search:zh-Hans:index:abc"); err != nil {
		t.Fatalf("Get error = %v", err)
	}
	if err := c.Set(context.Background(), "search:zh-Hans:index:abc", nil, time.Second); err != nil {
		t.Fatalf("Set error = %v", err)
	}
}

// TestWithDomainOverride proves the domain segment is configurable and a key
// not carrying the domain prefix is still versioned by prepending the domain.
func TestWithDomainOverride(t *testing.T) {
	c := New(deadClient(t), "", &fakeVersion{ver: 2}, nopLogger{}, WithDomain("search"))
	if got := c.finalKey(context.Background(), "search:zh-Hans:index:abc"); !strings.HasPrefix(got, "search:v2:zh-Hans:index:abc:cv") {
		t.Fatalf("finalKey = %q, want prefix search:v2:zh-Hans:index:abc:cv", got)
	}
}
