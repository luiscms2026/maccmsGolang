package thread

import (
	"context"
	"encoding/json"
)

// Service implements the D14 thread ownership slice (v11 AiThreadService's
// list / show / archive / delete over AiThreadOwner).
type Service struct {
	repo Repository
}

// New returns a Service backed by repo. Production wires the GORM adapter over
// the ai_thread / ai_thread_message tables; tests use MemoryStore.
func New(repo Repository) *Service {
	return &Service{repo: repo}
}

// List implements GET /api/ai/threads (v11 list(), V24030): return the owner's
// threads of the requested archive state, ordered by most-recently-active
// (updated_at DESC, id DESC) and capped at ListLimit. An anonymous owner (guest
// without a client id) yields an empty list, never an error.
func (s *Service) List(ctx context.Context, owner ThreadOwner, archived bool) ([]ThreadView, error) {
	if owner.IsAnonymous() {
		return []ThreadView{}, nil
	}
	status := StatusActive
	if archived {
		status = StatusArchived
	}
	rows, err := s.repo.List(ctx, owner, status, ListLimit)
	if err != nil {
		return nil, err
	}
	out := make([]ThreadView, 0, len(rows))
	for _, r := range rows {
		out = append(out, present(r))
	}
	return out, nil
}

// Show implements GET /api/ai/threads/{id} (v11 show(), V24068): return the
// owned thread plus its messages ordered by id ascending. A non-owned (or
// absent, or malformed-uid, or anonymous) request is ErrNotFound.
func (s *Service) Show(ctx context.Context, owner ThreadOwner, uid string) (ThreadDetail, error) {
	row, err := s.findOwned(ctx, owner, uid)
	if err != nil {
		return ThreadDetail{}, err
	}
	msgs, err := s.repo.Messages(ctx, row.ID)
	if err != nil {
		return ThreadDetail{}, err
	}
	out := ThreadDetail{
		ThreadView: present(*row),
		Messages:   make([]MessageView, 0, len(msgs)),
	}
	for _, m := range msgs {
		out.Messages = append(out.Messages, presentMessage(m))
	}
	return out, nil
}

// Archive implements POST /api/ai/threads/{id}/archive (v11 archive(), V24108):
// mark the owned thread archived. Only the status column changes; updated_at is
// left untouched (it records the last conversation time, not an archive event).
// A non-owned (or absent) thread is ErrNotFound.
func (s *Service) Archive(ctx context.Context, owner ThreadOwner, uid string) error {
	row, err := s.findOwned(ctx, owner, uid)
	if err != nil {
		return err
	}
	return s.repo.SetStatus(ctx, row.ID, StatusArchived)
}

// Delete implements DELETE /api/ai/threads/{id} (v11 delete(), V24090): remove
// the owned thread and all of its messages in one transaction (physical delete,
// no soft-delete). A non-owned (or absent) thread is ErrNotFound and nothing is
// removed.
func (s *Service) Delete(ctx context.Context, owner ThreadOwner, uid string) error {
	row, err := s.findOwned(ctx, owner, uid)
	if err != nil {
		return err
	}
	return s.repo.Delete(ctx, row.ID)
}

// findOwned mirrors v11 AiThreadService::findOwned: an anonymous owner, a uid
// that is not a valid thr_ id, or a thread that is absent OR not owned by the
// caller all return ErrNotFound (404) — the contract never distinguishes
// existence from ownership.
func (s *Service) findOwned(ctx context.Context, owner ThreadOwner, uid string) (*Thread, error) {
	if owner.IsAnonymous() || !UIDPattern.MatchString(uid) {
		return nil, ErrNotFound
	}
	row, err := s.repo.Find(ctx, owner, uid)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}
	return row, nil
}

// present maps an internal thread row to its outward view (v11 present()).
func present(row Thread) ThreadView {
	return ThreadView{
		ID:             row.UID,
		Title:          row.Title,
		SearchMode:     row.SearchMode,
		Archived:       row.Status == StatusArchived,
		MessageCount:   row.MessageCount,
		LastResponseID: row.LastResponseID,
		CreatedAt:      row.CreatedAt,
		UpdatedAt:      row.UpdatedAt,
	}
}

// presentMessage maps an internal message row to its outward view (v11 show()
// message mapping). payload is best-effort JSON-decoded; NULL or invalid JSON
// becomes nil (v11 json_decode(..., true) ?: null). The #1179 images refresh is
// a cross-service (MemberAiImageService) concern left to the integrator.
func presentMessage(m Message) MessageView {
	return MessageView{
		ID:         m.ID,
		ResponseID: m.ResponseID,
		Role:       m.Role,
		Content:    m.Content,
		Payload:    decodePayload(m.Payload),
		CreatedAt:  m.CreatedAt,
	}
}

// decodePayload decodes a raw JSON payload string into an any value, returning
// nil for NULL or invalid JSON (mirroring v11 json_decode's null on failure).
func decodePayload(raw *string) any {
	if raw == nil {
		return nil
	}
	var v any
	if err := json.Unmarshal([]byte(*raw), &v); err != nil {
		return nil
	}
	return v
}
