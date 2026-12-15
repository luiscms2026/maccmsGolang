package store

import (
	"context"
	"errors"
	"sync"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/lifecycle"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// GormStore is the real lifecycle.Store over GORM: it persists the `plugin`
// lifecycle ledger table so the three-state machine survives process restarts
// and is shared across nodes. Save is an atomic upsert keyed on the slug
// unique constraint (`INSERT ... ON CONFLICT (slug) DO UPDATE`): concurrent
// writes to one slug cannot produce duplicate rows or torn writes, which is the
// row-level half of the "并发启停防半装" requirement. The transition-level
// half (only one of several concurrent installs/enables takes effect) is
// provided by LockedManager's per-slug serialization plus the conditional
// SaveIfStatus CAS primitive below.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore over db. Call EnsureCoreSchema first so the
// `plugin` table exists (the lifecycle manager's caller owns bootstrap).
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

// FindBySlug implements lifecycle.Store. It returns nil (no error) when the
// slug has no row.
func (s *GormStore) FindBySlug(ctx context.Context, slug string) (*lifecycle.Row, error) {
	var m PluginModel
	err := s.db.WithContext(ctx).Where("slug = ?", slug).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return m.toRow(), nil
}

// Save implements lifecycle.Store. It inserts a brand-new row or atomically
// replaces the existing row with the same slug (the lifecycle manager never
// sets Row.ID; identity is resolved by slug, exactly like MemoryStore).
func (s *GormStore) Save(ctx context.Context, row *lifecycle.Row) (*lifecycle.Row, error) {
	m := pluginModelFromRow(row)
	err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "slug"}},
		DoUpdates: clause.AssignmentColumns([]string{"name", "version", "author", "status", "hooks_snapshot", "installed_at", "updated_at"}),
	}).Create(m).Error
	if err != nil {
		return nil, err
	}
	var out PluginModel
	if err := s.db.WithContext(ctx).Where("slug = ?", row.Slug).First(&out).Error; err != nil {
		return nil, err
	}
	return out.toRow(), nil
}

// SaveIfStatus is the conditional-update CAS primitive for cross-node
// transition safety (the "UPDATE ... WHERE status = 条件" half of the D07
// concurrency contract). It writes row's values only when the current stored
// status equals expected, and reports whether exactly one row matched. It lets
// a wiring layer turn an enable/disable/uninstall into "move 1→2 only if it is
// still 1" without an external lock, so a concurrent transition that already
// moved the state cannot be silently overwritten.
func (s *GormStore) SaveIfStatus(ctx context.Context, row *lifecycle.Row, expected lifecycle.Status) (bool, error) {
	res := s.db.WithContext(ctx).Model(&PluginModel{}).
		Where("slug = ? AND status = ?", row.Slug, int8(expected)).
		Updates(map[string]any{
			"name":           row.Name,
			"version":        row.Version,
			"author":         row.Author,
			"status":         int8(row.Status),
			"hooks_snapshot": row.HooksJSON,
			"installed_at":   row.InstalledAt,
			"updated_at":     row.UpdatedAt,
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// pluginModelFromRow converts a lifecycle.Row into the GORM model. ID is left
// zero: Save resolves identity by slug, and SaveIfStatus keys on slug+status.
func pluginModelFromRow(r *lifecycle.Row) *PluginModel {
	return &PluginModel{
		Slug:              r.Slug,
		Name:              r.Name,
		Version:           r.Version,
		Author:            r.Author,
		Status:            int8(r.Status),
		HooksJSON:         r.HooksJSON,
		InstalledAt:       r.InstalledAt,
		UpdatedAt:         r.UpdatedAt,
		Source:            "builtin",
		SignatureVerified: true,
	}
}

// toRow converts the model back to the lifecycle.Row view.
func (m *PluginModel) toRow() *lifecycle.Row {
	return &lifecycle.Row{
		ID:          m.ID,
		Slug:        m.Slug,
		Name:        m.Name,
		Version:     m.Version,
		Author:      m.Author,
		Status:      lifecycle.Status(m.Status),
		HooksJSON:   m.HooksJSON,
		InstalledAt: m.InstalledAt,
		UpdatedAt:   m.UpdatedAt,
	}
}

// slugLocker is a refcounted keyed mutex: goroutines contend only when they
// touch the same slug, so seven built-in plugins never serialise against each
// other. It is the in-process per-slug lock half of the D07 concurrency
// contract.
type slugLocker struct {
	mu   sync.Mutex
	refs map[string]*slugLockEntry
}

type slugLockEntry struct {
	mu  sync.Mutex
	ref int
}

func newSlugLocker() *slugLocker { return &slugLocker{refs: make(map[string]*slugLockEntry)} }

// lock acquires the per-slug lock and returns the matching unlock func.
func (l *slugLocker) lock(slug string) func() {
	l.mu.Lock()
	e, ok := l.refs[slug]
	if !ok {
		e = &slugLockEntry{}
		l.refs[slug] = e
	}
	e.ref++
	l.mu.Unlock()

	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		l.mu.Lock()
		e.ref--
		if e.ref == 0 {
			delete(l.refs, slug)
		}
		l.mu.Unlock()
	}
}

// LockedManager wraps a *lifecycle.Manager and serializes every lifecycle
// action per slug. It is the wiring-layer adapter that closes the P2-1
// read-modify-write gap: Install/Enable/Disable/Uninstall run their
// FindBySlug→decide→Save sequence under the slug lock, so concurrent
// installs/enables of one slug resolve to a single effective transition and
// the rest observe the already-moved state (already-installed, already-enabled)
// instead of overwriting it.
type LockedManager struct {
	m *lifecycle.Manager
	l *slugLocker
}

// NewLockedManager wraps m with per-slug serialization.
func NewLockedManager(m *lifecycle.Manager) *LockedManager {
	return &LockedManager{m: m, l: newSlugLocker()}
}

// Install implements the locked install transition.
func (lm *LockedManager) Install(ctx context.Context, slug string) (*lifecycle.Meta, error) {
	unlock := lm.l.lock(slug)
	defer unlock()
	return lm.m.Install(ctx, slug)
}

// Enable implements the locked enable transition.
func (lm *LockedManager) Enable(ctx context.Context, slug string) (*lifecycle.Meta, error) {
	unlock := lm.l.lock(slug)
	defer unlock()
	return lm.m.Enable(ctx, slug)
}

// Disable implements the locked disable transition.
func (lm *LockedManager) Disable(ctx context.Context, slug string) (*lifecycle.Meta, error) {
	unlock := lm.l.lock(slug)
	defer unlock()
	return lm.m.Disable(ctx, slug)
}

// Uninstall implements the locked uninstall transition.
func (lm *LockedManager) Uninstall(ctx context.Context, slug string, dropData bool) (*lifecycle.Meta, error) {
	unlock := lm.l.lock(slug)
	defer unlock()
	return lm.m.Uninstall(ctx, slug, dropData)
}
