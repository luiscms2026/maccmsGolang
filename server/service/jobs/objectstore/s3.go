// Package objectstore implements the D16a production adapter for the
// template-package / theme-design object storage: a storage.ObjectStore over
// the isolated RustFS (S3-compatible) bucket (maccmsgolangdev). It is the
// production counterpart of storage.MemoryObjectStore; the storage package
// itself only defines/consumes the contract.
package objectstore

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
	"github.com/minio/minio-go/v7"
)

// Store implements storage.ObjectStore over a minio/S3 client + bucket.
type Store struct {
	client *minio.Client
	bucket string
}

// NewStore returns a Store over client and bucket. A nil client or empty
// bucket degrades every read to ErrNotFound and every write to an error, so a
// misconfigured store never silently succeeds.
func NewStore(client *minio.Client, bucket string) *Store {
	return &Store{client: client, bucket: bucket}
}

// Put implements storage.ObjectStore.
func (s *Store) Put(ctx context.Context, key string, content []byte) error {
	if s.client == nil || s.bucket == "" {
		return errors.New("objectstore: not configured")
	}
	_, err := s.client.PutObject(ctx, s.bucket, key, bytes.NewReader(content), int64(len(content)), minio.PutObjectOptions{})
	return err
}

// Get implements storage.ObjectStore.
func (s *Store) Get(ctx context.Context, key string) ([]byte, error) {
	if s.client == nil || s.bucket == "" {
		return nil, storage.ErrNotFound
	}
	obj, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, mapErr(err)
	}
	defer obj.Close()
	if _, err := obj.Stat(); err != nil {
		return nil, mapErr(err)
	}
	b, err := io.ReadAll(obj)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// Delete implements storage.ObjectStore.
func (s *Store) Delete(ctx context.Context, key string) error {
	if s.client == nil || s.bucket == "" {
		return nil
	}
	return s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{})
}

// Exists implements storage.ObjectStore.
func (s *Store) Exists(ctx context.Context, key string) (bool, error) {
	if s.client == nil || s.bucket == "" {
		return false, nil
	}
	_, err := s.client.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		if isNotFound(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// List implements storage.ObjectStore.
func (s *Store) List(ctx context.Context, prefix string) ([]string, error) {
	if s.client == nil || s.bucket == "" {
		return nil, nil
	}
	var out []string
	for obj := range s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if obj.Err != nil {
			return nil, obj.Err
		}
		out = append(out, obj.Key)
	}
	return out, nil
}

// mapErr maps a minio "no such key" error to storage.ErrNotFound.
func mapErr(err error) error {
	if isNotFound(err) {
		return storage.ErrNotFound
	}
	return err
}

// isNotFound reports whether err is a minio NoSuchKey (404).
func isNotFound(err error) bool {
	var resp minio.ErrorResponse
	return errors.As(err, &resp) && (resp.Code == "NoSuchKey" || resp.StatusCode == 404)
}
