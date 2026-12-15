package sse

import "context"

// SseConnectionLimiter enforces the per-node SSE concurrent connection cap via
// Valkey leases (a sorted set: member = connection id, score = lease expiry
// timestamp). The counting is cross-process and self-healing: rather than a
// bare INCR/DECR (which leaks slots when a process is killed before it can
// DECR), each slot is a lease that the heartbeat loop renews; a connection that
// dies stops renewing and its slot is reclaimed the next time any request
// triggers the expired-member sweep (LeaseAcquire/LeaseRenew/LeaseCount all
// purge score <= now first).
//
// The counter key is per-node (node id comes from the server environment, never
// client input), so two nodes count independently and cannot crowd each other
// out — the cap protects a single node's process pool, not the whole site.
type SseConnectionLimiter struct {
	store Store
	node  string
}

// NewLimiter returns a limiter scoped to node.
func NewLimiter(store Store, node string) *SseConnectionLimiter {
	return &SseConnectionLimiter{store: store, node: node}
}

// Acquire tries to take a slot for connID. leaseTTL is how long the slot
// survives without a renew; now and maxConns are unix seconds / count. It
// returns false when the node is already at maxConns (after purging expired).
func (l *SseConnectionLimiter) Acquire(ctx context.Context, connID string, leaseTTL int64, now, maxConns int64) (bool, error) {
	ok, err := l.store.LeaseAcquire(ctx, l.node, connID, leaseTTL, now, maxConns)
	if err != nil {
		return false, dependencyError(err)
	}
	return ok, nil
}

// Renew extends connID's lease to now+leaseTTL. Unknown connIDs are a no-op.
func (l *SseConnectionLimiter) Renew(ctx context.Context, connID string, leaseTTL, now int64) error {
	if err := l.store.LeaseRenew(ctx, l.node, connID, leaseTTL, now); err != nil {
		return dependencyError(err)
	}
	return nil
}

// Release removes connID's slot (normal connection end).
func (l *SseConnectionLimiter) Release(ctx context.Context, connID string) error {
	if err := l.store.LeaseRelease(ctx, l.node, connID); err != nil {
		return dependencyError(err)
	}
	return nil
}

// Count returns the live slot count after purging expired leases.
func (l *SseConnectionLimiter) Count(ctx context.Context, now int64) (int64, error) {
	n, err := l.store.LeaseCount(ctx, l.node, now)
	if err != nil {
		return 0, dependencyError(err)
	}
	return n, nil
}
