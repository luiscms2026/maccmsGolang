package cachewarm

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// TestD05 is the domain acceptance entry for the D05 page-cache warm slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD05$'). It
// aggregates the three acceptance endpoints V15118 (register), V15211 (list)
// and V15253 (detail/progress) — the card's single-run / dedup / force_refresh /
// pagination / fail-closed assertions — against the in-memory store and the
// recording queue stand-in. No network, no real data.
func TestD05(t *testing.T) {
	ctx := context.Background()

	t.Run("V15118/register_enqueue_dedup_and_single_run", func(t *testing.T) {
		svc, store, queue := newSvc(t, true)
		admin := int64Ptr(42)

		view, err := svc.Register(ctx, RegisterInput{
			URLs:         []string{"/vod/1.html", "/vod/2.html", "/vod/1.html"},
			ForceRefresh: true,
			AdminID:      admin,
		})
		if err != nil {
			t.Fatalf("register: %v", err)
		}
		if view.ID != 1 || view.Status != "queued" {
			t.Fatalf("view = %+v, want id=1 status=queued", view)
		}
		if view.TotalPlanned == nil || *view.TotalPlanned != 2 {
			t.Fatalf("total_planned = %v, want 2 (deduped)", view.TotalPlanned)
		}
		if queue.Count() != 1 || queue.Pushes()[0].Queue != QueueName {
			t.Fatalf("enqueue after register not observed on %s", QueueName)
		}
		var p WarmPayload
		if err := json.Unmarshal(queue.Pushes()[0].Payload, &p); err != nil || p.TaskID != 1 {
			t.Fatalf("payload = %v err=%v, want task_id=1", p, err)
		}

		// Single-run protection: a second register while running is 422 with no
		// side effect (不双跑).
		before := store.TaskCount()
		_, err = svc.Register(ctx, RegisterInput{URLs: []string{"/vod/3.html"}, AdminID: admin})
		if !errors.Is(err, ErrStaticWarmAlreadyRunning) || Code(err) != CodeStaticWarmAlreadyRunning {
			t.Fatalf("second register err = %v code=%q, want static_warm_already_running", err, Code(err))
		}
		if store.TaskCount() != before || queue.Count() != 1 {
			t.Fatalf("422 register had side effects: rows=%d enqueues=%d", store.TaskCount(), queue.Count())
		}

		// static_disabled → 403 with no side effect.
		disabled, _, q2 := newSvc(t, false)
		if _, err := disabled.Register(ctx, RegisterInput{URLs: []string{"/vod/1.html"}}); !errors.Is(err, ErrStaticDisabled) {
			t.Fatalf("disabled register err = %v, want static_disabled", err)
		}
		if q2.Count() != 0 {
			t.Fatalf("disabled register enqueued %d jobs, want 0", q2.Count())
		}
	})

	t.Run("V15253/detail_progress_and_404", func(t *testing.T) {
		svc, store, _ := newSvc(t, true)
		planned := 5
		row := mustSeed(t, store, Task{
			Status:       StatusRunning,
			URLs:         []string{"/vod/1.html"},
			TotalPlanned: &planned,
			SuccessCount: 2,
			FailedCount:  1,
			CreatedAt:    testNow,
		})

		v, err := svc.Detail(ctx, row.ID)
		if err != nil || v.ID != row.ID || v.Status != "running" {
			t.Fatalf("detail = (%+v, %v), want id=%d status=running", v, err, row.ID)
		}
		if v.TotalPlanned == nil || *v.TotalPlanned != 5 || v.SuccessCount != 2 || v.FailedCount != 1 {
			t.Fatalf("progress = planned=%v success=%d failed=%d, want 5/2/1", v.TotalPlanned, v.SuccessCount, v.FailedCount)
		}
		if _, err := svc.Detail(ctx, 424242); !errors.Is(err, ErrNotFound) || Code(err) != CodeNotFound {
			t.Fatalf("missing detail err = %v code=%q, want not_found", err, Code(err))
		}
	})

	t.Run("V15211/list_pagination", func(t *testing.T) {
		svc, store, _ := newSvc(t, true)
		mustSeed(t, store, Task{Status: StatusQueued, URLs: []string{"/a"}, CreatedAt: testNow})
		mustSeed(t, store, Task{Status: StatusFailed, URLs: []string{"/b"}, CreatedAt: testNow})

		res, err := svc.List(ctx, ListInput{Page: 1, PerPage: 1})
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		if res.Total != 2 || len(res.Items) != 1 || res.Items[0].ID != 2 {
			t.Fatalf("total=%d items=%+v, want total=2 first item id=2", res.Total, res.Items)
		}
		if _, err := svc.List(ctx, ListInput{Page: 1, PerPage: 101}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("per_page=101 err = %v, want validation_failed", err)
		}
	})

	t.Run("V15118/queue_boundary_fail_closed", func(t *testing.T) {
		store := NewMemoryStore()
		svc := New(store, nil, StaticEnabledProvider(true))
		svc.now = func() time.Time { return testNow }

		_, err := svc.Register(ctx, RegisterInput{URLs: []string{"/vod/1.html"}})
		if !errors.Is(err, ErrEnqueueFailed) || Code(err) != CodeEnqueueFailed {
			t.Fatalf("nil queue err = %v code=%q, want static_warm_enqueue_failed", err, Code(err))
		}
		rows := store.Tasks()
		if len(rows) != 1 || rows[0].Status != StatusFailed {
			t.Fatalf("rows = %+v, want one failed row (no fake success)", rows)
		}
		if store.IsRunning() {
			t.Fatalf("lock still running after nil-queue fail-closed")
		}
	})
}
