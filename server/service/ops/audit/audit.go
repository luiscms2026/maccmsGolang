// Package audit implements the D15「管理审计」slice of the ops domain:
// AdminAuditRecorder (v11 app/common/service/audit/AdminAuditRecorder.php)
// and AdminAuditService (v11 app/common/service/audit/AdminAuditService.php).
//
// The write side (Recorder.RecordFromRequest) is invoked by the admin audit
// middleware after a backend write request (POST/PUT/PATCH/DELETE — v11
// LOGGED_METHODS) has produced its final Response. It only records requests
// where the authenticated admin is identified (an unidentified admin, i.e. the
// 401 path, is never recorded — audit requires knowing who did it), and it
// records exactly the 17A field set: admin snapshot, action
// (`<controller>/<action>`), target addressing (mid/rid pair, else controller
// + route :id), the de-identified request_summary, success (http status < 400),
// the failure error_code (parsed from the failure envelope's `error` field),
// the truncated IP and the normalized UA category.
//
// Recording is switch-gated (issue #599, v11 security scope, factory-off):
//
//	security.admin_audit_enabled  master switch (off = factory default)
//	security.admin_audit_get       also record GET requests (payload = query)
//	security.admin_audit_extra_redact  extra redact fragments (comma/space/pipe)
//	security.admin_audit_encrypt   AES-256-GCM encrypt the request_summary
//
// The read side (Service.List / Service.Show) is append-only: there are
// deliberately no update/delete methods. Encrypted request_summary values are
// decrypted on read with the current crypto secret; an undecryptable value
// (secret rotated) surfaces request_summary=null + request_summary_encrypted.
//
// The package is self-contained: persistence is expressed through the Store
// interface (GormStore in production, MemoryStore in tests), the security
// config through the ConfigStore interface, and the IP/UA de-identification
// reuses the sibling ops/ingest package (IpTruncator / DeviceCategoryClassifier).
package audit

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
)

// LogMethods are the HTTP methods the recorder logs by default (v11
// AdminAuditRecorder::LOGGED_METHODS). GET is only recorded when the
// security.admin_audit_get switch is on.
var LogMethods = []string{"POST", "PUT", "PATCH", "DELETE"}

// Security-scope config keys read by this slice (v11 ConfigService scope
// "security", issue #599).
const (
	// SecurityScope is the config scope the recorder reads.
	SecurityScope = "security"
	// KeyAdminAuditEnabled is the master switch (off = factory default).
	KeyAdminAuditEnabled = "admin_audit_enabled"
	// KeyAdminAuditGet records GET requests too (payload = query params).
	KeyAdminAuditGet = "admin_audit_get"
	// KeyAdminAuditExtraRedact adds comma/space/pipe-separated redact fragments.
	KeyAdminAuditExtraRedact = "admin_audit_extra_redact"
	// KeyAdminAuditEncrypt enables AES-256-GCM encryption of request_summary.
	KeyAdminAuditEncrypt = "admin_audit_encrypt"
	// KeyAdminAuditCryptoSecret is the crypto secret (auto-generated on first use).
	KeyAdminAuditCryptoSecret = "admin_audit_crypto_secret"
)

// DateTimeLayout mirrors v11 date('Y-m-d H:i:s'), the fixed-width layout used
// for admin_audit.created_at so string comparison equals chronological order.
const DateTimeLayout = "2006-01-02 15:04:05"

// Machine code carried by this package's not-found error (v11 ErrorCode::NotFound).
const CodeNotFound = "not_found"

// ErrNotFound reports a missing admin_audit row (Service.Show on unknown id).
var ErrNotFound = errors.New("audit: not_found")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	if errors.Is(err, ErrNotFound) {
		return CodeNotFound
	}
	return ""
}

// Row is one admin_audit table row as persisted. RequestSummary holds the raw
// JSON text of the request_summary column: either the masked summary object or,
// when encryption is on, a JSON string "MACENC1:…". Success is the raw
// TINYINT (0/1) so the GORM/driver round-trip is unambiguous; the public Entry
// view exposes it as a bool.
type Row struct {
	ID             uint64  `gorm:"column:id"`
	AdminID        uint64  `gorm:"column:admin_id"`
	AdminUsername  string  `gorm:"column:admin_username"`
	Action         string  `gorm:"column:action"`
	TargetMID      *int64  `gorm:"column:target_mid"`
	TargetRID      *int64  `gorm:"column:target_rid"`
	TargetResource *string `gorm:"column:target_resource"`
	TargetID       *int64  `gorm:"column:target_id"`
	RequestSummary string  `gorm:"column:request_summary"`
	Success        int8    `gorm:"column:success"`
	ErrorCode      *string `gorm:"column:error_code"`
	IPTruncated    string  `gorm:"column:ip_truncated"`
	UACategory     string  `gorm:"column:ua_category"`
	CreatedAt      string  `gorm:"column:created_at"`
}

// Entry is the public, read-time view of one audit row: the request_summary is
// decoded (and decrypted when needed) and Success is a bool (v11
// AdminAuditService::formatRow).
type Entry struct {
	ID                      uint64
	AdminID                 uint64
	AdminUsername           string
	Action                  string
	TargetMID               *int64
	TargetRID               *int64
	TargetResource          *string
	TargetID                *int64
	RequestSummary          any
	RequestSummaryEncrypted bool
	Success                 bool
	ErrorCode               *string
	IPTruncated             string
	UACategory              string
	CreatedAt               string
}

// ListFilter carries the read-side filters (v11 AdminAuditService::adminList).
// A nil pointer means "no filter"; a non-nil empty string means "filter to
// empty" only for the fields where v11 treats "" as absent (action,
// target_resource, keyword, from, to). The v11 `method` and `uri` filters are
// not represented: the Go admin_audit schema (adminbootstrap DDL, matching v11
// migration 20260921000101) does not carry the later issue-#732
// method/uri/http_code columns.
type ListFilter struct {
	AdminID        *uint64
	Action         *string
	Success        *bool
	TargetResource *string
	Keyword        *string
	From           *string
	To             *string
}

// ListResult is the list page (v11 {items, total}).
type ListResult struct {
	Items []Entry `json:"items"`
	Total int64   `json:"total"`
}

// shouldLog reports whether method is one of LogMethods (v11
// AdminAuditRecorder::shouldLog).
func shouldLog(method string) bool {
	m := strings.ToUpper(method)
	for _, lm := range LogMethods {
		if m == lm {
			return true
		}
	}
	return false
}

// asBool coerces a config value to bool, mirroring PHP's (bool) cast over the
// shapes the JSON-backed config store can produce (bool, 0/1 numbers, "1"/"on").
func asBool(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "1", "true", "on", "yes":
			return true
		default:
			return false
		}
	case float64:
		return t != 0
	case int:
		return t != 0
	case int32:
		return t != 0
	case int64:
		return t != 0
	case json.Number:
		f, err := t.Float64()
		return err == nil && f != 0
	default:
		return false
	}
}

// asString returns the value as a string, or "" when it is not a string.
func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// nonEmptyInt reports whether v is a non-empty integer (v11 resolveTarget's
// mid/rid check: an empty string is not a valid mid/rid and falls back to the
// controller + route-id addressing; a present number, including 0, is valid).
func nonEmptyInt(v any) (int64, bool) {
	switch t := v.(type) {
	case string:
		if t == "" {
			return 0, false
		}
		n, err := strconv.ParseInt(t, 10, 64)
		if err != nil {
			return 0, false
		}
		return n, true
	case int:
		return int64(t), true
	case int32:
		return int64(t), true
	case int64:
		return t, true
	case uint:
		return int64(t), true
	case uint64:
		return int64(t), true
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) || t != math.Trunc(t) {
			return 0, false
		}
		return int64(t), true
	case json.Number:
		n, err := t.Int64()
		if err != nil {
			return 0, false
		}
		return n, true
	default:
		return 0, false
	}
}

// boolToInt8 maps a bool to the raw TINYINT success value.
func boolToInt8(b bool) int8 {
	if b {
		return 1
	}
	return 0
}
