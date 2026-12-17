package meiliadmin

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilisync"
)

// TestD04 is the domain acceptance entry for the D04 Meili backend-ops slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD04$'). It
// aggregates the N047 card assertions: concurrent reindex → one lock / other
// 409, unreachable Meili → 503 unified message without host leak, the
// MeiliOperationLock SET NX EX + token-compare release (TTL 600s) from
// 04-search.md C, and the A7 orphan-indexes/status behaviour.
func TestD04(t *testing.T) {
	t.Run("N047/concurrent_reindex_only_one_lock_other_409", func(t *testing.T) {
		client := &fakeClient{}
		src := newFakeSource()
		src.blockOnce = make(chan struct{})
		svc := newTestService(t, client, src)

		done := make(chan error, 1)
		go func() {
			_, err := svc.Reindex(context.Background(), DefaultBatchSize)
			done <- err
		}()

		deadline := time.Now().Add(2 * time.Second)
		for {
			ok, _ := svc.lock.IsLocked(context.Background())
			if ok {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("first reindex never acquired the lock")
			}
			time.Sleep(time.Millisecond)
		}

		_, err := svc.Reindex(context.Background(), DefaultBatchSize)
		if Code(err) != CodeMeiliOperationInProgress || HTTPStatus(err) != 409 {
			t.Fatalf("concurrent reindex = %q/%d, want meili_operation_in_progress/409", Code(err), HTTPStatus(err))
		}

		close(src.blockOnce)
		if err := <-done; err != nil {
			t.Fatalf("first reindex error = %v, want nil", err)
		}
	})

	t.Run("N047/unreachable_meili_503_unified_no_host_leak", func(t *testing.T) {
		host := "10.99.99.99:7700"
		client := &fakeClient{ensureIndexErr: fmt.Errorf("dial tcp %s: connection refused", host)}
		svc := newTestService(t, client, newFakeSource())

		_, err := svc.Reindex(context.Background(), DefaultBatchSize)
		if Code(err) != CodeMeiliUnreachable || HTTPStatus(err) != 503 {
			t.Fatalf("reindex = %q/%d, want meili_unreachable/503", Code(err), HTTPStatus(err))
		}
		if !errors.Is(err, ErrMeiliUnreachable) {
			t.Fatalf("errors.Is(ErrMeiliUnreachable) = false")
		}
		if err.Error() != MessageMeiliUnreachable || strings.Contains(err.Error(), "10.99.99.99") {
			t.Fatalf("Error() = %q, want unified message without host", err.Error())
		}
	})

	t.Run("C/MeiliOperationLock_set_nx_ex_token_compare_release_ttl600", func(t *testing.T) {
		now := time.Unix(0, 0)
		store := newMemLockStore(func() time.Time { return now })
		lock := NewLock(store)

		token, err := lock.Acquire(context.Background())
		if err != nil || token == "" {
			t.Fatalf("Acquire = %q, %v", token, err)
		}
		if v := store.keys[LockKey]; v.expire.Sub(now) != LockTTL {
			t.Fatalf("TTL = %v, want %v", v.expire.Sub(now), LockTTL)
		}

		if again, _ := lock.Acquire(context.Background()); again != "" {
			t.Fatalf("contended acquire = %q, want empty", again)
		}
		if released, _ := lock.Release(context.Background(), "wrong-token"); released {
			t.Fatalf("wrong-token release must not clear the lock")
		}
		if ok, _ := lock.IsLocked(context.Background()); !ok {
			t.Fatalf("lock lost after wrong-token release")
		}
		if released, _ := lock.Release(context.Background(), token); !released {
			t.Fatalf("own-token release must clear the lock")
		}
	})

	t.Run("A7/orphan_indexes_list_delete_and_status_reindexing", func(t *testing.T) {
		client := &fakeClient{
			statsRes:    Stats{NumberOfDocuments: 3},
			settingsRes: fullSettings(),
			indexes: []Index{
				{UID: "content_zh-hans"},
				{UID: "content_en"},
			},
		}
		svc := newTestService(t, client, newFakeSource())

		items, err := svc.ListOrphanIndexes(context.Background())
		if err != nil {
			t.Fatalf("ListOrphanIndexes = %v", err)
		}
		var uids []string
		for _, i := range items {
			uids = append(uids, i.UID)
		}
		if !reflect.DeepEqual(uids, []string{"content_en"}) {
			t.Fatalf("orphans = %v, want [content_en]", uids)
		}

		res, err := svc.DeleteOrphanIndexes(context.Background(), []string{"content_en", "content_zh-hans"})
		if err != nil {
			t.Fatalf("DeleteOrphanIndexes = %v", err)
		}
		if !reflect.DeepEqual(res.Deleted, []string{"content_en"}) {
			t.Fatalf("deleted = %v, want [content_en]", res.Deleted)
		}
		if len(res.Skipped) != 1 || res.Skipped[0].Reason != "current_index" {
			t.Fatalf("skipped = %+v, want the active index skipped as current_index", res.Skipped)
		}

		st, err := svc.Status(context.Background())
		if err != nil {
			t.Fatalf("Status = %v", err)
		}
		if !st.Health.OK || st.IndexUID != "content_zh-hans" {
			t.Fatalf("Status = %+v", st)
		}
	})

	t.Run("A7/reindex_reports_per_module_breakdown", func(t *testing.T) {
		client := &fakeClient{}
		src := newFakeSource()
		src.rows[meilisync.MidVod] = []meilisync.Row{vodRow(1, "A"), vodRow(2, "B")}
		src.rows[meilisync.MidArt] = []meilisync.Row{{"id": 10, "name": "文章", "status": 1, "recycled_at": nil}}
		svc := newTestService(t, client, src)

		res, err := svc.Reindex(context.Background(), DefaultBatchSize)
		if err != nil {
			t.Fatalf("Reindex = %v", err)
		}
		if res.TotalProcessed != 3 || res.Interrupted {
			t.Fatalf("Reindex = %+v, want 3 processed, not interrupted", res)
		}
		if len(res.Modules) != 7 {
			t.Fatalf("modules = %d, want 7", len(res.Modules))
		}
	})
}
