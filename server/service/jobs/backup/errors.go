package backup

import (
	"errors"
	"net/http"
)

// 机器码：对齐 v11 ErrorCode 字符串，HTTP 适配器 1:1 映射。
//   - not_found → 404
//   - db_backup_not_ready → 422（目标备份非 done / 删除 running 任务）
//   - db_restore_checksum_mismatch → 422（还原请求校验和不一致）
const (
	CodeNotFound                = "not_found"
	CodeBackupNotReady          = "db_backup_not_ready"
	CodeRestoreChecksumMismatch = "db_restore_checksum_mismatch"
)

// 哨兵错误。直接返回（不包装），调用方用 errors.Is / Code 判定。
var (
	// ErrNotFound 是任务行不存在（备份不存在、详情/删除未命中）。
	ErrNotFound = errors.New("backup: not_found")
	// ErrBackupNotReady 是目标备份状态非 done（或删除 running 任务时）。
	ErrBackupNotReady = errors.New("backup: db_backup_not_ready")
	// ErrRestoreChecksumMismatch 是还原请求体校验和与登记值不一致。
	ErrRestoreChecksumMismatch = errors.New("backup: db_restore_checksum_mismatch")
	// ErrEnqueueUnavailable 是队列投递依赖缺失或失败（映射 500，绝不假成功）。
	ErrEnqueueUnavailable = errors.New("backup: enqueuer not wired (missing dependency)")
	// ErrNotRunning 是要求任务处于 running 但实际不是（内部状态守卫）。
	ErrNotRunning = errors.New("backup: task is not running")
)

// Code 返回 err 对应的 v11 机器码；非本包已知错误返回 ""（HTTP 适配器据此
// 归为 500 基础设施错误，绝不误判为业务拒绝）。
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrBackupNotReady):
		return CodeBackupNotReady
	case errors.Is(err, ErrRestoreChecksumMismatch):
		return CodeRestoreChecksumMismatch
	default:
		return ""
	}
}

// HTTPStatus 返回 err 对应的 HTTP 状态码；未知错误归 500。
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrBackupNotReady),
		errors.Is(err, ErrRestoreChecksumMismatch):
		return http.StatusUnprocessableEntity
	case errors.Is(err, ErrNotRunning):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}
