package engine

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// memObjRepo is a synthetic in-memory ObjectRepository. Put is atomic by
// contract: on error nothing is inserted (no half-written key) and a previous
// version under the same key is untouched. The corrupt flag makes Get return
// the stored bytes with a wrong checksum so the verify-after-write rollback and
// the read-path integrity check can be exercised.
type memObjRepo struct {
	mu             sync.Mutex
	objs           map[string]memObj
	putErr         error
	corrupt        bool
	corruptNextPut bool
}

type memObj struct {
	obj  Object
	data []byte
}

func newMemObjRepo() *memObjRepo {
	return &memObjRepo{objs: map[string]memObj{}}
}

func (r *memObjRepo) Put(_ context.Context, key string, data []byte, checksum string, size int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.putErr != nil {
		return r.putErr
	}
	if r.corruptNextPut {
		r.corruptNextPut = false
		checksum = "0000000000000000000000000000000000000000000000000000000000000000"
	}
	r.objs[key] = memObj{obj: Object{Key: key, Checksum: checksum, Size: size}, data: data}
	return nil
}

func (r *memObjRepo) Get(_ context.Context, key string) (Object, []byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.objs[key]
	if !ok {
		return Object{}, nil, ErrObjectNotFound
	}
	if r.corrupt {
		// Simulate silent corruption: the stored metadata no longer matches the
		// bytes (e.g. a flipped bit or a truncated metadata row).
		return Object{Key: key, Checksum: "0000000000000000000000000000000000000000000000000000000000000000", Size: m.obj.Size}, m.data, nil
	}
	return m.obj, m.data, nil
}

func (r *memObjRepo) Delete(_ context.Context, key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.objs, key)
	return nil
}

func TestDigestKnownVector(t *testing.T) {
	checksum, size := Digest([]byte("abc"))
	want := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if checksum != want {
		t.Fatalf("Digest(\"abc\") checksum = %q, want %q", checksum, want)
	}
	if size != 3 {
		t.Fatalf("Digest(\"abc\") size = %d, want 3", size)
	}
}

func TestDigestEmpty(t *testing.T) {
	checksum, size := Digest(nil)
	if size != 0 {
		t.Fatalf("Digest(nil) size = %d, want 0", size)
	}
	if len(checksum) != 64 {
		t.Fatalf("Digest(nil) checksum length = %d, want 64", len(checksum))
	}
}

func TestPutGetRoundTrip(t *testing.T) {
	svc := NewObjectService(newMemObjRepo())
	obj, err := svc.Put(ctx(), "k", []byte("hello world"))
	if err != nil {
		t.Fatalf("Put() err = %v", err)
	}
	wantChecksum, wantSize := Digest([]byte("hello world"))
	if obj.Checksum != wantChecksum || obj.Size != wantSize {
		t.Fatalf("Put() = %+v, want checksum %q size %d", obj, wantChecksum, wantSize)
	}
	got, data, err := svc.Get(ctx(), "k")
	if err != nil {
		t.Fatalf("Get() err = %v", err)
	}
	if string(data) != "hello world" {
		t.Fatalf("Get() data = %q, want %q", data, "hello world")
	}
	if got.Checksum != obj.Checksum || got.Size != obj.Size {
		t.Fatalf("Get() = %+v, want %+v", got, obj)
	}
}

func TestPutSameKeyRewriteIdempotent(t *testing.T) {
	svc := NewObjectService(newMemObjRepo())
	obj1, err := svc.Put(ctx(), "k", []byte("v1"))
	if err != nil {
		t.Fatalf("Put(v1) err = %v", err)
	}
	obj2, err := svc.Put(ctx(), "k", []byte("v2"))
	if err != nil {
		t.Fatalf("Put(v2) err = %v", err)
	}
	if obj1.Checksum == obj2.Checksum {
		t.Fatalf("rewrite checksum unchanged, want different content")
	}
	got, data, err := svc.Get(ctx(), "k")
	if err != nil {
		t.Fatalf("Get() err = %v", err)
	}
	if string(data) != "v2" {
		t.Fatalf("after rewrite data = %q, want v2", data)
	}
	if got.Checksum != obj2.Checksum || got.Size != 2 {
		t.Fatalf("after rewrite = %+v, want checksum %q size 2", got, obj2.Checksum)
	}

	// Rewriting the same bytes again is also idempotent (no error, same object).
	obj3, err := svc.Put(ctx(), "k", []byte("v2"))
	if err != nil {
		t.Fatalf("Put(v2 again) err = %v", err)
	}
	if obj3.Checksum != obj2.Checksum || obj3.Size != obj2.Size {
		t.Fatalf("idempotent rewrite = %+v, want %+v", obj3, obj2)
	}
}

func TestPutStorageErrorLeavesNoHalfKey(t *testing.T) {
	repo := newMemObjRepo()
	repo.putErr = errors.New("disk full")
	svc := NewObjectService(repo)

	if _, err := svc.Put(ctx(), "k", []byte("data")); err == nil {
		t.Fatalf("Put() err = nil, want storage error")
	}
	// No half-written key may remain.
	if _, _, err := svc.Get(ctx(), "k"); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("Get() after failed Put err = %v, want ErrObjectNotFound", err)
	}
}

func TestPutStorageErrorKeepsPreviousVersion(t *testing.T) {
	repo := newMemObjRepo()
	svc := NewObjectService(repo)
	if _, err := svc.Put(ctx(), "k", []byte("v1")); err != nil {
		t.Fatalf("Put(v1) err = %v", err)
	}
	repo.putErr = errors.New("disk full")
	if _, err := svc.Put(ctx(), "k", []byte("v2")); err == nil {
		t.Fatalf("Put(v2) err = nil, want storage error")
	}
	_, data, err := svc.Get(ctx(), "k")
	if err != nil {
		t.Fatalf("Get() err = %v", err)
	}
	if string(data) != "v1" {
		t.Fatalf("after failed rewrite data = %q, want v1 (old version retained)", data)
	}
}

func TestPutVerifyFailureRollsBackNoHalfKey(t *testing.T) {
	// Fault injection: the repository accepts the write but the read-back is
	// corrupted. Put must detect it via verify-after-write and roll the bad
	// object back so no key is left dangling.
	repo := newMemObjRepo()
	repo.corrupt = true
	svc := NewObjectService(repo)

	if _, err := svc.Put(ctx(), "k", []byte("data")); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("Put() err = %v, want ErrChecksumMismatch", err)
	}
	if _, _, err := svc.Get(ctx(), "k"); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("Get() after rolled-back Put err = %v, want ErrObjectNotFound", err)
	}
}

func TestPutVerifyFailureOnRewriteRestoresPreviousVersion(t *testing.T) {
	repo := newMemObjRepo()
	svc := NewObjectService(repo)
	if _, err := svc.Put(ctx(), "k", []byte("v1")); err != nil {
		t.Fatalf("Put(v1) err = %v", err)
	}
	// Fault injection: the rewrite writes corrupt metadata, so verify-after-write
	// fails on a key that already holds a good previous version.
	repo.corruptNextPut = true
	if _, err := svc.Put(ctx(), "k", []byte("v2")); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("Put(v2) err = %v, want ErrChecksumMismatch", err)
	}
	got, data, err := svc.Get(ctx(), "k")
	if err != nil {
		t.Fatalf("Get after failed rewrite err = %v, want previous version readable", err)
	}
	if string(data) != "v1" || got.Checksum != digestForTest([]byte("v1")) {
		t.Fatalf("after failed rewrite got %q %+v, want previous v1", data, got)
	}
}

func digestForTest(b []byte) string {
	c, _ := Digest(b)
	return c
}

func TestGetDetectsCorruption(t *testing.T) {
	repo := newMemObjRepo()
	svc := NewObjectService(repo)
	if _, err := svc.Put(ctx(), "k", []byte("data")); err != nil {
		t.Fatalf("Put() err = %v", err)
	}
	repo.corrupt = true
	if _, _, err := svc.Get(ctx(), "k"); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("Get() err = %v, want ErrChecksumMismatch", err)
	}
}

func TestGetMissingReturnsObjectNotFound(t *testing.T) {
	svc := NewObjectService(newMemObjRepo())
	if _, _, err := svc.Get(ctx(), "missing"); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("Get() err = %v, want ErrObjectNotFound", err)
	}
	if Code(ErrObjectNotFound) != CodeObjectNotFound {
		t.Fatalf("Code(ErrObjectNotFound) = %q", Code(ErrObjectNotFound))
	}
	if Code(ErrChecksumMismatch) != CodeChecksumMismatch {
		t.Fatalf("Code(ErrChecksumMismatch) = %q", Code(ErrChecksumMismatch))
	}
}

func TestDeleteIdempotent(t *testing.T) {
	svc := NewObjectService(newMemObjRepo())
	if _, err := svc.Put(ctx(), "k", []byte("data")); err != nil {
		t.Fatalf("Put() err = %v", err)
	}
	if err := svc.Delete(ctx(), "k"); err != nil {
		t.Fatalf("Delete() err = %v", err)
	}
	if err := svc.Delete(ctx(), "k"); err != nil {
		t.Fatalf("second Delete() err = %v, want nil (idempotent)", err)
	}
	if _, _, err := svc.Get(ctx(), "k"); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("Get() after Delete err = %v, want ErrObjectNotFound", err)
	}
}
