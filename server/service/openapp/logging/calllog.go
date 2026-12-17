// Package logging implements the D17 open_app 调用流水 / 配额归档 slice
// (v11 app/common/buffer/flusher/OpenAppLogFlusher.php +
// OpenAppService::logCall + app/common/command/OpenAppLogPrune.php +
// OpenAppQuotaArchive.php).
//
// It delivers four self-contained pieces, each expressed over narrow injected
// boundaries so the integrator wires the real CounterBuffer / Valkey usage
// source / MySQL connection without editing this package:
//
//   - CallLogger.LogCall — the write side of v11 OpenAppService::logCall: it
//     accumulates one call's dimensions into the D16 CounterBuffer under name
//     "open_app_log" (field "count"), never touching the database in-request.
//   - OpenAppLogFlusher — the buffer.Flusher that drains a chunk and expands
//     each member's "count" into that many INSERT rows of open_app_log
//     (append-only, no updated_at); created_at is the flush moment (the v11
//     documented CounterBuffer approximation).
//   - QuotaArchiver.Archive — the v11 open-app-quota:archive command body:
//     for every open_app id × the last N calendar days it reads the live
//     usage snapshot and overwrites open_app_quota_daily via
//     INSERT ... ON DUPLICATE KEY UPDATE on (app_id, date) — idempotent, never
//     accumulating.
//   - LogPruner.Prune — the v11 open-app-log:prune command body: it deletes
//     open_app_log rows older than log_retain_days (created_at < now -
//     days*86400s); days=0 skips, days<0 or >3650 is an error (the command
//     layer maps a non-nil error to exit code 1).
//
// Out of scope here and left to the integrator (shared wiring, like the
// sibling search/querylog and D16 bufferflush packages): registering the
// flusher into the shared buffer registry, the schedule command registration
// (open-app-log:prune / open-app-quota:archive into ScheduleRegistry and the
// schedule command runner), the MySQL DDL migrations for the two new tables,
// and wiring LogCall from the openapi call path.
package logging

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	// BufferName is the CounterBuffer name (v11 config/buffer.php
	// open_app_log). The write side (LogCall) and the flush side
	// (OpenAppLogFlusher) must agree on it.
	BufferName = "open_app_log"

	// FieldCount is the single accumulation field: how many times one member
	// (one exact dimension combination) appeared within the flush window.
	FieldCount = "count"

	// Column width caps mirrored from the v11 open_app_log migration and the
	// OpenAppLogFlusher mb_substr clamps.
	maxAppKeyLen = 64
	maxMethodLen = 10
	maxPathLen   = 255
	maxIPLen     = 45
)

// errNilBuffer is returned by LogCall when the write side is not wired (a
// programming error, never a runtime data condition).
var errNilBuffer = errors.New("openapp/logging: call logger: nil buffer")

// CallLogEvent is one third-party app call to record, mirroring the v11
// OpenAppService::logCall argument list. The caller (the openapi orchestration)
// supplies already-resolved values; LogCall performs no validation (v11
// logCall likewise only encodes and increments).
type CallLogEvent struct {
	AppID      uint64
	AppKey     string
	Method     string
	Path       string
	StatusCode uint16
	IP         string
}

// Buffer is the async write-side boundary: it accumulates one call into the
// CounterBuffer counter hash (v11
// CounterBuffer::incr('open_app_log', member, 'count', 1)). The integrator
// adapts the D16 jobs/buffer CounterBuffer; tests use an in-memory fake.
type Buffer interface {
	// Incr adds by to the pending count for member.
	Incr(ctx context.Context, member string, by uint32) error
}

// CallLogger is the write side of OpenAppService.LogCall (v11
// OpenAppService::logCall). It owns no Valkey key directly: the member is
// encoded by member() and accumulated by the injected Buffer (which owns the
// CounterBuffer key scheme). The request path must never touch the database —
// the real INSERT happens only in OpenAppLogFlusher during a buffer flush.
type CallLogger struct {
	buf Buffer
}

// NewCallLogger returns a CallLogger backed by buf. A nil buf is a programming
// error that LogCall rejects.
func NewCallLogger(buf Buffer) *CallLogger { return &CallLogger{buf: buf} }

// LogCall accumulates one call into the async buffer, mirroring v11 logCall:
// the member encodes every dimension as
// "<app_id>|<app_key>|<method>|<status_code>|<ip>|<base64(path)>" (path is
// base64-encoded and placed last, so any '|' inside it survives the 6-segment
// decode) and the field "count" is incremented by 1. It never INSERTs into
// open_app_log; the flush half (OpenAppLogFlusher) does that. The returned
// error is a real Buffer failure — v11 logCall is fire-and-forget, so the
// caller keeps that contract by treating a non-nil error as non-fatal
// (log/skip), never by failing the request.
func (c *CallLogger) LogCall(ctx context.Context, e CallLogEvent) error {
	if c.buf == nil {
		return errNilBuffer
	}
	return c.buf.Incr(ctx, member(e), 1)
}

// member encodes one call's dimensions for the CounterBuffer hash (v11
// OpenAppService::logCall sprintf + base64_encode). app_id and status_code are
// pure integers, app_key is fixed hex, method is an HTTP verb literal and ip is
// a resolved IP string — none of the five can contain '|'; path is
// request-controlled, so it is base64-encoded and placed last.
func member(e CallLogEvent) string {
	return fmt.Sprintf("%d|%s|%s|%d|%s|%s",
		e.AppID, e.AppKey, e.Method, e.StatusCode, e.IP,
		base64.StdEncoding.EncodeToString([]byte(e.Path)))
}

// splitMember decodes one member into its six dimensions. It returns ok=false
// for a member not in the "<app_id>|<app_key>|<method>|<status_code>|<ip>|
// <base64(path)>" shape (only the flusher itself produces members, so this is
// a defensive drop, never a hard error). A non-numeric app_id/status_code is
// also dropped; a base64 path that fails strict decoding falls back to an empty
// path (v11 base64_decode(..., true) === false → ”), without dropping the
// member.
func splitMember(m string) (CallLogEvent, bool) {
	parts := strings.SplitN(m, "|", 6)
	if len(parts) != 6 {
		return CallLogEvent{}, false
	}
	appID, err := strconv.ParseUint(parts[0], 10, 64)
	if err != nil {
		return CallLogEvent{}, false
	}
	status, err := strconv.ParseUint(parts[3], 10, 16)
	if err != nil {
		return CallLogEvent{}, false
	}
	rawPath, err := base64.StdEncoding.DecodeString(parts[5])
	if err != nil {
		rawPath = nil
	}
	return CallLogEvent{
		AppID:      appID,
		AppKey:     parts[1],
		Method:     parts[2],
		StatusCode: uint16(status),
		IP:         parts[4],
		Path:       string(rawPath),
	}, true
}

// truncateRunes truncates s to at most n Unicode code points (v11 mb_substr's
// character counting), used by the flusher's defensive column-width clamps.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
