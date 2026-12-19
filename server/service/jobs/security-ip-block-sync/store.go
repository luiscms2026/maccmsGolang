package ipblocksync

import (
	"context"
	"sort"
	"sync"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/ipblock"
	"gorm.io/gorm"
)

// Source is the persistence boundary for the sync: it supplies every currently
// effective ip_block row. A GORM adapter reads the real `ip_block` table in
// production; MemorySource backs tests. The sync only reads — it never mutates
// the table (the table is the auditable fact; Valkey is the reconstructed hot
// state).
type Source interface {
	// ActiveRows returns every effective block: revoked_at IS NULL AND
	// expires_at > now, ordered id asc. now is the "Y-m-d H:i:s" reference
	// string so the permanent sentinel (9999-12-31 23:59:59) is handled purely
	// lexicographically.
	ActiveRows(ctx context.Context, now string) ([]ipblock.BlockRow, error)
}

// GormSource adapts Source to a *gorm.DB over the v11 `ip_block` table. The
// schema itself is created by migrations, not here.
type GormSource struct {
	db *gorm.DB
}

// NewGormSource returns a GormSource backed by db.
func NewGormSource(db *gorm.DB) *GormSource {
	return &GormSource{db: db}
}

var _ Source = (*GormSource)(nil)

// ActiveRows implements Source.
func (s *GormSource) ActiveRows(ctx context.Context, now string) ([]ipblock.BlockRow, error) {
	var rows []ipblock.BlockRow
	err := s.db.WithContext(ctx).Table("ip_block").
		Where("revoked_at IS NULL AND expires_at > ?", now).
		Order("id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// MemorySource is an in-memory Source for tests and local development only. It
// faithfully emulates the active predicate and the id-asc ordering the GORM
// adapter provides.
type MemorySource struct {
	mu   sync.Mutex
	rows map[int64]ipblock.BlockRow
}

// NewMemorySource returns an empty in-memory Source.
func NewMemorySource() *MemorySource {
	return &MemorySource{rows: make(map[int64]ipblock.BlockRow)}
}

// Add stores a row under its ID (overwriting an existing row with the same ID).
func (m *MemorySource) Add(row ipblock.BlockRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[row.ID] = row
}

// ActiveRows implements Source.
func (m *MemorySource) ActiveRows(_ context.Context, now string) ([]ipblock.BlockRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var out []ipblock.BlockRow
	for _, r := range m.rows {
		if r.RevokedAt != nil || r.ExpiresAt <= now {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
