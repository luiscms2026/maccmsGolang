package portrait

import (
	"context"
	"sync"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// AnnexRecord is the annex-ledger row view this slice needs. MID/RID carry the
// reference source (MID == annex.MidUserPortrait, RID == user.id); a zero MID
// means unreferenced (SQL NULL).
type AnnexRecord struct {
	ID   int64
	Disk string
	Path string
	Hash string
	Size int64
	Mime string
	Ext  string
	MID  int32
	RID  int64
}

// AnnexMeta is the metadata handed to StoreOrReuse, mirroring v11
// AnnexService::storeOrReuse's meta argument.
type AnnexMeta struct {
	Disk         string
	Path         string
	Hash         string
	Mime         string
	Ext          string
	OriginalName string
	Mid          int32
	Rid          int64
}

// Store is the persistence boundary for the portrait slice: the annex ledger
// (current portrait row, content-addressed storeOrReuse and precise reference
// release), the object bucket and the user.portrait / portrait_thumb columns.
// A GORM + RustFS adapter implements it in production; MemoryStore backs tests
// and local development.
type Store interface {
	// CurrentAnnex returns the annex row currently referenced as (mid, rid),
	// or nil when there is none (v11 `where('mid', ...)->where('rid', ...)
	// ->find()`).
	CurrentAnnex(ctx context.Context, mid int32, rid int64) (*AnnexRecord, error)
	// StoreOrReuse stores bytes content-addressed by Hash and returns the annex
	// row. On a hash hit it reuses the existing row (backfilling the reference
	// only when the row is still unreferenced, v11 backfillReference); otherwise
	// it writes the object bytes and inserts a new row. The returned row is the
	// one the caller must switch to.
	StoreOrReuse(ctx context.Context, meta AnnexMeta, bytes []byte) (*AnnexRecord, error)
	// ReleaseReference clears the (mid, rid) reference on the row, but only when
	// the row currently holds exactly that reference (v11
	// AnnexService::releaseReference). It reports whether it actually released.
	ReleaseReference(ctx context.Context, id int64, mid int32, rid int64) (bool, error)
	// UpdatePortrait writes user.portrait / user.portrait_thumb for userID.
	UpdatePortrait(ctx context.Context, userID uint32, portrait, thumb string) error
}

// MemoryStore is an in-memory Store standing in for the annex ledger, the
// object bucket and the user.portrait / portrait_thumb columns. It is intended
// for tests and local development only; it is not shared across processes and
// must not be used to persist real data.
type MemoryStore struct {
	mu        sync.RWMutex
	annex     map[int64]*AnnexRecord
	nextAnnex int64
	objects   map[string][]byte
	portraits map[uint32][2]string // userID -> {portrait, portrait_thumb}

	failPut            error // when non-nil, StoreOrReuse's object write returns it
	failStoreOrReuse   error // when non-nil, StoreOrReuse returns it before any write
	failRelease        error // when non-nil, ReleaseReference returns it
	failUpdatePortrait error // when non-nil, UpdatePortrait returns it
	corruptPut         bool  // when true, StoreOrReuse stores a corrupted copy
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		annex:     make(map[int64]*AnnexRecord),
		nextAnnex: 1,
		objects:   make(map[string][]byte),
		portraits: make(map[uint32][2]string),
	}
}

// CurrentAnnex implements Store: the row whose MID/RID match exactly, or nil
// when none (mirroring v11 `where('mid', ...)->where('rid', ...)->find()`).
func (m *MemoryStore) CurrentAnnex(_ context.Context, mid int32, rid int64) (*AnnexRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, r := range m.annex {
		if r.MID == mid && r.RID == rid {
			return cloneAnnex(r), nil
		}
	}
	return nil, nil
}

// StoreOrReuse implements Store: on a hash hit the existing row is reused
// (reference backfilled only while still unreferenced); otherwise the object is
// written and a new row inserted with the next assigned id.
func (m *MemoryStore) StoreOrReuse(_ context.Context, meta AnnexMeta, bytes []byte) (*AnnexRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.failStoreOrReuse != nil {
		return nil, m.failStoreOrReuse
	}

	// v11 AnnexService::storeOrReuse dedup: same hash -> reuse the existing row.
	for _, r := range m.annex {
		if r.Hash == meta.Hash {
			if r.MID == 0 && meta.Mid != 0 {
				r.MID = meta.Mid
				r.RID = meta.Rid
			}
			return cloneAnnex(r), nil
		}
	}

	if m.failPut != nil {
		return nil, m.failPut
	}
	cp := append([]byte(nil), bytes...)
	if m.corruptPut {
		cp = append(cp, 0x00)
	}
	m.objects[meta.Path] = cp

	rec := &AnnexRecord{
		ID:   m.nextAnnex,
		Disk: meta.Disk,
		Path: meta.Path,
		Hash: meta.Hash,
		Size: int64(len(bytes)),
		Mime: meta.Mime,
		Ext:  meta.Ext,
		MID:  meta.Mid,
		RID:  meta.Rid,
	}
	m.nextAnnex++
	m.annex[rec.ID] = rec
	return cloneAnnex(rec), nil
}

// ReleaseReference implements Store: clears MID/RID on the row only when it
// currently holds exactly (mid, rid), mirroring v11 releaseReference's precise
// match; returns whether it actually released.
func (m *MemoryStore) ReleaseReference(_ context.Context, id int64, mid int32, rid int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failRelease != nil {
		return false, m.failRelease
	}
	r, ok := m.annex[id]
	if !ok {
		return false, nil
	}
	if r.MID != mid || r.RID != rid {
		return false, nil
	}
	r.MID = 0
	r.RID = 0
	return true, nil
}

// UpdatePortrait implements Store: writes the portrait / portrait_thumb pair
// for userID.
func (m *MemoryStore) UpdatePortrait(_ context.Context, userID uint32, portrait, thumb string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failUpdatePortrait != nil {
		return m.failUpdatePortrait
	}
	m.portraits[userID] = [2]string{portrait, thumb}
	return nil
}

// FailPut makes the StoreOrReuse object write return err without writing.
func (m *MemoryStore) FailPut(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failPut = err
}

// FailStoreOrReuse makes StoreOrReuse return err before any write.
func (m *MemoryStore) FailStoreOrReuse(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failStoreOrReuse = err
}

// FailRelease makes ReleaseReference return err.
func (m *MemoryStore) FailRelease(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failRelease = err
}

// FailUpdatePortrait makes UpdatePortrait return err.
func (m *MemoryStore) FailUpdatePortrait(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failUpdatePortrait = err
}

// SetCorruptPut toggles silent write corruption on the StoreOrReuse object
// write (the stored bytes get a trailing byte appended).
func (m *MemoryStore) SetCorruptPut(v bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.corruptPut = v
}

// Portrait returns the stored (portrait, portrait_thumb) pair for userID. It is
// a test helper.
func (m *MemoryStore) Portrait(userID uint32) (string, string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p := m.portraits[userID]
	return p[0], p[1]
}

// Annex returns the stored annex row for id and whether it exists. It is a test
// helper.
func (m *MemoryStore) Annex(id int64) (*AnnexRecord, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.annex[id]
	if !ok {
		return nil, false
	}
	return cloneAnnex(r), true
}

// AnnexCount returns the number of annex rows held. It is a test helper.
func (m *MemoryStore) AnnexCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.annex)
}

// CurrentAnnexFor returns the annex row currently referenced as userID's
// portrait, or nil. It is a test helper.
func (m *MemoryStore) CurrentAnnexFor(userID uint32) *AnnexRecord {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, r := range m.annex {
		if r.MID == annex.MidUserPortrait && r.RID == int64(userID) {
			return cloneAnnex(r)
		}
	}
	return nil
}

// Object returns the stored object bytes for key and whether it exists. It is a
// test helper.
func (m *MemoryStore) Object(key string) ([]byte, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	b, ok := m.objects[key]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), b...), true
}

// ObjectCount returns the number of objects held. It is a test helper.
func (m *MemoryStore) ObjectCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.objects)
}

func cloneAnnex(r *AnnexRecord) *AnnexRecord {
	cp := *r
	return &cp
}
