package seopush

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// TestD05 is the domain acceptance entry for the D05 SEO push slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD05$'). It
// aggregates the four acceptance endpoints V42455 (single register),
// V42530 (list), V42595 (detail) and V42629 (batch) — the card's quota /
// enqueue / list-by-id assertions — against the in-memory store and the
// recording queue stand-in. No network, no real data.
func TestD05(t *testing.T) {
	ctx := context.Background()

	t.Run("V42455/single_register_quota_and_enqueue", func(t *testing.T) {
		svc, store, queue := newSvc(t, 1)
		admin := int64Ptr(42)

		view, err := svc.Register(ctx, RegisterInput{Endpoint: EndpointBaidu, URL: "https://a.example/vod/1.html"}, admin)
		if err != nil {
			t.Fatalf("first register: %v", err)
		}
		if view.ID != 1 || view.Status != "queued" {
			t.Fatalf("view = %+v, want id=1 status=queued", view)
		}
		if queue.Count() != 1 || queue.Pushes()[0].Queue != QueueName {
			t.Fatalf("enqueue after register not observed on %s", QueueName)
		}
		var p PushPayload
		if err := json.Unmarshal(queue.Pushes()[0].Payload, &p); err != nil || p.TaskID != 1 {
			t.Fatalf("payload = %v err=%v, want task_id=1", p, err)
		}

		// Quota exhausted: single register must be 429, no row, no enqueue.
		before := store.TaskCount()
		_, err = svc.Register(ctx, RegisterInput{Endpoint: EndpointBaidu, URL: "https://a.example/vod/2.html"}, admin)
		if !errors.Is(err, ErrTooManyRequests) || Code(err) != CodeTooManyRequests {
			t.Fatalf("quota-exhausted err = %v code=%q, want too_many_requests", err, Code(err))
		}
		if store.TaskCount() != before || queue.Count() != 1 {
			t.Fatalf("429 register had side effects: rows=%d enqueues=%d", store.TaskCount(), queue.Count())
		}

		// Invalid endpoint/url: 422, no side effect.
		_, err = svc.Register(ctx, RegisterInput{Endpoint: "google", URL: "https://a.example/x"}, admin)
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("invalid endpoint err = %v, want validation_failed", err)
		}
	})

	t.Run("V42595/detail_by_id_and_404", func(t *testing.T) {
		svc, store, _ := newSvc(t, 10)
		row := mustSeed(t, store, Task{Endpoint: EndpointBing, URL: "https://a.example/x", Domain: "a.example", Status: StatusDone, CreatedAt: testNow, UpdatedAt: testNow})

		v, err := svc.Detail(ctx, row.ID)
		if err != nil || v.ID != row.ID || v.Status != "done" {
			t.Fatalf("detail = (%+v, %v), want id=%d status=done", v, err, row.ID)
		}
		if _, err := svc.Detail(ctx, 424242); !errors.Is(err, ErrNotFound) || Code(err) != CodeNotFound {
			t.Fatalf("missing detail err = %v code=%q, want not_found", err, Code(err))
		}
	})

	t.Run("V42530/list_pagination_quota_and_validation", func(t *testing.T) {
		svc, store, _ := newSvc(t, 5)
		mustSeed(t, store, Task{Endpoint: EndpointBaidu, URL: "https://a.example/1", Domain: "a.example", Status: StatusQueued, CreatedAt: testNow, UpdatedAt: testNow})
		mustSeed(t, store, Task{Endpoint: EndpointBaidu, URL: "https://a.example/2", Domain: "a.example", Status: StatusQueued, CreatedAt: testNow, UpdatedAt: testNow})

		res, err := svc.List(ctx, ListInput{Page: 1, PerPage: 20})
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		if res.Total != 2 || len(res.Items) != 2 {
			t.Fatalf("total=%d items=%d, want 2/2", res.Total, len(res.Items))
		}
		if res.Quota.DailyQuota != 5 || res.Quota.UsedToday != 2 || res.Quota.Remaining != 3 {
			t.Fatalf("quota = %+v, want daily=5 used=2 remaining=3", res.Quota)
		}
		if _, err := svc.List(ctx, ListInput{Status: "running"}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("bad status filter err = %v, want validation_failed", err)
		}
	})

	t.Run("V42629/batch_skipped_not_error", func(t *testing.T) {
		targets := []Target{{SiteID: nil, Domain: "main.example", Scheme: "https"}}
		svc, store, queue := newBatchSvc(t, 2, targets, contentIDs(5), nil)

		res, err := svc.RegisterBatch(ctx, BatchInput{Endpoint: EndpointBaidu, Module: "vod", Scope: "all"}, nil)
		if err != nil {
			t.Fatalf("batch: %v", err)
		}
		if res.Accepted != 2 || res.Skipped != 3 || res.QuotaLeft != 0 {
			t.Fatalf("accepted=%d skipped=%d quota_left=%d, want 2/3/0", res.Accepted, res.Skipped, res.QuotaLeft)
		}
		if store.TaskCount() != 2 || queue.Count() != 2 {
			t.Fatalf("rows=%d enqueues=%d, want 2/2 (over-quota skipped, never errored)", store.TaskCount(), queue.Count())
		}

		// Invalid module → 422, no side effect.
		if _, err := svc.RegisterBatch(ctx, BatchInput{Endpoint: EndpointBaidu, Module: "live"}, nil); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("bad module err = %v, want validation_failed", err)
		}
	})
}
