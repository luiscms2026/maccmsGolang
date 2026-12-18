package playlistcreate

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// Service implements the D14 playlist request-side Create slice (v11
// MemberPlaylistService::create()). It is pure orchestration over a Repository
// and a ConfigProvider: validation happens here, while the atomic Create unit
// (lock → activeCount → enqueue → charge → insert) is owned by
// Repository.Transact.
type Service struct {
	repo   Repository
	config ConfigProvider
	now    func() time.Time
}

// New returns a Service backed by repo. A nil config fails closed with the v11
// defaults (Enabled=false → every Create returns ErrDisabled). Production wires
// the resolved ai config and a GORM-backed Repository whose transaction spans
// the ai_task insert, quota charge and ai_playlist insert.
func New(repo Repository, config ConfigProvider) *Service {
	if config == nil {
		config = defaults
	}
	return &Service{
		repo:   repo,
		config: config,
		now:    time.Now,
	}
}

// SetNow overrides the service clock (used for created_at and test determinism).
func (s *Service) SetNow(now func() time.Time) {
	if now != nil {
		s.now = now
	}
}

// Create implements POST /api/ai/playlists (v11 create(), :100). It validates
// the switch/theme/count/type_ids, then — inside one transaction — locks the
// member, rejects when the member already holds playlist_concurrency
// queued/running tasks, enqueues the ai_task (scope=ai, kind=member_playlist,
// version=v1), charges one quota unit (purpose ai_playlist, ref
// ai_task:<task_id>) and writes the ai_playlist row (stage=understand). Any
// failure inside the transaction (including a quota rejection) rolls the whole
// unit back, so no orphan task or unrecorded charge is left behind. On success
// it returns the queued task's public view (202). Errors are the sentinel
// values documented in the package comment.
func (s *Service) Create(ctx context.Context, in CreateInput) (Task, error) {
	cfg := s.config()
	if !cfg.Enabled {
		return Task{}, ErrDisabled
	}

	theme := strings.TrimSpace(in.Theme)
	limit := maxItems(cfg)
	count := DefaultCount
	if in.Count != nil {
		count = *in.Count
	} else if count > limit {
		// v11 `$count ??= min(DEFAULT_COUNT, $max)`: an omitted count defaults
		// to 12, clamped by the configured upper bound.
		count = limit
	}

	if !validTheme(theme, in.AnnexID) || count < 1 || count > limit || !validTypeIDs(in.TypeIDs) {
		return Task{}, ErrValidation
	}

	typeIDs := dedupeIDs(in.TypeIDs)
	mode := ModeText
	if in.AnnexID > 0 {
		mode = ModeImage
	}

	var created PlaylistRow
	err := s.repo.Transact(ctx, func(tx Tx) error {
		if err := tx.LockMember(ctx, in.UserID); err != nil {
			return err
		}
		active, err := tx.ActiveCount(ctx, in.UserID)
		if err != nil {
			return err
		}
		if active >= concurrency(cfg) {
			return ErrBusy
		}

		prompt := theme
		if prompt == "" {
			prompt = imagePrompt
		}
		id, err := tx.Enqueue(ctx, EnqueueInput{
			Prompt:        prompt,
			PromptVersion: promptVersion,
			Scope:         scopeAI,
			TaskKind:      taskKindMemberPlaylist,
		})
		if err != nil {
			return err
		}

		ledgerID, err := tx.Charge(ctx, ChargeInput{
			UserID:  in.UserID,
			Purpose: purposePlaylist,
			Amount:  1,
			RefType: refTypeAITask,
			RefID:   strconv.FormatInt(id, 10),
		})
		if err != nil {
			return err
		}

		created = PlaylistRow{
			TaskID:    id,
			UserID:    in.UserID,
			LedgerID:  ledgerID,
			Mode:      mode,
			Theme:     theme,
			AnnexID:   in.AnnexID,
			TypeIDs:   encodeTypeIDs(typeIDs),
			ItemCount: count,
			Stage:     StageUnderstand,
			CreatedAt: s.now().In(siteLocation).Format(DateTimeLayout),
		}
		return tx.InsertPlaylist(ctx, created)
	})
	if err != nil {
		return Task{}, err
	}

	return s.view(created, typeIDs), nil
}

// view renders the fresh queued task's public view (v11 show() for a queued
// row: status=queued, stage=understand, no error/result).
func (s *Service) view(row PlaylistRow, typeIDs []int64) Task {
	stage := StageUnderstand
	return Task{
		ID:        row.TaskID,
		Status:    StatusQueued,
		Stage:     &stage,
		Mode:      row.Mode,
		Theme:     row.Theme,
		Count:     max(0, row.ItemCount),
		TypeIDs:   typeIDs,
		CreatedAt: formatCreatedAt(row.CreatedAt),
	}
}
