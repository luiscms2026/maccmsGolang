package comment

import (
	"context"
	"strings"
)

// Repository is the persistence boundary for comments. The integrator
// implements it against the `comment` table; tests use an in-memory
// implementation. Visibility is the adapter's responsibility: TopLevel and
// Replies return only StatusApproved rows, matching v11's public list (only
// status=1 top-level comments, then status=1 replies pulled in one batch by
// pid).
type Repository interface {
	// TopLevel returns the approved (status=1) top-level (pid=0) comments for a
	// target, in v11 list order (created_at DESC, id DESC), for the given
	// offset/limit window.
	TopLevel(ctx context.Context, mid int8, rid int32, offset, limit int) ([]Comment, error)
	// CountTopLevel returns the total approved top-level comments for a target
	// (for pagination).
	CountTopLevel(ctx context.Context, mid int8, rid int32) (int, error)
	// Replies returns the approved (status=1) child comments for the given
	// parent ids, in one batch (v11 "按 pid 一次性拉取子回复").
	Replies(ctx context.Context, parentIDs []int64) ([]Comment, error)
	// FindParent returns the top-level comment matching the exact v11 parent
	// gate where-clause (id=pid AND mid=mid AND rid=rid AND pid=0 AND
	// status=1), or found=false. It is the single source of truth for the
	// parent rule; Create maps not-found to CodeCommentParentInvalid.
	FindParent(ctx context.Context, pid int64, mid int8, rid int32) (*Comment, bool, error)
	// Insert creates a comment row and returns the stored row with its assigned
	// id and created-at filled in.
	Insert(ctx context.Context, c Comment) (*Comment, error)
	// SetStatus sets status on the given ids and returns the number of rows
	// changed. Missing ids are a no-op (not an error), matching the batch
	// audit/block semantics.
	SetStatus(ctx context.Context, ids []int64, status Status) (int, error)
}

// Service implements the D11 comment parent/child hierarchy and audit-status
// slice.
type Service struct {
	repo Repository
}

// New returns a Service backed by repo.
func New(repo Repository) *Service {
	return &Service{repo: repo}
}

// List returns the approved top-level comments for a target with their
// assembled in-thread replies (楼中楼). offset/limit are 0-based.
func (s *Service) List(ctx context.Context, mid int8, rid int32, offset, limit int) (*Page, error) {
	if !IsKnownMid(mid) {
		return nil, &Error{Code: CodeValidationFailed}
	}

	tops, err := s.repo.TopLevel(ctx, mid, rid, offset, limit)
	if err != nil {
		return nil, err
	}
	total, err := s.repo.CountTopLevel(ctx, mid, rid)
	if err != nil {
		return nil, err
	}

	if len(tops) == 0 {
		return &Page{Total: total}, nil
	}

	parentIDs := make([]int64, len(tops))
	for i, t := range tops {
		parentIDs[i] = t.ID
	}
	replies, err := s.repo.Replies(ctx, parentIDs)
	if err != nil {
		return nil, err
	}

	return &Page{Total: total, Items: AssembleThread(tops, replies)}, nil
}

// Create validates the request and stores a new comment. The parent/child rule
// mirrors v11 create(): a reply (pid>0) requires a parent matching
// id=pid AND mid AND rid AND pid=0 AND status=1 (see Repository.FindParent),
// otherwise CodeCommentParentInvalid. The initial status is StatusHidden when
// audit is true, StatusApproved otherwise (v11 `status = audit ? 0 : 1`). It
// returns the stored row with its assigned id, status and created-at.
func (s *Service) Create(ctx context.Context, req CreateRequest) (*Comment, error) {
	if !IsKnownMid(req.Mid) {
		return nil, &Error{Code: CodeValidationFailed}
	}

	content := strings.TrimSpace(req.Content)
	if content == "" || req.PID < 0 {
		return nil, &Error{Code: CodeValidationFailed}
	}

	if req.PID > 0 {
		if _, found, err := s.repo.FindParent(ctx, req.PID, req.Mid, req.Rid); err != nil {
			return nil, err
		} else if !found {
			return nil, &Error{Code: CodeCommentParentInvalid}
		}
	}

	status := StatusApproved
	if req.Audit {
		status = StatusHidden
	}

	return s.repo.Insert(ctx, Comment{
		Mid:     req.Mid,
		Rid:     req.Rid,
		PID:     req.PID,
		UserID:  req.UserID,
		Status:  status,
		Name:    req.Name,
		Content: content,
	})
}

// Audit batch-approves the given ids (status -> 1), mirroring the admin
// `POST /admin/comments/audit` transition. It returns the number of rows
// changed. Duplicate ids are collapsed first.
func (s *Service) Audit(ctx context.Context, ids []int64) (int, error) {
	return s.repo.SetStatus(ctx, dedupe(ids), StatusApproved)
}

// Block batch-hides the given ids (status -> 0), mirroring the admin
// `POST /admin/comments/block` transition. It returns the number of rows
// changed. Duplicate ids are collapsed first.
func (s *Service) Block(ctx context.Context, ids []int64) (int, error) {
	return s.repo.SetStatus(ctx, dedupe(ids), StatusHidden)
}

// dedupe collapses duplicate ids preserving first-seen order.
func dedupe(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
