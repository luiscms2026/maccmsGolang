// Package playlist implements the D14 member AI playlist-generation slice
// (v11 app/common/service/ai/MemberPlaylistService.php, the worker-side half
// driven by app/common/job/Ai/MemberPlaylistJob.php): the stage machine that
// turns a theme (or an uploaded image) into an ordered playlist of in-library
// titles, plus the two recovery paths that refund the member's quota.
//
// The centerpiece is Generate — the four-stage machine
//
//		understand → recall → rank → write
//
//	  - understand turns the theme (or image description) into structured search
//	    conditions (query / keywords / genre / year / area / language) with one
//	    model call; a kanju "midnight smart theme" whose text already carries the
//	    search intent skips that call.
//	  - recall asks the catalog to fetch candidates (with a one-shot looser retry
//	    when a strict structured filter returns nothing), and fails with
//	    no_match when even the looser recall is empty.
//	  - rank is a progress-only step (recall already returns ranked cards).
//	  - write asks the model to pick, order and justify up to count titles, then
//	    intersects the returned ids with the recalled candidate set (in-library
//	    only), de-duplicates and truncates; an empty intersection fails with
//	    generation_failed.
//
// Before every stage the machine re-checks that the task is still active
// (ai_task.status = processing AND ai_playlist.canceled_at IS NULL); a task
// canceled in the middle returns nil without calling the model again. Cancel
// performs the guarded transition (queued/processing → failed with
// error=canceled), stamps canceled_at and refunds the creation-time quota
// charge. ReclaimStaleQueued recovers queued tasks left behind by a crashed
// worker (ai_task.updated_at older than LeaseSeconds): each is conditionally
// failed with error=stale_queued and refunded, so a stuck queued row can no
// longer pin playlist_concurrency for a member.
//
// The slice is pure logic plus injected collaborators, mirroring the sibling
// ai/task and ai/memberimage slices: the ai_playlist table and the ai_task
// status transitions it performs live behind Repository; the model calls behind
// Completer; the catalog recall behind Recaller; the quota refund behind Quota;
// the recent-play exclusion read and the uploaded-image read behind
// ExcludeSource and AnnexReader. A GORM adapter and the HTTP/queue wiring are
// left to the integrator; MemoryStore backs tests and local dev. No
// MySQL/Valkey/network/model call is touched here.
//
// Out of scope (separate slices): the request-side Create (image upload,
// ai_playlist_enabled switch, playlist_concurrency limit, quota charge, ai_task
// enqueue, scope_midnight resolution), the queue consumer that claims/retries
// and writes the terminal result, and the HTTP endpoints
// (POST /api/ai/playlists, GET/POST .../generations/{id}[/cancel]).
package playlist

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Stage is the ai_playlist.stage enum: understand → recall → rank → write
// (v11 MemberPlaylistService::STAGES).
type Stage string

const (
	// StageUnderstand is "understand": theme/image → structured search conditions.
	StageUnderstand Stage = "understand"
	// StageRecall is "recall": search conditions → candidate cards.
	StageRecall Stage = "recall"
	// StageRank is "rank": progress-only step (recall already returns ranked cards).
	StageRank Stage = "rank"
	// StageWrite is "write": candidates → curated playlist (title + reasons).
	StageWrite Stage = "write"
)

// Stages is the ordered stage sequence driven by Generate.
var Stages = [...]Stage{StageUnderstand, StageRecall, StageRank, StageWrite}

// Valid reports whether s is one of the four defined stages.
func (s Stage) Valid() bool {
	switch s {
	case StageUnderstand, StageRecall, StageRank, StageWrite:
		return true
	default:
		return false
	}
}

// Playlist generation modes (ai_playlist.mode).
const (
	// ModeText is "text": the theme is a free-text string.
	ModeText = "text"
	// ModeImage is "image": the theme is an uploaded image (annex_id).
	ModeImage = "image"
)

// Status is the outward-facing task state of one playlist generation, mirroring
// v11 MemberPlaylistService::view()'s status mapping (canceled wins over the
// raw ai_task status; queued/processing/done map to queued/running/succeeded,
// anything else is failed).
type Status string

const (
	// StatusQueued is "queued": the ai_task row is status 0, waiting for the
	// queue worker.
	StatusQueued Status = "queued"
	// StatusRunning is "running": ai_task status 1 (worker claimed it).
	StatusRunning Status = "running"
	// StatusSucceeded is "succeeded": ai_task status 2 (playlist produced).
	StatusSucceeded Status = "succeeded"
	// StatusCanceled is "canceled": ai_playlist.canceled_at is set, regardless
	// of the raw ai_task status.
	StatusCanceled Status = "canceled"
	// StatusFailed is "failed": ai_task status 3 (terminal failure).
	StatusFailed Status = "failed"
)

// raw ai_task.status values (v11 AiJobService::STATUS_*). They are kept
// unexported; the public view only exposes the Status strings above.
const (
	rawTaskQueued     int8 = 0
	rawTaskProcessing int8 = 1
	rawTaskDone       int8 = 2
	rawTaskFailed     int8 = 3
)

// Slice constants mirroring v11 MemberPlaylistService.
const (
	// ThemeMax is the theme's rune cap (v11 THEME_MAX).
	ThemeMax = 200
	// DefaultCount is the item count when the request omits count (v11
	// DEFAULT_COUNT, clamped by playlist_max_items at create time).
	DefaultCount = 12
	// TypeIDsMax is the max type_ids a create may carry (v11 TYPE_IDS_MAX).
	TypeIDsMax = 50
	// PlayExcludeMax is the max recent-play vod ids the recall excludes (v11
	// PLAY_EXCLUDE_MAX).
	PlayExcludeMax = 50
	// LeaseSeconds is the stale-queued reclaim threshold and the processing
	// resume lease (v11 LEASE_SECONDS).
	LeaseSeconds = 600
	// MidnightSmartThemeMark is the kanju midnight smart-theme prefix (v11
	// MIDNIGHT_SMART_THEME_MARK).
	MidnightSmartThemeMark = "【午夜剧场·智能推荐】"
	// TitleMax is the written playlist title's rune cap (v11 TITLE_MAX).
	TitleMax = 60
	// ReasonMax is the written per-item reason's rune cap (v11 REASON_MAX).
	ReasonMax = 120
	// MaxOutputTokens is the completion output cap (v11 MAX_OUTPUT_TOKENS).
	MaxOutputTokens = 900
	// WriteCandidateMax is the candidate cap handed to the write model (v11
	// WRITE_CANDIDATE_MAX).
	WriteCandidateMax = 24
)

// DateTimeLayout is the v11 `date('Y-m-d H:i:s')` layout for the
// ai_playlist.created_at / canceled_at and ai_task.updated_at columns.
const DateTimeLayout = "2006-01-02 15:04:05"

// siteLocation is the site-timezone (Asia/Shanghai, UTC+8 fixed — China has no
// DST) used to write timestamps and to re-render created_at as RFC 3339,
// mirroring v11 date()/strtotime() under PHP's Asia/Shanghai default timezone.
var siteLocation = time.FixedZone("Asia/Shanghai", 8*3600)

// Row is the ai_playlist ⋈ ai_task join row read by the slice. The first fields
// are the ai_playlist columns (20261016118001); the three Task* fields are the
// joined ai_task status/error/result that drive the public view and the
// cancel/reclaim transitions.
type Row struct {
	TaskID     int64
	UserID     int64
	LedgerID   int64
	Mode       string
	Theme      string
	AnnexID    int64
	TypeIDs    string // JSON array of ints
	ItemCount  int
	Stage      *string
	CanceledAt *string
	CreatedAt  string

	// Joined from ai_task.
	TaskStatus    int8
	TaskError     string
	TaskResult    string
	TaskUpdatedAt string
}

// View is the public view of one playlist generation (v11 view()):
// {id,status,stage,mode,theme,count,type_ids,error,result,created_at}.
type View struct {
	ID        int64
	Status    Status
	Stage     *string
	Mode      string
	Theme     string
	Count     int
	TypeIDs   []int64
	Error     *string
	Result    *ViewResult
	CreatedAt string
}

// ViewResult is the parsed ai_task.result payload exposed on a succeeded task
// (v11 {title, items}).
type ViewResult struct {
	Title string `json:"title"`
	Items []Item `json:"items"`
}

// Item is one curated playlist entry (v11 written item / view result item):
// the recalled card fields plus the model-written reason.
type Item struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Actor  string `json:"actor"`
	Reason string `json:"reason"`
}

// Result is the Generate output (v11 generate()'s return: written + candidate_count).
type Result struct {
	Title          string `json:"title"`
	Items          []Item `json:"items"`
	CandidateCount int    `json:"candidate_count"`
}

// plan is the structured search condition produced by the understand stage
// (v11 understand() / planFromMidnightSmartTheme() return shape).
type plan struct {
	Query    string
	Keywords []string
	Genre    string
	Year     int
	Area     string
	Language string
}

// Card is one recalled catalog card (v11 AiChatService::recall card).
type Card struct {
	ID    int64
	Name  string
	Actor string
}

// RecallResult is the recall output: the ranked candidate cards plus the
// catalog's raw candidate count (v11 recall()['cards'] / ['candidate_count']).
type RecallResult struct {
	Cards          []Card
	CandidateCount int
}

// RecallFilter is the catalog filter handed to Recaller (v11 AiCatalogFilter).
// Empty Year (0) / Area / Language / Genre mean "unconstrained" and are omitted
// on the looser retry.
type RecallFilter struct {
	ExcludeIDs []int64
	TypeIDs    []int64
	Year       int
	Area       string
	Language   string
	Genre      string
}

// RecallRequest is one Recaller call (v11 AiChatService::recall(query,
// keywords, mid=1, limit, filter, rerank=true)).
type RecallRequest struct {
	Query    string
	Keywords []string
	Limit    int
	Filter   RecallFilter
}

// CompleteRequest is one Completer call (v11 MemberPlaylistService::complete).
// Model is empty for the default model (understand/write) and the vision model
// for describeImage; Images carries the base64 data URL for image mode.
type CompleteRequest struct {
	Model  string
	System string
	Prompt string
	Images []string
	JSON   bool
}

// ImageFile is the uploaded image read back for image-mode describe.
type ImageFile struct {
	Bytes []byte
	Mime  string
}

// Completer performs one model completion (understand / write / describeImage).
// It returns the raw completion text; the service trims it (v11 complete()).
type Completer interface {
	Complete(ctx context.Context, req CompleteRequest) (string, error)
}

// Recaller performs the catalog recall (v11 AiChatService::recall with
// rerank=true). The exclusion list and type filter are already resolved into
// RecallFilter by the service.
type Recaller interface {
	Recall(ctx context.Context, req RecallRequest) (RecallResult, error)
}

// ExcludeSource reads the member's recent-play vod ids restricted to typeIDs,
// for the recall exclusion list (v11 recentPlayExcludeIds). The real adapter
// de-duplicates and caps at PlayExcludeMax; the service skips the call entirely
// when userID <= 0 or typeIDs is empty (v11 returns [] in that case).
type ExcludeSource interface {
	RecentPlayIDs(ctx context.Context, userID int64, typeIDs []int64) ([]int64, error)
}

// AnnexReader reads the uploaded image bytes for image-mode describe (v11
// describeImage's annex + Filesystem read). A missing annex returns an error
// carrying ReasonImageMissing.
type AnnexReader interface {
	ReadImage(ctx context.Context, annexID int64) (ImageFile, error)
}

// Quota is the member-quota boundary (v11 AiMemberQuotaService). The playlist
// slice refunds on cancel, stale-queued reclaim and terminal failure; the quota
// logic (conditional usage update, ledger conditional refund) belongs to the
// separate memberquota slice.
type Quota interface {
	// Refund refunds one ledger row by id and returns whether a refund actually
	// happened: false when ledgerID <= 0 (quota disabled), the row is missing,
	// or it was already refunded — the conditional update refunds at most once.
	Refund(ctx context.Context, ledgerID int64) (bool, error)
}

// StaleRow is one stale queued task identified for reclaim (v11
// reclaimStaleQueued's select: task id + ledger id).
type StaleRow struct {
	TaskID   int64
	LedgerID int64
}

// Repository is the persistence boundary for the ai_playlist table plus the
// ai_task status transitions this slice performs (cancel, stale reclaim) and
// the join reads it needs (Generate loads the row + task status; Show/Cancel
// check ownership). The integrator implements it against ai_playlist ⋈
// ai_task; tests use MemoryStore.
type Repository interface {
	// FindByTaskID returns the join row for taskID, or (nil, nil) when absent.
	FindByTaskID(ctx context.Context, taskID int64) (*Row, error)

	// FindOwned returns the join row for (userID, taskID), or (nil, nil) when
	// the task does not exist or belongs to another member.
	FindOwned(ctx context.Context, userID, taskID int64) (*Row, error)

	// IsActive reports whether the task is still processing and not canceled
	// (ai_task.status = processing AND ai_playlist.canceled_at IS NULL). This
	// is the guard enterStage checks before each stage.
	IsActive(ctx context.Context, taskID int64) (bool, error)

	// SetStage writes ai_playlist.stage = stage for taskID.
	SetStage(ctx context.Context, taskID int64, stage Stage) error

	// CancelActive performs the cancel transition atomically:
	//
	//   UPDATE ai_task SET status=failed, error='canceled', updated_at=now
	//    WHERE id=? AND status IN (queued, processing);
	//   UPDATE ai_playlist SET canceled_at=now WHERE task_id=?
	//
	// It returns whether the task was actually canceled (the conditional update
	// matched); a task already terminal is left untouched.
	CancelActive(ctx context.Context, taskID int64, now string) (bool, error)

	// ReclaimStale performs the stale-queued transition:
	//
	//   UPDATE ai_task SET status=failed, error='stale_queued', updated_at=now
	//    WHERE id=? AND status=queued
	//
	// It returns whether the transition matched (the task was still queued).
	ReclaimStale(ctx context.Context, taskID int64, now string) (bool, error)

	// ListStaleQueued returns the (task_id, ledger_id) pairs for the member's
	// queued tasks whose ai_task.updated_at is strictly older than threshold.
	ListStaleQueued(ctx context.Context, userID int64, threshold string) ([]StaleRow, error)

	// LedgerID returns ai_playlist.ledger_id for taskID (the refund source). A
	// missing row yields (0, nil) — v11 refund on a missing row reads null → 0.
	LedgerID(ctx context.Context, taskID int64) (int64, error)
}

// Error is a structured HTTP-facing failure. Code carries the v11 ErrorCode
// machine string so the HTTP adapter maps it 1:1.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" if err is not a playlist
// Error (possibly wrapped).
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Machine codes returned by this slice, mirroring v11 ErrorCode strings.
const (
	// CodeNotFound mirrors not_found (404): Show/Cancel on an id the caller
	// does not own (or that does not exist).
	CodeNotFound = "not_found"
	// CodeNotCancelable mirrors ai_playlist_not_cancelable (409): Cancel hit a
	// task that is already terminal.
	CodeNotCancelable = "ai_playlist_not_cancelable"
)

// Sentinel HTTP failures, each carrying the v11 ErrorCode machine string.
var (
	// ErrNotFound mirrors not_found (404).
	ErrNotFound = &Error{Code: CodeNotFound}
	// ErrNotCancelable mirrors ai_playlist_not_cancelable (409).
	ErrNotCancelable = &Error{Code: CodeNotCancelable}
)

// GenerationError is a deterministic generation failure (v11
// MemberPlaylistException). Reason is the machine reason the queue consumer
// prefixes with "member_playlist_failed: " when it writes the terminal
// ai_task.error; retrying will not improve it.
type GenerationError struct {
	Reason string
}

func (e *GenerationError) Error() string { return e.Reason }

// GenerationReason returns the machine reason of err, or "" if err is not a
// GenerationError (possibly wrapped). It is the hook the queue consumer uses to
// write `member_playlist_failed: <reason>`.
func GenerationReason(err error) string {
	var e *GenerationError
	if errors.As(err, &e) {
		return e.Reason
	}
	return ""
}

// Deterministic generation-failure reasons (v11 MemberPlaylistException::reason).
const (
	// ReasonNoMatch is "no_match": recall returned no cards even after the
	// looser retry.
	ReasonNoMatch = "no_match"
	// ReasonGenerationFailed is "generation_failed": the write model produced
	// no in-library items.
	ReasonGenerationFailed = "generation_failed"
	// ReasonMissingRow is "missing_row": Generate was called for a task_id with
	// no ai_playlist row.
	ReasonMissingRow = "missing_row"
	// ReasonImageMissing is "image_missing": image mode but the annex row/bytes
	// are gone.
	ReasonImageMissing = "image_missing"
	// ReasonImageDescriptionEmpty is "image_description_empty": the vision model
	// returned an empty description.
	ReasonImageDescriptionEmpty = "image_description_empty"
)

// Sentinel deterministic generation failures.
var (
	ErrNoMatch               = &GenerationError{Reason: ReasonNoMatch}
	ErrGenerationFailed      = &GenerationError{Reason: ReasonGenerationFailed}
	ErrMissingRow            = &GenerationError{Reason: ReasonMissingRow}
	ErrImageMissing          = &GenerationError{Reason: ReasonImageMissing}
	ErrImageDescriptionEmpty = &GenerationError{Reason: ReasonImageDescriptionEmpty}
)

// The ai_task.error values the slice writes on cancel / stale reclaim (v11
// 'canceled' / 'stale_queued').
const (
	// ErrorCanceled is the ai_task.error stamped by Cancel.
	ErrorCanceled = "canceled"
	// ErrorStaleQueued is the ai_task.error stamped by ReclaimStaleQueued.
	ErrorStaleQueued = "stale_queued"
	// FailurePrefix is the queue consumer's prefix for deterministic failures
	// (v11 MemberPlaylistJob::fail → 'member_playlist_failed: ' . reason).
	FailurePrefix = "member_playlist_failed: "
)

// controlRe matches the ASCII controls/DEL that clean() collapses to a space
// (v11 `preg_replace('/[\x00-\x1F\x7F]+/u', ' ', …)`).
var controlRe = regexp.MustCompile(`[\x00-\x1F\x7F]+`)

// midnightSearchRe matches the kanju midnight smart-theme "用户近期搜索…" tail
// (v11 planFromMidnightSmartTheme's preg_match).
var midnightSearchRe = regexp.MustCompile(`用户近期搜索[：:]\s*(.+?)(?:。|\n|$)`)

// keywordSplitRe splits the smart-theme keywords (v11 preg_split /[；;、,，]+/).
var keywordSplitRe = regexp.MustCompile(`[；;、,，]+`)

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

// imageNote renders the image-description suffix appended to the understand
// input (v11 `$description !== ” ? "\nImage: " . $description : ”`).
func imageNote(description string) string {
	if description == "" {
		return ""
	}
	return "\nImage: " + description
}

// isMidnightSmartTheme reports whether theme carries the kanju midnight
// smart-theme mark (v11 isMidnightSmartTheme).
func isMidnightSmartTheme(theme string) bool {
	return strings.Contains(theme, MidnightSmartThemeMark)
}

// planFromMidnightSmartTheme extracts the search intent from a kanju midnight
// smart theme without a model call (v11 planFromMidnightSmartTheme).
func planFromMidnightSmartTheme(theme string) plan {
	var keywords []string
	if m := midnightSearchRe.FindStringSubmatch(theme); m != nil {
		for _, kw := range keywordSplitRe.Split(m[1], -1) {
			kw = strings.TrimSpace(kw)
			if kw == "" || len(keywords) >= 8 {
				continue
			}
			keywords = append(keywords, truncateRunes(kw, 30))
		}
	}
	query := "午夜 推荐"
	if len(keywords) > 0 {
		take := keywords
		if len(take) > 4 {
			take = take[:4]
		}
		query = strings.Join(take, " ")
	}
	return plan{Query: truncateRunes(query, 100), Keywords: keywords}
}

// parsePlan parses the understand completion's JSON into a plan, falling back
// to the raw input as the query when the JSON is missing/unusable (v11
// understand()'s `$json = is_array($json) ? $json : []` + query fallback).
func parsePlan(text, fallbackInput string) plan {
	var raw map[string]any
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		raw = map[string]any{}
	}

	query := truncateRunes(strings.TrimSpace(fallbackInput), 100)
	if q, ok := raw["query"].(string); ok && strings.TrimSpace(q) != "" {
		query = truncateRunes(strings.TrimSpace(q), 100)
	}

	return plan{
		Query:    query,
		Keywords: parseKeywords(raw["keywords"]),
		Genre:    shortAny(raw["genre"]),
		Year:     yearFromAny(raw["year"]),
		Area:     shortAny(raw["area"]),
		Language: shortAny(raw["language"]),
	}
}

// parseKeywords parses the understand completion's keywords list: strings only,
// trimmed, truncated to 30 runes, at most 8 (v11 understand()).
func parseKeywords(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, 8)
	for _, kw := range arr {
		s, ok := kw.(string)
		if !ok {
			continue
		}
		s = strings.TrimSpace(s)
		if s == "" || len(out) >= 8 {
			continue
		}
		out = append(out, truncateRunes(s, 30))
	}
	return out
}

// shortAny mirrors v11 short(): a string trimmed and truncated to 30 runes,
// anything else "".
func shortAny(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return truncateRunes(strings.TrimSpace(s), 30)
}

// yearFromAny mirrors v11 understand()'s year handling: numeric (or
// numeric-string) values are cast to int and clamped to 1900–2100; anything
// else (or out of range) is 0.
func yearFromAny(v any) int {
	var y int
	switch n := v.(type) {
	case float64:
		y = int(n)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		if err != nil {
			return 0
		}
		y = int(f)
	default:
		return 0
	}
	if y >= 1900 && y <= 2100 {
		return y
	}
	return 0
}

// cleanAny mirrors v11 clean(): collapse ASCII controls/DEL to a space, trim
// and truncate to max runes; anything non-string is "".
func cleanAny(v any, max int) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	s = controlRe.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	return truncateRunes(s, max)
}

// idFromAny mirrors the write stage's id acceptance (v11: is_int or a
// digit-only string; anything else — including non-integer floats and
// out-of-library ids — yields 0).
func idFromAny(v any) int64 {
	switch n := v.(type) {
	case float64:
		if n != math.Trunc(n) || n < 0 || n > 1<<53 {
			return 0
		}
		return int64(n)
	case string:
		if n == "" || !isDigits(n) {
			return 0
		}
		i, err := strconv.ParseInt(n, 10, 64)
		if err != nil {
			return 0
		}
		return i
	default:
		return 0
	}
}

// isDigits reports whether s is non-empty and all ASCII digits (v11 ctype_digit).
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// parseTypeIDs decodes the ai_playlist.type_ids JSON array into a list of
// positive ints (v11 `array_map('intval', …)` filtered > 0).
func parseTypeIDs(s string) []int64 {
	var raw []any
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return nil
	}
	out := make([]int64, 0, len(raw))
	for _, v := range raw {
		id := idFromAny(v)
		if id > 0 {
			out = append(out, id)
		}
	}
	return out
}

// mapStatus converts a raw ai_task.status to the public Status string (v11
// view()'s match: queued/processing/done → named, default → failed). The
// canceled override is applied by viewFromRow when canceled_at is set.
func mapStatus(raw int8) Status {
	switch raw {
	case rawTaskQueued:
		return StatusQueued
	case rawTaskProcessing:
		return StatusRunning
	case rawTaskDone:
		return StatusSucceeded
	default:
		return StatusFailed
	}
}

// formatCreatedAt re-renders a raw `Y-m-d H:i:s` created_at as RFC 3339 in the
// site timezone (v11 date(DATE_ATOM, strtotime(...))). An unparsable value is
// returned verbatim (defensive).
func formatCreatedAt(raw string) string {
	t, err := time.ParseInLocation(DateTimeLayout, raw, siteLocation)
	if err != nil {
		return raw
	}
	return t.Format(time.RFC3339)
}
