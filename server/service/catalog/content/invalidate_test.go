package content

import (
	"context"
	"testing"
)

// recordingInvalidator records every invalidation call for assertions.
type recordingInvalidator struct {
	bumps    []string
	contents []contentInv
	syncs    []syncInv
}

type contentInv struct {
	domain     string
	id         int32
	categoryID *int32
}

type syncInv struct {
	mid int
	ids []int32
}

func (r *recordingInvalidator) BumpDomain(_ context.Context, domain string) error {
	r.bumps = append(r.bumps, domain)
	return nil
}

func (r *recordingInvalidator) InvalidateContent(_ context.Context, domain string, id int32, categoryID *int32) error {
	r.contents = append(r.contents, contentInv{domain: domain, id: id, categoryID: categoryID})
	return nil
}

func (r *recordingInvalidator) SyncMeili(_ context.Context, mid int, ids []int32) {
	r.syncs = append(r.syncs, syncInv{mid: mid, ids: append([]int32(nil), ids...)})
}

// svcWithInvalidator builds a Service over the in-memory store with a recording
// invalidator and a fixed clock.
func svcWithInvalidator(rec *recordingInvalidator) (*Service, *MemoryStore) {
	store := NewMemoryStore()
	svc := New(store, WithInvalidator(rec))
	svc.now = fixedNow
	return svc, store
}

func TestRecycleFiresBumpAndMeili(t *testing.T) {
	rec := &recordingInvalidator{}
	svc, store := svcWithInvalidator(rec)
	store.Add("actor", Row{ID: 1, Status: 1})

	if n, err := svc.Recycle(context.Background(), Actor, []int32{1}); err != nil || n != 1 {
		t.Fatalf("Recycle = (%d, %v), want (1, nil)", n, err)
	}
	if len(rec.bumps) != 1 || rec.bumps[0] != "actor" {
		t.Fatalf("bumps = %v, want [actor]", rec.bumps)
	}
	if len(rec.syncs) != 1 || rec.syncs[0].mid != int(MidActor) || len(rec.syncs[0].ids) != 1 || rec.syncs[0].ids[0] != 1 {
		t.Fatalf("syncs = %+v, want [mid=8 ids=[1]]", rec.syncs)
	}
	// v11 RecycleBinService::recycle does not touch the page cache.
	if len(rec.contents) != 0 {
		t.Fatalf("contents = %+v, want empty (recycle does not invalidate page cache)", rec.contents)
	}
}

func TestRestoreFiresBumpAndMeili(t *testing.T) {
	rec := &recordingInvalidator{}
	svc, store := svcWithInvalidator(rec)
	store.Add("actor", Row{ID: 2, Status: 1, RecycledAt: at(fixedNow())})

	if n, err := svc.Restore(context.Background(), Actor, []int32{2}); err != nil || n != 1 {
		t.Fatalf("Restore = (%d, %v), want (1, nil)", n, err)
	}
	if len(rec.bumps) != 1 || rec.bumps[0] != "actor" {
		t.Fatalf("bumps = %v, want [actor]", rec.bumps)
	}
	if len(rec.syncs) != 1 || rec.syncs[0].mid != int(MidActor) {
		t.Fatalf("syncs = %+v, want [mid=8]", rec.syncs)
	}
	if len(rec.contents) != 0 {
		t.Fatalf("contents = %+v, want empty (restore does not invalidate page cache)", rec.contents)
	}
}

func TestDeleteFiresBumpMeiliAndContentTags(t *testing.T) {
	rec := &recordingInvalidator{}
	svc, store := svcWithInvalidator(rec)
	store.Add("actor", Row{ID: 1, Status: 1, RecycledAt: at(fixedNow())})

	if n, err := svc.Delete(context.Background(), Actor, []int32{1}); err != nil || n != 1 {
		t.Fatalf("Delete = (%d, %v), want (1, nil)", n, err)
	}
	if len(rec.bumps) != 1 || rec.bumps[0] != "actor" {
		t.Fatalf("bumps = %v, want [actor]", rec.bumps)
	}
	if len(rec.syncs) != 1 || rec.syncs[0].mid != int(MidActor) {
		t.Fatalf("syncs = %+v, want [mid=8]", rec.syncs)
	}
	// delete additionally invalidates the content/home tags (categoryID nil —
	// actor has no type_id channel column).
	if len(rec.contents) != 1 || rec.contents[0].domain != "actor" || rec.contents[0].id != 1 || rec.contents[0].categoryID != nil {
		t.Fatalf("contents = %+v, want [actor/1/nil]", rec.contents)
	}
}

func TestDeleteFiresCategoryTagForArt(t *testing.T) {
	rec := &recordingInvalidator{}
	svc, store := svcWithInvalidator(rec)
	// art rows carry a type_id (channel id); the delete tail must invalidate
	// category:{art}:{type_id} (v11 invalidateContentMany category_id).
	store.Add("art", Row{ID: 9, Status: 1, TypeID: 42, RecycledAt: at(fixedNow())})

	if n, err := svc.Delete(context.Background(), Art, []int32{9}); err != nil || n != 1 {
		t.Fatalf("Delete = (%d, %v), want (1, nil)", n, err)
	}
	if len(rec.contents) != 1 || rec.contents[0].domain != "art" || rec.contents[0].id != 9 {
		t.Fatalf("contents = %+v, want [art/9/42]", rec.contents)
	}
	if rec.contents[0].categoryID == nil || *rec.contents[0].categoryID != 42 {
		t.Fatalf("categoryID = %v, want 42", rec.contents[0].categoryID)
	}
}

func TestNoInvalidationWhenCountZero(t *testing.T) {
	rec := &recordingInvalidator{}
	svc, _ := svcWithInvalidator(rec)

	// Recycle over missing ids changes nothing → no invalidation.
	if n, err := svc.Recycle(context.Background(), Actor, []int32{404}); err != nil || n != 0 {
		t.Fatalf("Recycle = (%d, %v), want (0, nil)", n, err)
	}
	if len(rec.bumps) != 0 || len(rec.syncs) != 0 || len(rec.contents) != 0 {
		t.Fatalf("zero-count write fired invalidation: bumps=%v syncs=%v contents=%v", rec.bumps, rec.syncs, rec.contents)
	}
}
