package sse

import (
	"context"
	"testing"
)

func TestAcquireUnderLimit(t *testing.T) {
	l := NewLimiter(NewMemStore(), "node-a")
	ctx := context.Background()

	ok, err := l.Acquire(ctx, "conn-1", 30, 100, 2)
	if err != nil || !ok {
		t.Fatalf("Acquire = (%v, %v), want (true, nil)", ok, err)
	}
	ok, err = l.Acquire(ctx, "conn-2", 30, 100, 2)
	if err != nil || !ok {
		t.Fatalf("second Acquire = (%v, %v), want (true, nil)", ok, err)
	}
}

func TestAcquireAtLimitRejected(t *testing.T) {
	l := NewLimiter(NewMemStore(), "node-a")
	ctx := context.Background()

	if ok, _ := l.Acquire(ctx, "conn-1", 30, 100, 1); !ok {
		t.Fatal("first Acquire at max=1 failed")
	}
	ok, err := l.Acquire(ctx, "conn-2", 30, 100, 1)
	if err != nil {
		t.Fatalf("second Acquire error = %v", err)
	}
	if ok {
		t.Fatal("second Acquire at max=1 succeeded, want false")
	}
}

// TestLeaseExpiryAutoRecycle is the G04 "断连/进程退出后槽位租约到期自动回收"
// assertion: a connection that dies without releasing (kill -9) leaves its
// lease to expire; the next acquire sweeps it and the slot count does not leak.
func TestLeaseExpiryAutoRecycle(t *testing.T) {
	store := NewMemStore()
	l := NewLimiter(store, "node-a")
	ctx := context.Background()

	// One slot taken at t=100, lease 30s -> expires at 130.
	if ok, _ := l.Acquire(ctx, "conn-dead", 30, 100, 1); !ok {
		t.Fatal("Acquire at max=1 failed")
	}
	// While unexpired (t=129) the slot is still held.
	if n, _ := l.Count(ctx, 129); n != 1 {
		t.Fatalf("Count(129) = %d, want 1 (lease not yet expired)", n)
	}
	// A new acquire before expiry is rejected.
	if ok, _ := l.Acquire(ctx, "conn-new", 30, 129, 1); ok {
		t.Fatal("Acquire before expiry succeeded, want false")
	}

	// After the lease expires (t=130), the same node re-acquires successfully
	// and the count stays 1 (no leak).
	if ok, err := l.Acquire(ctx, "conn-new", 30, 130, 1); !ok || err != nil {
		t.Fatalf("Acquire after expiry = (%v, %v), want (true, nil) (slot recycled)", ok, err)
	}
	if n, _ := l.Count(ctx, 130); n != 1 {
		t.Fatalf("Count(130) = %d, want 1 (expired slot swept, no leak)", n)
	}
}

func TestRenewExtendsLease(t *testing.T) {
	store := NewMemStore()
	l := NewLimiter(store, "node-a")
	ctx := context.Background()

	if ok, _ := l.Acquire(ctx, "conn-1", 30, 100, 1); !ok {
		t.Fatal("Acquire failed")
	}
	// Renew at t=120 pushes expiry from 130 to 150.
	if err := l.Renew(ctx, "conn-1", 30, 120); err != nil {
		t.Fatalf("Renew error = %v", err)
	}
	if n, _ := l.Count(ctx, 140); n != 1 {
		t.Fatalf("Count(140) = %d, want 1 (renewal kept the lease alive)", n)
	}
	if n, _ := l.Count(ctx, 150); n != 0 {
		t.Fatalf("Count(150) = %d, want 0 (renewed lease expired)", n)
	}
}

func TestReleaseFreesSlot(t *testing.T) {
	l := NewLimiter(NewMemStore(), "node-a")
	ctx := context.Background()

	if ok, _ := l.Acquire(ctx, "conn-1", 30, 100, 2); !ok {
		t.Fatal("Acquire failed")
	}
	if err := l.Release(ctx, "conn-1"); err != nil {
		t.Fatalf("Release error = %v", err)
	}
	if n, _ := l.Count(ctx, 100); n != 0 {
		t.Fatalf("Count after release = %d, want 0", n)
	}
	// Release of an unknown id is a no-op, not an error.
	if err := l.Release(ctx, "conn-missing"); err != nil {
		t.Fatalf("Release(unknown) error = %v", err)
	}
}

// TestRenewUnknownIsNoOp pins the Store/limiter contract: renewing a lease
// that was already released or swept must not resurrect a slot (it would leak
// connection capacity after a dead connection's lease expiry).
func TestRenewUnknownIsNoOp(t *testing.T) {
	l := NewLimiter(NewMemStore(), "node-a")
	ctx := context.Background()
	if ok, _ := l.Acquire(ctx, "conn-1", 30, 100, 1); !ok {
		t.Fatal("Acquire failed")
	}
	if err := l.Release(ctx, "conn-1"); err != nil {
		t.Fatalf("Release error = %v", err)
	}
	if err := l.Renew(ctx, "conn-1", 30, 110); err != nil {
		t.Fatalf("Renew(unknown) error = %v", err)
	}
	if n, _ := l.Count(ctx, 110); n != 0 {
		t.Fatalf("Count after Renew(unknown) = %d, want 0 (no resurrected slot)", n)
	}
}

// TestNodeIsolation asserts per-node counting (independent review P1-2): the
// same connection id on two nodes must not crowd each other out.
func TestNodeIsolation(t *testing.T) {
	store := NewMemStore()
	a := NewLimiter(store, "node-a")
	b := NewLimiter(store, "node-b")
	ctx := context.Background()

	if ok, _ := a.Acquire(ctx, "conn-1", 30, 100, 1); !ok {
		t.Fatal("node-a Acquire at max=1 failed")
	}
	// Same conn id, different node: independent counter.
	if ok, err := b.Acquire(ctx, "conn-1", 30, 100, 1); !ok || err != nil {
		t.Fatalf("node-b Acquire = (%v, %v), want (true, nil) (nodes isolated)", ok, err)
	}
	if n, _ := a.Count(ctx, 100); n != 1 {
		t.Fatalf("node-a Count = %d, want 1", n)
	}
	if n, _ := b.Count(ctx, 100); n != 1 {
		t.Fatalf("node-b Count = %d, want 1", n)
	}
}
