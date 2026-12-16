package cover

import (
	"context"
	"errors"
	"net/http"
	"sync"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// Store is the persistence boundary for the `vod` table. The integrator
// implements it against the vod table; MemoryStore backs tests and local dev.
// The generated cover is written through UpdateCover (pic/pic_thumb/
// pic_original always — the service pre-computed the final values) and
// restored through RevertCover's guarded UPDATE.
type Store interface {
	// FindVod returns the vod row for id, or (nil, false, nil) when absent.
	FindVod(ctx context.Context, id int64) (*Vod, bool, error)
	// UpdateCover writes pic/pic_thumb/pic_original for id in one update (v11
	// generate()'s `Db::where('id', $id)->update($update)`).
	UpdateCover(ctx context.Context, id int64, pic, picThumb, picOriginal string) error
	// RevertCover restores pic=original and clears pic_original with a guarded
	// update:
	//
	//	UPDATE vod SET pic=?, pic_original='' WHERE id=? AND pic_original=?
	//
	// It reports whether the guard matched (0 rows = a concurrent revert or an
	// out-of-band pic_original change already happened).
	RevertCover(ctx context.Context, id int64, original string) (bool, error)
}

// MemoryStore is an in-memory Store standing in for the `vod` table. It is
// intended for tests and local development only; it is not shared across
// processes and must not be used to persist real data.
type MemoryStore struct {
	mu   sync.RWMutex
	vods map[int64]*Vod

	failUpdate error // when non-nil, UpdateCover returns it
	failRevert error // when non-nil, RevertCover returns it
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{vods: make(map[int64]*Vod)}
}

// Seed inserts (or replaces) a vod row. It is a test helper.
func (m *MemoryStore) Seed(v Vod) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := v
	m.vods[v.ID] = &cp
}

// FindVod implements Store.
func (m *MemoryStore) FindVod(_ context.Context, id int64) (*Vod, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.vods[id]
	if !ok {
		return nil, false, nil
	}
	cp := *v
	return &cp, true, nil
}

// UpdateCover implements Store.
func (m *MemoryStore) UpdateCover(_ context.Context, id int64, pic, picThumb, picOriginal string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failUpdate != nil {
		return m.failUpdate
	}
	v, ok := m.vods[id]
	if !ok {
		return ErrNotFound
	}
	v.Pic = pic
	v.PicThumb = picThumb
	v.PicOriginal = picOriginal
	return nil
}

// RevertCover implements Store.
func (m *MemoryStore) RevertCover(_ context.Context, id int64, original string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failRevert != nil {
		return false, m.failRevert
	}
	v, ok := m.vods[id]
	if !ok {
		return false, nil
	}
	if v.PicOriginal != original {
		return false, nil
	}
	v.Pic = original
	v.PicOriginal = ""
	return true, nil
}

// FailUpdate makes UpdateCover return err without writing. Test helper.
func (m *MemoryStore) FailUpdate(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failUpdate = err
}

// FailRevert makes RevertCover return err without writing. Test helper.
func (m *MemoryStore) FailRevert(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failRevert = err
}

// Vod returns the stored vod row for id. Test helper.
func (m *MemoryStore) Vod(id int64) (*Vod, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.vods[id]
	if !ok {
		return nil, false
	}
	cp := *v
	return &cp, true
}

// nilStore is the nil-store fallback: every operation fails (fail closed).
type nilStore struct{}

func (nilStore) FindVod(context.Context, int64) (*Vod, bool, error) {
	return nil, false, errors.New("cover: store not configured")
}
func (nilStore) UpdateCover(context.Context, int64, string, string, string) error {
	return errors.New("cover: store not configured")
}
func (nilStore) RevertCover(context.Context, int64, string) (bool, error) {
	return false, errors.New("cover: store not configured")
}

// AnnexImageStore adapts the D16 annex.Service (附件台账) to the ImageStore
// boundary. StoreGenerated persists the cover bytes as a vod-referenced annex
// row (MID=annex.MidVod, RID=vodID, Disk=annex.DefaultDisk) through the annex
// package's immutable write-then-verify-then-ledger path and returns the stored
// object reference (the disk's public URL when a prefix is configured, else the
// bare object path). FetchRemote is deliberately not wired here (v11
// RemoteUploadService::fetch is a separate slice) and refuses remote covers, so
// a misconfigured service fails closed rather than silently persisting a
// foreign URL.
type AnnexImageStore struct {
	Annex   *annex.Service
	DiskURL func(disk string) string // nil = bare object path
}

// StoreGenerated implements ImageStore via annex.Service.Create.
func (a *AnnexImageStore) StoreGenerated(ctx context.Context, vodID int64, data []byte) (Stored, error) {
	mime := http.DetectContentType(data)
	rec, err := a.Annex.Create(ctx, annex.NewInput{
		Disk:         annex.DefaultDisk,
		MIME:         mime,
		Ext:          extForMime(mime),
		OriginalName: "cover",
		MID:          annex.MidVod,
		RID:          vodID,
	}, data)
	if err != nil {
		return Stored{}, err
	}
	return Stored{Pic: a.publicURL(rec), PicThumb: ""}, nil
}

// FetchRemote implements ImageStore; it refuses remote covers (fail closed).
func (a *AnnexImageStore) FetchRemote(context.Context, int64, string) (Stored, error) {
	return Stored{}, ErrResponseInvalid
}

// publicURL resolves the stored object's public URL (v11 filesystem.disks.<disk>
// .url + LegacyUploadUrl::forKey); a missing prefix falls back to the bare
// object path so the cover reference is always usable in the isolated stack.
func (a *AnnexImageStore) publicURL(rec *annex.Record) string {
	base := ""
	if a.DiskURL != nil {
		base = a.DiskURL(rec.Disk)
	}
	if u := annex.PublicURL(base, rec.Path); u != "" {
		return u
	}
	return rec.Path
}

// extForMime maps a sniffed MIME to the canonical extension used by the annex
// storage key (v11 ImageRecoder::MIME_TO_EXT, the four formats the image
// pipeline supports). Anything unsupported falls back to "bin" so the object
// is still stored under a safe, content-addressed key.
func extForMime(mime string) string {
	switch mime {
	case "image/jpeg":
		return "jpg"
	case "image/png":
		return "png"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	default:
		return "bin"
	}
}
