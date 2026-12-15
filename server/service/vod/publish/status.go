// Package publish implements the D02 review/publish status machine for vod
// rows: the five-state model, the three precondition checks that gate
// reject/scheduled transitions, the status↔published_at mutual correction
// (normalizePublish) and the enabled-rule audit pass (applyAudit). Semantics
// mirror v11 VodAuditService (app/common/service/VodAuditService.php) and the
// "审核 + 定时发布" block of VodService::persist.
//
// The package is a pure, self-contained slice: no database, cache or network.
// Persistence, the scheduled due-scan (vod:publish-due) and the localized
// default reject remark are injected by the caller.
package publish

// Status is the five-state review/publish state of a vod row.
type Status int

// The five states of vod.status.
const (
	StatusPending   Status = 0 // 待审
	StatusApproved  Status = 1 // 已审
	StatusRejected  Status = 2 // 驳回
	StatusDraft     Status = 3 // 草稿
	StatusScheduled Status = 4 // 定时
)

// Valid reports whether the status is one of the five defined states.
func (s Status) Valid() bool {
	return s >= StatusPending && s <= StatusScheduled
}

// String returns a stable name for the status, used only in error output.
func (s Status) String() string {
	switch s {
	case StatusPending:
		return "pending"
	case StatusApproved:
		return "approved"
	case StatusRejected:
		return "rejected"
	case StatusDraft:
		return "draft"
	case StatusScheduled:
		return "scheduled"
	default:
		return "invalid"
	}
}
