package securityprune

import (
	"context"
	"sort"
	"sync"
)

// Store is the persistence boundary for the security:prune command. A GORM
// adapter implements it in production over the v11 `access_anomaly`,
// `monitor_abnormal_access` and `ip_block` tables; MemoryStore backs tests and
// local development. The schema itself is created by migrations, not here.
type Store interface {
	// DeleteAccessAnomalyBefore deletes access_anomaly rows whose created_at is
	// strictly before `before` (a "Y-m-d H:i:s" string) and returns the number
	// of rows removed.
	DeleteAccessAnomalyBefore(ctx context.Context, before string) (int64, error)

	// DeleteMonitorAbnormalAccessBefore deletes monitor_abnormal_access rows
	// whose stat_min (epoch seconds) is strictly before beforeUnix and returns
	// the number of rows removed.
	DeleteMonitorAbnormalAccessBefore(ctx context.Context, beforeUnix int64) (int64, error)

	// DeleteExpiredIPBlocksBefore deletes ip_block rows whose created_at is
	// strictly before `before` AND which are no longer effective (revoked_at
	// IS NOT NULL OR expires_at < now). A still-active block is never removed,
	// no matter how old it is. before/now are "Y-m-d H:i:s" strings.
	DeleteExpiredIPBlocksBefore(ctx context.Context, before, now string) (int64, error)
}

// accessAnomalyRow is one access_anomaly row as far as prune needs it: the
// created_at datetime that positions it against the retention threshold.
type accessAnomalyRow struct {
	ID        int64
	CreatedAt string // "Y-m-d H:i:s"
}

// monitorAbnormalAccessRow is one monitor_abnormal_access row as far as prune
// needs it: the stat_min epoch that positions it against the threshold.
type monitorAbnormalAccessRow struct {
	ID      int64
	StatMin int64 // epoch seconds
}

// ipBlockRow is one ip_block row as far as prune needs it: created_at for the
// age window, and revoked_at/expires_at for the effectiveness predicate.
type ipBlockRow struct {
	ID        int64
	CreatedAt string  // "Y-m-d H:i:s"
	ExpiresAt string  // "Y-m-d H:i:s"
	RevokedAt *string // nil = not revoked (still possibly active)
}

// MemoryStore is an in-memory Store intended for tests and local development
// only; it is not shared across processes and must not be used to persist real
// data. It faithfully emulates the three delete predicates and the returned
// affected-row counts the GORM adapter provides.
type MemoryStore struct {
	mu        sync.Mutex
	nextID    int64
	anomalies []accessAnomalyRow
	abnormals []monitorAbnormalAccessRow
	ipBlocks  []ipBlockRow
}

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{nextID: 1}
}

// SeedAccessAnomaly inserts one synthetic access_anomaly row (createdAt is
// "Y-m-d H:i:s").
func (m *MemoryStore) SeedAccessAnomaly(createdAt string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.anomalies = append(m.anomalies, accessAnomalyRow{ID: m.nextID, CreatedAt: createdAt})
	m.nextID++
}

// SeedMonitorAbnormalAccess inserts one synthetic monitor_abnormal_access row
// (statMin is epoch seconds).
func (m *MemoryStore) SeedMonitorAbnormalAccess(statMin int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.abnormals = append(m.abnormals, monitorAbnormalAccessRow{ID: m.nextID, StatMin: statMin})
	m.nextID++
}

// SeedIPBlock inserts one synthetic ip_block row. revokedAt may be nil (not
// revoked); expiresAt and createdAt are "Y-m-d H:i:s".
func (m *MemoryStore) SeedIPBlock(createdAt, expiresAt string, revokedAt *string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ipBlocks = append(m.ipBlocks, ipBlockRow{ID: m.nextID, CreatedAt: createdAt, ExpiresAt: expiresAt, RevokedAt: revokedAt})
	m.nextID++
}

// DeleteAccessAnomalyBefore implements Store.
func (m *MemoryStore) DeleteAccessAnomalyBefore(_ context.Context, before string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	kept := m.anomalies[:0]
	var removed int64
	for _, r := range m.anomalies {
		if r.CreatedAt < before {
			removed++
			continue
		}
		kept = append(kept, r)
	}
	m.anomalies = kept
	return removed, nil
}

// DeleteMonitorAbnormalAccessBefore implements Store.
func (m *MemoryStore) DeleteMonitorAbnormalAccessBefore(_ context.Context, beforeUnix int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	kept := m.abnormals[:0]
	var removed int64
	for _, r := range m.abnormals {
		if r.StatMin < beforeUnix {
			removed++
			continue
		}
		kept = append(kept, r)
	}
	m.abnormals = kept
	return removed, nil
}

// DeleteExpiredIPBlocksBefore implements Store: remove only rows that are both
// older than before and ineffective (revoked or expired). Active rows — even
// old ones — are always kept.
func (m *MemoryStore) DeleteExpiredIPBlocksBefore(_ context.Context, before, now string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	kept := m.ipBlocks[:0]
	var removed int64
	for _, r := range m.ipBlocks {
		ineffective := r.RevokedAt != nil || r.ExpiresAt < now
		if r.CreatedAt < before && ineffective {
			removed++
			continue
		}
		kept = append(kept, r)
	}
	m.ipBlocks = kept
	return removed, nil
}

// AccessAnomalyCreatedAts returns the created_at values of the remaining
// access_anomaly rows in ascending order. Test helper.
func (m *MemoryStore) AccessAnomalyCreatedAts() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.anomalies))
	for _, r := range m.anomalies {
		out = append(out, r.CreatedAt)
	}
	sort.Strings(out)
	return out
}

// MonitorAbnormalAccessStatMins returns the stat_min values of the remaining
// monitor_abnormal_access rows in ascending order. Test helper.
func (m *MemoryStore) MonitorAbnormalAccessStatMins() []int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]int64, 0, len(m.abnormals))
	for _, r := range m.abnormals {
		out = append(out, r.StatMin)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// IPBlockCreatedAts returns the created_at values of the remaining ip_block
// rows in ascending order. Test helper.
func (m *MemoryStore) IPBlockCreatedAts() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.ipBlocks))
	for _, r := range m.ipBlocks {
		out = append(out, r.CreatedAt)
	}
	sort.Strings(out)
	return out
}
