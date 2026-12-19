package update

import (
	"context"
	"time"
)

// Update audit (协议 §12.3, issue #1732). It writes only event / actor /
// task-version / manifest digest / result — never a key, signature, manifest
// body, artifact content or full response body.
type AuditService struct {
	store Store
	now   func() time.Time
}

// NewAuditService returns an AuditService over store.
func NewAuditService(store Store) *AuditService {
	return &AuditService{store: store, now: time.Now}
}

func (s *AuditService) clock() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// Record writes one audit row (v11 UpdateAuditService::record).
func (s *AuditService) Record(ctx context.Context, event, actor, result, taskID, version, manifestSHA256, errorCode string) error {
	return s.store.RecordAudit(ctx, event, actor, result, taskID, version, manifestSHA256, errorCode, s.clock())
}
