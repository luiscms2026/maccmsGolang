// Package suggestion implements the D14 AI-suggestion lifecycle slice of
// AiSuggestionService (v11 app/common/service/AiSuggestionService.php): the
// enqueue (pending registration + application-layer de-duplication), list,
// accept, reject, revoke and batch-accept operations, together with the
// sha256 confirm_token used by batch-accept's two-phase confirmation and the
// post-commit cache/index invalidation hook.
//
// The core invariants, mirroring v11:
//
//   - status is a strict one-way machine: pending(0) → accepted(1) → reverted(3)
//     or pending(0) → rejected(2). reverted is terminal — a reverted row can be
//     neither re-accepted nor re-revoked.
//   - accept() runs inside a transaction that locks the suggestion row
//     SELECT ... FOR UPDATE, then writes the suggested value into the content
//     table (summary truncated to 255, tag truncated to 100) and flips the
//     status with a conditional UPDATE (WHERE id=? AND status=pending), never a
//     bare read-then-write.
//   - revoke() is only allowed within config.ai_content.revoke_window_minutes
//     (default 60) of processed_at, and only while the current content value is
//     still equal to the value accept wrote — content columns compare byte-wise
//     after trim (valuesEqual), while a tag defers to the store's own comparison
//     (Tx.ValueMatches) so the database collation, per-name normalization and
//     truncation accept applies are not mistaken for a manual edit — an expired
//     window is 422 ai_suggestion_revoke_window_closed and a changed value is
//     409 ai_suggestion_value_stale.
//   - batchAccept() re-computes each row's sha256 confirm_token
//     (id|status|original_value|suggested_value) and rejects the whole batch
//     with 409 ai_suggestion_batch_confirm_stale if any single token differs,
//     before accepting rows one by one (a per-row failure only lands in failed,
//     it does not abort the batch).
//   - after a successful accept/revoke/batch-accept commits, invalidateAfterApply
//     fires the injected Invalidator (Meili sync + page-cache invalidation)
//     outside the transaction.
//
// The slice is pure logic plus a Repository persistence boundary. Repository
// owns each atomic database transaction (including the FOR UPDATE row lock and
// the conditional status update); a GORM adapter is left to the integrator, and
// MemoryStore backs tests and local dev. No MySQL/Valkey/network/model call is
// touched here.
package suggestion

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
)

// Status is the ai_suggestion.status tinyint, mirroring v11
// AiSuggestionService::STATUS_*. The four states form the one-way machine
// documented in the package comment.
type Status int8

const (
	// StatusPending is 0: registered, waiting for AI output / manual review.
	StatusPending Status = 0
	// StatusAccepted is 1: the suggested value has been applied to content.
	StatusAccepted Status = 1
	// StatusRejected is 2: the suggestion was dismissed, content untouched.
	StatusRejected Status = 2
	// StatusReverted is 3: an accepted suggestion was rolled back. Terminal.
	StatusReverted Status = 3
)

// Label returns the v11 outward-facing string enum for the status
// (AiSuggestionService::STATUS_LABELS). An invalid status falls back to
// "pending", matching the PHP `?? 'pending'` guard.
func (s Status) Label() string {
	switch s {
	case StatusAccepted:
		return "accepted"
	case StatusRejected:
		return "rejected"
	case StatusReverted:
		return "reverted"
	default:
		return "pending"
	}
}

// Valid reports whether s is one of the four defined states.
func (s Status) Valid() bool { return s >= StatusPending && s <= StatusReverted }

// parseStatusLabel maps the outward string enum back to a Status (the inverse
// of Label). ok is false for an unknown label, which callers treat as "no rows
// match" (v11 STATUS_BY_LABEL[$label] ?? -1).
func parseStatusLabel(label string) (Status, bool) {
	switch label {
	case "pending":
		return StatusPending, true
	case "accepted":
		return StatusAccepted, true
	case "rejected":
		return StatusRejected, true
	case "reverted":
		return StatusReverted, true
	default:
		return 0, false
	}
}

// ai_suggestion.type enum values (AiSuggestionType). Tag does not map to a
// single content column — it is applied via tag sync — while the rest map to a
// content-table column (contentColumn).
const (
	TypeTag            = "tag"
	TypeSummary        = "summary"
	TypeSeoTitle       = "seo_title"
	TypeSeoDescription = "seo_description"
	TypeTitle          = "title"
	TypeBody           = "body"
	TypeTypeID         = "type_id"
)

var knownTypes = []string{
	TypeTag, TypeSummary, TypeSeoTitle, TypeSeoDescription, TypeTitle, TypeBody, TypeTypeID,
}

// IsKnownType reports whether typ is a registered ai_suggestion type.
func IsKnownType(typ string) bool {
	for _, k := range knownTypes {
		if k == typ {
			return true
		}
	}
	return false
}

// IsTag reports whether typ is the tag type (applied via content_tag sync, no
// single content column).
func IsTag(typ string) bool { return typ == TypeTag }

// contentColumn returns the content-table column a type writes on accept and
// whether the type maps to a single column. tag has no single column (false).
func contentColumn(typ string) (string, bool) {
	switch typ {
	case TypeSummary:
		return "blurb", true
	case TypeSeoTitle:
		return "seo_title", true
	case TypeSeoDescription:
		return "seo_des", true
	case TypeTitle:
		return "name", true
	case TypeBody:
		return "content", true
	case TypeTypeID:
		return "type_id", true
	default:
		return "", false
	}
}

// fieldFor returns the content-model field key for a type. Tag maps to its own
// synthetic "tag" field (backed by content_tag in the real schema); every other
// type maps to its content column (type_id included).
func fieldFor(typ string) string {
	if col, ok := contentColumn(typ); ok {
		return col
	}
	return TypeTag
}

// The ai_suggestion slice only operates on the three content tables that have
// suggestion targets (v11 AiSuggestionService::TABLE_BY_MID): 1=vod, 2=art,
// 12=manga. The full MeiliMid set (topic/actor/role/website) is not suggestion
// material.
const (
	midVod   = 1
	midArt   = 2
	midManga = 12
)

// IsKnownMid reports whether mid is a suggestion-capable content module id.
func IsKnownMid(mid int64) bool { return mid == midVod || mid == midArt || mid == midManga }

// tableFor returns the content table name for a known mid, or "" when unknown.
func tableFor(mid int64) string {
	switch mid {
	case midVod:
		return "vod"
	case midArt:
		return "art"
	case midManga:
		return "manga"
	default:
		return ""
	}
}

// adopt truncation caps, mirroring v11 AnnotationAdopter::BLURB_MAX/TAG_MAX:
// a summary is truncated to 255 characters and a tag string to 100 characters
// before being written (mb_substr counts characters; []rune counts UTF-8
// runes, the Go equivalent). Only summary and tag are truncated/trimmed; every
// other type is written verbatim.
const (
	// SummaryMax is the 255-character blurb cap (blurb is varchar(255)).
	SummaryMax = 255
	// TagMax is the 100-character tag-string cap.
	TagMax = 100
)

// DateTimeLayout is the v11 `date('Y-m-d H:i:s')` layout used for the
// ai_suggestion created_at / processed_at / reverted_at / updated_at columns.
const DateTimeLayout = "2006-01-02 15:04:05"

// Suggestion is one ai_suggestion row. Pointer fields mirror the nullable
// columns (suggested_value, generation_error, confidence, processed_by/at,
// reverted_by/at). ConfirmToken is populated by the service's format step (it
// is empty on raw store rows).
type Suggestion struct {
	ID              int64
	Mid             int64
	RID             int64
	Type            string
	Status          Status
	AITaskID        int64
	PromptVersion   string
	Model           string
	OriginalValue   string
	SuggestedValue  *string
	GenerationError *string
	Confidence      *float64
	ProcessedBy     *int64
	ProcessedAt     *string
	RevertedBy      *int64
	RevertedAt      *string
	CreatedAt       string
	UpdatedAt       string
	// ConfirmToken is the sha256 token re-computed from the row's current
	// id|status|original_value|suggested_value. It is not a stored column.
	ConfirmToken string
}

// Query is the public list filter (v11 AiSuggestionService::list parameters).
// A nil / empty Status defaults to "pending"; "all" disables the status filter.
type Query struct {
	Mid     *int64
	RID     *int64
	Type    *string
	Status  string // "pending" (default) / "accepted" / "rejected" / "reverted" / "all"
	Page    int
	PerPage int
}

// Page is one list page.
type Page struct {
	Items []Suggestion
	Total int
}

// EnqueueResult is the outcome of Enqueue (v11 enqueue() return shape).
type EnqueueResult struct {
	Enqueued []int64    // created ai_suggestion ids (or reused failed-row ids in v11)
	Skipped  []SkipItem // rids skipped with a reason
}

// SkipItem records one rid Enqueue did not register, with its v11 reason.
type SkipItem struct {
	RID    int64
	Reason string
}

// Skip reasons used by Enqueue, matching the v11 `skipped[].reason` strings.
const (
	// ReasonPendingExists is the application-layer de-duplication skip: a
	// pending row for (mid, rid, type) already exists. There is deliberately
	// no unique index on ai_suggestion (v11 契约明示可接受), so this check is
	// a plain read, not a constraint.
	ReasonPendingExists = "pending_exists"
	// ReasonContentNotFound is the skip when the content row no longer exists.
	ReasonContentNotFound = "content_not_found"
)

// BatchItem is one batch-accept entry: the suggestion id plus the confirm_token
// the caller saw when it listed the row.
type BatchItem struct {
	ID           int64
	ConfirmToken string
}

// BatchResult is the outcome of BatchAccept (v11 batchAccept() return shape).
type BatchResult struct {
	Accepted []int64
	Failed   []FailedItem
}

// FailedItem records one per-row accept failure inside an otherwise-valid batch.
type FailedItem struct {
	ID    int64
	Error string // v11 machine code, e.g. ai_suggestion_not_ready
}

// Error is a structured suggestion failure. Code is the v11 ErrorCode machine
// string so the HTTP adapter maps it 1:1 (e.g. ai_suggestion_value_stale →
// 409). Sentinel values are returned directly, so errors.Is works with the
// exported sentinels below.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" if err is not a suggestion
// Error (possibly wrapped). It is the assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Sentinel failures, each carrying the v11 ErrorCode machine string
// (app/common/enum/ErrorCode.php).
var (
	// ErrValidation mirrors validation_failed (422): unknown mid/type, empty or
	// over-batch rids, or a batch-accept expected_count/duplicate-id mismatch.
	ErrValidation = &Error{Code: "validation_failed"}
	// ErrNotFound mirrors not_found (404): the suggestion or content row does
	// not exist.
	ErrNotFound = &Error{Code: "not_found"}
	// ErrContentDisabled mirrors ai_content_disabled (403): the ai_content
	// scope is disabled; enqueue refuses to register anything.
	ErrContentDisabled = &Error{Code: "ai_content_disabled"}
	// ErrDailyQuotaExceeded mirrors ai_daily_quota_exceeded (429): the AI daily
	// call budget is exhausted; enqueue aborts the whole batch.
	ErrDailyQuotaExceeded = &Error{Code: "ai_daily_quota_exceeded"}
	// ErrNotPending mirrors ai_suggestion_not_pending (422): accept/reject hit
	// a row that is no longer pending.
	ErrNotPending = &Error{Code: "ai_suggestion_not_pending"}
	// ErrNotReady mirrors ai_suggestion_not_ready (422): accept hit a pending
	// row whose suggested_value is not yet backfilled (or whose generation
	// failed).
	ErrNotReady = &Error{Code: "ai_suggestion_not_ready"}
	// ErrNotAccepted mirrors ai_suggestion_not_accepted (422): revoke hit a row
	// that is not accepted.
	ErrNotAccepted = &Error{Code: "ai_suggestion_not_accepted"}
	// ErrRevokeWindowClosed mirrors ai_suggestion_revoke_window_closed (422):
	// the revoke window has elapsed (or processed_at is unparsable).
	ErrRevokeWindowClosed = &Error{Code: "ai_suggestion_revoke_window_closed"}
	// ErrValueStale mirrors ai_suggestion_value_stale (409): the content value
	// was changed after accept, so revoke must not clobber it.
	ErrValueStale = &Error{Code: "ai_suggestion_value_stale"}
	// ErrBatchConfirmStale mirrors ai_suggestion_batch_confirm_stale (409):
	// at least one confirm_token in a batch-accept did not match the row's
	// current state; the whole batch is rejected untouched.
	ErrBatchConfirmStale = &Error{Code: "ai_suggestion_batch_confirm_stale"}
)

// ConfirmToken returns the row's state hash (v11 AiSuggestionService::confirmToken):
// sha256 of `id|status|original_value|suggested_value` where status is the raw
// int and a null suggested_value hashes as "". It is a state-staleness token,
// not a security credential (no key/salt); any administrator who listed the row
// can see it. It is constant in the sense that only the four encoded fields
// contribute to the digest.
func ConfirmToken(row Suggestion) string {
	suggested := ""
	if row.SuggestedValue != nil {
		suggested = *row.SuggestedValue
	}
	payload := strconv.FormatInt(row.ID, 10) + "|" +
		strconv.Itoa(int(row.Status)) + "|" +
		row.OriginalValue + "|" +
		suggested
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

// confirmTokenEqual compares two sha256 hex tokens in constant time (v11
// hash_equals). Lengths must match for subtle to be safe; both are 64-hex
// digests here.
func confirmTokenEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// valuesEqual mirrors v11 AiSuggestionService::valuesEqual: trim() then strict
// (byte-wise) equality, with null treated as empty. It is deliberately NOT a
// SQL `WHERE value = ?` — the content tables use utf8mb4_0900_ai_ci, whose
// case/accent-insensitive collation would judge "Foo" == "foo", whereas this
// comparison must catch any real edit (including a case-only change).
func valuesEqual(a, b string) bool {
	return strings.TrimSpace(a) == strings.TrimSpace(b)
}

// adoptValue applies the v11 accept-side normalization: summary and tag are
// trimmed and truncated (to SummaryMax / TagMax characters), every other type
// passes through verbatim.
func adoptValue(typ, value string) string {
	switch typ {
	case TypeSummary:
		return truncateRunes(strings.TrimSpace(value), SummaryMax)
	case TypeTag:
		return truncateRunes(strings.TrimSpace(value), TagMax)
	default:
		return value
	}
}

// truncateRunes truncates s to at most n UTF-8 runes (mb_substr(s, 0, n)).
func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// dedupeIDs returns the unique ids in first-occurrence order, mirroring v11
// array_unique(array_map('intval', $rids)).
func dedupeIDs(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
