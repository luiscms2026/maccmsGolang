package searchhotrefresh

import (
	"context"
	"errors"
	"testing"
)

// fakeCache is an in-memory Cache for the bumpDomain invalidation tests.
type fakeCache struct {
	setNXCalled []string
	incrCalled  []string
	incrVal     int64
	err         error
}

func (f *fakeCache) SetNX(_ context.Context, key, value string) error {
	f.setNXCalled = append(f.setNXCalled, key)
	return f.err
}

func (f *fakeCache) Incr(_ context.Context, key string) (int64, error) {
	f.incrCalled = append(f.incrCalled, key)
	if f.err != nil {
		return 0, f.err
	}
	f.incrVal++
	return f.incrVal, nil
}

func TestSearchHotCacheInvalidateBumpsVersion(t *testing.T) {
	fc := &fakeCache{}
	c := NewSearchHotCache(fc, "cmsai:")

	if err := c.Invalidate(context.Background()); err != nil {
		t.Fatalf("Invalidate = %v", err)
	}
	wantKey := "cmsai:cachever:search_hot"
	if len(fc.setNXCalled) != 1 || fc.setNXCalled[0] != wantKey {
		t.Fatalf("SetNX keys = %v, want [%s]", fc.setNXCalled, wantKey)
	}
	if len(fc.incrCalled) != 1 || fc.incrCalled[0] != wantKey {
		t.Fatalf("Incr keys = %v, want [%s]", fc.incrCalled, wantKey)
	}
	// SETNX establishes the baseline (1) and INCR advances it, so the bump
	// yields a version >= 2 and can never collide with the "missing = 1"
	// default.
	if fc.incrVal != 1 {
		t.Fatalf("Incr returned %d, want 1 (baseline SETNX then one INCR)", fc.incrVal)
	}
}

func TestSearchHotCacheEmptyPrefix(t *testing.T) {
	fc := &fakeCache{}
	c := NewSearchHotCache(fc, "")

	if err := c.Invalidate(context.Background()); err != nil {
		t.Fatalf("Invalidate = %v", err)
	}
	if want := "cachever:search_hot"; fc.setNXCalled[0] != want {
		t.Fatalf("SetNX key = %q, want %q (bare v11 key)", fc.setNXCalled[0], want)
	}
}

func TestSearchHotCacheNilCacheNoOp(t *testing.T) {
	c := NewSearchHotCache(nil, "")
	if err := c.Invalidate(context.Background()); err != nil {
		t.Fatalf("Invalidate(nil cache) = %v, want nil (no Valkey wired)", err)
	}
}

func TestSearchHotCacheSetNXErrorPropagates(t *testing.T) {
	fc := &fakeCache{err: errors.New("setnx down")}
	c := NewSearchHotCache(fc, "")

	if err := c.Invalidate(context.Background()); err == nil {
		t.Fatal("Invalidate = nil, want setnx error propagated")
	}
	if len(fc.incrCalled) != 0 {
		t.Fatal("Incr called despite SetNX error")
	}
}

func TestSearchHotCacheIncrErrorPropagates(t *testing.T) {
	fc := &fakeCache{}
	c := NewSearchHotCache(fc, "")

	if err := c.Invalidate(context.Background()); err != nil {
		t.Fatalf("first Invalidate = %v", err)
	}
	fc.err = errors.New("incr down")
	if err := c.Invalidate(context.Background()); err == nil {
		t.Fatal("Invalidate = nil, want incr error propagated")
	}
}
