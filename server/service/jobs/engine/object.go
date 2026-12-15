package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
)

// Object is the metadata of one immutable object stored under a key.
type Object struct {
	Key      string // object key (unique)
	Checksum string // lowercase hex sha256 of the content
	Size     int64  // content length in bytes
}

// Machine codes carried by the object store's errors.
const (
	CodeObjectNotFound   = "object_not_found"
	CodeChecksumMismatch = "object_checksum_mismatch"
)

// Sentinel errors for the object store.
var (
	// ErrObjectNotFound is returned by ObjectRepository.Get / ObjectService.Get
	// when no object matches the key.
	ErrObjectNotFound = errors.New("engine: object not found")

	// ErrChecksumMismatch is returned when the stored object's recomputed
	// sha256/size does not match its stored metadata (corruption), and when
	// Put's verify-after-write detects that the written object is not intact.
	ErrChecksumMismatch = errors.New("engine: object checksum mismatch")
)

// ObjectRepository is the storage boundary for the object store. The integrator
// implements it against the RustFS bucket (and the object/annex metadata row);
// tests use an in-memory implementation.
//
// Put must be all-or-nothing: on error the key must be absent — no half-written
// object — and a previous version under the same key, if any, must be left
// untouched (v11「先写不可变对象并校验，再切 DB 引用，失败保留旧版本」). A
// same-key rewrite replaces the previous version atomically (idempotent: exactly
// one object remains under the key).
type ObjectRepository interface {
	// Put atomically stores data under key with the given checksum/size.
	Put(ctx context.Context, key string, data []byte, checksum string, size int64) error

	// Get returns the stored object metadata and bytes, or ErrObjectNotFound.
	Get(ctx context.Context, key string) (Object, []byte, error)

	// Delete removes the object. Deleting a missing key is a no-op (idempotent).
	Delete(ctx context.Context, key string) error
}

// ObjectService implements the D16a minimal immutable object store.
type ObjectService struct {
	repo ObjectRepository
}

// NewObjectService returns an ObjectService backed by repo.
func NewObjectService(repo ObjectRepository) *ObjectService {
	return &ObjectService{repo: repo}
}

// Digest returns the lowercase hex sha256 and the byte length of data. It is
// the single source of truth for object integrity, shared by Put (to record
// metadata) and Get (to verify on read).
func Digest(data []byte) (checksum string, size int64) {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), int64(len(data))
}

// Put stores data under key and returns its object metadata. It computes the
// sha256/size, writes the object atomically (a same-key rewrite replaces the
// previous version, leaving exactly one object), then verifies the written
// object before returning:
//
//   - a storage error propagates unchanged — the repository's atomic Put
//     guarantees no half-written key exists;
//   - a verify-after-write failure (the stored bytes/metadata do not match what
//     was written) rolls the bad object back via Delete so the key is never
//     left dangling, and returns ErrChecksumMismatch.
func (s *ObjectService) Put(ctx context.Context, key string, data []byte) (Object, error) {
	checksum, size := Digest(data)

	// Snapshot any previous version so a verify-after-write failure can restore
	// it rather than destroying a good object during a same-key rewrite.
	prev, prevData, prevErr := s.repo.Get(ctx, key)
	hadPrev := prevErr == nil
	if prevErr != nil && !errors.Is(prevErr, ErrObjectNotFound) {
		return Object{}, prevErr
	}

	if err := s.repo.Put(ctx, key, data, checksum, size); err != nil {
		return Object{}, err
	}
	if err := s.verify(ctx, key); err != nil {
		if hadPrev {
			if restoreErr := s.repo.Put(ctx, key, prevData, prev.Checksum, prev.Size); restoreErr != nil {
				return Object{}, fmt.Errorf("engine: restore previous version after verify failure: %v: %w", restoreErr, err)
			}
		} else if delErr := s.repo.Delete(ctx, key); delErr != nil {
			return Object{}, fmt.Errorf("engine: roll back corrupt object after verify failure: %v: %w", delErr, err)
		}
		return Object{}, err
	}
	return Object{Key: key, Checksum: checksum, Size: size}, nil
}

// Get returns the stored object and its bytes, verifying integrity on read: the
// recomputed sha256/size must match the stored metadata, otherwise it returns
// ErrChecksumMismatch (corruption is never silently returned to the caller).
func (s *ObjectService) Get(ctx context.Context, key string) (Object, []byte, error) {
	obj, data, err := s.repo.Get(ctx, key)
	if err != nil {
		return Object{}, nil, err
	}
	if err := verifyObject(obj, data); err != nil {
		return Object{}, nil, err
	}
	return obj, data, nil
}

// Delete removes the object. Deleting a missing key is a no-op (idempotent).
func (s *ObjectService) Delete(ctx context.Context, key string) error {
	return s.repo.Delete(ctx, key)
}

// verify reads the object back and confirms its stored metadata matches the
// recomputed digest of the stored bytes.
func (s *ObjectService) verify(ctx context.Context, key string) error {
	obj, data, err := s.repo.Get(ctx, key)
	if err != nil {
		return err
	}
	return verifyObject(obj, data)
}

// verifyObject checks that obj.Checksum/obj.Size equal the sha256/length of
// data. A zero-length object is valid (sha256 of empty input is a well-defined,
// non-empty hex string).
func verifyObject(obj Object, data []byte) error {
	checksum, size := Digest(data)
	if obj.Checksum != checksum || obj.Size != size {
		return ErrChecksumMismatch
	}
	return nil
}
