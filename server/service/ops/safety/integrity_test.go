package safety

import (
	"context"
	"errors"
	"testing"
	"time"
)

func integrityClock() time.Time {
	return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
}

func sampleManifest() *Manifest {
	return &Manifest{
		GeneratedAt:   "2026-01-01T00:00:00+00:00",
		IncludeVendor: false,
		Files:         map[string]string{"app.go": "h1", "old.go": "h2", "gone.go": "h3"},
	}
}

// TestIntegrityTriggerManifestMissing 锁定清单未生成时触发被 422 拒绝且不创建
// 任务行（V45964 反例）。
func TestIntegrityTriggerManifestMissing(t *testing.T) {
	store := NewMemoryIntegrityStore()
	manifest := NewMemoryManifest(nil) // 清单不存在
	enq := &recordingEnqueuer{}
	svc := NewIntegrityScanService(store, manifest, enq.enqueue, WithIntegrityClock(integrityClock))

	if _, err := svc.Trigger(context.Background(), int64Ptr(1)); !errors.Is(err, ErrIntegrityManifestMissing) {
		t.Fatalf("Trigger = %v; want ErrIntegrityManifestMissing", err)
	}
	if n, _ := store.CountActive(context.Background()); n != 0 {
		t.Fatalf("no task row should be created; CountActive=%d", n)
	}
	if len(enq.deliveries()) != 0 {
		t.Fatalf("nothing should be enqueued; got %d", len(enq.deliveries()))
	}
}

// TestIntegrityTriggerStorageUnreachable 锁定对象存储不可达时 422
// integrity_storage_unreachable（与「清单不存在」区分，V45964 反例）。
func TestIntegrityTriggerStorageUnreachable(t *testing.T) {
	store := NewMemoryIntegrityStore()
	manifest := NewMemoryManifest(nil)
	manifest.Unreachable = true
	enq := &recordingEnqueuer{}
	svc := NewIntegrityScanService(store, manifest, enq.enqueue, WithIntegrityClock(integrityClock))

	if _, err := svc.Trigger(context.Background(), int64Ptr(1)); !errors.Is(err, ErrIntegrityStorageUnreachable) {
		t.Fatalf("Trigger = %v; want ErrIntegrityStorageUnreachable", err)
	}
}

// TestIntegrityTriggerEnqueues 锁定触发返回任务详情且任务入队、结果查询可见
// （V45964/V46035 正向）。
func TestIntegrityTriggerEnqueues(t *testing.T) {
	store := NewMemoryIntegrityStore()
	manifest := NewMemoryManifest(sampleManifest())
	enq := &recordingEnqueuer{}
	svc := NewIntegrityScanService(store, manifest, enq.enqueue, WithIntegrityClock(integrityClock))

	detail, err := svc.Trigger(context.Background(), int64Ptr(7))
	if err != nil {
		t.Fatalf("Trigger = %v", err)
	}
	if detail.Status != "queued" {
		t.Fatalf("detail.Status = %q; want queued", detail.Status)
	}

	ds := enq.deliveries()
	if len(ds) != 1 || ds[0].Queue != QueueIntegrityScan {
		t.Fatalf("deliveries = %+v; want one integrity.scan", ds)
	}
	if got := decodeScanPayload(t, ds[0].Payload); got != detail.ID {
		t.Fatalf("payload scan_id = %d; want %d", got, detail.ID)
	}

	// 结果查询可见（GET 侧用 Latest/Detail 读同一行）。
	got, err := svc.Detail(context.Background(), detail.ID)
	if err != nil || got.ID != detail.ID || got.Status != "queued" {
		t.Fatalf("Detail = %+v, %v", got, err)
	}
}

// TestIntegrityTriggerAlreadyRunning 锁定已有扫描进行时重复触发被 422 拒绝
// （V45964 幂等反例）。
func TestIntegrityTriggerAlreadyRunning(t *testing.T) {
	store := NewMemoryIntegrityStore()
	manifest := NewMemoryManifest(sampleManifest())
	enq := &recordingEnqueuer{}
	svc := NewIntegrityScanService(store, manifest, enq.enqueue, WithIntegrityClock(integrityClock))

	if _, err := svc.Trigger(context.Background(), int64Ptr(1)); err != nil {
		t.Fatalf("first Trigger = %v", err)
	}
	if _, err := svc.Trigger(context.Background(), int64Ptr(1)); !errors.Is(err, ErrIntegrityScanAlreadyRunning) {
		t.Fatalf("second Trigger = %v; want ErrIntegrityScanAlreadyRunning", err)
	}
}

// TestIntegrityTriggerEnqueueFailure 锁定队列投递失败时 fail-closed：任务行被
// 补偿为 failed，绝不假成功（V45964 故障注入）。
func TestIntegrityTriggerEnqueueFailure(t *testing.T) {
	store := NewMemoryIntegrityStore()
	manifest := NewMemoryManifest(sampleManifest())
	enq := &recordingEnqueuer{FailErr: errors.New("valkey down")}
	svc := NewIntegrityScanService(store, manifest, enq.enqueue, WithIntegrityClock(integrityClock))

	if _, err := svc.Trigger(context.Background(), int64Ptr(1)); err == nil {
		t.Fatal("Trigger should fail when enqueue fails")
	}
	scans := store.Scans()
	if len(scans) != 1 || scans[0].Status != StatusFailed {
		t.Fatalf("scan should be compensated to failed; got %+v", scans)
	}
}

// TestCompareManifest 锁定清单比对三类差异（modified/missing/extra）。
func TestCompareManifest(t *testing.T) {
	manifest := map[string]string{"a.go": "h1", "b.go": "h2", "c.go": "h3"}
	local := map[string]string{"a.go": "h1", "b.go": "changed", "d.go": "h4"}

	diff := CompareManifest(manifest, local)
	if len(diff.Modified) != 1 || diff.Modified[0].Path != "b.go" {
		t.Fatalf("Modified = %+v; want [b.go]", diff.Modified)
	}
	if len(diff.Missing) != 1 || diff.Missing[0].Path != "c.go" {
		t.Fatalf("Missing = %+v; want [c.go]", diff.Missing)
	}
	if len(diff.Extra) != 1 || diff.Extra[0].Path != "d.go" {
		t.Fatalf("Extra = %+v; want [d.go]", diff.Extra)
	}
}

// TestIntegrityComplete 锁定扫描完成：落三类计数、标记 done、结果查询可见
// （V46035 正向）。
func TestIntegrityComplete(t *testing.T) {
	store := NewMemoryIntegrityStore()
	manifest := NewMemoryManifest(sampleManifest())
	enq := &recordingEnqueuer{}
	svc := NewIntegrityScanService(store, manifest, enq.enqueue, WithIntegrityClock(integrityClock))

	detail, err := svc.Trigger(context.Background(), int64Ptr(1))
	if err != nil {
		t.Fatalf("Trigger = %v", err)
	}
	if outcome, err := svc.Claim(context.Background(), detail.ID); err != nil || outcome != ClaimedFresh {
		t.Fatalf("Claim = %v, %v", outcome, err)
	}

	local := map[string]string{"app.go": "h1", "old.go": "tampered", "new.go": "h9"}
	if err := svc.Complete(context.Background(), detail.ID, "2026-01-01T00:00:00+00:00", false, sampleManifest().Files, local); err != nil {
		t.Fatalf("Complete = %v", err)
	}

	got, err := svc.Detail(context.Background(), detail.ID)
	if err != nil {
		t.Fatalf("Detail = %v", err)
	}
	if got.Status != "done" {
		t.Fatalf("status = %q; want done", got.Status)
	}
	if got.ModifiedCount == nil || *got.ModifiedCount != 1 {
		t.Fatalf("modified_count = %v; want 1", got.ModifiedCount)
	}
	if got.MissingCount == nil || *got.MissingCount != 1 {
		t.Fatalf("missing_count = %v; want 1", got.MissingCount)
	}
	if got.ExtraCount == nil || *got.ExtraCount != 1 {
		t.Fatalf("extra_count = %v; want 1", got.ExtraCount)
	}
	if len(got.Modified) != 1 || len(got.Missing) != 1 || len(got.Extra) != 1 {
		t.Fatalf("diff buckets = %d/%d/%d; want 1/1/1", len(got.Modified), len(got.Missing), len(got.Extra))
	}
}

// TestIntegrityLatestNeverScanned 锁定从未扫描过时返回 never_scanned 壳，
// manifest_available 仍如实反映清单是否生成（V46035）。
func TestIntegrityLatestNeverScanned(t *testing.T) {
	store := NewMemoryIntegrityStore()
	manifest := NewMemoryManifest(sampleManifest())
	svc := NewIntegrityScanService(store, manifest, nil, WithIntegrityClock(integrityClock))

	got, err := svc.Latest(context.Background())
	if err != nil {
		t.Fatalf("Latest = %v", err)
	}
	if got.Status != "never_scanned" || !got.ManifestAvailable {
		t.Fatalf("Latest = %+v; want never_scanned with manifest_available=true", got)
	}
}
