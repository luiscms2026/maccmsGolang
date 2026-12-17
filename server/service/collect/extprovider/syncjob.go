// 本文件是 D10 外部数据源同步任务的模型切片：ext_sync_job 的参数快照
// (param JSON) 与 ext_sync_log 运行日志模型。它只定义表行形状与 param 白名单
// 校验，不实现 ExtSyncJobService 的行 CRUD，也不发起任何队列调用——真正的抓取
// 由 app/common/job/Ext/SyncJob（队列 ext.sync）执行，投递时机由
// collect:dispatch-due 按 status=1 AND next_run_at<=now() 扫描投递
// (app/common/service/ext/ExtSyncJobService.php 的类文档口径)。
//
// 模型字段与迁移 database/migrations/20260910000012_create_collect_tables.php
// 的 ext_sync_job (:151) 与 ext_sync_log (:167) 逐列对齐：
//
//   - ext_sync_job: provider_code/type/status/param/interval_sec/retry/
//     last_run_at/next_run_at + created_at/updated_at。param 是字段白名单 JSON，
//     目前只支持 page（下一次抓取从远端第几页开始，默认 1，严格正整数）
//     (ExtSyncJobService::assertParam)。retry/last_run_at/next_run_at 是系统
//     维护字段，不接受客户端写入。
//   - ext_sync_log: job_id/provider_code/status(0=失败 1=成功)/msg/total/
//     success/created_at。
//
// 这些 HTTP 端点（V28805–V28960）与队列/命令接线属整合人，不在本切片。
package extprovider

import (
	"fmt"
	"strings"
)

// SyncJob type values (ext_sync_job.type column).
const (
	// SyncJobTypeFeedRecent is the default: 定期拉取最新一页做索引.
	SyncJobTypeFeedRecent = "feed_recent"
	// SyncJobTypeFullSync is a full-sync task type.
	SyncJobTypeFullSync = "full_sync"
)

// SyncJobTypeMaxLength mirrors ExtSyncJobService::TYPE_MAX_LENGTH.
const SyncJobTypeMaxLength = 32

// SyncJob interval bounds mirrored from ExtSyncJobService.
const (
	SyncJobMinInterval = 60      // MIN_INTERVAL
	SyncJobMaxInterval = 2592000 // MAX_INTERVAL: 30 天
)

// SyncJobParam is the ext_sync_job.param snapshot. The v11 whitelist only
// allows `page` (positive int, default 1) — the queue job fetches a single page
// per run and does not recurse (ExtSyncJobService::assertParam).
type SyncJobParam struct {
	Page int `json:"page"`
}

// NormalizeSyncJobParam validates and normalizes a raw param snapshot, exactly
// mirroring ExtSyncJobService::assertParam: page must be a strict positive int,
// defaults to 1, and no other key is allowed. It returns ErrValidation on any
// violation.
//
// raw is a map[string]any from the JSON decode of the param column (or the
// request body); a nil raw is the "absent param" shape and yields {page:1}.
func NormalizeSyncJobParam(raw map[string]any) (SyncJobParam, error) {
	out := SyncJobParam{Page: 1}
	for k := range raw {
		if k != "page" {
			return SyncJobParam{}, fmt.Errorf("%w: sync job param only allows %q key, got %q", ErrValidation, "page", k)
		}
	}
	if v, present := raw["page"]; present {
		page, ok := toStrictPosInt(v)
		if !ok {
			return SyncJobParam{}, fmt.Errorf("%w: sync job param.page must be a positive integer", ErrValidation)
		}
		out.Page = page
	}
	return out, nil
}

// toStrictPosInt converts a JSON number to a strict positive int (v11
// strictPosInt: integer-valued, > 0). bool/string/float-with-fraction are
// rejected.
func toStrictPosInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, n > 0
	case int64:
		return int(n), n > 0
	case float64:
		if n != float64(int64(n)) || n <= 0 {
			return 0, false
		}
		return int(n), true
	default:
		return 0, false
	}
}

// SyncJob is the ext_sync_job table row (v11 ExtSyncJobService::format output
// shape plus the system-maintained fields).
type SyncJob struct {
	ID           int64
	ProviderCode string
	Type         string
	Status       int
	Param        SyncJobParam
	IntervalSec  int
	Retry        int
	LastRunAt    *string
	NextRunAt    *string
	CreatedAt    string
	UpdatedAt    string
}

// SyncJobWrite is the ext_sync_job create/update payload (partial update). The
// system-maintained fields (retry/last_run_at/next_run_at) are not writable —
// they never appear here (v11 ALLOWED_TOP_LEVEL_KEYS = provider_code/type/
// status/param/interval_sec).
type SyncJobWrite struct {
	ProviderCode *string
	Type         *string
	Status       *int
	Param        *SyncJobParam
	IntervalSec  *int
}

// ValidateSyncJobType mirrors ExtSyncJobService's type validation: non-empty,
// trimmed, <= SyncJobTypeMaxLength, no disallowed format characters.
func ValidateSyncJobType(t string) (string, error) {
	t = strings.TrimSpace(t)
	if t == "" {
		return "", fmt.Errorf("%w: sync job type is empty", ErrValidation)
	}
	if len([]rune(t)) > SyncJobTypeMaxLength {
		return "", fmt.Errorf("%w: sync job type exceeds %d characters", ErrValidation, SyncJobTypeMaxLength)
	}
	if hasDisallowedChar(t) {
		return "", fmt.Errorf("%w: sync job type contains disallowed format characters", ErrValidation)
	}
	return t, nil
}

// ValidateSyncJobInterval mirrors ExtSyncJobService's interval_sec validation:
// a strict uint in [MIN_INTERVAL, MAX_INTERVAL].
func ValidateSyncJobInterval(v int) error {
	if v < SyncJobMinInterval || v > SyncJobMaxInterval {
		return fmt.Errorf("%w: sync job interval_sec must be in [%d,%d], got %d",
			ErrValidation, SyncJobMinInterval, SyncJobMaxInterval, v)
	}
	return nil
}

// SyncLog status values (ext_sync_log.status column).
const (
	// SyncLogStatusFailed is the 0=失败 result.
	SyncLogStatusFailed = 0
	// SyncLogStatusSuccess is the 1=成功 result.
	SyncLogStatusSuccess = 1
)

// SyncLogMsgMaxLength mirrors the ext_sync_log.msg column bound (1000).
const SyncLogMsgMaxLength = 1000

// SyncLog is the ext_sync_log table row: one run-log record per sync job
// execution (v11 migration 20260910000012:167).
type SyncLog struct {
	ID           int64
	JobID        int64
	ProviderCode string
	Status       int
	Msg          string
	Total        int
	Success      int
	CreatedAt    string
}
