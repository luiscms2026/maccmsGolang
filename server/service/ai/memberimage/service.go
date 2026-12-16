package memberimage

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// Service implements the D14 member-image slice (v11 MemberAiImageService).
// It is pure orchestration over a Repository and a ConfigProvider: validation
// happens here, while the atomic Create unit (lock → activeCount → enqueue →
// charge → insert) is owned by Repository.Transact.
type Service struct {
	repo   Repository
	config ConfigProvider
	now    func() time.Time
}

// New returns a Service backed by repo. A nil config fails closed with the v11
// defaults (Enabled=false → every Create returns ErrDisabled). Production wires
// the resolved ai config and a GORM-backed Repository whose transaction spans
// the ai_task insert, quota charge and ai_member_image insert.
func New(repo Repository, config ConfigProvider) *Service {
	if config == nil {
		config = defaults
	}
	return &Service{
		repo:   repo,
		config: config,
		now:    func() time.Time { return time.Now().UTC() },
	}
}

// SetNow overrides the service clock (used for created_at and test determinism).
func (s *Service) SetNow(now func() time.Time) {
	if now != nil {
		s.now = now
	}
}

var _ MemberImageService = (*Service)(nil)

// Create implements POST /api/ai/images (v11 create(), :76). It validates the
// switch/prompt/thread_id, then — inside one transaction — locks the member,
// rejects when the member already holds member_image_concurrency queued/running
// tasks, enqueues the ai_task (scope=ai, kind=member_image, version=v1), charges
// one quota unit (purpose ai_image, ref ai_task:<task_id>) and writes the
// ai_member_image row. Any failure inside the transaction (including a quota
// rejection) rolls the whole unit back, so no orphan task or unrecorded charge
// is left behind. On success it returns the queued task's public view (202).
// Errors are the sentinel values documented in the package comment.
func (s *Service) Create(ctx context.Context, userID int64, prompt string, threadID *string) (Task, error) {
	cfg := s.config()
	if !cfg.Enabled {
		return Task{}, ErrDisabled
	}

	prompt = strings.TrimSpace(prompt)
	if !validPrompt(prompt, promptMax(cfg)) {
		return Task{}, ErrValidation
	}
	if threadID != nil && !threadIDPattern.MatchString(*threadID) {
		return Task{}, ErrValidation
	}

	var taskID int64
	err := s.repo.Transact(ctx, func(tx Tx) error {
		if err := tx.LockMember(ctx, userID); err != nil {
			return err
		}
		active, err := tx.ActiveCount(ctx, userID)
		if err != nil {
			return err
		}
		if active >= concurrency(cfg) {
			return ErrBusy
		}

		id, err := tx.Enqueue(ctx, EnqueueInput{
			Prompt:        prompt,
			PromptVersion: promptVersion,
			Scope:         scopeAI,
			TaskKind:      taskKindMemberImage,
			Params:        encodeParams(threadID),
		})
		if err != nil {
			return err
		}

		ledgerID, err := tx.Charge(ctx, ChargeInput{
			UserID:  userID,
			Purpose: purposeImage,
			Amount:  1,
			RefType: refTypeAITask,
			RefID:   strconv.FormatInt(id, 10),
		})
		if err != nil {
			return err
		}

		taskID = id
		return tx.InsertMemberImage(ctx, MemberImageRow{
			TaskID:    id,
			UserID:    userID,
			LedgerID:  ledgerID,
			ThreadID:  cloneStringPtr(threadID),
			CreatedAt: s.now().In(siteLocation).Format(DateTimeLayout),
		})
	})
	if err != nil {
		return Task{}, err
	}

	return s.Show(ctx, userID, taskID)
}

// Show implements GET /api/ai/images/{id} (v11 show(), :118): read-only, only
// the caller's own rows; a foreign or missing id is not_found (404).
func (s *Service) Show(ctx context.Context, userID, id int64) (Task, error) {
	row, err := s.repo.FindByID(ctx, userID, id)
	if err != nil {
		return Task{}, err
	}
	if row == nil {
		return Task{}, ErrNotFound
	}
	return s.formatRow(*row), nil
}

// Statuses implements GET /api/ai/images/statuses (v11 statuses(), :131):
// read-only batch; empty or over-StatusesMax id lists are validation_failed;
// foreign/missing ids are omitted, and the result preserves the request order
// (after de-duplication).
func (s *Service) Statuses(ctx context.Context, userID int64, ids []int64) ([]Task, error) {
	if len(ids) == 0 || len(ids) > StatusesMax {
		return nil, ErrValidation
	}
	unique := dedupeIDs(ids)

	rows, err := s.repo.ListByIDs(ctx, userID, unique)
	if err != nil {
		return nil, err
	}

	byID := make(map[int64]Task, len(rows))
	for _, r := range rows {
		byID[r.TaskID] = s.formatRow(r)
	}
	out := make([]Task, 0, len(unique))
	for _, id := range unique {
		if t, ok := byID[id]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

// Refund implements the worker's terminal-failure hook (v11
// MemberAiImageService::refund(), :175): resolve the task's ledger_id and refund
// it. The "refund at most once" guarantee lives in the Repository's conditional
// update (status 1 → 2); a missing row (or quota disabled, ledger_id=0) yields
// (false, nil) without touching anything.
func (s *Service) Refund(ctx context.Context, taskID int64) (bool, error) {
	ledgerID, err := s.repo.LedgerID(ctx, taskID)
	if err != nil {
		return false, err
	}
	if ledgerID <= 0 {
		return false, nil
	}
	return s.repo.Refund(ctx, ledgerID)
}

// formatRow maps a join row to the public Task view (v11 rows()).
func (s *Service) formatRow(row Row) Task {
	status := mapStatus(row.TaskStatus)

	var url *string
	if status == StatusSucceeded {
		if u, ok := storedResult(row.Result); ok {
			url = &u
		}
	}

	var failure *string
	if status == StatusFailed {
		f := errorGenerationFailed
		failure = &f
	}

	return Task{
		ID:        row.TaskID,
		Status:    status,
		URL:       url,
		Error:     failure,
		ThreadID:  cloneStringPtr(row.ThreadID),
		CreatedAt: formatCreatedAt(row.CreatedAt),
	}
}

// encodeParams renders the ai_task.params JSON. threadID is validated to
// [A-Za-z0-9_-]{1,64} before this point, so no JSON escaping is needed; a nil
// threadID yields an empty (no-params) string.
func encodeParams(threadID *string) string {
	if threadID == nil {
		return ""
	}
	return `{"thread_id":"` + *threadID + `"}`
}
