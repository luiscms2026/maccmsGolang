package taskboard

import (
	"context"
	"encoding/json"
)

// Scope is the ai_task.scope the board operates on (v11
// AiTaskBoardService::SCOPE). Only tasks read via the ai_content credentials
// (and the historical rows migrated in from v10's PluginAicontentStep) are
// shown here.
const Scope = "ai_content"

// PerPage is the fixed board page size (v11 AiTaskBoardService::PER_PAGE).
const PerPage = 20

// ai_task.status column values (v11 AiJobService::STATUS_*).
const (
	// StatusQueued is 0.
	StatusQueued = 0
	// StatusProcessing is 1.
	StatusProcessing = 1
	// StatusDone is 2.
	StatusDone = 2
	// StatusFailed is 3.
	StatusFailed = 3
)

// ai_suggestion.status value cleaned up by delete: pending(0) suggestions whose
// ai_task is gone are orphans. accepted/rejected/reverted are kept (v11
// AiTaskBoardService::delete).
const suggestionStatusPending = 0

// outwardStatus maps the four-state column to the v10 three-state view the
// board exposes: done/failed are their own states, everything else (queued +
// processing) collapses to "pending".
func outwardStatus(status int) string {
	switch status {
	case StatusDone:
		return "done"
	case StatusFailed:
		return "failed"
	default:
		return "pending"
	}
}

// outwardState maps the four-state column to the v11 state label (an invalid
// column value falls back to "queued", mirroring v11 `STATES[$state] ??
// 'queued'`).
func outwardState(status int) string {
	switch status {
	case StatusQueued:
		return "queued"
	case StatusProcessing:
		return "processing"
	case StatusDone:
		return "done"
	case StatusFailed:
		return "failed"
	default:
		return "queued"
	}
}

// statusFilterValues maps an outward status label to the column-value set it
// filters on (v11 STATUS_FILTERS). ok is false for an unknown label.
func statusFilterValues(label string) ([]int, bool) {
	switch label {
	case "pending":
		return []int{StatusQueued, StatusProcessing}, true
	case "done":
		return []int{StatusDone}, true
	case "failed":
		return []int{StatusFailed}, true
	default:
		return nil, false
	}
}

// TaskRow is the raw ai_task columns the board reads. Pointer fields mirror the
// nullable columns. The raw prompt / system_prompt / task_kind are deliberately
// absent: the board only needs the columns it presents (and the context/params
// used to resolve the content reference, which are never returned verbatim).
type TaskRow struct {
	ID           int64
	Status       int
	Driver       string
	Model        string
	Error        *string
	Attempts     int
	Context      *string
	Params       *string
	Output       *string
	OutputTokens *int64
	CostCents    *int64
	CreatedAt    string
	UpdatedAt    string
}

// ContentRef identifies the content a task is associated with, resolved from
// params.v10_content_* (migrated v10 rows) or context.mid/rid (v11 suggestion
// tasks).
type ContentRef struct {
	Mid  int64   `json:"mid"`
	RID  int64   `json:"rid"`
	Name *string `json:"name"`
}

// TaskItem is one outward board row: the v10 three-state status plus the v11
// four-state state, the resolved content reference and the displayed columns.
type TaskItem struct {
	ID        int64       `json:"id"`
	Status    string      `json:"status"`
	State     string      `json:"state"`
	Content   *ContentRef `json:"content"`
	Kind      *string     `json:"kind"`
	Driver    string      `json:"driver"`
	Model     string      `json:"model"`
	Error     *string     `json:"error"`
	Attempts  int         `json:"attempts"`
	CreatedAt string      `json:"created_at"`
	UpdatedAt string      `json:"updated_at"`
}

// Stats is the four counters. It is computed over every scope row regardless of
// the list status filter (v11: 统计不受状态筛选影响).
type Stats struct {
	Total   int `json:"total"`
	Done    int `json:"done"`
	Pending int `json:"pending"`
	Failed  int `json:"failed"`
}

// BoardPage is the List result: the four counters plus one filtered page.
type BoardPage struct {
	Stats Stats      `json:"stats"`
	Items []TaskItem `json:"items"`
	Total int        `json:"total"`
}

// TaskDetail is the Show result: a TaskItem plus the output columns. Output is
// the JSON-decoded output when it decodes to an array/object, the raw string
// otherwise, or nil when empty.
type TaskDetail struct {
	TaskItem
	Output       any    `json:"output"`
	OutputTokens *int64 `json:"output_tokens"`
	CostCents    *int64 `json:"cost_cents"`
}

// DeleteResult mirrors v11 delete(): {deleted, suggestions_deleted}.
type DeleteResult struct {
	Deleted            int `json:"deleted"`
	SuggestionsDeleted int `json:"suggestions_deleted"`
}

// BoardService implements the AI-content task board read/delete slice
// (v11 AiTaskBoardService).
type BoardService struct {
	repo Repository
}

// NewBoard returns a BoardService backed by repo.
func NewBoard(repo Repository) *BoardService {
	return &BoardService{repo: repo}
}

// List implements GET /admin/ai/tasks (v11 list(), :48): compute the four
// counters over all scope rows, then return one page (id DESC, PerPage) with an
// optional three-state status filter. An unknown status label is
// validation_failed. page is clamped to 1 (v11 `max(1, $page)`); the HTTP
// adapter owns the page>=1 integer validation, mirroring v11's controller
// validator.
func (s *BoardService) List(ctx context.Context, status string, page int) (BoardPage, error) {
	var statuses []int
	if status != "" {
		vals, ok := statusFilterValues(status)
		if !ok {
			return BoardPage{}, ErrValidation
		}
		statuses = vals
	}
	if page < 1 {
		page = 1
	}

	counts, err := s.repo.CountByStatus(ctx, Scope)
	if err != nil {
		return BoardPage{}, err
	}
	stats := Stats{
		Total:   sumCounts(counts),
		Done:    counts[StatusDone],
		Pending: counts[StatusQueued] + counts[StatusProcessing],
		Failed:  counts[StatusFailed],
	}

	rows, total, err := s.repo.ListTasks(ctx, Scope, statuses, page, PerPage)
	if err != nil {
		return BoardPage{}, err
	}
	items, err := s.present(ctx, rows)
	if err != nil {
		return BoardPage{}, err
	}
	return BoardPage{Stats: stats, Items: items, Total: total}, nil
}

// Show implements GET /admin/ai/tasks/{id} (v11 show(), :74): load the row, 404
// when the id is absent or not an ai_content task, and present it with the
// (JSON-decoded) output. Prompt / context / params are never returned.
func (s *BoardService) Show(ctx context.Context, id int64) (*TaskDetail, error) {
	row, found, err := s.repo.Find(ctx, Scope, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	items, err := s.present(ctx, []TaskRow{*row})
	if err != nil {
		return nil, err
	}
	return &TaskDetail{
		TaskItem:     items[0],
		Output:       decodeOutput(row.Output),
		OutputTokens: row.OutputTokens,
		CostCents:    row.CostCents,
	}, nil
}

// Delete implements DELETE /admin/ai/tasks[/{id}] (v11 delete(), :105): sanitize
// the ids (de-duplicate, drop non-positive), short-circuit an empty set, then
// transactionally delete the owned (scope, id∈ids) tasks together with their
// pending suggestions. Ids that are not ai_content tasks are skipped; the
// returned Deleted is the number actually removed (0 means nothing was owned).
func (s *BoardService) Delete(ctx context.Context, ids []int64) (DeleteResult, error) {
	ids = sanitizeIDs(ids)
	if len(ids) == 0 {
		return DeleteResult{}, nil
	}
	return s.repo.DeleteTasks(ctx, Scope, ids)
}

// present resolves the content reference for each row and formats the outward
// items, never exposing the raw context/params columns.
func (s *BoardService) present(ctx context.Context, rows []TaskRow) ([]TaskItem, error) {
	refs := make([]contentRef, len(rows))
	var needNames []ContentKey
	for i, row := range rows {
		refs[i] = refFor(row)
		r := refs[i]
		if r.mid != nil && r.name == nil && isContentTable(*r.mid) {
			needNames = append(needNames, ContentKey{Mid: *r.mid, RID: r.rid})
		}
	}

	names, err := s.repo.ContentNames(ctx, needNames)
	if err != nil {
		return nil, err
	}

	items := make([]TaskItem, len(rows))
	for i, row := range rows {
		r := refs[i]
		var content *ContentRef
		if r.mid != nil {
			name := r.name
			if name == nil {
				if n, ok := names[ContentKey{Mid: *r.mid, RID: r.rid}]; ok {
					name = &n
				}
			}
			content = &ContentRef{Mid: *r.mid, RID: r.rid, Name: name}
		}
		items[i] = TaskItem{
			ID:        row.ID,
			Status:    outwardStatus(row.Status),
			State:     outwardState(row.Status),
			Content:   content,
			Kind:      r.kind,
			Driver:    row.Driver,
			Model:     row.Model,
			Error:     row.Error,
			Attempts:  row.Attempts,
			CreatedAt: row.CreatedAt,
			UpdatedAt: row.UpdatedAt,
		}
	}
	return items, nil
}

// contentRef is the resolved content reference of one row (mid nil = no
// reference).
type contentRef struct {
	mid  *int64
	rid  int64
	name *string
	kind *string
}

// v10ContentMID maps the v10 content_type to the v11 mid (v11
// V10_CONTENT_MID).
var v10ContentMID = map[string]int64{"video": 1, "article": 2, "topic": 3}

// contentTables is the set of mids whose content table can resolve a name (v11
// CONTENT_TABLE: 1=vod, 2=art, 3=topic, 12=manga).
var contentTables = map[int64]struct{}{1: {}, 2: {}, 3: {}, 12: {}}

// isContentTable reports whether mid has a content table whose name the board
// can look up.
func isContentTable(mid int64) bool {
	_, ok := contentTables[mid]
	return ok
}

// refFor resolves the content reference of a row: first the migrated-v10 shape
// (params.v10_content_type / v10_content_id / v10_content_name), then the v11
// suggestion shape (context.mid / context.rid / context.type).
func refFor(row TaskRow) contentRef {
	if ref, ok := refFromParams(row.Params); ok {
		return ref
	}
	return refFromContext(row.Context)
}

// refFromParams handles the v10-migrated rows stored in params. ok is false
// when params is not the v10_content_* shape.
func refFromParams(params *string) (contentRef, bool) {
	if params == nil {
		return contentRef{}, false
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(*params), &m); err != nil {
		return contentRef{}, false
	}
	typeVal, hasType := m["v10_content_type"]
	if !hasType {
		return contentRef{}, false
	}
	typ, _ := typeVal.(string)
	rid := asInt(m["v10_content_id"])

	ref := contentRef{rid: rid}
	if typ != "" {
		kind := typ
		ref.kind = &kind
	}
	if rid > 0 {
		if mid, ok := v10ContentMID[typ]; ok {
			ref.mid = &mid
		}
	}
	if n, ok := m["v10_content_name"].(string); ok && n != "" {
		name := n
		ref.name = &name
	}
	return ref, true
}

// refFromContext handles the v11 suggestion rows stored in context JSON. A
// reference is returned only when context carries a positive rid (mirroring
// v11 `isset(mid, rid) && (int)rid > 0`).
func refFromContext(context *string) contentRef {
	if context == nil {
		return contentRef{}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(*context), &m); err != nil {
		return contentRef{}
	}
	rid := asInt(m["rid"])
	if rid <= 0 {
		return contentRef{}
	}
	midVal, hasMid := m["mid"]
	if !hasMid {
		return contentRef{}
	}
	mid := asInt(midVal)
	ref := contentRef{mid: &mid, rid: rid}
	if k, ok := m["type"].(string); ok {
		kind := k
		ref.kind = &kind
	}
	return ref
}

// asInt converts a JSON-decoded numeric value to int64 (0 when absent or not a
// number), mirroring PHP's `(int)` cast over decoded JSON.
func asInt(v any) int64 {
	f, ok := v.(float64)
	if !ok {
		return 0
	}
	return int64(f)
}

// sanitizeIDs de-duplicates the ids in first-occurrence order and drops
// non-positive values (v11 array_unique(array_filter(array_map('intval', $ids),
// fn($id) => $id > 0))).
func sanitizeIDs(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// sumCounts sums every status counter (v11 array_sum($counts)).
func sumCounts(counts map[int]int) int {
	total := 0
	for _, n := range counts {
		total += n
	}
	return total
}

// decodeOutput mirrors v11 show(): empty output is nil; a JSON array/object is
// decoded; any other value (including a JSON scalar or invalid JSON) is kept as
// the raw string.
func decodeOutput(raw *string) any {
	if raw == nil || *raw == "" {
		return nil
	}
	var v any
	if err := json.Unmarshal([]byte(*raw), &v); err == nil {
		switch v.(type) {
		case map[string]any, []any:
			return v
		}
	}
	return *raw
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
