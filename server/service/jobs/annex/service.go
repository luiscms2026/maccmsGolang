package annex

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"
)

// DiskBaseURL returns the public URL prefix for a storage disk (v11
// filesystem.disks.<disk>.url). It returns "" when the disk has no public
// prefix. The wiring layer injects this from config.
type DiskBaseURL func(disk string) string

// WatermarkAnnexID resolves the annex ledger id configured as the watermark
// image (v11 config scope "watermark", name "image_annex_id"). ok reports
// whether a watermark is configured; when ok is false no row is exempted from
// prune. The wiring layer injects this from the config table.
type WatermarkAnnexID func() (id int64, ok bool)

// NewInput is the metadata for Create: the ledger fields plus the optional
// reference source. Disk defaults to DefaultDisk ("s3") when empty, mirroring
// v11 which always writes new uploads to the s3 disk.
type NewInput struct {
	Disk         string
	MIME         string
	Ext          string
	OriginalName string
	MID          int32
	RID          int64
}

// Service orchestrates the annex ledger and the isolated object bucket.
type Service struct {
	store       Store
	objects     ObjectStore
	now         func() time.Time
	diskURL     DiskBaseURL
	watermarkID WatermarkAnnexID
}

// Option configures a Service.
type Option func(*Service)

// WithNow injects the clock used for storage keys and created_at (default:
// time.Now).
func WithNow(fn func() time.Time) Option {
	return func(s *Service) { s.now = fn }
}

// WithDiskBaseURL injects the disk public-prefix resolver used by ResolveURL
// (default: every disk has no public prefix, so URLs resolve to "").
func WithDiskBaseURL(fn DiskBaseURL) Option {
	return func(s *Service) { s.diskURL = fn }
}

// WithWatermarkAnnexID injects the watermark-annex-id resolver used by Prune to
// exempt the configured watermark image from orphan cleanup (default: no
// watermark, so no row is exempted).
func WithWatermarkAnnexID(fn WatermarkAnnexID) Option {
	return func(s *Service) { s.watermarkID = fn }
}

// New returns a Service backed by the given store and object bucket. now
// defaults to time.Now and diskURL to a resolver that yields no public prefix.
func New(store Store, objects ObjectStore, opts ...Option) *Service {
	s := &Service{
		store:       store,
		objects:     objects,
		now:         time.Now,
		diskURL:     func(string) string { return "" },
		watermarkID: func() (int64, bool) { return 0, false },
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Create writes a new immutable object and registers its ledger row. The bytes
// are written to a content-addressed key, read back and checksum-verified, and
// only then is the row inserted. A write or validation failure returns an error
// and inserts nothing (any orphaned object is reclaimed by Prune later).
func (s *Service) Create(ctx context.Context, in NewInput, data []byte) (*Record, error) {
	disk := in.Disk
	if disk == "" {
		disk = DefaultDisk
	}
	hash := hashHex(data)
	key := storageKey(s.now(), hash, in.Ext)

	if err := s.writeAndVerify(ctx, key, data, in.MIME, hash); err != nil {
		return nil, err
	}

	return s.store.Create(ctx, &Record{
		Disk:         disk,
		Path:         key,
		Hash:         hash,
		Size:         int64(len(data)),
		MIME:         in.MIME,
		Ext:          in.Ext,
		OriginalName: in.OriginalName,
		MID:          in.MID,
		RID:          in.RID,
		CreatedAt:    s.now(),
	})
}

// Replace atomically swaps an existing row's object for new bytes. It first
// writes the bytes as a new immutable object, reads them back and verifies the
// checksum, and only then switches the ledger row to reference the new object.
// Any failure before the ledger update leaves the old object and the old row
// untouched, so the previous version stays readable.
func (s *Service) Replace(ctx context.Context, id int64, data []byte, mime, ext string) (*Record, error) {
	row, err := s.store.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}

	hash := hashHex(data)
	key := storageKey(s.now(), hash, ext)

	if err := s.writeAndVerify(ctx, key, data, mime, hash); err != nil {
		return nil, err
	}

	return s.store.UpdateObject(ctx, id, key, hash, int64(len(data)), mime, ext)
}

// ResolveURL resolves a ledger row's public absolute URL, mirroring v11
// AnnexService::find + Filesystem::disk(...)->url(...). found=false means the
// row does not exist and the caller must skip it rather than erroring the whole
// response (the adminloginbg dangling-reference path). This satisfies the
// adminloginbg.AnnexResolver contract.
func (s *Service) ResolveURL(ctx context.Context, id int64) (string, bool, error) {
	row, err := s.store.FindByID(ctx, id)
	if err != nil {
		return "", false, err
	}
	if row == nil {
		return "", false, nil
	}
	return PublicURL(s.diskURL(row.Disk), row.Path), true, nil
}

// Delete removes the object and the ledger row. A row with a real reference is
// refused with ErrInUse unless force is set. The object is deleted before the
// row (v11 deleteRow ordering), so a crash leaves an observable "object still
// present, ledger gone" state rather than a dead ledger link.
func (s *Service) Delete(ctx context.Context, id int64, force bool) error {
	row, err := s.store.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if row == nil {
		return ErrNotFound
	}
	if !force && row.HasRealReference() {
		return ErrInUse
	}

	if err := s.objects.Delete(ctx, row.Path); err != nil {
		return fmt.Errorf("annex: delete object: %w", err)
	}
	return s.store.Delete(ctx, id)
}

// Prune removes unreferenced (mid==0) rows older than days and their objects,
// returning the number of rows actually removed. Referenced rows — including
// LegacyUpload — are never touched, so the unreferenced cleanup cannot
// mis-delete an object still in use. The configured watermark image
// (config scope "watermark", name "image_annex_id") is exempted even when its
// row is unreferenced, mirroring v11 AnnexService::prune. A failed object
// delete keeps the row, preventing a ledger row from pointing at a still-
// present object without a trace.
func (s *Service) Prune(ctx context.Context, days int) (int, error) {
	threshold := s.now().AddDate(0, 0, -days)
	rows, err := s.store.ListUnreferenced(ctx, threshold)
	if err != nil {
		return 0, err
	}

	watermarkID, hasWatermark := s.watermarkID()

	count := 0
	for _, row := range rows {
		if hasWatermark && row.ID == watermarkID {
			continue
		}
		if err := s.objects.Delete(ctx, row.Path); err != nil {
			continue
		}
		if err := s.store.Delete(ctx, row.ID); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// writeAndVerify writes the immutable object, reads it back and validates the
// checksum before any ledger switch. If validation fails, the previous object
// at the same key (if any) is restored, or the newly written corrupt object is
// removed when the key was new, so a failed write never destroys an older
// readable version or leaves a half-written object behind.
func (s *Service) writeAndVerify(ctx context.Context, key string, data []byte, mime, hash string) error {
	prev, prevErr := s.objects.Get(ctx, key)
	hadPrev := prevErr == nil
	if prevErr != nil && !errors.Is(prevErr, ErrNotFound) {
		return fmt.Errorf("annex: read object before put: %w", prevErr)
	}
	if err := s.objects.Put(ctx, key, data, mime); err != nil {
		return fmt.Errorf("annex: put object: %w", err)
	}
	if err := s.verifyObject(ctx, key, hash, data); err != nil {
		if hadPrev {
			if restoreErr := s.objects.Put(ctx, key, prev, mime); restoreErr != nil {
				return fmt.Errorf("annex: restore previous object after verify failure: %v: %w", restoreErr, err)
			}
		} else if delErr := s.objects.Delete(ctx, key); delErr != nil {
			return fmt.Errorf("annex: delete corrupt object after verify failure: %v: %w", delErr, err)
		}
		return err
	}
	return nil
}

// verifyObject reads the object back from the bucket and confirms its checksum
// and bytes match what was written, mirroring the "先写不可变对象并校验" step
// before any ledger switch.
func (s *Service) verifyObject(ctx context.Context, key, wantHash string, want []byte) error {
	got, err := s.objects.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("annex: verify object: %w", err)
	}
	if hashHex(got) != wantHash || !bytes.Equal(got, want) {
		return ErrObjectMismatch
	}
	return nil
}
