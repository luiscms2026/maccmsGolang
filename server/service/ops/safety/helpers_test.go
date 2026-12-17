package safety

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
)

// recordingEnqueuer 记录投递的 (queue, payload)，并可选地按 FailErr 返回错误，
// 供触发幂等与 fail-closed 测试用。
type recordingEnqueuer struct {
	mu       sync.Mutex
	enqueued []delivery
	FailErr  error
}

type delivery struct {
	Queue   string
	Payload []byte
}

func (r *recordingEnqueuer) enqueue(ctx context.Context, queue string, payload []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.enqueued = append(r.enqueued, delivery{Queue: queue, Payload: payload})
	return r.FailErr
}

func (r *recordingEnqueuer) deliveries() []delivery {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]delivery, len(r.enqueued))
	copy(out, r.enqueued)
	return out
}

// decodeScanPayload 解出投递 payload 里的 scan_id。
func decodeScanPayload(t *testing.T, payload []byte) int64 {
	t.Helper()
	var p scanPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	return p.ScanID
}

func int64Ptr(v int64) *int64 { return &v }
