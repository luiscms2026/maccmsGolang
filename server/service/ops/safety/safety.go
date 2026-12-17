// Package safety implements the D15「系统健康」slice of the ops domain:
// SecurityCheckupService（安全体检 + 一键修复）、IntegrityScanService（文件
// 完整性异步扫描）、MalwareScanService（DB 挂马异步扫描）。
//
// 三个服务只做「登记任务行 → 投递队列 → 只读查询 → 状态机条件更新」，真正的
// 遍历/哈希/比对（integrity.scan）与表扫描（malware.scan）由 worker 异步执行；
// 触发端点返回任务详情（HTTP 适配层据此回 201），结果由查询端点另行读取。
//
// 持久化（integrity_scan/integrity_scan_result、malware_scan/
// malware_scan_result）、清单基线（对象存储）与队列投递全部经注入接口
// （Store / ManifestStore / Enqueuer），本包不直接连真实文件系统、DB 或
// Valkey；生产 GORM/RustFS/Valkey 适配器留待整合人接线（待联调）。
//
// 权限边界（v11 Safety/Malware 控制器的分工）：权限校验在 HTTP 适配层
// （路由中间件）完成，`security.read`（checkup/integrity/malware 只读）、
// `security.update`（fix/scan 触发）两个权限点不进入本服务层——本服务层不持有
// 管理员身份、不做 Casbin 判定。
//
// v11 参照：app/common/service/security/SecurityCheckupService.php、
// IntegrityScanService.php、IntegrityManifestService.php、MalwareScanService.php、
// MalwareScanScope.php。
package safety

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// DateTimeLayout 与 v11 date('Y-m-d H:i:s') 对齐；定宽布局使字符串比较等于
// 时间先后比较（同 ops/ipblock、ops/alert 的口径）。
const DateTimeLayout = "2006-01-02 15:04:05"

// 体检报告三级（v11 SecurityCheckupService LEVEL_*）。
const (
	LevelOK   = "ok"
	LevelWarn = "warn"
	LevelRisk = "risk"
)

// 异步任务队列名（v11 QueueRegistry：integrity.scan / malware.scan）。
const (
	QueueIntegrityScan = "integrity.scan"
	QueueMalwareScan   = "malware.scan"
)

// Status 是异步任务生命周期状态，整数编码对齐 v11：0=queued 1=running 2=done
// 3=failed。
type Status int8

const (
	// StatusQueued 是 0：已登记，等待队列消费。
	StatusQueued Status = 0
	// StatusRunning 是 1：worker 正在处理。
	StatusRunning Status = 1
	// StatusDone 是 2：成功。
	StatusDone Status = 2
	// StatusFailed 是 3：失败（error_message 留痕）。
	StatusFailed Status = 3
)

// String 返回状态稳定名（v11 format 的 status 映射）。
func (s Status) String() string {
	switch s {
	case StatusQueued:
		return "queued"
	case StatusRunning:
		return "running"
	case StatusDone:
		return "done"
	case StatusFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// ClaimOutcome 是 Claim 的三态裁决结果（v11 ClaimOutcome 枚举）。扫描出队时
// 任何 attempts 取值都必须先经过这道裁决，不能只在首次投递时检查状态。
type ClaimOutcome int8

const (
	// ClaimedFresh：任务原本是 queued，本次投递成功转成 running，正常执行。
	ClaimedFresh ClaimOutcome = iota
	// RecoveredFromCrash：任务已经是 running——上一次执行异常终止（单 worker
	// 串行，running 即死）。扫描是只读比对，可安全重来一遍。
	RecoveredFromCrash
	// AlreadyFinished：任务已经 done/failed，或行不存在，无需处理。
	AlreadyFinished
)

// 本包错误携带的 machine code，与 v11 错误字符串一一对应，供未来 HTTP 适配层
// 1:1 映射到状态码（422/404）。
const (
	CodeNotFound                    = "not_found"
	CodeSafetyFixActionUnknown      = "safety_fix_action_unknown"
	CodeIntegrityManifestMissing    = "integrity_manifest_missing"
	CodeIntegrityScanAlreadyRunning = "integrity_scan_already_running"
	CodeIntegrityStorageUnreachable = "integrity_storage_unreachable"
	CodeMalwareScanAlreadyRunning   = "malware_scan_already_running"
)

// Sentinel errors。它们被直接返回（尽量不包裹）以便调用方用 errors.Is 判定；
// Code 把它们映射回 v11 machine code。
var (
	// ErrNotFound 报告不存在的任务行（detail/claim 读未知 id）。
	ErrNotFound = errors.New("safety: not_found")
	// ErrSafetyFixActionUnknown 报告 fix 的 action 不在白名单（v11
	// SafetyFixActionUnknown，422）。
	ErrSafetyFixActionUnknown = errors.New("safety: safety_fix_action_unknown")
	// ErrIntegrityManifestMissing 报告完整性扫描触发时清单尚未生成（v11
	// IntegrityManifestMissing，422）。
	ErrIntegrityManifestMissing = errors.New("safety: integrity_manifest_missing")
	// ErrIntegrityScanAlreadyRunning 报告已有完整性扫描处于 queued/running
	// （v11 IntegrityScanAlreadyRunning，422）。
	ErrIntegrityScanAlreadyRunning = errors.New("safety: integrity_scan_already_running")
	// ErrIntegrityStorageUnreachable 报告读对象存储清单失败（v11
	// IntegrityStorageUnreachable，422）。
	ErrIntegrityStorageUnreachable = errors.New("safety: integrity_storage_unreachable")
	// ErrMalwareScanAlreadyRunning 报告已有挂马扫描处于 queued/running（v11
	// MalwareScanAlreadyRunning，422）。
	ErrMalwareScanAlreadyRunning = errors.New("safety: malware_scan_already_running")
	// ErrEnqueueUnavailable 报告队列投递未接线（enqueue 为 nil）。Trigger
	// fail-closed：绝不把未入队的任务当成 201 成功返回。
	ErrEnqueueUnavailable = errors.New("safety: enqueue unavailable")
)

// Code 返回 err 的 v11 machine code，err 不是本包已知错误时返回 ""。
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrSafetyFixActionUnknown):
		return CodeSafetyFixActionUnknown
	case errors.Is(err, ErrIntegrityManifestMissing):
		return CodeIntegrityManifestMissing
	case errors.Is(err, ErrIntegrityScanAlreadyRunning):
		return CodeIntegrityScanAlreadyRunning
	case errors.Is(err, ErrIntegrityStorageUnreachable):
		return CodeIntegrityStorageUnreachable
	case errors.Is(err, ErrMalwareScanAlreadyRunning):
		return CodeMalwareScanAlreadyRunning
	default:
		return ""
	}
}

// formatTime 把 t 格式化为定宽的 v11 日期时间串。零值时间返回空串。
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(DateTimeLayout)
}

// scanPayload 是 integrity.scan / malware.scan 的 job 数据（v11 ScanJob data
// ['scan_id'=>...]）。
type scanPayload struct {
	ScanID int64 `json:"scan_id"`
}

// marshalScanPayload 序列化扫描 job 数据。
func marshalScanPayload(id int64) ([]byte, error) {
	b, err := json.Marshal(scanPayload{ScanID: id})
	if err != nil {
		return nil, fmt.Errorf("safety: marshal scan payload: %w", err)
	}
	return b, nil
}

// deliver 投递队列；enqueue 未接线时 fail-closed 返回 ErrEnqueueUnavailable。
func deliver(ctx context.Context, enqueue Enqueuer, queue string, payload []byte) error {
	if enqueue == nil {
		return ErrEnqueueUnavailable
	}
	if err := enqueue(ctx, queue, payload); err != nil {
		return fmt.Errorf("safety: enqueue %s: %w", queue, err)
	}
	return nil
}
